package ddos

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestGRPCStreamFloodOverRealHTTP2Server(t *testing.T) {
	var requests atomic.Int64
	var bad atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.ProtoMajor != 2 || r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/grpc" ||
			r.Header.Get("Te") != "trailers" || r.URL.Path != "/rc.Test/Flood" || len(r.Header.Get("X-Rc-Grpc-Metadata")) != 128 ||
			len(body) != 5 || string(body) != "\x00\x00\x00\x00\x00" {
			t.Logf("mismatch proto=%d method=%s ct=%q te=%q path=%q meta=%d body=%x", r.ProtoMajor, r.Method, r.Header.Get("Content-Type"), r.Header.Get("Te"), r.URL.Path, len(r.Header.Get("X-Rc-Grpc-Metadata")), body)
			bad.Add(1)
		}
		requests.Add(1)
		w.Header().Set("Content-Type", "application/grpc")
		w.WriteHeader(200)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	m := NewManager(Limits{MaxConcurrency: 4, MaxDurationSec: 5, MaxJobs: 2})
	st, err := m.Start(context.Background(), JobRequest{
		Target: srv.URL + "/ignored", Method: "grpc_stream_flood", DurationSec: 2, Concurrency: 1, RatePPS: 1,
		Options: map[string]any{"grpc": map[string]any{"streams": float64(4), "metadata_size": float64(128), "method": "/rc.Test/Flood"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Stop(st.JobID)
	deadline := time.Now().Add(3 * time.Second)
	var cur JobStatus
	for time.Now().Before(deadline) {
		cur, _ = m.Status(st.JobID)
		if cur.RequestsOK > 0 && cur.RequestsErr == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if cur.RequestsOK == 0 || cur.RequestsErr != 0 || cur.StreamsOpened < 4 || cur.FramesSent < 8 {
		t.Fatalf("gRPC job failed: %+v", cur)
	}
	if bad.Load() != 0 || requests.Load() < 4 {
		t.Fatalf("server saw bad=%d requests=%d", bad.Load(), requests.Load())
	}
	_, _ = m.Stop(st.JobID)
}

func TestGRPCHeaderBlockHPACK(t *testing.T) {
	block := grpcHeaderBlock("example.test:443", "/svc/M", 300)
	// Must start with indexed :method POST (0x83), :scheme https (0x87) and a
	// literal :path without indexing using a new name.
	if len(block) < 10 || block[0] != 0x83 || block[1] != 0x87 || block[2] != 0x00 {
		t.Fatalf("bad gRPC HPACK prefix: %x", block[:12])
	}
	if !strings.Contains(string(block), "application/grpc") || !strings.Contains(string(block), "x-rc-grpc-metadata") {
		t.Fatal("gRPC headers missing")
	}
}
