package ddos

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
)

func ipv4FragTestJob(method string, options map[string]any) *job {
	return &job{req: JobRequest{Target: "192.0.2.10:5000", Method: method, Options: options}}
}

func TestIPv4UDPFragmentSetReassembly(t *testing.T) {
	src, dst := net.ParseIP("192.0.2.20"), net.ParseIP("192.0.2.10")
	id := uint16(0x1234)
	total := 192
	data := bytes.Repeat([]byte{'x'}, total-8)
	full, err := buildIPv4UDPPacket(src, dst, 40000, 5000, data, id)
	if err != nil {
		t.Fatal(err)
	}
	frames, err := buildIPv4FragmentSet(src, dst, 60, 17, id, full[20:], 64)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 3 {
		t.Fatalf("fragments=%d want3", len(frames))
	}
	var assembled []byte
	for i, frame := range frames {
		if len(frame) != 84 || frame[0] != 0x45 || binary.BigEndian.Uint16(frame[2:4]) != 84 || binary.BigEndian.Uint16(frame[4:6]) != id || frame[8] != 60 || frame[9] != 17 {
			t.Fatalf("bad fragment %d IPv4 header: %x", i, frame[:20])
		}
		if !bytes.Equal(frame[12:16], src.To4()) || !bytes.Equal(frame[16:20], dst.To4()) || checksum(frame[:20]) != 0 {
			t.Fatalf("bad fragment %d addresses/checksum", i)
		}
		field := binary.BigEndian.Uint16(frame[6:8])
		if int(field&0x1fff) != i*8 {
			t.Fatalf("fragment %d offset units=%d want=%d", i, field&0x1fff, i*8)
		}
		wantMF := i < 2
		if (field&0x2000 != 0) != wantMF {
			t.Fatalf("fragment %d MF mismatch field=%04x", i, field)
		}
		assembled = append(assembled, frame[20:]...)
	}
	if !bytes.Equal(assembled, full[20:]) {
		t.Fatal("reassembled UDP payload differs")
	}
	if binary.BigEndian.Uint16(assembled[0:2]) != 40000 || binary.BigEndian.Uint16(assembled[2:4]) != 5000 || binary.BigEndian.Uint16(assembled[4:6]) != 192 {
		t.Fatalf("bad reassembled UDP header: %x", assembled[:8])
	}
	if !bytes.Equal(assembled[8:], data) {
		t.Fatal("bad reassembled UDP data")
	}
	// Atomic fragment (one full-size chunk) must carry offset 0 with MF=0.
	one, err := buildIPv4FragmentSet(src, dst, 60, 17, id, assembled[:64], 64)
	if err != nil || len(one) != 1 || binary.BigEndian.Uint16(one[0][6:8]) != 0 {
		t.Fatalf("bad atomic IPv4 fragment: %v %x", err, one)
	}
}

