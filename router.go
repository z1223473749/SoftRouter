package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	routerInterval   = 5 * time.Second
	deviceWindow     = 5 * time.Minute
	connectionLimit  = 1000
	trafficRetention = 8 * 24 * time.Hour
	failoverChecks   = 3
	standbyChecks    = 2
	recoveryChecks   = 6
)

type clashConnections struct {
	Upload      int64             `json:"uploadTotal"`
	Download    int64             `json:"downloadTotal"`
	Connections []clashConnection `json:"connections"`
}

type clashConnection struct {
	ID       string   `json:"id"`
	Up       int64    `json:"upload"`
	Down     int64    `json:"download"`
	Chains   []string `json:"chains"`
	Metadata struct {
		SourceIP      string `json:"sourceIP"`
		Host          string `json:"host"`
		DestinationIP string `json:"destinationIP"`
		Port          string `json:"destinationPort"`
		Network       string `json:"network"`
	} `json:"metadata"`
}

type connectionTransfer struct {
	up   int64
	down int64
}

type probeState struct {
	status  string
	latency int
	bad     int
	good    int
}

type routeRecovery struct {
	node  string
	until time.Time
}

func (a *app) clash(ctx context.Context, method, path string, body any, result any) error {
	var payload []byte
	var err error
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(a.cfg.ClashURL, "/")+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	if a.clashSecret != "" {
		req.Header.Set("Authorization", "Bearer "+a.clashSecret)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Clash API HTTP %d", resp.StatusCode)
	}
	if result != nil {
		return json.NewDecoder(resp.Body).Decode(result)
	}
	return nil
}

func (a *app) collectRouter(ctx context.Context) {
	ticker := time.NewTicker(routerInterval)
	defer ticker.Stop()
	var lastSample time.Time
	var lastUp, lastDown int64
	nextCleanup := time.Now()
	for {
		var sample clashConnections
		err := a.clash(ctx, http.MethodGet, "/connections", nil, &sample)
		now := time.Now()
		var upRate, downRate *float64
		if err == nil && !lastSample.IsZero() && now.Sub(lastSample) <= 3*routerInterval && sample.Upload >= lastUp && sample.Download >= lastDown {
			up, down := sample.Upload-lastUp, sample.Download-lastDown
			sampleSeconds := now.Sub(lastSample).Seconds()
			u, d := float64(up)/sampleSeconds, float64(down)/sampleSeconds
			upRate, downRate = &u, &d
			if _, err := a.db.ExecContext(ctx, `INSERT INTO traffic (time, up, down) VALUES (?, ?, ?)
				ON CONFLICT(time) DO UPDATE SET up = excluded.up, down = excluded.down`, now.Unix(), up, down); err != nil {
				log.Printf("保存流量样本: %v", err)
			}
		}
		if err == nil {
			lastUp, lastDown, lastSample = sample.Upload, sample.Download, now
		} else {
			lastSample = time.Time{}
		}
		if !now.Before(nextCleanup) {
			if _, err := a.db.ExecContext(ctx, `DELETE FROM traffic WHERE time < ?`, now.Add(-trafficRetention).Unix()); err != nil {
				log.Printf("清理流量历史: %v", err)
			}
			nextCleanup = now.Add(time.Hour)
		}
		a.updateRouter(sample, now, err, upRate, downRate)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a *app) updateRouter(sample clashConnections, now time.Time, apiErr error, upRate, downRate *float64) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.router.RouterOnline = apiErr == nil
	a.router.UploadRate, a.router.DownloadRate = upRate, downRate
	a.router.Message = ""
	if apiErr != nil {
		a.router.Message = "等待 sing-box Clash API"
	} else {
		a.router.UpdatedAt = now
		a.updateConnections(sample.Connections, now)
	}
	for device, seen := range a.devices {
		if now.Sub(seen) >= deviceWindow {
			delete(a.devices, device)
		}
	}
	a.router.Devices = nil
	if apiErr == nil {
		total := len(a.devices)
		a.router.Devices = &total
	}
}

