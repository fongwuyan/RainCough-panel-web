package ddos

import (
	"reflect"
	"testing"
)

func reflectionMultiValidRequest() JobRequest {
	return JobRequest{
		Target: "192.0.2.10:80", Method: "reflection_multi",
		Reflectors:  []string{"198.51.100.1:53", "udp://198.51.100.2:123", "198.51.100.1:53"},
		SpoofSource: "192.0.2.10",
		Vectors: []VectorSpec{
			{Method: "dns_amplification", Weight: 2, Options: map[string]any{"dns": map[string]any{"qname": "mix.example"}}},
			{Method: "NTP_AMPLIFICATION", Weight: 0, Options: map[string]any{"ntp": map[string]any{"mode": "readvar"}}},
			{Method: "coap_amplification", Weight: -1, Options: map[string]any{"coap": map[string]any{"uri": "/.well-known/core"}}},
		},
	}
}

func TestPickReflectionVectorWeights(t *testing.T) {
	vs := []VectorSpec{{Method: "a", Weight: 2}, {Method: "b", Weight: 1}, {Method: "c", Weight: 0}}
	want := []string{"a", "a", "b", "c", "a", "a", "b", "c"}
	for i, w := range want {
		got, err := pickReflectionVector(vs, i)
		if err != nil || got.Method != w {
			t.Fatalf("attempt %d: got=%q err=%v want=%q", i, got.Method, err, w)
		}
	}
	if got, err := pickReflectionVector(vs, -1); err != nil || got.Method != "a" {
		t.Fatalf("negative attempt: %+v %v", got, err)
	}
	if _, err := pickReflectionVector(nil, 0); err == nil {
		t.Fatal("empty vectors accepted")
	}
	if _, err := pickReflectionVector([]VectorSpec{{Method: "a", Weight: 1000001}}, 0); err == nil {
		t.Fatal("oversized weight accepted")
	}
}

func TestValidateReflectionMultiRequest(t *testing.T) {
	req := reflectionMultiValidRequest()
	if err := ValidateReflectionMultiRequest(&req); err != nil {
		t.Fatal(err)
	}
	wantReflectors := []string{"198.51.100.1:53", "198.51.100.2:123"}
	if !reflect.DeepEqual(req.Reflectors, wantReflectors) {
		t.Fatalf("reflectors=%v want=%v", req.Reflectors, wantReflectors)
	}
	if len(req.Vectors) != 3 || req.Vectors[0].Weight != 2 || req.Vectors[1].Weight != 1 || req.Vectors[2].Weight != 1 {
		t.Fatalf("weights not normalized: %+v", req.Vectors)
	}
	if req.Vectors[0].Method != "dns_amplification" || req.Vectors[1].Method != "ntp_amplification" || req.Vectors[2].Method != "coap_amplification" {
		t.Fatalf("methods not normalized: %+v", req.Vectors)
	}
	if req.Vectors[0].Options["dns"] == nil || req.Vectors[1].Options["ntp"] == nil {
		t.Fatalf("vector-specific options were not preserved: %+v", req.Vectors)
	}

	mutate := func(f func(*JobRequest)) JobRequest {
		r := reflectionMultiValidRequest()
		f(&r)
		return r
	}
	bad := []JobRequest{
		mutate(func(r *JobRequest) { r.Reflectors = nil }),
		mutate(func(r *JobRequest) { r.Reflectors = []string{"198.51.100.1"} }),
		mutate(func(r *JobRequest) { r.Reflectors = []string{"udp://198.51.100.1"} }),
		mutate(func(r *JobRequest) { r.Reflectors = []string{"198.51.100.1:99999"} }),
		mutate(func(r *JobRequest) { r.Vectors = nil }),
		mutate(func(r *JobRequest) { r.Vectors = []VectorSpec{{Method: "dns_query_flood"}} }),
		mutate(func(r *JobRequest) { r.Vectors = []VectorSpec{{Method: "reflection_multi"}} }),
		mutate(func(r *JobRequest) {
			r.Vectors = []VectorSpec{{Method: "coap_amplification", Options: map[string]any{"coap": map[string]any{"method": "PATCH"}}}}
		}),
		mutate(func(r *JobRequest) { r.Vectors[0].Weight = 1000001 }),
		mutate(func(r *JobRequest) { r.SpoofSource = "" }),
		mutate(func(r *JobRequest) { r.SpoofSource = "not-an-ip" }),
		mutate(func(r *JobRequest) { r.SpoofRange = "0.0.0.0/0" }),
		mutate(func(r *JobRequest) {
			r.Vectors = make([]VectorSpec, 33)
			for i := range r.Vectors {
				r.Vectors[i] = VectorSpec{Method: "dns_amplification"}
			}
		}),
	}
	for i := range bad {
		if err := ValidateReflectionMultiRequest(&bad[i]); err == nil {
			t.Fatalf("invalid reflection_multi request %d accepted", i)
		}
	}

	// A CIDR source range is shared by every selected vector.
	rng := reflectionMultiValidRequest()
	rng.SpoofSource, rng.SpoofRange = "", "192.0.2.0/24"
	if err := ValidateReflectionMultiRequest(&rng); err != nil || rng.SpoofRange != "192.0.2.0/24" {
		t.Fatalf("CIDR reflection_multi failed: %v range=%q", err, rng.SpoofRange)
	}
}

func TestReflectionMultiSpecAndCapabilities(t *testing.T) {
	sp, ok := LookupSpec("reflection_multi")
	if !ok || sp.Category != "mixed" || sp.TargetKind != "host_port" || sp.Unit != "packets" {
		t.Fatalf("bad reflection_multi spec: %+v", sp)
	}
	if methodAvailable(sp, DDoSCaps{}) || methodAvailable(sp, DDoSCaps{RawSocket: true}) || methodAvailable(sp, DDoSCaps{CanSpoofSource: true}) {
		t.Fatal("reflection_multi advertised without both raw_socket and source_spoof")
	}
	if !methodAvailable(sp, DDoSCaps{RawSocket: true, CanSpoofSource: true}) {
		t.Fatal("reflection_multi unavailable with raw+spoof")
	}
}
