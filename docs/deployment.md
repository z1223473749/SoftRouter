# 软路由搭建与 SoftRouter 部署

## 1. 网络拓扑

示例使用一台 Ubuntu 或 Debian Linux 软路由、两台分属不同 AWS 区域的 Lightsail 实例，以及同网段的测试设备。软路由使用带 Clash API 的 sing-box 1.14，两个云节点运行 Hysteria 2。

```text
内网终端 → Linux 软路由 / sing-box → 东部 Lightsail / Hysteria 2
                              └→ 西部 Lightsail / Hysteria 2

浏览器 → SoftRouter 看板 → 本机 Clash API
                     └→ AWS Lightsail 只读 API
```

| 用途 | 文档示例 | 部署时填写 |
| --- | --- | --- |
| 上游路由 | `192.168.50.1` | 原路由器的内网地址 |
| Linux 软路由 | `192.168.50.2` | 在上游做 DHCP 保留或分配固定内网地址 |
| 内网网段 | `192.168.50.0/24` | 客户端实际所在网段 |
| 西部出口测试设备 | `192.168.50.21` | 测试设备的固定地址 |
| 东部 Lightsail | `us-east-1` / `router-exit-east` | 实际区域及实例名 |
| 西部 Lightsail | `us-west-2` / `router-exit-west` | 实际区域及实例名 |

软路由自己的默认网关指向上游路由器。先只把一台测试设备的 IPv4 默认网关改为软路由地址，验证成功后再给其他设备配置。已有软路由可直接跳到第 3 节的 Clash API 和出站组配置，按字段合并现有规则。

## 2. 搭建两个 Lightsail 节点