// updateConnections runs with a.mu held. The previous sample's byte counters
// prevent live connections outside the retained log from reappearing as new.
func (a *app) updateConnections(sample []clashConnection, now time.Time) {
	transfers := make(map[string]connectionTransfer, len(sample))
	changed := false
	for _, conn := range sample {
		if conn.ID == "" {
			continue
		}
		transfer := connectionTransfer{up: conn.Up, down: conn.Down}
		transfers[conn.ID] = transfer
		if previous, ok := a.connectionSample[conn.ID]; ok && previous == transfer {
			continue
		}
		source := conn.Metadata.SourceIP
		if source == "" {
			source = "本机"
		}
		target := conn.Metadata.Host
		if target == "" {
			target = conn.Metadata.DestinationIP
			if target != "" && conn.Metadata.Port != "" {
				target = net.JoinHostPort(target, conn.Metadata.Port)
			}
		}
		if target == "" {
			target = "未知目标"
		}
		if a.isClient(source) {
			a.devices[source] = now
		}
		node := ""
		for _, tag := range conn.Chains {
			for _, configured := range a.cfg.Nodes {
				if configured.ID == tag {
					node = tag
				}
			}
		}
		if node == "" {
			for _, tag := range conn.Chains {
				if tag != "direct" {
					node = tag
				}
			}
		}
		a.connections[conn.ID] = connectionRow{ID: conn.ID, Source: source, Target: target,
			Protocol: strings.ToUpper(conn.Metadata.Network), Node: node, Up: conn.Up, Down: conn.Down, Seen: now}
		changed = true
	}
	a.connectionSample = transfers
	if !changed {
		return
	}
	rows := make([]connectionRow, 0, len(a.connections))
	for _, row := range a.connections {
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Seen.Equal(rows[j].Seen) {
			return rows[i].ID < rows[j].ID
		}
		return rows[i].Seen.After(rows[j].Seen)
	})
	if len(rows) > connectionLimit {
		for _, row := range rows[connectionLimit:] {
			delete(a.connections, row.ID)
		}
		rows = rows[:connectionLimit]
	}
	a.router.Connections = rows
}

func (a *app) isClient(source string) bool {
	ip, err := netip.ParseAddr(source)
	if err != nil || ip.IsLoopback() || source == a.cfg.Gateway {
		return false
	}
	for _, network := range a.networks {
		if network.Contains(ip.Unmap()) {
			return true
		}
	}
	return false
}

