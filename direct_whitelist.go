package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/netip"
	"os"
	"slices"
	"strings"
)

const directRuleSetVersion = 3

// sing-box accepts comments in local source rule sets. Keep the dashboard's
// disabled entries and remarks in comments alongside the active rules.
const disabledTargetsMarker = "\n// Disabled targets: "
const directRemarksMarker = "\n// Remarks: "

type directTarget struct {
	Target  string  `json:"target"`
	Enabled bool    `json:"enabled"`
	Remark  *string `json:"remark,omitempty"`
}

type directWhitelistView struct {
	Records    []directTarget `json:"records"`
	Configured bool           `json:"configured"`
	Editable   bool           `json:"editable"`
}

type directRule struct {
	Domains []string `json:"domain,omitempty"`
	IPs     []string `json:"ip_cidr,omitempty"`
}

type directRuleSet struct {
	Version int          `json:"version"`
	Rules   []directRule `json:"rules"`
}

func normalizeDirectTarget(target string) (string, string) {
	target = strings.TrimSpace(target)
	if ip, err := netip.ParseAddr(target); err == nil && ip.Zone() == "" {
		return ip.Unmap().String(), ""
	}
	if domain, problem := normalizeHostName(target); problem == "" {
		return domain, ""
	}
	return "", "请输入 IPv4、IPv6 或完整域名，地址中无需填写端口"
}

func readDirectWhitelist(path string) (map[string]directTarget, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	source, remarksComment, hasRemarks := bytes.Cut(content, []byte(directRemarksMarker))
	source, comment, hasComment := bytes.Cut(source, []byte(disabledTargetsMarker))
	var rules directRuleSet
	decoder := json.NewDecoder(bytes.NewReader(source))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&rules) != nil || decoder.Decode(&struct{}{}) != io.EOF || rules.Version != directRuleSetVersion {
		return nil, errors.New("无效的白名单规则文件")
	}
	records := make(map[string]directTarget)
	for _, rule := range rules.Rules {
		for _, name := range rule.Domains {
			domain, problem := normalizeHostName(name)
			if problem != "" {
				return nil, errors.New(problem)
			}
			records[domain] = directTarget{Target: domain, Enabled: true}
		}
		for _, cidr := range rule.IPs {
			prefix, err := netip.ParsePrefix(cidr)
			if err != nil || prefix.Bits() != prefix.Addr().BitLen() {
				return nil, fmt.Errorf("无效的白名单目标 IP %q", cidr)
			}
			target := prefix.Addr().Unmap().String()
			records[target] = directTarget{Target: target, Enabled: true}
		}
	}
	if hasComment {
		var disabled []string
		if err := json.Unmarshal(comment, &disabled); err != nil {
			return nil, err
		}
		for _, target := range disabled {
			value, problem := normalizeDirectTarget(target)
			if problem != "" {
				return nil, errors.New(problem)
			}
			if _, exists := records[value]; exists {
				return nil, fmt.Errorf("白名单目标 %q 重复", value)
			}
			records[value] = directTarget{Target: value}
		}
	}
	if hasRemarks {
		var remarks map[string]*string
		if err := json.Unmarshal(remarksComment, &remarks); err != nil {
			return nil, err
		}
		for target, record := range records {
			record.Remark = remarks[target]
			records[target] = record
		}
	}
	return records, nil
}

