package ddos

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
)

func TestTCPControlSegmentBuilders(t *testing.T) {
	src, dst := net.ParseIP("192.0.2.20"), net.ParseIP("192.0.2.10")
	seg, err := buildTCPControlSegment(src, dst, 40000, 80, 0x12, 0x11223344, 0x55667788, 64240, 1460, nil)
	if err != nil || len(seg) != 24 {
		t.Fatalf("SYN-ACK segment: len=%d err=%v", len(seg), err)
	}
	if binary.BigEndian.Uint16(seg[0:2]) != 40000 || binary.BigEndian.Uint16(seg[2:4]) != 80 || binary.BigEndian.Uint32(seg[4:8]) != 0x11223344 || binary.BigEndian.Uint32(seg[8:12]) != 0x55667788 {
		t.Fatalf("bad TCP header fields: %x", seg[:20])
	}
	if seg[12] != 0x60 || seg[13] != 0x12 || binary.BigEndian.Uint16(seg[14:16]) != 64240 || !bytes.Equal(seg[20:24], []byte{2, 4, 0x05, 0xb4}) {
		t.Fatalf("bad SYN-ACK flags/options: %x", seg)
	}
	zero := append([]byte(nil), seg...)
	zero[16], zero[17] = 0, 0
	if binary.BigEndian.Uint16(seg[16:18]) != tcpChecksum(src, dst, zero) {
		t.Fatal("bad SYN-ACK checksum")
	}
	seg, err = buildTCPControlSegment(src, dst, 40001, 443, 0x18, 1, 2, 0, 0, []byte{'x'})
	if err != nil || len(seg) != 21 || seg[12] != 0x50 || seg[13] != 0x18 || binary.BigEndian.Uint16(seg[14:16]) != 0 || seg[20] != 'x' {
		t.Fatalf("bad persist segment: %x err=%v", seg, err)
	}
}

func TestIPv4OptionsPacket(t *testing.T) {
	src, dst := net.ParseIP("192.0.2.20"), net.ParseIP("192.0.2.10")
	full, err := buildIPv4UDPPacket(src, dst, 40000, 5000, []byte("hello"), 0x4242)
	if err != nil {
		t.Fatal(err)
	}
	opts := bytes.Repeat([]byte{0x01}, 40)
	pkt, err := buildIPv4WithOptions(src, dst, 55, 0x4242, opts, full[20:])
	if err != nil {
		t.Fatal(err)
	}
	if len(pkt) != 60+8+5 || pkt[0] != 0x4f || pkt[8] != 55 || pkt[9] != 17 || binary.BigEndian.Uint16(pkt[2:4]) != uint16(len(pkt)) || checksum(pkt[:60]) != 0 {
		t.Fatalf("bad IPv4 options header: %x", pkt[:60])
	}
	if !bytes.Equal(pkt[20:60], opts) || !bytes.Equal(pkt[60:], full[20:]) {
		t.Fatal("options or UDP payload placement wrong")
	}
	udp := pkt[60:]
	if binary.BigEndian.Uint16(udp[0:2]) != 40000 || binary.BigEndian.Uint16(udp[2:4]) != 5000 || binary.BigEndian.Uint16(udp[4:6]) != 13 || !bytes.Equal(udp[8:], []byte("hello")) {
		t.Fatalf("bad UDP payload after options: %x", udp)
	}
	if _, err := buildIPv4WithOptions(src, dst, 64, 1, make([]byte, 3), nil); err == nil {
		t.Fatal("unaligned options accepted")
	}
}

func TestAdvancedRawValidationAndSpecs(t *testing.T) {
	valid := []struct {
		method string
		opts   map[string]any
	}{
		{"tcp_synack_flood", map[string]any{"tcp": map[string]any{"window": float64(4096), "ttl": float64(50), "mss": float64(1400)}, "ipv4": map[string]any{"source": "192.0.2.20"}}},
		{"tcp_persist_flood", map[string]any{"tcp": map[string]any{"window": float64(0), "payload_size": float64(1), "persist_interval_ms": float64(20), "ttl": float64(60)}, "ipv4": map[string]any{"source": "192.0.2.20"}}},
		{"ip_option_flood", map[string]any{"ipv4": map[string]any{"option_length": float64(40), "ttl": float64(52), "payload_size": float64(64), "source": "192.0.2.20"}}},
		{"land_attack", map[string]any{"land": map[string]any{"port": float64(80), "ttl": float64(64), "window": float64(64240)}}},
	}
	for _, c := range valid {
		req := JobRequest{Target: "192.0.2.10:443", Method: c.method, Options: c.opts}
		if err := ValidateAdvancedRawRequest(&req, c.method); err != nil {
			t.Fatalf("valid %s rejected: %v", c.method, err)
		}
	}
	bad := []struct {
		method string
		opts   map[string]any
		target string
	}{
		{"tcp_synack_flood", map[string]any{"tcp": map[string]any{"window": float64(0)}}, "192.0.2.10:80"},
		{"tcp_synack_flood", map[string]any{"tcp": map[string]any{"mss": float64(70000)}}, "192.0.2.10:80"},
		{"tcp_synack_flood", map[string]any{"tcp": map[string]any{"ttl": float64(0)}}, "192.0.2.10:80"},
		{"tcp_persist_flood", map[string]any{"tcp": map[string]any{"payload_size": float64(1401)}}, "192.0.2.10:80"},
		{"tcp_persist_flood", map[string]any{"tcp": map[string]any{"persist_interval_ms": float64(-1)}}, "192.0.2.10:80"},
		{"ip_option_flood", map[string]any{"ipv4": map[string]any{"option_length": float64(42)}}, "192.0.2.10:80"},
		{"ip_option_flood", map[string]any{"ipv4": map[string]any{"option_length": float64(0)}}, "192.0.2.10:80"},
		{"ip_option_flood", map[string]any{"ipv4": map[string]any{"source": "2001:db8::1"}}, "192.0.2.10:80"},
		{"land_attack", map[string]any{"land": map[string]any{"port": float64(70000)}}, "192.0.2.10:80"},
		{"land_attack", map[string]any{"land": map[string]any{"window": float64(0)}}, "192.0.2.10:80"},
		{"land_attack", map[string]any{}, "2001:db8::1:80"},
	}
	for i := range bad {
		c := bad[i]
		req := JobRequest{Target: c.target, Method: c.method, Options: c.opts}
		if err := ValidateAdvancedRawRequest(&req, c.method); err == nil {
			t.Fatalf("invalid advanced raw case %d accepted", i)
		}
	}
	for _, id := range []string{"tcp_synack_flood", "tcp_persist_flood", "ip_option_flood", "land_attack"} {
		sp, ok := LookupSpec(id)
		if !ok || sp.Category != "transport" || sp.Unit != "packets" {
			t.Fatalf("bad spec %s: %+v", id, sp)
		}
		if id == "land_attack" {
			if !containsStr(sp.Requires, "source_spoof") {
				t.Fatal("land_attack must require source_spoof")
			}
		}
	}
}

func containsStr(list []string, want string) bool {
	for _, x := range list {
		if x == want {
			return true
		}
	}
	return false
}