func (a *app) monitorRoutes(ctx context.Context) {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	for {
		for _, node := range a.cfg.Nodes {
			if ctx.Err() != nil {
				return
			}
			a.probeNode(ctx, node.ID)
		}
		a.routeMu.Lock()
		a.syncRoutes(ctx)
		a.routeMu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a *app) probeNode(ctx context.Context, id string) {
	path := "/proxies/" + url.PathEscape(id) + "/delay?" + url.Values{
		"url": {a.cfg.ProbeURL}, "timeout": {strconv.Itoa(3500)},
	}.Encode()
	var result struct {
		Delay *int `json:"delay"`
	}
	err := a.clash(ctx, http.MethodGet, path, nil, &result)
	a.mu.Lock()
	defer a.mu.Unlock()
	state := a.probes[id]
	if err != nil || result.Delay == nil {
		state.status, state.latency = "down", 0
		state.bad++
		state.good = 0
	} else if *result.Delay > a.cfg.SlowMS {
		state.status, state.latency = "degraded", *result.Delay
		state.bad++
		state.good = 0
	} else {
		state.status, state.latency = "healthy", *result.Delay
		state.good++
		state.bad = 0
	}
	a.probes[id] = state
}

type selectorStatus struct {
	Now string   `json:"now"`
	All []string `json:"all"`
}

func (a *app) readGroups(ctx context.Context) (map[string]selectorStatus, error) {
	states := make(map[string]selectorStatus, len(a.cfg.Groups))
	active := make(map[string]string, len(a.cfg.Groups))
	for _, group := range a.cfg.Groups {
		var state selectorStatus
		if err := a.clash(ctx, http.MethodGet, "/proxies/"+url.PathEscape(group.Tag), nil, &state); err != nil {
			return nil, fmt.Errorf("读取出站组 %s 失败: %w", group.Tag, err)
		}
		if state.Now == "" || !contains(state.All, state.Now) {
			return nil, fmt.Errorf("出站组 %s 未配置有效的 selector", group.Tag)
		}
		states[group.Tag] = state
		active[group.Tag] = state.Now
	}
	a.mu.Lock()
	a.active = active
	a.mu.Unlock()
	return states, nil
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func (a *app) syncRoutes(ctx context.Context) {
	if len(a.cfg.Groups) == 0 {
		return
	}
	actual, err := a.readGroups(ctx)
	var message string
	if err != nil {
		message = "等待 sing-box 出站组"
	} else if a.cfg.AutoFailover && a.clashSecret != "" {
		a.mu.Lock()
		desired := a.desiredGroups(actual, time.Now())
		a.mu.Unlock()
		if err := a.applyGroups(ctx, actual, desired); err != nil {
			log.Printf("更新双节点分流: %v", err)
			message = "自动切换未完成，请检查出站组"
		} else {
			for _, group := range a.cfg.Groups {
				if desired[group.Tag] == group.Primary && actual[group.Tag].Now != group.Primary {
					a.mu.Lock()
					a.recovery = routeRecovery{node: group.Primary, until: time.Now().Add(time.Minute)}
					a.mu.Unlock()
					break
				}
			}
		}
	}
	a.mu.Lock()
	a.routingNotice = message
	a.mu.Unlock()
}

// desiredGroups runs with a.mu held.
func (a *app) desiredGroups(actual map[string]selectorStatus, now time.Time) map[string]string {
	desired := map[string]string{}
	for _, group := range a.cfg.Groups {
		state := actual[group.Tag]
		unhealthy := a.probes[state.Now].bad >= failoverChecks
		pool := a.fullPool(state.Now, now)
		canUse := func(id string, minGood int) bool {
			if id == state.Now || !contains(state.All, id) || a.probes[id].good < minGood || a.fullPool(id, now) != "" {
				return false
			}
			quota := a.cloud[id].quota
			return unhealthy || pool == "" || (quota != nil && quota.Pool != pool && quotaFresh(quota, now))
		}
		if canUse(group.Primary, recoveryChecks) {
			desired[group.Tag] = group.Primary
			continue
		}
		if !unhealthy && pool == "" {
			continue
		}
		if canUse(group.Primary, standbyChecks) {
			desired[group.Tag] = group.Primary
			continue
		}
		for _, candidate := range a.cfg.Nodes {
			if canUse(candidate.ID, standbyChecks) {
				desired[group.Tag] = candidate.ID
				break
			}
		}
	}
	return desired
}

// routingLabel runs with a.mu held and uses the confirmed selector assignments.
func (a *app) routingLabel(view overview, now time.Time) string {
	if !view.RouterOnline || view.Groups == 0 {
		return "等待路由数据"
	}
	if !a.cfg.AutoFailover {
		return "自动分流未启用"
	}
	allDown := len(view.Nodes) != 0
	for _, node := range view.Nodes {
		allDown = allDown && a.probes[node.ID].bad >= failoverChecks
	}
	if allDown {
		return "暂无可用出口"
	}
	if view.Groups > 1 {
		for _, node := range view.Nodes {
			if node.ID == a.recovery.node && now.Before(a.recovery.until) {
				return node.Name + " 已恢复分流"
			}
		}
		return "双节点分流中"
	}
	if len(a.cfg.Groups) == 1 {
		return "单节点分流中"
	}
	for _, group := range a.cfg.Groups {
		if a.active[group.Tag] != group.Primary && a.probes[group.Primary].good > 0 && a.fullPool(group.Primary, now) == "" {
			return "正在恢复双节点分流"
		}
	}
	for _, node := range view.Nodes {
		if node.Active {
			return "已自动切往 " + node.Name
		}
	}
	return "等待路由数据"
}

func quotaFresh(quota *quotaInfo, now time.Time) bool {
	return now.Before(quota.End) && now.Sub(quota.UpdatedAt) < 20*time.Minute
}

// fullPool returns the exhausted pool only when explicit quota automation is enabled.
func (a *app) fullPool(id string, now time.Time) string {
	quota := a.cloud[id].quota
	if a.cfg.QuotaPercent == 0 || quota == nil || !quotaFresh(quota, now) || quota.Allocated <= 0 {
		return ""
	}
	if float64(quota.Used)/float64(quota.Allocated)*100 >= float64(a.cfg.QuotaPercent) {
		return quota.Pool
	}
	return ""
}

func (a *app) changeGroup(ctx context.Context, group, node string) error {
	return a.clash(ctx, http.MethodPut, "/proxies/"+url.PathEscape(group), map[string]string{"name": node}, nil)
}

func (a *app) applyGroups(ctx context.Context, actual map[string]selectorStatus, desired map[string]string) error {
	for tag, target := range desired {
		if !contains(actual[tag].All, target) {
			return fmt.Errorf("出站组 %s 未包含目标节点 %s", tag, target)
		}
	}
	changed := make([]string, 0, len(desired))
	for _, group := range a.cfg.Groups {
		tag := group.Tag
		target := desired[tag]
		if target == "" || target == actual[tag].Now {
			continue
		}
		changed = append(changed, tag)
		if err := a.changeGroup(ctx, tag, target); err != nil {
			return errors.Join(err, a.rollbackGroups(changed, actual))
		}
	}
	if len(changed) == 0 {
		return nil
	}
	confirmed, err := a.readGroups(ctx)
	if err == nil {
		for _, tag := range changed {
			if confirmed[tag].Now != desired[tag] {
				err = fmt.Errorf("出站组 %s 未应用切换", tag)
				break
			}
		}
	}
	if err != nil {
		return errors.Join(err, a.rollbackGroups(changed, actual))
	}
	return nil
}

func (a *app) rollbackGroups(changed []string, actual map[string]selectorStatus) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var err error
	for i := len(changed) - 1; i >= 0; i-- {
		tag := changed[i]
		err = errors.Join(err, a.changeGroup(ctx, tag, actual[tag].Now))
	}
	_, readErr := a.readGroups(ctx)
	return errors.Join(err, readErr)
}