1. 在两个不同区域各建一台 Linux 实例，分别分配同区域的 Lightsail 静态 IPv4 并绑定。为两个节点分别配置 DNS A 记录，填各自绑定的 IPv4。[Lightsail 静态 IP](https://docs.aws.amazon.com/lightsail/latest/userguide/lightsail-create-static-ip.html)
2. 在两台实例的 Lightsail 防火墙放行入站 `443/UDP`。如果 Ubuntu 自身启用了防火墙，也放行该端口。下文用 ACME HTTP 验证证书，还需要证书机构能访问 `80/TCP`。SSH 端口可按管理来源限制。[Lightsail 防火墙](https://docs.aws.amazon.com/lightsail/latest/userguide/understanding-firewall-and-port-mappings-in-amazon-lightsail.html)
3. 按官方安装指引安装 Hysteria 2 的 systemd 服务。分别编辑两台实例的 `/etc/hysteria/config.yaml`。修改示例域名、证书邮箱和密码，每台用独立密码，可用 `openssl rand -hex 24` 生成。[Hysteria 2 安装](https://v2.hysteria.network/docs/getting-started/Server-Installation-Script/) · [服务端 TLS 和认证](https://v2.hysteria.network/docs/advanced/Full-Server-Config/)

```yaml
listen: :443
acme:
  domains:
    - east.example.com
  email: ops@example.com
  type: http
auth:
  type: password
  password: REPLACE_WITH_EAST_HY2_PASSWORD
```

西部节点将域名和密码换为自己的值。启动或重启 Hysteria 2，然后检查日志和 UDP 端口。

```sh
sudo systemctl enable --now hysteria-server.service
sudo systemctl restart hysteria-server.service
sudo journalctl -u hysteria-server.service -n 40 --no-pager
sudo ss -lun 'sport = :443'
```

## 3. 配置 Linux 软路由

按发行版安装支持 Clash API 的 sing-box。新建软路由需要开启 IPv4 转发。如果已有转发、防火墙和分流设置，保留原有规则，只合并所需配置。[sing-box 安装](https://sing-box.sagernet.org/installation/package-manager/) · [Linux TUN 配置](https://sing-box.sagernet.org/configuration/inbound/tun/)

```sh
printf '%s\n'   'net.ipv4.ip_forward = 1'   'net.ipv4.conf.all.send_redirects = 0'   'net.ipv4.conf.default.send_redirects = 0' |
  sudo tee /etc/sysctl.d/80-softrouter.conf >/dev/null
sudo sysctl -p /etc/sysctl.d/80-softrouter.conf
```

单网口旁路由如果仍向客户端发 ICMP Redirect，还需要把对应 LAN 网卡的 `net.ipv4.conf.<网卡>.send_redirects` 设为 0。先保留原网关作为测试设备的恢复选项。

下面是新建软路由的完整 `/etc/sing-box/config.json` 示例。示例只分配 `192.168.50.21` 走西部，其他需要代理的流量走东部。内网目标走直连，DNS 示例使用上游路由器的解析服务。已有路由规则时，保留现有的 DNS 和直连规则顺序，把对应流量的出站改为 selector 标签。

```json
{
  "log": { "level": "warn", "timestamp": true },
  "dns": {
    "servers": [{ "type": "udp", "tag": "lan-dns", "server": "192.168.50.1" }],
    "final": "lan-dns"
  },
  "inbounds": [
    {
      "type": "tun",
      "tag": "tun-in",
      "address": ["172.31.255.1/30"],
      "auto_route": true,
      "auto_redirect": true,
      "route_exclude_address": ["192.168.50.0/24", "192.0.2.41/32", "203.0.113.82/32"]
    }
  ],
  "outbounds": [
    { "type": "direct", "tag": "direct" },
    {
      "type": "hysteria2",
      "tag": "hy2-east",
      "server": "192.0.2.41",
      "server_port": 443,
      "password": "REPLACE_WITH_EAST_HY2_PASSWORD",
      "tls": { "enabled": true, "server_name": "east.example.com" }
    },
    {
      "type": "hysteria2",
      "tag": "hy2-west",
      "server": "203.0.113.82",
      "server_port": 443,
      "password": "REPLACE_WITH_WEST_HY2_PASSWORD",
      "tls": { "enabled": true, "server_name": "west.example.com" }
    },
    {
      "type": "selector",
      "tag": "exit-east",
      "outbounds": ["hy2-east", "hy2-west"],
      "default": "hy2-east",
      "interrupt_exist_connections": false
    },
    {
      "type": "selector",
      "tag": "exit-west",
      "outbounds": ["hy2-east", "hy2-west"],
      "default": "hy2-west",
      "interrupt_exist_connections": false
    }
  ],
  "route": {
    "auto_detect_interface": true,
    "default_domain_resolver": "lan-dns",
    "rules": [
      { "inbound": "tun-in", "port": 53, "action": "hijack-dns" },
      { "ip_is_private": true, "action": "route", "outbound": "direct" },
      { "source_ip_cidr": ["192.168.50.21/32"], "action": "route", "outbound": "exit-west" }
    ],
    "final": "exit-east"
  },
  "experimental": {
    "cache_file": { "enabled": true },
    "clash_api": { "external_controller": "127.0.0.1:9090", "secret": "REPLACE_WITH_CLASH_SECRET" }
  }
}
```

- 把示例公网 IPv4 同时替换到 `server` 和 `route_exclude_address` 的 `/32` 条目，使到节点的拨号流量绕开 TUN。TUN 地址段需与已有网段错开。
- `tls.server_name` 要与云节点证书的域名一致。TUN、IPv6 和现有 DNS 策略按实际网络合并。需要让公网 DNS 走代理时，把 DNS 的出站指向可切换的 selector。
- 每个 selector 都包含两个节点，默认首选不同。SoftRouter 根据健康检查修改 selector 的目标。Clash API 仅绑定回环地址，密钥使用单独生成的随机值。

使用软件包的 systemd 服务时，先确认它读取的配置目录和数据目录。配置文件应允许 sing-box 服务读取，并避免其他用户读取其中的密码。新装可用下面的命令校验并启动，已有服务在备份、校验和维护时段确认后再加载。

```sh
sudo systemctl cat sing-box.service
sudo sing-box check -c /etc/sing-box/config.json
sudo systemctl enable sing-box.service
sudo systemctl restart sing-box.service
sudo ss -ltn 'sport = :9090'
```

[Hysteria 2 出站](https://sing-box.sagernet.org/configuration/outbound/hysteria2/) · [Selector](https://sing-box.sagernet.org/configuration/outbound/selector/) · [Clash API](https://sing-box.sagernet.org/configuration/experimental/clash-api/)

## 4. 配置 AWS 只读凭证

给 SoftRouter 使用的 IAM 身份仅授予实例列表和实例指标的读取权限。示例将两个操作限制在选定区域，区域不同时同步改这里与 SoftRouter 配置。[Lightsail IAM/API 权限参考](https://docs.aws.amazon.com/service-authorization/latest/reference/list_lightsail.html)

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["lightsail:GetInstances", "lightsail:GetInstanceMetricData"],
      "Resource": "*",
      "Condition": {
        "StringEquals": { "aws:RequestedRegion": ["us-east-1", "us-west-2"] }
      }
    }
  ]
}
```

使用 AWS SDK 凭证链。下节的 systemd 示例通过服务器本地的 root 专用环境文件传入凭证。使用临时凭证时同时提供 `AWS_SESSION_TOKEN`，按其到期时间续期。AWS 上的静态地址由操作者在 Lightsail 管理。

## 5. 安装 SoftRouter 看板

### 构建与应用配置

在能执行 Go 和 Node.js 的构建机器上，从仓库根目录运行。将编译好的二进制和 `config.example.json` 传给 Linux 软路由。ARM64 设备把 `GOARCH=amd64` 改成 `GOARCH=arm64`。

```sh
(cd web && npm ci && npm run build)
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o softrouter .
```

在软路由上安装二进制和配置模板。已有部署可直接编辑原配置，保留数据库路径。把 `database` 改为 `/var/lib/softrouter/traffic.db`，`gateway` 和 `client_cidrs` 改为实际内网地址及网段。

```sh
sudo install -d -m 0755 /opt/softrouter /etc/softrouter
sudo install -m 0755 ./softrouter /opt/softrouter/softrouter
sudo install -m 0644 ./config.example.json /etc/softrouter/config.json
sudoedit /etc/softrouter/config.json
```

`nodes[].id` 对应 sing-box 的 Hysteria 2 出站 `tag`，`nodes[].instance` 对应 AWS 中的实例名。每个 `groups[].tag` 对应一个 sing-box selector，`primary` 对应该 selector 的首选 Hysteria 2 出站。示例开启自动故障切换，并以估算用量的 95% 为额度切换阈值。填 `0` 可关闭按额度切换。

创建只有 root 能读的 `/etc/softrouter/credentials.env`。Clash 密钥应与 sing-box 的 `clash_api.secret` 完全一致。

```sh
sudo touch /etc/softrouter/credentials.env
sudo chmod 0600 /etc/softrouter/credentials.env
sudoedit /etc/softrouter/credentials.env
```

```ini
SOFTROUTER_CLASH_SECRET=REPLACE_WITH_CLASH_SECRET
AWS_ACCESS_KEY_ID=REPLACE_WITH_ACCESS_KEY_ID
AWS_SECRET_ACCESS_KEY=REPLACE_WITH_SECRET_ACCESS_KEY
```

### 注册 systemd 服务

新建 `/etc/systemd/system/softrouter.service`。systemd 会创建 `/var/lib/softrouter` 并管理其权限。

```ini
[Unit]
Description=SoftRouter dashboard and automatic routing
Wants=network-online.target
After=network-online.target sing-box.service

[Service]
DynamicUser=yes
StateDirectory=softrouter
StateDirectoryMode=0700
EnvironmentFile=/etc/softrouter/credentials.env
ExecStart=/opt/softrouter/softrouter -config /etc/softrouter/config.json
Restart=on-failure
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes

[Install]
WantedBy=multi-user.target
```

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now softrouter.service
sudo journalctl -u softrouter.service -n 50 --no-pager
curl -fsS http://127.0.0.1:8780/api/overview
```

### 内网只读入口

SoftRouter 默认监听软路由自己的 `127.0.0.1:8780`。管理员可在电脑上执行 `ssh -N -L 8781:127.0.0.1:8780 user@192.168.50.2`，然后打开 [http://127.0.0.1:8781/](http://127.0.0.1:8781/)。

需要从内网直接打开时，把下面的站点放进 Nginx 的 HTTP 站点配置目录，例如 `/etc/nginx/conf.d/softrouter-lan.conf`。将监听地址、Host 和网段一起改为真实值。允许网段里的设备可查看流量和连接明细，写请求在 Nginx 层被拒绝。示例排除了网关自身的 LAN 源地址，避免 VPN 等流量经源地址转换后走进免登录入口。

```nginx
server {
    listen 192.168.50.2:8780;
    server_name 192.168.50.2;
    access_log off;

    if ($http_host != "192.168.50.2:8780") { return 421; }
    satisfy all;
    deny 192.168.50.2;
    allow 192.168.50.0/24;
    deny all;
    auth_basic off;

    location / {
        limit_except GET { deny all; }
        proxy_set_header Host 127.0.0.1:8780;
        proxy_set_header Authorization "";
        proxy_set_header X-SoftRouter-Read-Only "1";
        proxy_pass http://127.0.0.1:8780;
    }
}
```

执行 `sudo nginx -t` 确认配置成功，再执行 `sudo systemctl reload nginx`。用内网浏览器打开示例地址 [http://192.168.50.2:8780/](http://192.168.50.2:8780/)。

## 6. 验证分流和看板

1. 在软路由确认 `sing-box.service` 和 `softrouter.service` 均在运行，看板显示两节点健康。首次启动时 AWS 指标可能要等到同步成功后出现。
2. 在两台分属不同组的测试设备上访问可信的公网 IP 查询服务。对比两个查询结果和 Lightsail 绑定的地址，确认源设备规则生效。原 DHCP 网关可用于恢复测试设备。
3. 在测试环境或维护时段模拟单节点中断，确认新连接切去健康出口。探测每 20 秒一轮，连续 3 次异常才判定离开当前线路，目标至少连续通过 2 次。健康备用出口接管期间，首选节点连续通过 6 次探测且额度可用后自动回迁。故障发生前的连接可能需要客户端重连。
4. 在网络概览核对入站、出站、双向已用和估算剩余，活跃设备按最近 5 分钟的来源 IP 去重。在连接记录页查看最近活动，默认每页 50 条。进程在内存里滚动保留最新 1000 条连接明细，重启看板后从新观测重新累计。打开或刷新页面读取本机数据，后台独立每 5 分钟同步 Lightsail。

月额度按 AWS 的同区域同套餐额度池估算。看板把当月 `NetworkIn` 和 `NetworkOut` 按小时汇总。上报延迟、同池实例变化或月中删除的实例都可能让估算与账单不同，费用以 AWS Billing 为准。[Lightsail 指标](https://docs.aws.amazon.com/lightsail/latest/userguide/amazon-lightsail-viewing-instance-health-metrics.html) · [流量额度规则](https://docs.aws.amazon.com/lightsail/latest/userguide/amazon-lightsail-faq-data-transfer-allowance.html)

## 7. 可选的 AWS 换址功能

源码包含按需启用的换址服务。它适用于两条 Hysteria 2 出站、一个 `/etc/sing-box/config.json`、带两个公网 IPv4 绕行条目的 Linux TUN，以及回环地址 `127.0.0.1:9090` 的 Clash API。基础看板运行只需要前六节。

启用前确认 sing-box 服务使用 `/var/lib/sing-box` 作为数据目录，并支持 `systemctl reload sing-box.service`。换址涉及节点配置重载，先在测试环境验证再启用。各文件安装路径见下表。

| 本仓库文件 | 安装位置 |
| --- | --- |
| `deploy/softrouter-node-ip.py` | `/opt/softrouter/softrouter-node-ip.py` |
| `deploy/softrouter-node-ip.service` | `/etc/systemd/system/softrouter-node-ip.service` |
| `deploy/softrouter-node-ip.socket` | `/etc/systemd/system/softrouter-node-ip.socket` |
| `deploy/40-node-ip.conf` | `/etc/systemd/system/softrouter.service.d/40-node-ip.conf` |

从仓库根目录在安装机器上执行以下命令。系统组用于限制套接字访问，系统组已存在时可跳过创建。

```sh
getent group softrouter-ip >/dev/null || sudo groupadd --system softrouter-ip
sudo install -o root -g root -m 0644 deploy/softrouter-node-ip.py /opt/softrouter/
sudo install -o root -g root -m 0644 deploy/softrouter-node-ip.service deploy/softrouter-node-ip.socket /etc/systemd/system/
sudo install -d -m 0755 /etc/systemd/system/softrouter.service.d
sudo install -o root -g root -m 0644 deploy/40-node-ip.conf /etc/systemd/system/softrouter.service.d/
sudo systemctl daemon-reload
sudo systemctl enable --now softrouter-node-ip.socket
sudo systemctl restart softrouter.service
```

在 Lightsail 把新静态 IPv4 绑定到原实例后，SoftRouter 自动读取新地址。当 AWS 新地址与拨号地址不同时，从 SSH 转发的管理入口点击「应用 AWS 新 IP」，确认新旧地址。程序重新核对 AWS 地址并探测 Hysteria 2 出网，再更新目标节点的地址及 TUN 绕行条目。加载后复检，失败时尝试恢复原配置。换址后的 DNS A 记录也要同步更新，以便节点证书续期。

## 8. 静态域名解析

在需要迁移主路由静态映射的软路由上，用 sing-box 1.14 或更新版本接入 SoftRouter 管理的专用 hosts 文件。以下路径适用于第 5 节的 systemd 配置及以 root 运行的 sing-box。如果 sing-box 使用独立服务账号，请选用两个服务均可访问的专用目录，确保 SoftRouter 可在目录内创建和原子替换文件，sing-box 可读取该文件。

1. 在 `/etc/softrouter/config.json` 增加 `"static_hosts_path": "/var/lib/softrouter/static-hosts"`，升级并重启 `softrouter.service`。首次保存映射会创建文件。
2. 在现有 sing-box 配置的 `dns.servers` 追加下列服务器，保留原有的默认 DNS 服务器。

   ```json
   { "type": "hosts", "tag": "softrouter-hosts", "path": "/var/lib/softrouter/static-hosts" }
   ```

3. 在 `dns.rules` 开头按下列顺序插入两条规则。静态映射的 A 和 AAAA 查询由 hosts 处理，HTTPS 和 SVCB 返回空应答，避免客户端使用上游的地址提示。其他查询继续匹配现有规则。[sing-box Hosts](https://sing-box.sagernet.org/configuration/dns/server/hosts/) · [DNS 规则动作](https://sing-box.sagernet.org/configuration/dns/rule_action/)

   ```json
   [
     { "preferred_by": "softrouter-hosts", "query_type": ["HTTPS", "SVCB"], "action": "predefined", "rcode": "NOERROR" },
     { "preferred_by": "softrouter-hosts", "query_type": ["A", "AAAA"], "action": "route", "server": "softrouter-hosts", "disable_cache": true, "rewrite_ttl": 30 }
   ]
   ```

4. 用 `sudo sing-box check -c /etc/sing-box/config.json` 校验，按现有服务方式加载一次 sing-box 配置。之后在 SoftRouter 管理入口打开「静态域名」，新增原路由中的映射。sing-box 会在后续查询中刷新 hosts 文件，终端已有的 DNS 缓存会在过期后更新。内网只读入口可以查看映射。
5. 在 DNS 查询已通过软路由的终端上执行 `nslookup whats.ws.qiuya.cc`。如果新增的是 `whats.ws.qiuya.cc → 192.168.8.5`，应看到该内网地址。停用或删除映射后，该域名回到原有 DNS 规则。

### 可选的 OpenVPN 备用地址

在「静态域名」中编辑已有记录，保留「IP 地址」作为主地址，在「OpenVPN 地址」填写同一台主机的 VPN 内网地址。两者需要是同一 IP 版本的不同私有地址。留空或清空后只使用主地址。升级不会修改既有记录。

- 仅启用且配置了备用地址的记录参与检测。SoftRouter 每 5 秒从软路由测试主地址的 TCP 80 端口，连续 3 次失败且备用地址的端口可连接时才切换。主地址连续 3 次可连接后切回。两端都不可用时保留当前解析。演示模式不发起网络检测。
- hosts 文件中每个域名只发布一个地址，主备配置保存在对应的 `# OpenVPN:` 注释中。列表状态标识当前发布的地址。已缓存的 DNS 答案要等 TTL 到期，已有连接需要重新建立。
- 使用前确保 VPN 地址稳定、终端的网关能路由到 VPN 网段，并从实际终端验证服务可用性。软路由能连通该端口只说明它自身的路径可达。此功能不修改 VPN、转发规则或客户端路由。

## 9. 直连白名单

1. 在 `/etc/softrouter/config.json` 增加 `"direct_whitelist_path": "/var/lib/softrouter/direct-whitelist.json"`，升级并启动 SoftRouter，使其创建规则文件。sing-box 服务需能够读取该文件。该文件由 SoftRouter 管理，编辑时自动原子替换。[本地规则集](https://sing-box.sagernet.org/configuration/rule-set/)
2. 在现有 sing-box 的 `route.rule_set` 追加以下条目，并在 `dns` 中设置 `"reverse_mapping": true`。这样按域名连接远程桌面时，软路由也能用经它解析的 DNS 应答识别目标域名。[DNS 反向映射](https://sing-box.sagernet.org/configuration/dns/#reverse_mapping)

   ```json
   { "type": "local", "tag": "softrouter-direct-whitelist", "format": "source", "path": "/var/lib/softrouter/direct-whitelist.json" }
   ```

3. 在 `route.rules` 中，将这条规则放在 DNS 劫持及已有协议识别规则之后、设备分组和其他代理规则之前。`direct` 填现有直连出站的标签。

   ```json
   { "rule_set": "softrouter-direct-whitelist", "action": "route", "outbound": "direct" }
   ```

4. 校验并加载一次 sing-box 配置，然后在管理入口打开「白名单」，添加单个 IPv4、IPv6 或完整域名。规则更新会由 sing-box 自动加载。启用状态会匹配目标的 TCP 和 UDP 流量，因此标准及自定义远程桌面端口都适用。停用后新连接按原有规则处理，已建立的连接可断开并重连来验证。
5. 使用 `mstsc` 连接目标，从「连接记录」查看对应连接的出口是否为「直连」。用域名连接时，Windows 的 DNS 查询须经过软路由。若 Windows 已缓存旧结果，可运行 `ipconfig /flushdns` 后重连。多个域名共用 IP 时，反向映射可能被其他域名更新；固定地址的远程桌面可直接把目标 IP 加入白名单。使用远程桌面网关时，白名单填写 Windows 实际连接的网关地址。

## 10. 排查速查

| 现象 | 检查 |
| --- | --- |
| 看板显示待连接路由 | 检查本机 9090 监听、Clash 密钥一致性、sing-box 和 SoftRouter 服务日志 |
| 单个节点不可用 | 检查它的 `443/UDP`、TLS 域名、密码、公网 IPv4 和 `route_exclude_address` |
| 能出网但只走一条 | 检查源 IP 分组规则、两个 selector 都包含 A/B，以及 SoftRouter 里的首选标签 |
| 额度显示待同步 | 检查 IAM 权限、凭证到期时间、实例名和区域。新实例的指标也可能尚未上报 |
| 内网端口访问失败 | 用 `ss -ltn 'sport = :8780'` 核对监听，用 `nginx -t` 核对站点和网段 |
| IP 已绑但暂无应用按钮 | 核对 AWS 同步、SSH 管理入口、换址套接字是否启用，以及新旧地址是否确实不同 |
| 静态域名已启用但仍返回原地址 | 检查终端 DNS 查询是否经过软路由、两个服务中的文件路径是否一致、hosts 规则是否在原 DNS 规则之前，以及终端 DNS 缓存 |
| 远程桌面仍走代理 | 核对 Windows 实际连接的是目标还是远程桌面网关、域名查询是否经过软路由，以及直连白名单规则是否位于代理规则之前 |

### AWS 控制台静态资源的 HTTP/3 回退

如果控制台长时间只显示 AWS 标志，先在浏览器的网络面板确认 `console.awsstatic.com` 下的大文件通过 HTTP/3 下载缓慢，并对比同一文件的 HTTP/2 耗时。只有走代理的 QUIC 明显更慢时，才建议应用此规则。

1. 备份现有配置到 sing-box 加载目录之外。把 [aws-console-http2.json](../deploy/aws-console-http2.json) 中的**单条规则**插入 `route.rules`，放在协议识别、内网、国内及直连白名单规则之后，第一条设备分组或代理规则之前。按实际 TUN 标签替换 `tun-in`。不要将片段作为独立配置放入 `/etc/sing-box`。
2. 网关需要能识别目标域名。已有覆盖 UDP 443 的 `sniff` 规则时直接复用。使用第 3 节的最小示例时，先在回退规则前加上以下 QUIC 识别规则。

   ```json
   { "inbound": "tun-in", "network": "udp", "port": 443, "action": "sniff", "sniffer": "quic", "timeout": "300ms" }
   ```

3. 按服务实际启动参数校验配置。使用配置目录的服务可执行 `sudo sing-box -D /var/lib/sing-box -C /etc/sing-box check`。通过后再执行 `sudo systemctl reload sing-box`，已有连接可能短暂重连。
4. 打开新的 AWS 控制台页面，在网络面板禁用缓存后重新加载。确认大文件通过 TCP（通常为 `h2`）完整返回，双节点仍健康。该规则仅拒绝指定域名的 UDP 443，客户端需支持 TCP 回退。Hysteria 2 出站本身继续使用 UDP。
5. 如需回滚，移除本次插入的回退规则和仅为它新增的识别规则，保留已有的 `sniff`。重新校验并加载配置。