func TestIPv4OverlappingTCPFragments(t *testing.T) {
	src, dst := net.ParseIP("192.0.2.20"), net.ParseIP("192.0.2.10")
	id := uint16(0x2222)
	seg, err := buildIPv4TCPSegment(src, dst, 12345, 443, 232)
	if err != nil {
		t.Fatal(err)
	}
	if len(seg) != 232 || binary.BigEndian.Uint16(seg[0:2]) != 12345 || binary.BigEndian.Uint16(seg[2:4]) != 443 || seg[12] != 0x50 || seg[13] != 0x02 || binary.BigEndian.Uint16(seg[14:16]) != 64240 {
		t.Fatalf("bad TCP base segment: %x", seg[:20])
	}
	zeroSum := append([]byte(nil), seg...)
	zeroSum[16], zeroSum[17] = 0, 0
	if binary.BigEndian.Uint16(seg[16:18]) != tcpChecksum(src, dst, zeroSum) {
		t.Fatal("bad TCP base checksum")
	}
	frames, err := buildIPv4OverlappingFragments(src, dst, 50, 6, id, seg, 64, 8, 4)
	if err != nil {
		t.Fatal(err)
	}
	wantFields := []uint16{0x2000, 0x2007, 0x200e, 0x0015}
	if len(frames) != len(wantFields) {
		t.Fatalf("overlap fragments=%d", len(frames))
	}
	reassembled := make([]byte, len(seg))
	written := make([]bool, len(seg))
	for i, frame := range frames {
		if len(frame) != 84 || frame[9] != 6 || binary.BigEndian.Uint16(frame[4:6]) != id || binary.BigEndian.Uint16(frame[6:8]) != wantFields[i] {
			t.Fatalf("bad overlap fragment %d header: %x", i, frame[:20])
		}
		field := binary.BigEndian.Uint16(frame[6:8])
		off := int(field&0x1fff) * 8
		payload := frame[20:]
		copy(reassembled[off:], payload)
		for j := range payload {
			written[off+j] = true
		}
	}
	for i, ok := range written {
		if !ok {
			t.Fatalf("byte %d never covered by fragments", i)
		}
	}
	if !bytes.Equal(reassembled, seg) {
		t.Fatal("overlap reassembly differs from TCP segment")
	}
	// Overlap means total unique bytes are smaller than the sum of fragment payloads.
	if unique := len(reassembled); unique >= 4*64 {
		t.Fatalf("no effective overlap: unique=%d", unique)
	}
	if _, err := buildIPv4OverlappingFragments(src, dst, 64, 6, id, seg, 64, 0, 4); err == nil {
		t.Fatal("zero overlap accepted")
	}
	if _, err := buildIPv4OverlappingFragments(src, dst, 64, 6, id, seg[:100], 64, 8, 4); err == nil {
		t.Fatal("mismatched overlap payload accepted")
	}
}

func TestIPv4ICMPFragmentPayload(t *testing.T) {
	src, dst := net.ParseIP("192.0.2.20"), net.ParseIP("192.0.2.10")
	icmp := make([]byte, 192)
	icmp[0] = 8
	copy(icmp[4:8], []byte{0x12, 0x34, 0x00, 0x01})
	for i := 8; i < len(icmp); i++ {
		icmp[i] = 'x'
	}
	binary.BigEndian.PutUint16(icmp[2:4], checksum(icmp))
	if checksum(icmp) != 0 {
		t.Fatal("bad ICMP base checksum")
	}
	frames, err := buildIPv4FragmentSet(src, dst, 44, 1, 0x3333, icmp, 64)
	if err != nil {
		t.Fatal(err)
	}
	var joined []byte
	for i, frame := range frames {
		if frame[9] != 1 || frame[8] != 44 || binary.BigEndian.Uint16(frame[4:6]) != 0x3333 {
			t.Fatalf("bad ICMP fragment %d header", i)
		}
		joined = append(joined, frame[20:]...)
	}
	if !bytes.Equal(joined, icmp) || checksum(joined) != 0 || joined[0] != 8 {
		t.Fatal("ICMP fragments did not reassemble to valid Echo Request")
	}
}

