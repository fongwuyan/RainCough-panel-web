package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"raincough/internal/config"
	"raincough/internal/ddos"
)

func testServer(t *testing.T) *server {
	t.Helper()
	dir := t.TempDir()
	return &server{cfg: &config.Config{DataDir: dir}, ddos: ddos.NewManager(ddos.Limits{MaxConcurrency: 4, MaxDurationSec: 10, MaxJobs: 2}), ddosAttacks: map[string]*panelAttack{}}
}

func TestSanitizeNodeKeepsSecretsPrivate(t *testing.T) {
	n := sanitizeNode(Node{ID: "n1", Token: "secret", SSHPassword: "pw"})
	if n.Token != "" || n.SSHPassword != "***" {
		t.Fatalf("node leaked secrets: %+v", n)
	}
}

func TestEnsureSelfNodeIdempotentAndProtected(t *testing.T) {
	s := testServer(t)
	if err := s.ensureSelfNode(4321); err != nil {
		t.Fatal(err)
	}
	if err := s.ensureSelfNode(4321); err != nil {
		t.Fatal(err)
	}
	nodes, err := s.loadNodes()
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || nodes[0].ID != "local-panel" || nodes[0].Port != 4321 {
		t.Fatalf("bad self node: %+v", nodes)
	}
	if !nodes[0].Local || !nodes[0].PanelManaged || !nodes[0].DDoS.Enabled || !containsStr(nodes[0].Capabilities, "ddos") {
		t.Fatalf("self node fields wrong: %+v", nodes[0])
	}
	tok, _ := s.selfNodeToken()
	if tok == "" || nodes[0].Token != tok {
		t.Fatal("self token mismatch")
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(filepath.Join(s.cfg.DataDir, "secret", "self-node.token")); st.Mode().Perm() != 0600 {
			t.Fatalf("token mode %o", st.Mode().Perm())
		}
	}
	body := bytes.NewBufferString(`{"id":"local-panel"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/nodes/delete", body)
	w := httptest.NewRecorder()
	s.handleNodeDelete(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("delete local code=%d", w.Code)
	}
}

func TestNodeEndpointBearerOnly(t *testing.T) {
	s := testServer(t)
	tok, err := s.selfNodeToken()
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/node/v1/health", nil)
	w := httptest.NewRecorder()
	s.handleNodeV1(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("no bearer code=%d", w.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/node/v1/health?token="+tok, nil)
	w = httptest.NewRecorder()
	s.handleNodeV1(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("query token accepted: %d", w.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/node/v1/health", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	w = httptest.NewRecorder()
	s.handleNodeV1(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("valid bearer code=%d body=%s", w.Code, w.Body.String())
	}
}

func TestDDoSAvailabilityAndAggregate(t *testing.T) {
	s := testServer(t)
	local := Node{ID: "local-panel", Local: true, Enabled: true, Status: "online", Capabilities: []string{"ddos"}, DDoS: &NodeDDoS{Enabled: true}}
	off := Node{ID: "off", Enabled: true, Status: "offline", Capabilities: []string{"ddos"}, DDoS: &NodeDDoS{Enabled: true}}
	if !ddosNodeAvailable(local) || ddosNodeAvailable(off) {
		t.Fatal("availability filter wrong")
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) }))
	defer up.Close()
	st, err := s.ddos.Start(t.Context(), ddos.JobRequest{Target: up.URL, Method: "http_get", DurationSec: 1, Concurrency: 1, RatePPS: 10})
	if err != nil {
		t.Fatal(err)
	}
	atk := &panelAttack{ID: "atk-test", State: "running", Target: up.URL, Method: "http_get", Nodes: []panelAttackTarget{{NodeID: "local-panel", JobID: st.JobID}}}
	s.ddosAttacks[atk.ID] = atk
	if _, err := s.fetchNodeJob(local, st.JobID); err != nil {
		t.Fatalf("local job read failed: %v", err)
	}
}

func TestDDoSNodesViewIncludesMethodMetadata(t *testing.T) {
	s := testServer(t)
	if err := s.ensureSelfNode(4321); err != nil {
		t.Fatal(err)
	}
	views := s.ddosNodesView()
	if len(views) != 1 {
		t.Fatalf("views=%d", len(views))
	}
	d, ok := views[0]["ddos"].(map[string]interface{})
	if !ok {
		t.Fatal("missing ddos metadata")
	}
	specs, ok := d["method_specs"].([]ddos.MethodSpec)
	if !ok || len(specs) == 0 || len(specs) != len(s.ddos.MethodSpecs()) {
		t.Fatalf("method_specs missing/stale: %T len=%d", d["method_specs"], len(specs))
	}
	if _, ok := d["unavailable_methods"].([]ddos.UnavailableMethod); !ok {
		t.Fatalf("unavailable_methods wrong type: %T", d["unavailable_methods"])
	}
	caps, ok := d["caps"].(*ddos.DDoSCaps)
	if !ok || caps == nil {
		t.Fatalf("caps missing: %T", d["caps"])
	}
	// HTTP application methods carry real option schemas even when raw methods
	// are unavailable in the test process.
	foundSchema := false
	for _, sp := range specs {
		if sp.ID == "http_get" {
			foundSchema = len(sp.ParamsSchema) > 0
		}
	}
	if !foundSchema {
		t.Fatal("http_get params_schema missing from view")
	}
}
