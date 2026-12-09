package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/lightsail"
)

type nodeIPRequest struct {
	Node      string `json:"node"`
	CurrentIP string `json:"currentIp"`
	NewIP     string `json:"newIp"`
}

type nodeIPReply struct {
	Endpoints map[string]string `json:"endpoints"`
	Error     string            `json:"error"`
}

// The root helper accepts requests only through a group-restricted Unix socket.
func (a *app) nodeIPAgent(ctx context.Context, request nodeIPRequest) (nodeIPReply, error) {
	var reply nodeIPReply
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", a.nodeIPSocket)
	if err != nil {
		return reply, err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return reply, err
	}
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return reply, err
	}
	err = json.NewDecoder(io.LimitReader(conn, 32<<10)).Decode(&reply)
	return reply, err
}

func (a *app) loadDialIPs(ctx context.Context, view *overview) {
	if a.nodeIPSocket == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	reply, err := a.nodeIPAgent(ctx, nodeIPRequest{})
	if err != nil || reply.Error != "" {
		return
	}
	for i := range view.Nodes {
		view.Nodes[i].DialIP = reply.Endpoints[view.Nodes[i].ID]
	}
	view.IPEditable = a.cfg.AutoFailover && len(a.cfg.Groups) > 0 && a.cfg.ClashURL != "" && a.clashSecret != ""
}

func (a *app) handleNodeIP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get(readOnlyHeader) == "1" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "当前入口仅供查看"})
		return
	}
	var req nodeIPRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil || req.Node == "" ||
		!validNodeIPv4(req.CurrentIP) || !validNodeIPv4(req.NewIP) || req.CurrentIP == req.NewIP {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "请求格式错误"})
		return
	}
	if err := a.applyNodeIP(r.Context(), req); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"ip": req.NewIP})
}

func validNodeIPv4(value string) bool {
	ip, err := netip.ParseAddr(value)
	return err == nil && ip.Is4() && ip.IsGlobalUnicast()
}

func (a *app) applyNodeIP(ctx context.Context, req nodeIPRequest) error {
	if !a.routeMu.TryLock() {
		return errors.New("路由正在更新，请稍后重试")
	}
	defer a.routeMu.Unlock()
	if a.demo {
		if req != (nodeIPRequest{Node: demoWestNode, CurrentIP: demoDialIP, NewIP: demoNewIP}) {
			return errors.New("演示地址已变化，请刷新后重试")
		}
		a.mu.Lock()
		a.demoIPApplied = true
		a.mu.Unlock()
		return nil
	}
	if a.nodeIPSocket == "" || !a.cfg.AutoFailover || a.cfg.ClashURL == "" || a.clashSecret == "" {
		return errors.New("换址服务尚未启用")
	}
	var spec nodeSpec
	for _, candidate := range a.cfg.Nodes {
		if candidate.ID == req.Node {
			spec = candidate
			break
		}
	}
	if spec.ID == "" {
		return errors.New("未知出口节点")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	sdk, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		log.Printf("复核 Lightsail 公网 IP: %v", err)
		return errors.New("无法复核 AWS 新 IP，请稍后再试")
	}
	sdk.Region = spec.Region
	instances, err := listInstances(ctx, lightsail.NewFromConfig(sdk), spec.Region)
	if err != nil {
		log.Printf("复核 Lightsail 公网 IP: %v", err)
		return errors.New("无法复核 AWS 新 IP，请稍后再试")
	}
	instance, ok := instances[spec.Instance]
	if !ok || !aws.ToBool(instance.IsStaticIp) || aws.ToString(instance.PublicIpAddress) != req.NewIP {
		return errors.New("AWS 实例的静态 IP 与待应用地址不一致，请刷新后再确认")
	}
	// Finish the transaction and keep selector writes serialized if the browser disconnects.
	applyCtx, cancelApply := context.WithTimeout(context.WithoutCancel(ctx), 120*time.Second)
	defer cancelApply()
	reply, err := a.nodeIPAgent(applyCtx, req)
	if err != nil {
		log.Printf("应用节点 %q 的 AWS 新 IP: %v", spec.ID, err)
		return errors.New("无法确认应用结果，请刷新后检查当前拨号 IP")
	}
	if reply.Error != "" {
		return errors.New(reply.Error)
	}
	return nil
}
