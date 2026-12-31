//go:build linux

package ddos

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

// TestGRPCPythonInteropServer is a helper server for the embedded Python
// node's real HTTP/2 gRPC framing test. It is skipped unless explicitly asked.
func TestGRPCPythonInteropServer(t *testing.T) {
	if os.Getenv("RC_DDOS_GRPC_PY_SERVER") != "1" {
		t.Skip("helper server only")
	}
	urlFile := os.Getenv("RC_DDOS_GRPC_URL_FILE")
	if urlFile == "" {
		t.Fatal("RC_DDOS_GRPC_URL_FILE required")
	}
	var requests, bad atomic.Int64
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.ProtoMajor != 2 || r.Method != "POST" || r.Header.Get("Content-Type") != "application/grpc" ||
			r.URL.Path != "/py.Test/Call" || len(r.Header.Get("X-Rc-Grpc-Metadata")) != 128 ||
			string(body) != "\x00\x00\x00\x00\x00" {
			bad.Add(1)
		}
		requests.Add(1)
		w.Header().Set("Content-Type", "application/grpc")
		w.WriteHeader(200)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	if err := os.WriteFile(urlFile, []byte(srv.URL), 0644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && requests.Load() < 3 {
		time.Sleep(20 * time.Millisecond)
	}
	if requests.Load() < 3 || bad.Load() != 0 {
		t.Fatalf("python gRPC interop server saw requests=%d bad=%d", requests.Load(), bad.Load())
	}
}