func TestIPv4FragmentValidationAndSpecs(t *testing.T) {
	valid := []struct {
		method string
		opts   map[string]any
	}{
		{"ip_fragment_flood", map[string]any{"ipv4": map[string]any{"fragment_size": float64(64), "fragment_count": float64(3), "ttl": float64(60), "source": "192.0.2.20"}}},
		{"tcp_frag_overlap", map[string]any{"ipv4": map[string]any{"fragment_size": float64(64), "overlap_bytes": float64(8), "fragment_count": float64(4), "source": "192.0.2.20"}}},
		{"icmp_fragment", map[string]any{"ipv4": map[string]any{"fragment_size": float64(64), "fragment_count": float64(3), "source": "192.0.2.20"}}},
	}
	for _, c := range valid {
		req := JobRequest{Target: "192.0.2.10:5000", Method: c.method, Options: c.opts}
		if err := ValidateIPv4FragmentRequest(&req, c.method); err != nil {
			t.Fatalf("valid %s rejected: %v", c.method, err)
		}
	}
	type badCase struct {
		method string
		opts   map[string]any
		target string
	}
	bad := []badCase{
		{"ip_fragment_flood", map[string]any{"ipv4": map[string]any{"fragment_size": float64(1001)}}, "192.0.2.10:9"},
		{"ip_fragment_flood", map[string]any{"ipv4": map[string]any{"fragment_size": float64(1482)}}, "192.0.2.10:9"},
		{"ip_fragment_flood", map[string]any{"ipv4": map[string]any{"fragment_count": float64(0)}}, "192.0.2.10:9"},
		{"ip_fragment_flood", map[string]any{"ipv4": map[string]any{"fragment_size": float64(1280), "fragment_count": float64(64)}}, "192.0.2.10:9"},
		{"ip_fragment_flood", map[string]any{"ipv4": map[string]any{"ttl": float64(0)}}, "192.0.2.10:9"},
		{"ip_fragment_flood", map[string]any{"ipv4": map[string]any{"source": "2001:db8::1"}}, "192.0.2.10:9"},
		{"tcp_frag_overlap", map[string]any{"ipv4": map[string]any{"overlap_bytes": float64(0)}}, "192.0.2.10:9"},
		{"tcp_frag_overlap", map[string]any{"ipv4": map[string]any{"overlap_bytes": float64(64)}}, "192.0.2.10:9"},
		{"tcp_frag_overlap", map[string]any{"ipv4": map[string]any{"overlap_bytes": float64(4)}}, "192.0.2.10:9"},
		{"tcp_frag_overlap", map[string]any{"ipv4": map[string]any{"fragment_size": float64(8)}}, "192.0.2.10:9"},
		{"tcp_frag_overlap", map[string]any{"ipv4": map[string]any{"fragment_count": float64(1)}}, "192.0.2.10:9"},
		{"tcp_frag_overlap", map[string]any{"ipv4": map[string]any{"fragment_size": float64(1480), "overlap_bytes": float64(8), "fragment_count": float64(64)}}, "192.0.2.10:9"},
		{"icmp_fragment", map[string]any{"ipv4": map[string]any{"fragment_size": float64(1001)}}, "192.0.2.10:9"},
		{"icmp_fragment", map[string]any{"ipv4": map[string]any{"fragment_count": float64(65)}}, "192.0.2.10:9"},
		{"icmp_fragment", map[string]any{"ipv4": map[string]any{}}, "2001:db8::1:9"},
		{"icmp_fragment", map[string]any{"ipv4": map[string]any{}}, "[2001:db8::1]:9"},
	}
	for i := range bad {
		c := bad[i]
		req := JobRequest{Target: c.target, Method: c.method, Options: c.opts}
		if err := ValidateIPv4FragmentRequest(&req, c.method); err == nil {
			t.Fatalf("invalid IPv4 fragment case %d accepted: %+v", i, c)
		}
	}
	for _, id := range []string{"ip_fragment_flood", "tcp_frag_overlap", "icmp_fragment"} {
		sp, ok := LookupSpec(id)
		if !ok || sp.Category != "transport" || sp.TargetKind != "host_port" || sp.Unit != "packets" {
			t.Fatalf("bad spec %s: %+v", id, sp)
		}
		if len(sp.Requires) != 2 || sp.Requires[0] != "raw_socket" || sp.Requires[1] != "raw_hdrincl" {
			t.Fatalf("bad requires for %s: %v", id, sp.Requires)
		}
		if methodAvailable(sp, DDoSCaps{RawSocket: true}) != fullRawPacketSupported() {
			t.Fatalf("capability gate mismatch for %s on this platform", id)
		}
	}
}
