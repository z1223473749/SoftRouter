package main

import (
	"context"
	"log"
	"net"
	"sync"
	"time"
)

// A streak counts consecutive reasons to leave the currently published address.
type domainHealth struct {
	record staticDomain
	streak int
}

func (a *app) monitorStaticDomains(ctx context.Context) {
	ticker := time.NewTicker(routerInterval)
	defer ticker.Stop()
	health := make(map[string]*domainHealth)
	for {
		if err := a.checkStaticDomains(ctx, health, domainReachable); err != nil {
			log.Printf("静态域名检测失败: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func domainReachable(ctx context.Context, ip string) bool {
	dialer := net.Dialer{Timeout: 1500 * time.Millisecond}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(ip, "80"))
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func (a *app) checkStaticDomains(ctx context.Context, health map[string]*domainHealth, reachable func(context.Context, string) bool) error {
	// Hosts changes are atomic. Don't hold the editor lock during network I/O.
	records, err := readStaticHosts(a.cfg.StaticHosts)
	if err != nil {
		return err
	}
	for domain, state := range health {
		r := records[domain]
		if !r.Enabled || !r.samePair(state.record) || state.record.UsingOpenVPN != r.UsingOpenVPN {
			delete(health, domain)
		}
	}
	var workers sync.WaitGroup
	limit := make(chan struct{}, 6)
	for domain, r := range records {
		if !r.Enabled || r.OpenVPNIP == nil || ctx.Err() != nil {
			continue
		}
		state := health[domain]
		if state == nil {
			state = &domainHealth{record: r}
			health[domain] = state
		}
		limit <- struct{}{}
		workers.Go(func() {
			defer func() { <-limit }()
			mainUp := reachable(ctx, r.IP)
			if mainUp != r.UsingOpenVPN {
				state.streak = 0
				return
			}
			state.streak++
			// Publish the backup only when it actually accepts connections.
			if !mainUp && state.streak >= failoverChecks && !reachable(ctx, *r.OpenVPNIP) {
				state.streak = failoverChecks - 1
			}
		})
	}
	workers.Wait()
	if ctx.Err() != nil {
		return nil
	}
	var changes []staticDomain
	for _, state := range health {
		if state.streak >= failoverChecks {
			changes = append(changes, state.record)
		}
	}
	if len(changes) == 0 {
		return nil
	}

	a.staticDomainsMu.Lock()
	defer a.staticDomainsMu.Unlock()
	// Keep edits made during probes and never resurrect a disabled or deleted row.
	current, err := readStaticHosts(a.cfg.StaticHosts)
	if err != nil {
		return err
	}
	changed := false
	for _, before := range changes {
		r := current[before.Domain]
		if r.Enabled && r.samePair(before) && r.UsingOpenVPN == before.UsingOpenVPN {
			r.UsingOpenVPN = !r.UsingOpenVPN
			current[r.Domain] = r
			changed = true
		}
	}
	if changed {
		return saveStaticHosts(a.cfg.StaticHosts, current)
	}
	return nil
}
