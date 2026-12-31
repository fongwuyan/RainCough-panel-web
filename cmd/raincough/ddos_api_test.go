package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"
	"time"

	"raincough/internal/auth"
	"raincough/internal/ddos"
)

type memoryKV struct{ m map[string]interface{} }

func (k *memoryKV) Set(key string, v interface{}) error       { k.m[key] = v; return nil }
func (k *memoryKV) Get(key string) (interface{}, bool, error) { v, ok := k.m[key]; return v, ok, nil }

func TestDDoSAPIAuthJobLifecycle(t *testing.T) {
	old := globalAPIKey
	ks, err := auth.LoadAPIKey(&memoryKV{m: map[string]interface{}{}})
	if err != nil {
		t.Fatal(err)
	}
	globalAPIKey = ks
	defer func() { globalAPIKey = old }()
	s := testServer(t)
	if err := s.ensureSelfNode(3900); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.routes(mux)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer target.Close()

	// Missing key must be rejected even though /api/ddos is outside session middleware.
	req := httptest.NewRequest(http.MethodGet, "/api/ddos/nodes", nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("missing key code=%d", w.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/ddos/nodes?key="+ks.Key(), nil)
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("query key must not be accepted: %d", w.Code)
	}

	body, _ := json.Marshal(map[string]interface{}{"target": target.URL, "method": "http_get", "duration_sec": 1, "concurrency": 1, "rate_pps": 10, "node_ids": []string{"local-panel"}})
	req = httptest.NewRequest(http.MethodPost, "/api/ddos/jobs", bytes.NewReader(body))
	req.Header.Set("X-RC-Key", ks.Key())
	req.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("start code=%d body=%s", w.Code, w.Body.String())
	}
	var started struct {
		AttackID string `json:"attack_id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &started)
	if started.AttackID == "" {
		t.Fatalf("missing attack id: %s", w.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/api/ddos/jobs/"+started.AttackID, nil)
	req.Header.Set("X-RC-Key", ks.Key())
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status code=%d", w.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/ddos/jobs/"+started.AttackID+"/stop", nil)
	req.Header.Set("X-RC-Key", ks.Key())
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("stop code=%d body=%s", w.Code, w.Body.String())
	}
}

func TestDDoSRemotePartialFailureRollsBack(t *testing.T) {
	oldKey := globalAPIKey
	ks, _ := auth.LoadAPIKey(&memoryKV{m: map[string]interface{}{}})
	globalAPIKey = ks
	defer func() { globalAPIKey = oldKey }()
	s := testServer(t)
	stopped := make(chan struct{}, 1)
	okNode := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/node/v1/ddos/jobs" {
			_, _ = w.Write([]byte(`{"ok":true,"job":{"job_id":"remote-job","state":"running"}}`))
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/node/v1/ddos/jobs/remote-job/stop" {
			stopped <- struct{}{}
			_, _ = w.Write([]byte(`{"ok":true,"state":"stopping"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer okNode.Close()
	badNode := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"ok":false,"error":"boom"}`, 500)
	}))
	defer badNode.Close()
	toNode := func(id string, srv *httptest.Server) Node {
		u, _ := url.Parse(srv.URL)
		h, p, _ := net.SplitHostPort(u.Host)
		port, _ := strconv.Atoi(p)
		return Node{ID: id, Name: id, Host: h, Port: port, Enabled: true, Status: "online", Capabilities: []string{"ddos"}, DDoS: &NodeDDoS{Enabled: true, MaxJobs: 4}, Token: "remote-token"}
	}
	_ = s.saveNodes([]Node{toNode("node-ok", okNode), toNode("node-bad", badNode)})
	mux := http.NewServeMux()
	s.routes(mux)
	body, _ := json.Marshal(map[string]interface{}{"target": okNode.URL, "method": "http_get", "duration_sec": 5, "concurrency": 1, "node_ids": []string{"node-ok", "node-bad"}})
	req := httptest.NewRequest(http.MethodPost, "/api/ddos/jobs", bytes.NewReader(body))
	req.Header.Set("X-RC-Key", ks.Key())
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("want 502 got %d body=%s", w.Code, w.Body.String())
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("started remote node was not rolled back")
	}
	s.ddosMu.Lock()
	n := len(s.ddosAttacks)
	s.ddosMu.Unlock()
	if n != 0 {
		t.Fatalf("failed attack should not be stored, got %d", n)
	}
}

func TestValidateDDoSRequestExpandedMethodsForRemoteNodes(t *testing.T) {
	// The panel's local engine may have raw/spoof disabled while a selected
	// remote node supports them. Request validation must therefore be driven by
	// the registered method contract, not by DetectCaps() of the panel process.
	amp := ddos.JobRequest{Target: "192.0.2.10:80", Method: "dns_amplification", DurationSec: 10, Concurrency: 1, Reflectors: []string{"198.51.100.53"}, SpoofSource: "192.0.2.10"}
	got, err := validateDDoSRequest(amp)
	if err != nil {
		t.Fatalf("valid remote amplification request rejected: %v", err)
	}
	if len(got.Reflectors) != 1 || got.Reflectors[0] != "198.51.100.53:53" {
		t.Fatalf("reflectors were not normalized: %v", got.Reflectors)
	}
	amp.Reflectors = nil
	if _, err := validateDDoSRequest(amp); err == nil {
		t.Fatal("amplification without reflectors was accepted")
	}
	amp.Reflectors = []string{"198.51.100.53"}
	amp.SpoofSource = ""
	if _, err := validateDDoSRequest(amp); err == nil {
		t.Fatal("amplification without spoof source/range was accepted")
	}
	l2 := ddos.JobRequest{Target: "198.51.100.20:9", Method: "arp_flood", DurationSec: 10, Concurrency: 1, Options: map[string]any{"l2": map[string]any{"interface": "eth0"}}}
	if _, err := validateDDoSRequest(l2); err != nil {
		t.Fatalf("valid L2 request rejected by panel: %v", err)
	}
	delete(l2.Options, "l2")
	if _, err := validateDDoSRequest(l2); err == nil {
		t.Fatal("L2 request without interface was accepted")
	}
	ipv6 := ddos.JobRequest{Target: "[2001:db8::1]:9", Method: "ipv6_fragment_flood", DurationSec: 10, Concurrency: 1, Options: map[string]any{"ipv6": map[string]any{"fragment_size": float64(1280), "fragment_count": float64(2)}}}
	if _, err := validateDDoSRequest(ipv6); err != nil {
		t.Fatalf("valid IPv6 fragment request rejected by panel: %v", err)
	}
	ipv6.Options = map[string]any{"ipv6": map[string]any{"fragment_size": float64(1001)}}
	if _, err := validateDDoSRequest(ipv6); err == nil {
		t.Fatal("invalid IPv6 fragment options accepted by panel")
	}
	mix := ddos.JobRequest{Target: "192.0.2.10:80", Method: "reflection_multi", DurationSec: 10, Concurrency: 1,
		Reflectors: []string{"198.51.100.1:53", "198.51.100.2:123"}, SpoofSource: "192.0.2.10",
		Vectors: []ddos.VectorSpec{{Method: "dns_amplification", Weight: 2}, {Method: "ntp_amplification", Weight: 1}}}
	if got, err := validateDDoSRequest(mix); err != nil || got.Vectors[0].Weight != 2 || got.Vectors[1].Weight != 1 {
		t.Fatalf("valid reflection_multi rejected/modified: %v %+v", err, got.Vectors)
	}
	mix.Reflectors = []string{"198.51.100.1"}
	if _, err := validateDDoSRequest(mix); err == nil {
		t.Fatal("reflection_multi without explicit reflector ports accepted by panel")
	}
}

func TestDDoSMethodsCatalogUnionsRemotePythonCapabilities(t *testing.T) {
	old := globalAPIKey
	ks, err := auth.LoadAPIKey(&memoryKV{m: map[string]interface{}{}})
	if err != nil {
		t.Fatal(err)
	}
	globalAPIKey = ks
	defer func() { globalAPIKey = old }()
	s := testServer(t)
	if err := s.ensureSelfNode(3900); err != nil {
		t.Fatal(err)
	}
	nodes, _ := s.loadNodes()
	remote := Node{ID: "remote-python", Name: "Remote Python", Host: "192.0.2.143", Port: 8000, Enabled: true, Status: "online", Capabilities: []string{"ddos"},
		DDoS: &NodeDDoS{Enabled: true, Ready: true, Methods: []string{"http_get", "tls_renegotiation_flood"}, MethodSpecs: []ddos.MethodSpec{
			{ID: "http_get", Name: "HTTP GET", Category: "application", TargetKind: "url", Unit: "requests", ParamsSchema: map[string]ddos.OptionField{}},
			{ID: "tls_renegotiation_flood", Name: "TLS 1.2 Client Renegotiation Flood", Category: "tls", TargetKind: "host_port", Unit: "handshakes", Requires: []string{"tls_renegotiation"}, ParamsSchema: map[string]ddos.OptionField{"tls.reneg_per_conn": {Type: "int", Default: 3}}},
		}}}
	nodes = append(nodes, remote)
	if err := s.saveNodes(nodes); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.routes(mux)
	req := httptest.NewRequest(http.MethodGet, "/api/ddos/methods", nil)
	req.Header.Set("X-RC-Key", ks.Key())
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("code=%d body=%s", w.Code, w.Body.String())
	}
	var resp struct {
		Methods []map[string]interface{} `json:"methods"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	foundTLS, foundHTTP := false, false
	for _, m := range resp.Methods {
		id, _ := m["id"].(string)
		avail, _ := m["available_nodes"].([]interface{})
		if id == "tls_renegotiation_flood" {
			foundTLS = len(avail) == 1 && avail[0] == "remote-python"
		}
		if id == "http_get" {
			foundHTTP = len(avail) >= 2
		}
	}
	if !foundTLS || !foundHTTP {
		t.Fatalf("union catalog wrong: foundTLS=%v foundHTTP=%v methods=%d", foundTLS, foundHTTP, len(resp.Methods))
	}
}
