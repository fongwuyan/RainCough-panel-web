//go:build linux

package ddos

import (
	"context"
	"os"
	"strings"
	"testing"
)

// TestHTTP3RequestFloodExternalIntegration runs the Go HTTP/3 transport against
// an external test server when RC_DDOS_TEST_HTTP3_URL is set. It is used with
// the isolated aioquic server during cross-implementation verification.
func TestHTTP3RequestFloodExternalIntegration(t *testing.T) {
	base := strings.TrimRight(os.Getenv("RC_DDOS_TEST_HTTP3_URL"), "/")
	if base == "" {
		t.Skip("set RC_DDOS_TEST_HTTP3_URL to an HTTP/3 test server")
	}
	m := NewManager(Limits{MaxConcurrency: 4, MaxDurationSec: 5, MaxJobs: 2})
	cases := []struct {
		name    string
		url     string
		method  string
		headers map[string]string
		body    string
	}{
		{"GET", base + "/go-get?x=1", "GET", map[string]string{"X-Test": "go-get-hdr"}, ""},
		{"POST", base + "/go-post", "POST", map[string]string{"X-Test": "go-post-hdr"}, "go-body"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, err := m.Start(context.Background(), JobRequest{
				Target: tc.url, Method: "http3_request_flood", DurationSec: 2, Concurrency: 1, RatePPS: 10,
				Options: map[string]any{"http3": map[string]any{"method": tc.method}}, Headers: tc.headers, Body: tc.body,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer m.Stop(st.JobID)
			cur := waitJobOK(t, m, st.JobID)
			if cur.RequestsOK == 0 || cur.RequestsErr != 0 || cur.BytesSent == 0 {
				t.Fatalf("HTTP/3 %s failed: %+v", tc.name, cur)
			}
			_, _ = m.Stop(st.JobID)
		})
	}
}
