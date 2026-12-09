package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStaticDomainMappings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hosts")
	newHandler := func(hosts string) http.Handler {
		a := &app{cfg: config{StaticHosts: hosts}}
		mux := http.NewServeMux()
		a.registerStaticDomains(mux)
		return a.protect(mux)
	}
	handler := newHandler("")
	const collection = "/api/static-domains"
	const entry = collection + "/nas.example.com"
	const input = `{"domain":" NAS.Example.COM. ","ip":"192.168.8.5","enabled":true}`
	request := func(method, url, body string, headers map[string]string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "http://127.0.0.1"+url, strings.NewReader(body))
		for name, value := range headers {
			req.Header.Set(name, value)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != status {
			t.Fatalf("%s %s returned %d, want %d: %s", method, url, response.Code, status, response.Body)
		}
		return response
	}
	assertFile := func(want string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil || string(got) != "# Managed by SoftRouter\n"+want {
			t.Fatalf("unexpected hosts file: %q, %v", got, err)
		}
	}
	request("POST", collection, input, nil, http.StatusConflict)
	handler = newHandler(path)
	readonly := map[string]string{readOnlyHeader: "1"}
	request("POST", collection, input, readonly, http.StatusForbidden)
	request("POST", collection, `{"domain":"*.example.com","ip":"192.168.8.5","enabled":true}`, nil, http.StatusBadRequest)
	request("POST", collection, input, nil, http.StatusOK)
	request("POST", collection, input, nil, http.StatusConflict)
	request("HEAD", collection, "", nil, http.StatusOK)
	request("DELETE", entry, "", map[string]string{"Origin": "http://other.example"}, http.StatusForbidden)
	assertFile("192.168.8.5\tnas.example.com\n")

	const disabled = `{"domain":"nas.example.com","ip":"fd00::5","enabled":false}`
	request("PUT", entry, disabled, nil, http.StatusOK)
	assertFile("# disabled fd00::5\tnas.example.com\n")

	handler = newHandler(path)
	response := request("GET", collection, "", readonly, http.StatusOK)
	var view staticDomainList
	want := staticDomain{Domain: "nas.example.com", IP: "fd00::5", Enabled: false}
	if err := json.Unmarshal(response.Body.Bytes(), &view); err != nil || view.Editable || !view.Configured ||
		len(view.Records) != 1 || view.Records[0] != want {
		t.Fatalf("unexpected read-only view after reopening: %s", response.Body)
	}
	request("PUT", entry, `{"domain":"nas.example.com","ip":"fd00::5","enabled":false,"remark":" 办公室 NAS\n备用存储 "}`, nil, http.StatusOK)
	assertFile("# disabled fd00::5\tnas.example.com\n# Remark: nas.example.com\t\"办公室 NAS\\n备用存储\"\n")
	request("PUT", entry, disabled, nil, http.StatusOK)
	if got, err := readStaticHosts(path); err != nil || got[want.Domain].Remark == nil || *got[want.Domain].Remark != "办公室 NAS\n备用存储" {
		t.Fatalf("remark after writing without the field: %v, %v", got, err)
	}
	request("PUT", entry, `{"domain":"nas.example.com","ip":"fd00::5","enabled":false,"remark":""}`, nil, http.StatusOK)
	assertFile("# disabled fd00::5\tnas.example.com\n")
	request("DELETE", entry, "", readonly, http.StatusForbidden)
	request("DELETE", entry, "", nil, http.StatusOK)
	request("DELETE", entry, "", nil, http.StatusNotFound)
	assertFile("")
}
