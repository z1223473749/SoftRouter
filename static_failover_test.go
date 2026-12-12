package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStaticOpenVPN(t *testing.T) {
	const name = "console.example.com"
	const primary = "192.168.8.5"
	const vpn = "10.8.0.3"
	const collection = "/api/static-domains"
	const entry = collection + "/" + name
	const base = `{"domain":"console.example.com","ip":"192.168.8.5","enabled":true`
	const pair = base + `,"openvpn_ip":"10.8.0.3","remark":"one","using_openvpn":true}`
	path := filepath.Join(t.TempDir(), "hosts")
	a := &app{cfg: config{StaticHosts: path}}
	mux := http.NewServeMux()
	a.registerStaticDomains(mux)
	request := func(method, url, body string, code int) staticDomainList {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, url, strings.NewReader(body)))
		if w.Code != code {
			t.Fatalf("%s %s: want %d, got %d %s", method, url, code, w.Code, w.Body)
		}
		var result staticDomainList
		if code == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	assertIP := func(want string) {
		t.Helper()
		r := request("GET", collection, "", 200).Records[0]
		if r.IP != primary || r.OpenVPNIP == nil || *r.OpenVPNIP != vpn || r.UsingOpenVPN != (want == vpn) {
			t.Fatalf("unexpected record for %s: %+v", want, r)
		}
		buf, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(buf), "\n"+want+"\t"+name+"\n") ||
			strings.Count(string(buf), "\t"+name+"\n") != 1 {
			t.Fatalf("expected a single live hosts entry for %s: %q %v", want, buf, err)
		}
	}
	for _, invalid := range []string{"invalid", primary, "127.0.0.1", "8.8.8.8", "fd00::3", "10.8.0.3:80"} {
		request("POST", collection, base+`,"openvpn_ip":"`+invalid+`"}`, 400)
	}
	request("POST", collection, pair, 200)
	assertIP(primary)
	state := make(map[string]*domainHealth)
	mainUp, vpnUp := false, false
	check := func(rounds int) {
		t.Helper()
		for range rounds {
			err := a.checkStaticDomains(t.Context(), state, func(_ context.Context, ip string) bool {
				return ip == primary && mainUp || ip == vpn && vpnUp
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	check(4) // Both down: keep the current answer.
	assertIP(primary)
	mainUp, vpnUp = true, true
	check(1)
	mainUp = false
	check(2)
	assertIP(primary)
	check(1)
	assertIP(vpn)
	// Simulate a restart, an old client and an editor opened before failover.
	state = make(map[string]*domainHealth)
	request("PUT", entry, base+`,"remark":"two","using_openvpn":false}`, 200)
	assertIP(vpn)
	check(2)
	mainUp = true
	check(2)
	assertIP(vpn)
	mainUp = false
	check(1)
	mainUp = true
	check(3)
	assertIP(primary)
	r := request("GET", collection, "", 200).Records[0]
	if r.Remark == nil || *r.Remark != "two" {
		t.Fatal("lost remark")
	}
	mainUp = false
	check(3)
	assertIP(vpn)
	request("PUT", entry, strings.Replace(pair, "true", "false", 1), 200)
	check(3)
	r = request("GET", collection, "", 200).Records[0]
	if r.Enabled || r.UsingOpenVPN || r.OpenVPNIP == nil || len(state) != 0 {
		t.Fatal("disabled record must retain both addresses without monitoring")
	}
	request("PUT", entry, base+`,"openvpn_ip":""}`, 200)
	check(3)
	buf, _ := os.ReadFile(path)
	if len(state) != 0 || strings.Contains(string(buf), openVPNPrefix) || !strings.Contains(string(buf), primary+"\t"+name) {
		t.Fatalf("failed to clear backup: %s", buf)
	}
}

func TestStaticProbeConcurrentEdit(t *testing.T) {
	for _, edit := range []string{"change", "delete", "remark", "disable"} {
		t.Run(edit, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "hosts")
			a := &app{cfg: config{StaticHosts: path}}
			mux := http.NewServeMux()
			a.registerStaticDomains(mux)
			vpn := "10.8.0.3"
			r := staticDomain{Domain: "example.com", IP: "192.168.8.5", Enabled: true, OpenVPNIP: &vpn}
			plain := staticDomain{Domain: "plain.example.com", IP: "127.0.0.1", Enabled: true}
			if err := saveStaticHosts(path, map[string]staticDomain{r.Domain: r, plain.Domain: plain}); err != nil {
				t.Fatal(err)
			}
			state := map[string]*domainHealth{r.Domain: {record: r, streak: failoverChecks - 1}}
			err := a.checkStaticDomains(t.Context(), state, func(_ context.Context, ip string) bool {
				if ip == plain.IP {
					t.Error("unexpected probe for a single-IP mapping")
				}
				if ip != vpn {
					return false
				}
				method, changed := "PUT", r
				switch edit {
				case "change":
					changed.IP = "192.168.8.6"
				case "delete":
					method = "DELETE"
				case "disable":
					changed.Enabled = false
				case "remark":
					value := "new"
					changed.Remark = &value
				}
				body, _ := json.Marshal(changed)
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, httptest.NewRequest(method, "/api/static-domains/"+r.Domain, strings.NewReader(string(body))))
				if w.Code != 200 {
					t.Errorf("edit failed: %s", w.Body)
				}
				return true
			})
			if err != nil {
				t.Fatal(err)
			}
			records, err := readStaticHosts(path)
			got, exists := records[r.Domain]
			if err != nil || records[plain.Domain] != plain || exists != (edit != "delete") ||
				got.UsingOpenVPN != (edit == "remark") || (edit == "change" && got.IP != "192.168.8.6") ||
				(edit == "remark" && (got.Remark == nil || *got.Remark != "new")) || (edit == "disable" && got.Enabled) {
				t.Fatalf("concurrent edit overwritten: %+v %v", got, err)
			}
		})
	}
}