func saveDirectWhitelist(path string, records map[string]directTarget) error {
	var domains, addresses directRule
	var disabled []string
	remarks := make(map[string]*string)
	for _, target := range slices.Sorted(maps.Keys(records)) {
		record := records[target]
		if record.Remark != nil {
			remarks[target] = record.Remark
		}
		if !record.Enabled {
			disabled = append(disabled, target)
		} else if addr, err := netip.ParseAddr(target); err == nil {
			addresses.IPs = append(addresses.IPs, netip.PrefixFrom(addr, addr.BitLen()).String())
		} else {
			domains.Domains = append(domains.Domains, target)
		}
	}
	rules := make([]directRule, 0, 2)
	if len(domains.Domains) > 0 {
		rules = append(rules, domains)
	}
	if len(addresses.IPs) > 0 {
		rules = append(rules, addresses)
	}
	content, err := json.MarshalIndent(directRuleSet{Version: directRuleSetVersion, Rules: rules}, "", "  ")
	if err != nil {
		return err
	}
	if len(disabled) > 0 {
		comment, err := json.Marshal(disabled)
		if err != nil {
			return err
		}
		content = append(content, disabledTargetsMarker...)
		content = append(content, comment...)
	}
	if len(remarks) > 0 {
		comment, err := json.Marshal(remarks)
		if err != nil {
			return err
		}
		content = append(content, directRemarksMarker...)
		content = append(content, comment...)
	}
	return writeManagedFile(path, append(content, '\n'))
}

func initDirectWhitelist(path string, demo bool) error {
	if demo {
		return saveDirectWhitelist(path, map[string]directTarget{
			"203.0.113.10":        {Target: "203.0.113.10", Enabled: true},
			"desktop.example.com": {Target: "desktop.example.com"},
		})
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return saveDirectWhitelist(path, nil)
}

func (a *app) registerDirectWhitelist(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/direct-whitelist", a.handleDirectWhitelist)
	mux.HandleFunc("POST /api/direct-whitelist", a.handleDirectWhitelist)
	mux.HandleFunc("PUT /api/direct-whitelist/{target}", a.handleDirectWhitelist)
	mux.HandleFunc("DELETE /api/direct-whitelist/{target}", a.handleDirectWhitelist)
}

func (a *app) handleDirectWhitelist(w http.ResponseWriter, r *http.Request) {
	path := a.cfg.DirectWhitelist
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	readOnly := r.Header.Get(readOnlyHeader) == "1"
	view := directWhitelistView{Records: []directTarget{}, Configured: path != "", Editable: path != "" && !readOnly}
	replyError := func(status int, message string) {
		writeJSON(w, status, map[string]string{"error": message})
	}
	if !read && readOnly {
		replyError(http.StatusForbidden, "当前入口仅供查看")
		return
	}
	if !view.Configured {
		if read {
			writeJSON(w, http.StatusOK, view)
		} else {
			replyError(http.StatusConflict, "软路由尚未配置白名单规则")
		}
		return
	}
	var record directTarget
	if r.Method == http.MethodPost || r.Method == http.MethodPut {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&record) != nil || decoder.Decode(&struct{}{}) != io.EOF {
			replyError(http.StatusBadRequest, "请求格式错误")
			return
		}
		value, problem := normalizeDirectTarget(record.Target)
		if problem != "" {
			replyError(http.StatusBadRequest, problem)
			return
		}
		record.Target = value
	}
	a.whitelistMu.Lock()
	defer a.whitelistMu.Unlock()
	records, err := readDirectWhitelist(path)
	if err != nil {
		log.Printf("读取白名单: %v", err)
		replyError(http.StatusInternalServerError, "读取白名单失败")
		return
	}
	if !read {
		previous := r.PathValue("target")
		if _, exists := records[previous]; previous != "" && !exists {
			replyError(http.StatusNotFound, "此目标已变更，请刷新列表")
			return
		}
		if _, exists := records[record.Target]; exists && record.Target != previous {
			replyError(http.StatusConflict, "该目标已在白名单中")
			return
		}
		record.Remark = updateRemark(records[previous].Remark, record.Remark)
		delete(records, previous)
		if r.Method != http.MethodDelete {
			records[record.Target] = record
		}
		if err := saveDirectWhitelist(path, records); err != nil {
			log.Printf("保存白名单: %v", err)
			replyError(http.StatusInternalServerError, "保存白名单失败")
			return
		}
	}
	for _, target := range slices.Sorted(maps.Keys(records)) {
		view.Records = append(view.Records, records[target])
	}
	writeJSON(w, http.StatusOK, view)
}
