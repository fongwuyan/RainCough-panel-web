package ddos

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestIKEv2SAInitStructure(t *testing.T) {
	msg, err := buildIKEv2SAInit(0x0102030405060708, "aes128-sha256")
	if err != nil {
		t.Fatal(err)
	}
	if len(msg) != 372 {
		t.Fatalf("IKEv2 SA_INIT len=%d want372", len(msg))
	}
	if binary.BigEndian.Uint64(msg[0:8]) != 0x0102030405060708 || !bytes.Equal(msg[8:16], make([]byte, 8)) {
		t.Fatalf("bad IKE SPI fields: %x", msg[:16])
	}
	if !bytes.Equal(msg[16:28], []byte{33, 0x20, 34, 0x08, 0, 0, 0, 0, 0, 0, 0x01, 0x74}) {
		t.Fatalf("bad IKEv2 header: %x", msg[16:28])
	}
	// SA generic header + proposal + three transforms (encryption, integrity,
	// PRF). Child SPI is random but all other transform bytes are deterministic.
	if !bytes.Equal(msg[28:32], []byte{34, 0, 0x00, 0x2c}) {
		t.Fatalf("bad SA payload header: %x", msg[28:32])
	}
	if !bytes.Equal(msg[32:40], []byte{0, 0, 0x00, 0x28, 1, 3, 4, 3}) {
		t.Fatalf("bad Proposal fixed fields: %x", msg[32:39])
	}
	wantEnc := []byte{3, 0, 0, 12, 1, 0, 0, 12, 0x80, 0x0e, 0, 128}
	wantIntegrity := []byte{3, 0, 0, 8, 3, 0, 0, 12}
	wantPRF := []byte{0, 0, 0, 8, 4, 0, 0, 5}
	if !bytes.Equal(msg[44:56], wantEnc) || !bytes.Equal(msg[56:64], wantIntegrity) || !bytes.Equal(msg[64:72], wantPRF) {
		t.Fatalf("bad transforms: enc=%x int=%x prf=%x", msg[44:56], msg[56:64], msg[64:72])
	}
	if !bytes.Equal(msg[72:80], []byte{40, 0, 0x01, 0x08, 0, 14, 0, 0}) {
		t.Fatalf("bad KE payload header: %x", msg[72:80])
	}
	if msg[80]&0x80 != 0 || (msg[80] == 0 && msg[81] == 0) {
		t.Fatalf("bad MODP public value leading bytes: %x", msg[80:84])
	}
	if !bytes.Equal(msg[336:340], []byte{0, 0, 0, 36}) {
		t.Fatalf("bad Nonce payload header: %x", msg[336:340])
	}
}

func TestIKEv2TransformVariants(t *testing.T) {
	msg, err := buildIKEv2SAInit(1, "aes256-sha256")
	if err != nil || len(msg) != 372 || !bytes.Equal(msg[44:56], []byte{3, 0, 0, 12, 1, 0, 0, 12, 0x80, 0x0e, 0x01, 0x00}) {
		t.Fatalf("bad AES-256 proposal: %v %x", err, msg[44:56])
	}
	msg, err = buildIKEv2SAInit(1, "chacha20poly1305")
	if err != nil || len(msg) != 360 {
		t.Fatalf("bad ChaCha proposal len=%d err=%v", len(msg), err)
	}
	if !bytes.Equal(msg[44:52], []byte{3, 0, 0, 8, 1, 0, 0, 28}) || !bytes.Equal(msg[52:60], []byte{0, 0, 0, 8, 4, 0, 0, 5}) {
		t.Fatalf("bad ChaCha transforms: %x", msg[44:60])
	}
}

func TestIPSecValidationAndSPIRange(t *testing.T) {
	lo, hi, err := parseSPIRange("0x100-0x1ff")
	if err != nil || lo != 0x100 || hi != 0x1ff {
		t.Fatalf("hex SPI range: %x %x %v", lo, hi, err)
	}
	lo, hi, err = parseSPIRange("")
	if err != nil || lo != 1 || hi != 65535 {
		t.Fatalf("default SPI range: %d %d %v", lo, hi, err)
	}
	for _, bad := range []string{"0-10", "10-1", "abc", "1-xyz", "1-2-3"} {
		if _, _, err := parseSPIRange(bad); err == nil {
			t.Fatalf("bad SPI range accepted: %s", bad)
		}
	}
	for _, bad := range []string{"aes128-cbc", "3des", "bogus"} {
		if _, err := buildIKEv2SAInit(1, bad); err == nil {
			t.Fatalf("bad transform accepted: %s", bad)
		}
	}
	req := JobRequest{Target: "192.0.2.10:500", Method: "ipsec_sa_exhaust", Options: map[string]any{"ipsec": map[string]any{"spi_range": "1-255", "transform": "aes128-sha256"}}}
	if err := ValidateIPSecRequest(&req, req.Method); err != nil {
		t.Fatal(err)
	}
	req.Options = map[string]any{"ipsec": map[string]any{"spi_range": "bad"}}
	if err := ValidateIPSecRequest(&req, req.Method); err == nil {
		t.Fatal("invalid ipsec request accepted")
	}
	sp, ok := LookupSpec("ipsec_sa_exhaust")
	if !ok || sp.Category != "protocol" || sp.Unit != "packets" {
		t.Fatalf("bad ipsec spec: %+v", sp)
	}
}
