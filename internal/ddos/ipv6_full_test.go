package ddos

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
)

func ipv6TestJob(method string, options map[string]any) *job {
	return &job{req: JobRequest{Target: "[2001:db8::1]:443", Method: method, Options: options}}
}

func TestIPv6FragmentSetEncodingAndReassembly(t *testing.T) {
	src := net.ParseIP("2001:db8::2")
	dst := net.ParseIP("2001:db8::1")
	j := ipv6TestJob("ipv6_fragment_flood", map[string]any{"ipv6": map[string]any{
		"fragment_size": float64(64), "fragment_count": float64(3), "hop_limit": float64(55), "source": "2001:db8::2",
	}})
	cfg, err := parseIPv6FullConfig(j)
	if err != nil {
		t.Fatal(err)
	}
	frames, id, err := buildIPv6FragmentSet(src, dst, 40000, 443, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(frames) != 3 || id == 0 {
		t.Fatalf("frames=%d id=%08x", len(frames), id)
	}
	var reassembled []byte
	for i, frame := range frames {
		if len(frame) != 40+8+64 {
			t.Fatalf("frame %d len=%d", i, len(frame))
		}
		if frame[0]>>4 != 6 || frame[6] != 44 || frame[7] != 55 || binary.BigEndian.Uint16(frame[4:6]) != 72 {
			t.Fatalf("bad fragment %d IPv6 header: %x", i, frame[:8])
		}
		if !bytes.Equal(frame[8:24], src.To16()) || !bytes.Equal(frame[24:40], dst.To16()) {
			t.Fatalf("bad fragment %d addresses", i)
		}
		fh := frame[40:48]
		if fh[0] != 17 || fh[1] != 0 || binary.BigEndian.Uint32(fh[4:8]) != id {
			t.Fatalf("bad fragment %d header: %x", i, fh)
		}
		field := binary.BigEndian.Uint16(fh[2:4])
		wantOffset := i * 64 / 8
		if int(field>>3) != wantOffset {
			t.Fatalf("fragment %d offset units=%d want=%d", i, field>>3, wantOffset)
		}
		wantMore := i < 2
		if (field&1 != 0) != wantMore {
			t.Fatalf("fragment %d M flag mismatch field=%04x", i, field)
		}
		reassembled = append(reassembled, frame[48:]...)
	}
	if len(reassembled) != 192 {
		t.Fatalf("reassembled length=%d", len(reassembled))
	}
	if binary.BigEndian.Uint16(reassembled[0:2]) != 40000 || binary.BigEndian.Uint16(reassembled[2:4]) != 443 || binary.BigEndian.Uint16(reassembled[4:6]) != 192 {
		t.Fatalf("bad reassembled UDP header: %x", reassembled[:8])
	}
	if !bytes.Equal(reassembled[8:], bytes.Repeat([]byte{'x'}, 184)) {
		t.Fatal("reassembled UDP payload corrupted")
	}
	wantCS := binary.BigEndian.Uint16(reassembled[6:8])
	zero := append([]byte(nil), reassembled...)
	zero[6], zero[7] = 0, 0
	if got := ipv6UpperChecksum(src, dst, zero, ipv6NextUDP); got != wantCS {
		t.Fatalf("reassembled UDP checksum=%04x want=%04x", wantCS, got)
	}

	// A single-fragment (atomic) set carries offset 0 with M=0.
	cfg.fragCount = 1
	frames, _, err = buildIPv6FragmentSet(src, dst, 40000, 443, cfg)
	if err != nil || len(frames) != 1 {
		t.Fatalf("atomic fragment build: %v", err)
	}
	if field := binary.BigEndian.Uint16(frames[0][42:44]); field != 0 {
		t.Fatalf("atomic fragment offset/M field=%04x", field)
	}
}

func parseExtensionFrame(t *testing.T, frame []byte, want []byte, wantPayload int, src, dst net.IP) []byte {
	t.Helper()
	if frame[0]>>4 != 6 || frame[6] != want[0] || binary.BigEndian.Uint16(frame[4:6]) != uint16(len(frame)-40) {
		t.Fatalf("bad IPv6 base header: %x", frame[:8])
	}
	if !bytes.Equal(frame[8:24], src.To16()) || !bytes.Equal(frame[24:40], dst.To16()) {
		t.Fatal("bad IPv6 addresses")
	}
	off := 40
	for i, typ := range want {
		hdr := frame[off : off+8]
		if int(typ) == ipv6NextFragment {
			if hdr[0] != ipv6NextUDP || hdr[1] != 0 || binary.BigEndian.Uint16(hdr[2:4]) != 0 {
				t.Fatalf("bad atomic fragment header at %d: %x", i, hdr)
			}
		} else {
			next := byte(ipv6NextUDP)
			if i+1 < len(want) {
				next = want[i+1]
			}
			if hdr[0] != next || hdr[1] != 0 {
				t.Fatalf("bad extension header %d type=%d: %x", i, typ, hdr)
			}
			if int(typ) == ipv6NextRouting && (hdr[2] != 0 || hdr[3] != 0) {
				t.Fatalf("bad routing header fields: %x", hdr)
			}
		}
		off += 8
	}
	if len(frame)-off != wantPayload {
		t.Fatalf("final payload length=%d want=%d", len(frame)-off, wantPayload)
	}
	return frame[off:]
}

func TestIPv6ExtensionChainEncoding(t *testing.T) {
	src := net.ParseIP("2001:db8::2")
	dst := net.ParseIP("2001:db8::1")
	j := ipv6TestJob("ipv6_extension_header_flood", map[string]any{"ipv6": map[string]any{
		"header_count": float64(5), "header_types": []any{"hop", "destination", "routing", "destination", "destination"},
		"payload_size": float64(16), "hop_limit": float64(42), "source": "2001:db8::2",
	}})
	cfg, err := parseIPv6FullConfig(j)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(cfg.headers, []byte{0, 60, 43, 60, 60}) {
		t.Fatalf("headers=%v", cfg.headers)
	}
	frame, err := buildIPv6ExtensionChain(src, dst, 40000, 443, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(frame) != 40+5*8+8+16 || frame[7] != 42 {
		t.Fatalf("frame len=%d hop=%d", len(frame), frame[7])
	}
	udp := parseExtensionFrame(t, frame, cfg.headers, 24, src, dst)
	if binary.BigEndian.Uint16(udp[0:2]) != 40000 || binary.BigEndian.Uint16(udp[2:4]) != 443 || binary.BigEndian.Uint16(udp[4:6]) != 24 {
		t.Fatalf("bad UDP header after extension chain: %x", udp[:8])
	}
	if !bytes.Equal(udp[8:], bytes.Repeat([]byte{'x'}, 16)) {
		t.Fatal("bad UDP payload after extension chain")
	}
	wantCS := binary.BigEndian.Uint16(udp[6:8])
	zero := append([]byte(nil), udp...)
	zero[6], zero[7] = 0, 0
	if got := ipv6UpperChecksum(src, dst, zero, ipv6NextUDP); got != wantCS {
		t.Fatalf("extension-chain UDP checksum=%04x want=%04x", wantCS, got)
	}

	// Explicit final atomic fragment header sits between extensions and UDP.
	j = ipv6TestJob("ipv6_extension_header_flood", map[string]any{"ipv6": map[string]any{
		"header_count": float64(3), "header_types": []any{"hop", "destination", "fragment"},
		"payload_size": float64(8), "source": "2001:db8::2",
	}})
	cfg, err = parseIPv6FullConfig(j)
	if err != nil {
		t.Fatal(err)
	}
	frame, err = buildIPv6ExtensionChain(src, dst, 40000, 443, cfg)
	if err != nil || len(frame) != 40+3*8+8+8 {
		t.Fatalf("fragment-ext frame: %v len=%d", err, len(frame))
	}
	udp = parseExtensionFrame(t, frame, cfg.headers, 16, src, dst)
	if binary.BigEndian.Uint16(udp[4:6]) != 16 {
		t.Fatalf("bad UDP after atomic fragment: %x", udp[:8])
	}
}

func TestIPv6DefaultHeaderSequenceAndValidation(t *testing.T) {
	if seq, err := ipv6HeaderSequence(1, nil); err != nil || !bytes.Equal(seq, []byte{60}) {
		t.Fatalf("count=1 default: %v %v", seq, err)
	}
	if seq, err := ipv6HeaderSequence(4, nil); err != nil || !bytes.Equal(seq, []byte{0, 60, 60, 60}) {
		t.Fatalf("count=4 default: %v %v", seq, err)
	}
	if seq, err := ipv6HeaderSequence(4, []string{"destination", "routing"}); err != nil || !bytes.Equal(seq, []byte{60, 43, 60, 43}) {
		t.Fatalf("cyclic explicit types: %v %v", seq, err)
	}
	badSeq := []struct {
		n     int
		names []string
	}{
		{0, nil}, {65, nil}, {2, []string{"destination", "hop"}}, {2, []string{"fragment", "destination"}}, {2, []string{"destination", "ah"}},
	}
	for _, c := range badSeq {
		if _, err := ipv6HeaderSequence(c.n, c.names); err == nil {
			t.Fatalf("bad extension sequence accepted: %+v", c)
		}
	}
	validFrag := JobRequest{Target: "[2001:db8::1]:9", Method: "ipv6_fragment_flood", Options: map[string]any{"ipv6": map[string]any{"fragment_size": float64(1280), "fragment_count": float64(2)}}}
	if err := ValidateIPv6Request(&validFrag, validFrag.Method); err != nil {
		t.Fatal(err)
	}
	validExt := JobRequest{Target: "[2001:db8::1]:9", Method: "ipv6_extension_header_flood", Options: map[string]any{"ipv6": map[string]any{"header_count": float64(3), "payload_size": float64(0)}}}
	if err := ValidateIPv6Request(&validExt, validExt.Method); err != nil {
		t.Fatal(err)
	}
	bad := []JobRequest{
		{Target: "2001:db8::1:9", Method: "ipv6_fragment_flood"},
		{Target: "[192.0.2.1]:9", Method: "ipv6_fragment_flood"},
		{Target: "[2001:db8::1]:9", Method: "ipv6_fragment_flood", Options: map[string]any{"ipv6": map[string]any{"fragment_size": float64(1001)}}},
		{Target: "[2001:db8::1]:9", Method: "ipv6_fragment_flood", Options: map[string]any{"ipv6": map[string]any{"fragment_size": float64(1400), "fragment_count": float64(64)}}},
		{Target: "[2001:db8::1]:9", Method: "ipv6_fragment_flood", Options: map[string]any{"ipv6": map[string]any{"fragment_count": float64(65)}}},
		{Target: "[2001:db8::1]:9", Method: "ipv6_fragment_flood", Options: map[string]any{"ipv6": map[string]any{"hop_limit": float64(256)}}},
		{Target: "[2001:db8::1]:9", Method: "ipv6_fragment_flood", Options: map[string]any{"ipv6": map[string]any{"source": "192.0.2.1"}}},
		{Target: "[2001:db8::1]:9", Method: "ipv6_extension_header_flood", Options: map[string]any{"ipv6": map[string]any{"header_count": float64(2), "header_types": []any{"hop", "hop"}}}},
		{Target: "[2001:db8::1]:9", Method: "ipv6_extension_header_flood", Options: map[string]any{"ipv6": map[string]any{"header_count": float64(2), "header_types": []any{"fragment", "destination"}}}},
		{Target: "[2001:db8::1]:9", Method: "ipv6_extension_header_flood", Options: map[string]any{"ipv6": map[string]any{"payload_size": float64(1401)}}},
	}
	// The fragment_count=65 case must fail for its count rather than silently clamp.
	for i := range bad {
		if err := ValidateIPv6Request(&bad[i], bad[i].Method); err == nil {
			t.Fatalf("invalid IPv6 request %d accepted", i)
		}
	}
	// Source address is valid in the extension method, so test a malformed one separately.
	badSource := JobRequest{Target: "[2001:db8::1]:9", Method: "ipv6_extension_header_flood", Options: map[string]any{"ipv6": map[string]any{"source": "192.0.2.1"}}}
	if err := ValidateIPv6Request(&badSource, badSource.Method); err == nil {
		t.Fatal("IPv4 source accepted for full IPv6 method")
	}
}

func TestIPv6FullMethodCapabilities(t *testing.T) {
	for _, id := range []string{"ipv6_fragment_flood", "ipv6_extension_header_flood"} {
		sp, ok := LookupSpec(id)
		if !ok || sp.Category != "ipv6" || sp.TargetKind != "host_port" || sp.Unit != "packets" {
			t.Fatalf("bad spec %s: %+v", id, sp)
		}
		if methodAvailable(sp, DDoSCaps{IPv6Raw: true}) {
			t.Fatalf("%s advertised without full header capability", id)
		}
		if methodAvailable(sp, DDoSCaps{IPv6Raw: true, IPv6RawHdrincl: true}) != true {
			t.Fatalf("%s not advertised with full header capability", id)
		}
	}
}
