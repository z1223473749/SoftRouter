#!/usr/bin/env python3
"""Apply a validated Lightsail IPv4 change from a restricted local socket."""

import hashlib
import ipaddress
import json
import os
from pathlib import Path
import re
import socket
import socketserver
import stat
import subprocess
import tempfile
import threading
import time
import urllib.parse
import urllib.request


ROUTER = Path("/etc/sing-box/config.json")
PANEL = Path("/etc/softrouter/config.json")
STATE = Path("/var/lib/softrouter-node-ip")
JOURNAL = STATE / "pending.json"
CONTROL = "127.0.0.1:9090"
SING_BOX = "/usr/bin/sing-box"
SYSTEMCTL = "/usr/bin/systemctl"
PROBE_LIMIT = 3500


class UpdateError(Exception):
    pass


def run(*args, timeout=7):
    return subprocess.run(args, capture_output=True, check=True, timeout=timeout).stdout


def json_bytes(data):
    return (json.dumps(data, indent=2, ensure_ascii=False) + "\n").encode()


def sync_dir(path):
    fd = os.open(path, os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def atomic_write(path, data, owner=None):
    fd, name = tempfile.mkstemp(prefix=".softrouter-", dir=path.parent)
    try:
        with os.fdopen(fd, "wb") as stream:
            if owner:
                os.fchown(stream.fileno(), owner.st_uid, owner.st_gid)
                os.fchmod(stream.fileno(), stat.S_IMODE(owner.st_mode))
            stream.write(data)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(name, path)
        sync_dir(path.parent)
    finally:
        Path(name).unlink(missing_ok=True)


def digest(content):
    return hashlib.sha256(content).hexdigest()


def is_public_ipv4(value):
    try:
        address = ipaddress.IPv4Address(value)
    except (ValueError, TypeError):
        return False
    return str(address) == value and address.is_global and not address.is_multicast


def managed_outbounds(config, panel):
    tags = {node["id"] for node in panel["nodes"]}
    outbounds = {}
    for row in config["outbounds"]:
        tag = row.get("tag")
        if tag not in tags:
            continue
        if tag in outbounds or row.get("type") != "hysteria2" or not is_public_ipv4(row.get("server")):
            raise UpdateError("现有出站配置不支持从看板换址")
        outbounds[tag] = row
    if outbounds.keys() != tags or len(tags) != 2:
        raise UpdateError("换址需要两个已配置的 Hysteria 2 出站")
    return outbounds


def make_candidate(config, outbounds, tag, before, after):
    if tag not in outbounds or outbounds[tag]["server"] != before:
        raise UpdateError("当前拨号地址已变化，请刷新后再确认")
    if any(node["server"] == after for node in outbounds.values()):
        raise UpdateError("该地址已在现有出口中使用")
    tun = [item for item in config["inbounds"] if item.get("type") == "tun" and item.get("auto_redirect")]
    old_prefix = before + "/32"
    new_prefix = after + "/32"
    if len(tun) != 1 or tun[0].get("route_exclude_address", []).count(old_prefix) != 1:
        raise UpdateError("无法定位该节点的 TUN 绕行规则")
    excludes = tun[0]["route_exclude_address"]
    if new_prefix in excludes:
        raise UpdateError("新地址已出现在其他 TUN 绕行规则中")
    excludes[excludes.index(old_prefix)] = new_prefix
    outbounds[tag]["server"] = after


def check(path, work_dir):
    try:
        run(SING_BOX, "-D", str(work_dir), "-c", str(path), "check")
    except (subprocess.SubprocessError, OSError) as exc:
        raise UpdateError("sing-box 配置校验失败") from exc


def probe_candidate(node, probe_url, work_dir, mark):
    # Use a separate one-node outbound and the live TUN output mark, so this
    # probes the new address without changing the active TUN configuration.
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        port = listener.getsockname()[1]
    trial = {
        "log": {"level": "error"},
        "inbounds": [{"type": "mixed", "listen": "127.0.0.1", "listen_port": port}],
        "outbounds": [dict(node, routing_mark=mark)],
        "route": {"auto_detect_interface": True, "final": node["tag"]},
    }
    path = work_dir / "test.json"
    path.write_bytes(json_bytes(trial))
    check(path, work_dir)
    process = subprocess.Popen(
        [SING_BOX, "-D", str(work_dir), "-c", str(path), "run"],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    try:
        for _ in range(8):
            if process.poll() is not None:
                break
            try:
                result = run(
                    "/usr/bin/curl", "--silent", "--noproxy", "",
                    "--socks5-hostname", f"127.0.0.1:{port}", "--connect-timeout", "2",
                    "--max-time", "5", "--output", "/dev/null", "--write-out", "%{http_code}",
                    probe_url, timeout=6,
                )
                if result == b"204" and process.poll() is None:
                    return
                break
            except subprocess.CalledProcessError as exc:
                if exc.returncode != 7:
                    break
                time.sleep(0.15)
            except subprocess.TimeoutExpired:
                break
        raise UpdateError("新 IP 未通过 Hysteria 2 出网检测")
    finally:
        process.terminate()
        try:
            process.wait(timeout=2)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()


def controller(config):
    settings = config.get("experimental", {}).get("clash_api", {})
    if settings.get("external_controller") != CONTROL or not settings.get("secret"):
        raise UpdateError("当前 Clash API 配置不支持换址验证")
    return settings["secret"]


def route_delay(secret, node, probe_url):
    query = urllib.parse.urlencode({"url": probe_url, "timeout": PROBE_LIMIT})
    url = f"http://{CONTROL}/proxies/{urllib.parse.quote(node, safe='')}/delay?{query}"
    request = urllib.request.Request(url, headers={"Authorization": "Bearer " + secret})
    client = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with client.open(request, timeout=5) as response:
        return json.load(response)["delay"]


def control_listener():
    output = run("/usr/bin/ss", "-Hlnte", "( sport = :9090 )").decode()
    for line in output.splitlines():
        if CONTROL in line.split():
            match = re.search(r"\bino:(\d+)\b", line)
            if match:
                return match.group(1)
    return ""


def wait_for_control(previous):
    end = time.monotonic() + 12
    while time.monotonic() < end:
        current = control_listener()
        if current and current != previous:
            return
        time.sleep(0.25)
    raise UpdateError("等待 sing-box 重新加载超时")


def reload_router():
    try:
        previous = control_listener()
        run(SYSTEMCTL, "reload", "sing-box.service")
        wait_for_control(previous)
    except (subprocess.SubprocessError, OSError) as exc:
        raise UpdateError("sing-box 未能重新加载配置") from exc


def clear_pending():
    JOURNAL.unlink()
    sync_dir(STATE)


def recover_pending():
    if not JOURNAL.exists():
        return
    pending = json.loads(JOURNAL.read_bytes())
    original = pending["original"].encode()
    current = ROUTER.read_bytes()
    if digest(current) == pending["candidate"]:
        atomic_write(ROUTER, original, ROUTER.stat())
    elif current != original:
        raise UpdateError("检测到其他配置更新，请管理员检查换址备份")
    try:
        reload_router()
    except UpdateError:
        previous = control_listener()
        run(SYSTEMCTL, "restart", "sing-box.service", timeout=15)
        wait_for_control(previous)
    clear_pending()


def apply(data):
    tag, before, after = (data.get(key) for key in ("node", "currentIp", "newIp"))
    if not isinstance(tag, str) or not is_public_ipv4(before) or not is_public_ipv4(after) or before == after:
        raise UpdateError("地址或节点无效")
    if JOURNAL.exists():
        raise UpdateError("存在待处理的换址备份，请管理员核查")
    if list(ROUTER.parent.glob("*.json")) != [ROUTER]:
        raise UpdateError("需要管理员确认当前 sing-box 配置目录")
    panel = json.loads(PANEL.read_bytes())
    original = ROUTER.read_bytes()
    config = json.loads(original)
    outbounds = managed_outbounds(config, panel)
    secret = controller(config)
    make_candidate(config, outbounds, tag, before, after)
    other = next(name for name in outbounds if name != tag)
    probe_url = panel.get("probe_url") or "https://www.gstatic.com/generate_204"
    if urllib.parse.urlsplit(probe_url).scheme != "https":
        raise UpdateError("出网检测需要 HTTPS 地址")
    try:
        delay = route_delay(secret, other, probe_url)
        if not 0 <= delay <= panel.get("slow_ms", 1500):
            raise UpdateError("另一条线路暂不适合接管流量")
    except (OSError, ValueError, KeyError, TypeError) as exc:
        raise UpdateError("另一条线路未通过出网检测") from exc

    updated = json_bytes(config)
    with tempfile.TemporaryDirectory(dir=STATE) as name:
        trial_dir = Path(name)
        candidate = trial_dir / "candidate.json"
        candidate.write_bytes(updated)
        check(candidate, Path("/var/lib/sing-box"))
        tun = next(row for row in config["inbounds"] if row.get("type") == "tun" and row.get("auto_redirect"))
        probe_candidate(outbounds[tag], probe_url, trial_dir, tun.get("auto_redirect_output_mark", "0x2024"))

    if ROUTER.read_bytes() != original:
        raise UpdateError("检测到其他配置更新，请刷新后再试")
    owner = ROUTER.stat()
    atomic_write(JOURNAL, json_bytes({"original": original.decode(), "candidate": digest(updated)}))
    try:
        atomic_write(ROUTER, updated, owner)
        reload_router()
        for node in (tag, other):
            if not 0 <= route_delay(secret, node, probe_url) <= PROBE_LIMIT:
                raise UpdateError("加载后出口检测未通过")
    except Exception as exc:
        try:
            recover_pending()
        except Exception:
            raise UpdateError("加载和回滚未能确认，请管理员检查 sing-box") from exc
        raise UpdateError("加载后验证失败，已恢复换址前的配置") from exc
    clear_pending()


class Handler(socketserver.StreamRequestHandler):
    timeout = 5

    def handle(self):
        try:
            data = json.loads(self.rfile.readline(4097))
            if set(data) != {"node", "currentIp", "newIp"}:
                raise UpdateError("请求格式错误")
            if not self.server.update_lock.acquire(timeout=0.2):
                raise UpdateError("上一笔换址还在处理")
            try:
                if not any(data.values()):
                    config = json.loads(ROUTER.read_bytes())
                    panel = json.loads(PANEL.read_bytes())
                    nodes = managed_outbounds(config, panel)
                    result = {"endpoints": {tag: item["server"] for tag, item in nodes.items()}}
                else:
                    apply(data)
                    result = {}
            finally:
                self.server.update_lock.release()
        except UpdateError as exc:
            result = {"error": str(exc)}
        except (ValueError, TypeError, OSError, KeyError, subprocess.SubprocessError):
            result = {"error": "无法读取或验证本机换址配置"}
        try:
            self.wfile.write(json_bytes(result))
        except OSError:
            pass


def serve():
    if os.environ.get("LISTEN_PID") != str(os.getpid()) or os.environ.get("LISTEN_FDS") != "1":
        raise RuntimeError("Requires the systemd Unix socket")
    recover_pending()
    with socketserver.ThreadingUnixStreamServer("", Handler, bind_and_activate=False) as server:
        server.socket.close()
        server.socket = socket.fromfd(3, socket.AF_UNIX, socket.SOCK_STREAM)
        server.update_lock = threading.Lock()
        server.serve_forever()


if __name__ == "__main__":
    serve()
