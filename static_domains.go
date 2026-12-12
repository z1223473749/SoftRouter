package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type staticDomain struct {
	Domain       string  `json:"domain"`
	IP           string  `json:"ip"`
	OpenVPNIP    *string `json:"openvpn_ip,omitempty"`
	UsingOpenVPN bool    `json:"using_openvpn,omitempty"`
	Enabled      bool    `json:"enabled"`
	Remark       *string `json:"remark,omitempty"`
}

type staticDomainList struct {
	Records    []staticDomain `json:"records"`
	Configured bool           `json:"configured"`
	Editable   bool           `json:"editable"`
}

const disabledHostPrefix = "# disabled "
const staticRemarkPrefix = "# Remark: "
const openVPNPrefix = "# OpenVPN: "

var hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func (a *app) registerStaticDomains(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/static-domains", a.handleStaticDomains)
	mux.HandleFunc("POST /api/static-domains", a.handleStaticDomains)
	mux.HandleFunc("PUT /api/static-domains/{domain}", a.handleStaticDomains)
	mux.HandleFunc("DELETE /api/static-domains/{domain}", a.handleStaticDomains)
}

func (record *staticDomain) normalize() string {
	domain, problem := normalizeHostName(record.Domain)
	if problem != "" {
		return problem
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(record.IP))
	if err != nil || ip.Zone() != "" {
		return "请输入有效的 IPv4 或 IPv6 地址"
	}
	record.Domain, record.IP = domain, ip.Unmap().String()
	if record.OpenVPNIP == nil || strings.TrimSpace(*record.OpenVPNIP) == "" {
		record.OpenVPNIP = nil
		return ""
	}
	backup, err := netip.ParseAddr(strings.TrimSpace(*record.OpenVPNIP))
	if err != nil || backup.Zone() != "" {
		return "请输入有效的 OpenVPN 地址"
	}
	ip, backup = ip.Unmap(), backup.Unmap()
	if !ip.IsPrivate() || !backup.IsPrivate() || ip.BitLen() != backup.BitLen() {
		return "配置 OpenVPN 时，请使用同一 IP 版本的两个内网地址"
	}
	if ip == backup {
		return "OpenVPN 地址不能与主地址相同"
	}
	value := backup.String()
	record.OpenVPNIP = &value
	return ""
}

func (record staticDomain) resolvedIP() string {
	if record.UsingOpenVPN && record.Enabled && record.OpenVPNIP != nil {
		return *record.OpenVPNIP
	}
	return record.IP
}

func (record staticDomain) samePair(other staticDomain) bool {
	return record.IP == other.IP && record.OpenVPNIP != nil && other.OpenVPNIP != nil &&
		*record.OpenVPNIP == *other.OpenVPNIP
}

func normalizeHostName(value string) (string, string) {
	domain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(value), "."))
	if len(domain) > 253 {
		return "", "域名不能超过 253 个字符"
	}
	for label := range strings.SplitSeq(domain, ".") {
		if !hostLabel.MatchString(label) {
			return "", "请输入有效的域名，例如 nas.example.com"
		}
	}
	if _, err := netip.ParseAddr(domain); err == nil {
		return "", "域名不能填写 IP 地址"
	}
	return domain, ""
}

// The dedicated hosts file is also the persistent store. sing-box ignores the
// commented records, so saving a change updates both views in one rename.
func readStaticHosts(path string) (map[string]staticDomain, error) {
	records := make(map[string]staticDomain)
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return records, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for number := 1; scanner.Scan(); number++ {
		line := strings.TrimSpace(scanner.Text())
		if comment, ok := strings.CutPrefix(line, openVPNPrefix); ok {
			domain, pair, _ := strings.Cut(comment, "\t")
			mainIP, vpnIP, valid := strings.Cut(pair, "\t")
			record, exists := records[domain]
			current := record.IP
			if !valid || !exists || record.OpenVPNIP != nil {
				return nil, fmt.Errorf("静态域名文件第 %d 行 OpenVPN 记录无效", number)
			}
			record.IP, record.OpenVPNIP = mainIP, &vpnIP
			if record.normalize() != "" || record.OpenVPNIP == nil ||
				(current != record.IP && current != *record.OpenVPNIP) {
				return nil, fmt.Errorf("静态域名文件第 %d 行 OpenVPN 地址无效", number)
			}
			record.UsingOpenVPN = record.Enabled && current == *record.OpenVPNIP
			records[domain] = record
			continue
		}
		if comment, ok := strings.CutPrefix(line, staticRemarkPrefix); ok {
			domain, value, found := strings.Cut(comment, "\t")
			record, exists := records[domain]
			if !found || !exists || json.Unmarshal([]byte(value), &record.Remark) != nil {
				return nil, fmt.Errorf("静态域名文件第 %d 行备注无效", number)
			}
			records[domain] = record
			continue
		}
		line, disabled := strings.CutPrefix(line, disabledHostPrefix)
		if !disabled && (line == "" || strings.HasPrefix(line, "#")) {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("静态域名文件第 %d 行需要 IP 和域名", number)
		}
		record := staticDomain{Domain: fields[1], IP: fields[0], Enabled: !disabled}
		if problem := record.normalize(); problem != "" {
			return nil, fmt.Errorf("静态域名文件第 %d 行: %s", number, problem)
		}
		if _, exists := records[record.Domain]; exists {
			return nil, fmt.Errorf("静态域名文件第 %d 行的域名重复", number)
		}
		records[record.Domain] = record
	}
	return records, scanner.Err()
}

