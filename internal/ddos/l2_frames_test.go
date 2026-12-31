package ddos

import (
	"bytes"
	"encoding/binary"
	"net"
	"strings"
	"testing"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"
)

func testMAC(t *testing.T, s string) net.HardwareAddr {
	t.Helper()
	m, err := net.ParseMAC(s)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestARPFrames(t *testing.T) {
	src := testMAC(t, "02:00:00:00:00:11")
	broadcast := testMAC(t, "ff:ff:ff:ff:ff:ff")
	frame, err := buildARPFrame(src, broadcast, nil, net.ParseIP("192.0.2.10"), net.ParseIP("198.51.100.20"), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(frame) != 60 || !bytes.Equal(frame[0:6], broadcast) || !bytes.Equal(frame[6:12], src) || binary.BigEndian.Uint16(frame[12:14]) != 0x0806 {
		t.Fatalf("bad Ethernet/ARP header: %x", frame)
	}
	a := frame[14:]
	if binary.BigEndian.Uint16(a[0:2]) != 1 || binary.BigEndian.Uint16(a[2:4]) != 0x0800 || a[4] != 6 || a[5] != 4 || binary.BigEndian.Uint16(a[6:8]) != 1 {
		t.Fatalf("bad ARP fixed fields: %x", a[:8])
	}
	if !bytes.Equal(a[8:14], src) || !bytes.Equal(a[14:18], []byte{192, 0, 2, 10}) || !bytes.Equal(a[18:24], make([]byte, 6)) || !bytes.Equal(a[24:28], []byte{198, 51, 100, 20}) {
		t.Fatalf("bad ARP addresses: %x", a[8:28])
	}
	dst := testMAC(t, "02:00:00:00:00:22")
	frame, err = buildARPFrame(src, dst, dst, net.ParseIP("192.0.2.10"), net.ParseIP("198.51.100.20"), 2)
	if err != nil || binary.BigEndian.Uint16(frame[14+6:14+8]) != 2 || !bytes.Equal(frame[14+18:14+24], dst) {
		t.Fatalf("bad ARP reply: %x err=%v", frame, err)
	}
	if _, err := buildARPFrame(src, broadcast, nil, net.ParseIP("::1"), net.ParseIP("198.51.100.20"), 1); err == nil {
		t.Fatal("IPv6 ARP accepted")
	}
}

func TestDHCPDiscoverFrame(t *testing.T) {
	mac := testMAC(t, "02:00:00:00:00:33")
	frame, err := buildDHCPDiscoverFrame(mac, 0x12345678)
	if err != nil {
		t.Fatal(err)
	}
	if len(frame) != 14+20+8+300 || !bytes.Equal(frame[0:6], []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}) || !bytes.Equal(frame[6:12], mac) || binary.BigEndian.Uint16(frame[12:14]) != 0x0800 {
		t.Fatalf("bad DHCP Ethernet header len=%d", len(frame))
	}
	packet := gopacket.NewPacket(frame, layers.LayerTypeEthernet, gopacket.Default)
	ip, _ := packet.Layer(layers.LayerTypeIPv4).(*layers.IPv4)
	udp, _ := packet.Layer(layers.LayerTypeUDP).(*layers.UDP)
	if ip == nil || udp == nil || !ip.SrcIP.Equal(net.IPv4zero) || !ip.DstIP.Equal(net.IPv4bcast) || ip.Protocol != layers.IPProtocolUDP {
		t.Fatalf("bad DHCP IPv4 layer: %+v", ip)
	}
	if udp.SrcPort != 68 || udp.DstPort != 67 {
		t.Fatalf("bad DHCP ports: %+v", udp)
	}
	dhcp := frame[14+20+8:]
	if dhcp[0] != 1 || dhcp[1] != 1 || dhcp[2] != 6 || binary.BigEndian.Uint32(dhcp[4:8]) != 0x12345678 || binary.BigEndian.Uint16(dhcp[10:12]) != 0x8000 {
		t.Fatalf("bad DHCP BOOTP header: %x", dhcp[:12])
	}
	if !bytes.Equal(dhcp[28:34], mac) || !bytes.Equal(dhcp[236:240], []byte{0x63, 0x82, 0x53, 0x63}) {
		t.Fatalf("bad DHCP chaddr/magic: %x", dhcp[:44])
	}
	opts := dhcp[240:]
	if opts[0] != 53 || opts[1] != 1 || opts[2] != 1 || opts[3] != 61 || opts[4] != 7 || opts[5] != 1 || !bytes.Equal(opts[6:12], mac) {
		t.Fatalf("bad DHCP options: %x", opts[:20])
	}
	if !bytes.Contains(opts, []byte{55, 3, 1, 3, 6}) || !bytes.Contains(opts, []byte{255}) {
		t.Fatalf("DHCP option list incomplete: %x", opts)
	}
}

func TestSTPConfigurationBPDU(t *testing.T) {
	src := testMAC(t, "02:00:00:00:00:44")
	root := testMAC(t, "02:00:00:00:00:55")
	frame, err := buildSTPFrame(src, root, 4096, 8192)
	if err != nil {
		t.Fatal(err)
	}
	if len(frame) != 60 || !bytes.Equal(frame[0:6], []byte{0x01, 0x80, 0xc2, 0x00, 0x00, 0x00}) || !bytes.Equal(frame[6:12], src) {
		t.Fatalf("bad STP Ethernet header: %x", frame[:14])
	}
	if binary.BigEndian.Uint16(frame[12:14]) != 38 || !bytes.Equal(frame[14:17], []byte{0x42, 0x42, 0x03}) {
		t.Fatalf("bad STP LLC/length: %x", frame[12:17])
	}
	b := frame[17:]
	if b[2] != 0 || b[3] != 0 || b[4] != 0 {
		t.Fatalf("bad BPDU protocol/version/type: %x", b[:5])
	}
	if binary.BigEndian.Uint16(b[5:7]) != 4096 || !bytes.Equal(b[7:13], root) || binary.BigEndian.Uint32(b[13:17]) != 0 {
		t.Fatalf("bad root identifier: %x", b[5:17])
	}
	if binary.BigEndian.Uint16(b[17:19]) != 8192 || !bytes.Equal(b[19:25], src) || binary.BigEndian.Uint16(b[25:27]) != 0x8001 {
		t.Fatalf("bad bridge identifier/port: %x", b[17:27])
	}
	if binary.BigEndian.Uint16(b[29:31]) != 20*256 || binary.BigEndian.Uint16(b[31:33]) != 2*256 || binary.BigEndian.Uint16(b[33:35]) != 15*256 {
		t.Fatalf("bad STP timers: %x", b[29:35])
	}
	if _, err := buildSTPFrame(src, root, 1234, 4096); err == nil {
		t.Fatal("non-multiple STP priority accepted")
	}
}

func TestLLDPFrameTLVs(t *testing.T) {
	src := testMAC(t, "02:00:00:00:00:66")
	frame, err := buildLLDPFrame(src, "", "eth-test", "RainCough-Unit", 120)
	if err != nil {
		t.Fatal(err)
	}
	if len(frame) != 60 || !bytes.Equal(frame[0:6], []byte{0x01, 0x80, 0xc2, 0x00, 0x00, 0x0e}) || binary.BigEndian.Uint16(frame[12:14]) != 0x88cc {
		t.Fatalf("bad LLDP Ethernet header: %x", frame[:14])
	}
	body := frame[14:]
	readTLV := func() (int, []byte) {
		h := binary.BigEndian.Uint16(body[0:2])
		n := int(h & 0x1ff)
		v := body[2 : 2+n]
		body = body[2+n:]
		return int(h >> 9), v
	}
	typ, v := readTLV()
	if typ != 1 || !bytes.Equal(v, append([]byte{4}, src...)) {
		t.Fatalf("bad chassis TLV type=%d %x", typ, v)
	}
	typ, v = readTLV()
	if typ != 2 || !bytes.Equal(v, append([]byte{5}, []byte("eth-test")...)) {
		t.Fatalf("bad port TLV type=%d %x", typ, v)
	}
	typ, v = readTLV()
	if typ != 3 || binary.BigEndian.Uint16(v) != 120 {
		t.Fatalf("bad TTL TLV type=%d %x", typ, v)
	}
	typ, v = readTLV()
	if typ != 5 || string(v) != "RainCough-Unit" {
		t.Fatalf("bad system name TLV type=%d %q", typ, v)
	}
	typ, v = readTLV()
	if typ != 0 || len(v) != 0 {
		t.Fatalf("missing end TLV: type=%d len=%d", typ, len(v))
	}
	// A caller-provided textual chassis ID uses the locally assigned subtype.
	frame, err = buildLLDPFrame(src, "device-42", "p1", "", 30)
	if err != nil || frame[14+2] != 7 || !bytes.Contains(frame[14:], []byte("device-42")) || !bytes.Contains(frame[14:], []byte("p1")) {
		t.Fatalf("bad textual chassis/fallback port: %x err=%v", frame, err)
	}
}

func TestCDPFrameLLCSNAPAndTLVs(t *testing.T) {
	src := testMAC(t, "02:00:00:00:00:77")
	frame, err := buildCDPFrame(src, "Switch-Node", "GigabitEthernet1/0/9", "RainCough CDP 1.0", "Linux", 180, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(frame) <= 60 || !bytes.Equal(frame[0:6], []byte{0x01, 0x00, 0x0c, 0xcc, 0xcc, 0xcc}) || !bytes.Equal(frame[6:12], src) {
		t.Fatalf("bad CDP Ethernet header: %x", frame[:14])
	}
	payloadLen := len(frame) - 14
	if int(binary.BigEndian.Uint16(frame[12:14])) != payloadLen {
		t.Fatalf("CDP 802.3 length=%d payload=%d", binary.BigEndian.Uint16(frame[12:14]), payloadLen)
	}
	if !bytes.Equal(frame[14:17], []byte{0xaa, 0xaa, 0x03}) || !bytes.Equal(frame[17:22], []byte{0x00, 0x00, 0x0c, 0x20, 0x00}) {
		t.Fatalf("bad CDP LLC/SNAP: %x", frame[14:22])
	}
	cdp := frame[22:]
	if cdp[0] != 2 || cdp[1] != 180 {
		t.Fatalf("bad CDP version/TTL: %x", cdp[:4])
	}
	if checksum(cdp) != 0 {
		t.Fatalf("invalid CDP checksum: %x", cdp[:4])
	}
	tlvs := map[uint16][]byte{}
	for off := 4; off < len(cdp); {
		if off+4 > len(cdp) {
			t.Fatalf("truncated CDP TLV header at %d", off)
		}
		typ, length := binary.BigEndian.Uint16(cdp[off:off+2]), int(binary.BigEndian.Uint16(cdp[off+2:off+4]))
		if length < 4 || off+length > len(cdp) {
			t.Fatalf("bad CDP TLV type=%d length=%d at %d", typ, length, off)
		}
		tlvs[typ] = cdp[off+4 : off+length]
		off += length
	}
	if string(tlvs[0x0001]) != "Switch-Node" || string(tlvs[0x0003]) != "GigabitEthernet1/0/9" || string(tlvs[0x0005]) != "RainCough CDP 1.0" || string(tlvs[0x0006]) != "Linux" {
		t.Fatalf("bad CDP string TLVs: %+v", tlvs)
	}
	if len(tlvs[0x0004]) != 4 || binary.BigEndian.Uint32(tlvs[0x0004]) != 8 {
		t.Fatalf("bad CDP capabilities TLV: %x", tlvs[0x0004])
	}
	if _, err := buildCDPFrame(src, "", "p1", "v", "p", 180, 0); err == nil {
		t.Fatal("empty CDP device ID accepted")
	}
	if _, err := buildCDPFrame(src, "d", "p1", "v", "p", 0, 0); err == nil {
		t.Fatal("zero CDP TTL accepted")
	}
}

func TestARPCachePoisonValidation(t *testing.T) {
	valid := JobRequest{Target: "192.0.2.50:9", Options: map[string]any{
		"l2":  map[string]any{"interface": "eth0", "dst_mac": "02:00:00:00:00:50"},
		"arp": map[string]any{"gateway_ip": "192.0.2.1", "spoof_mac": "02:00:00:00:00:99"},
	}}
	if err := ValidateL2Request(&valid, "arp_cache_poison"); err != nil {
		t.Fatal(err)
	}
	// victim_ip overrides the target host when supplied.
	valid.Options["arp"].(map[string]any)["victim_ip"] = "192.0.2.60"
	if err := ValidateL2Request(&valid, "arp_cache_poison"); err != nil {
		t.Fatal(err)
	}
	makeReq := func(mut func(map[string]any, map[string]any)) JobRequest {
		l2 := map[string]any{"interface": "eth0", "dst_mac": "02:00:00:00:00:50"}
		arp := map[string]any{"gateway_ip": "192.0.2.1", "spoof_mac": "02:00:00:00:00:99"}
		mut(l2, arp)
		return JobRequest{Target: "192.0.2.50:9", Options: map[string]any{"l2": l2, "arp": arp}}
	}
	bad := []JobRequest{
		makeReq(func(l2, arp map[string]any) { delete(arp, "gateway_ip") }),
		makeReq(func(l2, arp map[string]any) { arp["gateway_ip"] = "192.0.2.50" }),
		makeReq(func(l2, arp map[string]any) { arp["victim_ip"] = "not-a-host" }),
		makeReq(func(l2, arp map[string]any) { arp["victim_ip"] = "192.0.2.1" }),
		makeReq(func(l2, arp map[string]any) { delete(l2, "dst_mac") }),
		makeReq(func(l2, arp map[string]any) { arp["spoof_mac"] = "bad-mac" }),
		makeReq(func(l2, arp map[string]any) { l2["dst_mac"] = "bad-mac" }),
	}
	for i := range bad {
		if err := ValidateL2Request(&bad[i], "arp_cache_poison"); err == nil {
			t.Fatalf("invalid ARP poison request %d accepted", i)
		}
	}
}

func TestCDPValidation(t *testing.T) {
	valid := JobRequest{Target: "192.0.2.50:9", Options: map[string]any{"l2": map[string]any{"interface": "eth0", "src_mac": "02:00:00:00:00:77"}, "cdp": map[string]any{"ttl": float64(60), "capabilities": float64(16), "device_id": "test-switch"}}}
	if err := ValidateL2Request(&valid, "cdp_flood"); err != nil {
		t.Fatal(err)
	}
	for name, cdp := range map[string]map[string]any{
		"ttl0":        {"ttl": float64(0)},
		"ttl256":      {"ttl": float64(256)},
		"negativeCap": {"capabilities": float64(-1)},
		"largeCap":    {"capabilities": float64(4294967296)},
		"longDevice":  {"device_id": strings.Repeat("x", 256)},
	} {
		req := JobRequest{Target: "192.0.2.50:9", Options: map[string]any{"l2": map[string]any{"interface": "eth0"}, "cdp": cdp}}
		if err := ValidateL2Request(&req, "cdp_flood"); err == nil {
			t.Fatalf("invalid CDP %s accepted", name)
		}
	}
}

func TestL2RequestValidationAndCapabilities(t *testing.T) {
	valid := JobRequest{Target: "198.51.100.20:9", Options: map[string]any{"l2": map[string]any{"interface": "eth0", "src_mac": "02:00:00:00:00:11"}}}
	if err := ValidateL2Request(&valid, "arp_flood"); err != nil {
		t.Fatal(err)
	}
	invalid := []JobRequest{
		{Target: "198.51.100.20:9", Options: map[string]any{}},
		{Target: "198.51.100.20:9", Options: map[string]any{"l2": map[string]any{"interface": "bad/if"}}},
		{Target: "198.51.100.20:9", Options: map[string]any{"l2": map[string]any{"interface": "eth0", "src_mac": "zz:00:00:00:00:01"}}},
		{Target: "[2001:db8::1]:9", Options: map[string]any{"l2": map[string]any{"interface": "eth0"}}},
		{Target: "198.51.100.20:9", Options: map[string]any{"l2": map[string]any{"interface": "eth0"}, "stp": map[string]any{"root_priority": float64(123)}}},
	}
	for i := range invalid {
		method := "arp_flood"
		if i == 4 {
			method = "stp_bpdu_flood"
		}
		if err := ValidateL2Request(&invalid[i], method); err == nil {
			t.Fatalf("invalid L2 request %d accepted", i)
		}
	}
	for _, id := range []string{"arp_flood", "arp_cache_poison", "dhcp_starvation", "stp_bpdu_flood", "lldp_flood", "cdp_flood", "vrrp_hsrp_flood", "ospf_hello_flood"} {
		sp, ok := LookupSpec(id)
		if !ok || sp.Category != "l2" || sp.TargetKind != "host_port" || sp.Unit != "packets" {
			t.Fatalf("bad L2 spec %s: %+v", id, sp)
		}
		if methodAvailable(sp, DDoSCaps{RawSocket: true}) {
			t.Fatalf("%s available without l2_access", id)
		}
		if !methodAvailable(sp, DDoSCaps{RawSocket: true, L2Access: true}) {
			t.Fatalf("%s unavailable with raw+L2", id)
		}
	}
	for i := 0; i < 8; i++ {
		m := randomMAC()
		if len(m) != 6 || m[0]&1 != 0 || m[0]&2 == 0 {
			t.Fatalf("bad random locally administered MAC: %v", m)
		}
	}
}
