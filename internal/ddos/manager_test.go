package ddos

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestManagerBoundedJobAndStop(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200); _, _ = w.Write([]byte("ok")) }))
	defer srv.Close()
	m := NewManager(Limits{MaxConcurrency: 4, MaxDurationSec: 10, MaxJobs: 1})
	gotCaps := map[string]bool{}
	for _, x := range m.Capabilities() {
		gotCaps[x] = true
	}
	for _, want := range []string{"http_get", "http_post", "udp_flood", "tcp_connect"} {
		if !gotCaps[want] {
			t.Fatalf("missing implemented capability %s", want)
		}
	}
	st, err := m.Start(context.Background(), JobRequest{Target: srv.URL, Method: "http_get", DurationSec: 1, Concurrency: 1, RatePPS: 10})
	if err != nil {
		t.Fatal(err)
	}
	if st.JobID == "" {
		t.Fatal("missing job id")
	}
	if _, err := m.Start(context.Background(), JobRequest{Target: srv.URL, Method: "http_get", DurationSec: 1, Concurrency: 1}); err != ErrBusy {
		t.Fatalf("want busy, got %v", err)
	}
	if _, err := m.Stop(st.JobID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cur, ok := m.Status(st.JobID)
		if ok && cur.State == "stopped" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("job did not stop")
}

func TestManagerRejectsUnsupportedMethodAndTarget(t *testing.T) {
	m := NewManager(Limits{})
	if _, err := m.Start(context.Background(), JobRequest{Target: "http://127.0.0.1", Method: "syn_flood", DurationSec: 1, Concurrency: 1}); err == nil {
		t.Fatal("unknown method must be rejected")
	}
	if _, err := m.Start(context.Background(), JobRequest{Target: "file:///etc/passwd", Method: "http_get", DurationSec: 1, Concurrency: 1}); err == nil {
		t.Fatal("non-http target must be rejected")
	}
}

func TestManagerUDPAndTCPMethods(t *testing.T) {
	// UDP listener: one bounded datagram flood, then stop.
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	m := NewManager(Limits{MaxConcurrency: 2, MaxDurationSec: 5, MaxJobs: 2})
	st, err := m.Start(context.Background(), JobRequest{Target: pc.LocalAddr().String(), Method: "udp_flood", DurationSec: 2, Concurrency: 1, RatePPS: 10, PayloadSize: 32})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur, _ := m.Status(st.JobID)
		if cur.RequestsSent > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	cur, _ := m.Status(st.JobID)
	if cur.RequestsSent == 0 || cur.BytesSent == 0 {
		t.Fatalf("udp stats missing: %+v", cur)
	}
	_, _ = m.Stop(st.JobID)

	// TCP listener: accept-and-close, verify connect attempts are accounted.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			_ = c.Close()
		}
	}()
	st2, err := m.Start(context.Background(), JobRequest{Target: ln.Addr().String(), Method: "tcp_connect", DurationSec: 2, Concurrency: 1, RatePPS: 20})
	if err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur, _ := m.Status(st2.JobID)
		if cur.RequestsOK > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	cur, _ = m.Status(st2.JobID)
	t.Fatalf("tcp stats missing: %+v", cur)
}

func TestMethodRegistrySpecsAndHTTPHead(t *testing.T) {
	caps := DetectCaps()
	ids := AvailableMethodIDs(caps)
	want := map[string]bool{"http_get": true, "http_head": true, "http_slowloris": true, "tls_handshake_flood": true, "dns_query_flood": true, "http2_rapid_reset": true, "tcp_syn_flood": caps.RawSocket}
	for k, present := range want {
		found := false
		for _, id := range ids {
			if id == k {
				found = true
			}
		}
		if found != present {
			t.Fatalf("method %s available=%v want=%v", k, found, present)
		}
	}
	sp, ok := LookupSpec("http_head")
	if !ok || sp.Category != "application" || sp.Unit != "requests" {
		t.Fatalf("bad spec %+v", sp)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead {
			t.Errorf("method=%s", r.Method)
		}
		w.WriteHeader(200)
	}))
	defer srv.Close()
	m := NewManager(Limits{MaxConcurrency: 2, MaxDurationSec: 5, MaxJobs: 2})
	st, err := m.Start(context.Background(), JobRequest{Target: srv.URL, Method: "http_head", DurationSec: 1, Concurrency: 1, RatePPS: 10})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur, _ := m.Status(st.JobID)
		if cur.RequestsOK > 0 {
			_, _ = m.Stop(st.JobID)
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("http_head produced no successful request")
}