func saveStaticHosts(path string, records map[string]staticDomain) error {
	var content strings.Builder
	content.WriteString("# Managed by SoftRouter\n")
	for _, domain := range slices.Sorted(maps.Keys(records)) {
		record := records[domain]
		if !record.Enabled {
			content.WriteString(disabledHostPrefix)
		}
		fmt.Fprintf(&content, "%s\t%s\n", record.resolvedIP(), domain)
		if record.OpenVPNIP != nil {
			fmt.Fprintf(&content, "%s%s\t%s\t%s\n", openVPNPrefix, domain, record.IP, *record.OpenVPNIP)
		}
		if record.Remark != nil {
			remark, err := json.Marshal(record.Remark)
			if err != nil {
				return err
			}
			fmt.Fprintf(&content, "%s%s\t%s\n", staticRemarkPrefix, domain, remark)
		}
	}
	return writeManagedFile(path, []byte(content.String()))
}

func updateRemark(previous, supplied *string) *string {
	if supplied == nil {
		return previous
	}
	value := strings.TrimSpace(*supplied)
	if value == "" {
		return nil
	}
	return &value
}

func writeManagedFile(path string, content []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.Write(content); err != nil {
		return err
	}
	if err := file.Chmod(0644); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (a *app) handleStaticDomains(w http.ResponseWriter, r *http.Request) {
	path := a.cfg.StaticHosts
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	view := staticDomainList{Records: []staticDomain{}, Configured: path != "",
		Editable: path != "" && r.Header.Get(readOnlyHeader) != "1"}
	replyError := func(status int, message string) {
		writeJSON(w, status, map[string]string{"error": message})
	}
	if !read && !view.Editable {
		if r.Header.Get(readOnlyHeader) == "1" {
			replyError(http.StatusForbidden, "当前入口仅供查看")
		} else {
			replyError(http.StatusConflict, "软路由尚未配置静态域名解析")
		}
		return
	}
	if !view.Configured {
		writeJSON(w, http.StatusOK, view)
		return
	}
	var record staticDomain
	if r.Method == http.MethodPost || r.Method == http.MethodPut {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&record) != nil || decoder.Decode(&struct{}{}) != io.EOF {
			replyError(http.StatusBadRequest, "请求格式错误")
			return
		}
	}

	a.staticDomainsMu.Lock()
	defer a.staticDomainsMu.Unlock()
	records, err := readStaticHosts(path)
	if err != nil {
		log.Printf("读取静态域名: %v", err)
		replyError(http.StatusInternalServerError, "读取静态域名失败")
		return
	}
	if !read {
		previous := r.PathValue("domain")
		if _, exists := records[previous]; previous != "" && !exists {
			replyError(http.StatusNotFound, "此映射已变更，请刷新列表")
			return
		}
		if r.Method == http.MethodDelete {
			delete(records, previous)
		} else {
			old := records[previous]
			// Old clients omit the new field. An explicit empty string removes it.
			if record.OpenVPNIP == nil {
				record.OpenVPNIP = old.OpenVPNIP
			}
			if problem := record.normalize(); problem != "" {
				replyError(http.StatusBadRequest, problem)
				return
			}
			if _, exists := records[record.Domain]; exists && record.Domain != previous {
				replyError(http.StatusConflict, "该域名已有映射")
				return
			}
			record.Remark = updateRemark(old.Remark, record.Remark)
			// Only the monitor can choose the published address.
			record.UsingOpenVPN = old.UsingOpenVPN && record.Enabled && record.samePair(old)
			delete(records, previous)
			records[record.Domain] = record
		}
		if err := saveStaticHosts(path, records); err != nil {
			log.Printf("保存静态域名: %v", err)
			replyError(http.StatusInternalServerError, "保存静态域名失败")
			return
		}
	}
	for _, domain := range slices.Sorted(maps.Keys(records)) {
		view.Records = append(view.Records, records[domain])
	}
	writeJSON(w, http.StatusOK, view)
}

func demoStaticHosts() (string, func(), error) {
	dir, err := os.MkdirTemp("", "softrouter-demo-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	path := filepath.Join(dir, "hosts")
	record := staticDomain{Domain: "whats.ws.qiuya.cc", IP: "192.168.8.5", Enabled: true}
	if err := saveStaticHosts(path, map[string]staticDomain{record.Domain: record}); err != nil {
		cleanup()
		return "", nil, err
	}
	return path, cleanup, nil
}
