package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDirectWhitelistPublishesOnlyEnabledTargets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "direct-whitelist.json")
	if err := initDirectWhitelist(path, false); err != nil {
		t.Fatal(err)
	}
	a := &app{cfg: config{DirectWhitelist: path}}
	mux := http.NewServeMux()
	a.registerDirectWhitelist(mux)
	handler := a.protect(mux)
	const endpoint = "/api/direct-whitelist"
	request := func(method, url, body string, readonly bool, status int) {
		t.Helper()
		req := httptest.NewRequest(method, "http://127.0.0.1"+url, strings.NewReader(body))
		if readonly {
			req.Header.Set(readOnlyHeader, "1")
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != status {
			t.Fatalf("%s %s returned %d: %s", method, url, response.Code, response.Body)
		}
	}
	ip := `{"target":"fd00::5","enabled":true}`
	request("POST", endpoint, ip, true, http.StatusForbidden)
	request("POST", endpoint, ip, false, http.StatusOK)
	request("POST", endpoint, `{"target":" Desktop.Example.com. ","enabled":false}`, false, http.StatusOK)
	request("POST", endpoint, `{"target":"192.168.8.5:3389","enabled":true}`, false, http.StatusBadRequest)
	request("POST", endpoint, `{"target":"FD00:0::5","enabled":true}`, false, http.StatusConflict)
	request("HEAD", endpoint, "", true, http.StatusOK)
	want := map[string]bool{"fd00::5": true, "desktop.example.com": false}
	if got, err := readDirectWhitelist(path); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("persisted entries = %v, %v", got, err)
	}
	assertTargets := func(want, absent string) {
		t.Helper()
		content, err := os.ReadFile(path)
		rules, _, _ := strings.Cut(string(content), disabledTargetsMarker)
		if err != nil || !strings.Contains(rules, want) || strings.Contains(rules, absent) {
			t.Fatalf("unexpected active rules %q, %v", rules, err)
		}
	}
	assertTargets(`"fd00::5/128"`, `"desktop.example.com"`)
	request("PUT", endpoint+"/desktop.example.com", `{"target":"desktop.example.com","enabled":true}`, false, http.StatusOK)
	request("DELETE", endpoint+"/fd00%3A%3A5", "", false, http.StatusOK)
	assertTargets(`"desktop.example.com"`, `"fd00::5/128"`)
	if err := initDirectWhitelist(path, false); err != nil {
		t.Fatal(err)
	}
	assertTargets(`"desktop.example.com"`, `"fd00::5/128"`)
}
