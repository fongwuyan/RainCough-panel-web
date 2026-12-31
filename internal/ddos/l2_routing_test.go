package ddos

import (
	"bytes"
	"encoding/binary"
	"net"
	"testing"
)

func TestVRRPv2FrameAndChecksum(t *testing.T) {
	srcIP := net.ParseIP("192.0.2.10")
	addrs := []net.IP{net.ParseIP("192.0.2.1"), net.ParseIP("192.0.2.2")}
	frame, err := buildVRRPFrame(vrrpVirtualMAC(7), srcIP, 7, 120, 1, addrs, "")
	if err != nil {
		t.Fatal(err)
	}
	vmac := []byte{0x00, 0x00, 0x5e, 0x00, 0x01, 0x07}
	if len(frame) != 60 || !bytes.Equal(frame[0:6], vmac) || !bytes.Equal(frame[6:12], vmac) || !bytes.Equal(frame[12:14], []byte{0x08, 0x00}) {
		t.Fatalf("bad VRRP Ethernet header: %x", frame[:14])
	}
	ip := frame[14:34]
	if ip[0] != 0x45 || ip[8] != 255 || ip[9] != 112 || !bytes.Equal(ip[12:16], srcIP.To4()) || !bytes.Equal(ip[16:20], []byte{224, 0, 0, 18}) || checksum(ip) != 0 {
		t.Fatalf("bad VRRP IPv4 header: %x", ip)
	}
	if binary.BigEndian.Uint16(ip[2:4]) != 44 {
		t.Fatalf("VRRP IPv4 total length=%d", binary.BigEndian.Uint16(ip[2:4]))
	}
	v := frame[34:58]
	// VRRPv2: version/type, vrid, priority, count, authtype(1), interval(1), checksum(2), addresses.
	if !bytes.Equal(v[:6], []byte{0x21, 7, 120, 2, 0, 1}) {
		t.Fatalf("bad VRRP header: %x", v[:6])
	}
	if checksum(v) != 0 {
		t.Fatalf("invalid VRRP checksum: %x", v[:8])
	}
	if got := binary.BigEndian.Uint16(v[6:8]); got != 0xe2f0 {
		t.Fatalf("VRRP checksum=%04x want e2f0 (Scapy golden)", got)
	}
	if !bytes.Equal(v[8:12], []byte{192, 0, 2, 1}) || !bytes.Equal(v[12:16], []byte{192, 0, 2, 2}) {
		t.Fatalf("bad VRRP address list: %x", v[8:])
	}
	if !bytes.Equal(v[16:24], make([]byte, 8)) {
		t.Fatalf("VRRPv2 auth-type-0 trailer must be 8 zero bytes: %x", v[16:24])
	}

	// Simple-text auth appends an 8-byte zero-padded password and sets type 1.
	frame, err = buildVRRPFrame(vrrpVirtualMAC(7), srcIP, 7, 120, 1, addrs[:1], "secret")
	if err != nil {
		t.Fatal(err)
	}
	ip = frame[14:34]
	v = frame[34 : 34+20]
	if v[4] != 1 || !bytes.Equal(v[12:20], []byte("secret\x00\x00")) || checksum(v) != 0 {
		t.Fatalf("bad VRRP simple-auth packet: %x", v)
	}
	if got := binary.BigEndian.Uint16(v[6:8]); got != 0x67a8 {
		t.Fatalf("VRRP simple-auth checksum=%04x want 67a8 (Scapy golden)", got)
	}

	if _, err := buildVRRPFrame(vrrpVirtualMAC(1), srcIP, 0, 100, 1, addrs, ""); err == nil {
		t.Fatal("VRID 0 accepted")
	}
	if _, err := buildVRRPFrame(vrrpVirtualMAC(1), srcIP, 1, 100, 1, nil, ""); err == nil {
		t.Fatal("empty VRRP address list accepted")
	}
	if _, err := buildVRRPFrame(vrrpVirtualMAC(1), srcIP, 1, 100, 0, addrs, ""); err == nil {
		t.Fatal("zero advertisement interval accepted")
	}
	if _, err := buildVRRPFrame(vrrpVirtualMAC(1), srcIP, 1, 100, 1, addrs, "123456789"); err == nil {
		t.Fatal("overlong VRRP auth accepted")
	}
	if _, err := buildVRRPFrame(vrrpVirtualMAC(1), srcIP, 1, 100, 1, []net.IP{net.ParseIP("2001:db8::1")}, ""); err == nil {
		t.Fatal("IPv6 VRRP address accepted")
	}
}

func TestHSRPv1Frame(t *testing.T) {
	ethSrc := testMAC(t, "02:00:00:00:00:44")
	srcIP := net.ParseIP("192.0.2.20")
	vip := net.ParseIP("192.0.2.1")
	frame, err := buildHSRPFrame(ethSrc, srcIP, vip, 5, 0, 16, 3, 10, 110, "cisco")
	if err != nil {
		t.Fatal(err)
	}
	if len(frame) != 62 || !bytes.Equal(frame[0:6], []byte{0x00, 0x00, 0x0c, 0x07, 0xac, 0x05}) || !bytes.Equal(frame[6:12], ethSrc) || !bytes.Equal(frame[12:14], []byte{0x08, 0x00}) {
		t.Fatalf("bad HSRP Ethernet header: %x", frame[:14])
	}
	ip := frame[14:34]
	if ip[8] != 1 || ip[9] != 17 || !bytes.Equal(ip[12:16], srcIP.To4()) || !bytes.Equal(ip[16:20], []byte{224, 0, 0, 2}) || checksum(ip) != 0 {
		t.Fatalf("bad HSRP IPv4 header: %x", ip)
	}
	udp := frame[34:42]
	if binary.BigEndian.Uint16(udp[0:2]) != 1985 || binary.BigEndian.Uint16(udp[2:4]) != 1985 || binary.BigEndian.Uint16(udp[4:6]) != 28 {
		t.Fatalf("bad HSRP UDP header: %x", udp)
	}
	wantHSRP := []byte{0x00, 0x00, 0x10, 0x03, 0x0a, 0x6e, 0x05, 0x00, 'c', 'i', 's', 'c', 'o', 0, 0, 0, 192, 0, 2, 1}
	if !bytes.Equal(frame[42:62], wantHSRP) {
		t.Fatalf("bad HSRP payload: %x", frame[42:62])
	}
	// UDP checksum with IPv4 pseudo header.
	pseudo := make([]byte, 12+28)
	copy(pseudo[0:4], ip[12:16])
	copy(pseudo[4:8], ip[16:20])
	pseudo[9] = 17
	binary.BigEndian.PutUint16(pseudo[10:12], 28)
	copy(pseudo[12:], frame[34:62])
	if checksum(pseudo) != 0 {
		t.Fatal("invalid HSRP UDP checksum")
	}
	if _, err := buildHSRPFrame(ethSrc, srcIP, vip, 0, 0, 16, 3, 10, 100, "cisco"); err == nil {
		t.Fatal("HSRP group 0 accepted")
	}
	if _, err := buildHSRPFrame(ethSrc, srcIP, vip, 1, 3, 16, 3, 10, 100, "cisco"); err == nil {
		t.Fatal("HSRP opcode 3 accepted")
	}
	if _, err := buildHSRPFrame(ethSrc, srcIP, vip, 1, 0, 3, 3, 10, 100, "cisco"); err == nil {
		t.Fatal("HSRP invalid state accepted")
	}
	if _, err := buildHSRPFrame(ethSrc, srcIP, vip, 1, 0, 16, 0, 10, 100, "cisco"); err == nil {
		t.Fatal("HSRP zero hello time accepted")
	}
	if _, err := buildHSRPFrame(ethSrc, srcIP, vip, 1, 0, 16, 3, 10, 100, "123456789"); err == nil {
		t.Fatal("overlong HSRP auth accepted")
	}
}

func TestOSPFv2HelloFrameAndChecksum(t *testing.T) {
	ethSrc := testMAC(t, "02:00:00:00:00:55")
	srcIP := net.ParseIP("192.0.2.30")
	routerID := net.ParseIP("1.1.1.1")
	areaID := net.ParseIP("0.0.0.1")
	mask := net.ParseIP("255.255.255.0")
	dr := net.ParseIP("192.0.2.1")
	bdr := net.ParseIP("192.0.2.2")
	neighbors := []net.IP{net.ParseIP("192.0.2.3"), net.ParseIP("192.0.2.4")}
	frame, err := buildOSPFHelloFrame(ethSrc, srcIP, routerID, areaID, mask, dr, bdr, 10, 40, 1, neighbors)
	if err != nil {
		t.Fatal(err)
	}
	if len(frame) != 86 || !bytes.Equal(frame[0:6], []byte{0x01, 0x00, 0x5e, 0x00, 0x00, 0x05}) || !bytes.Equal(frame[6:12], ethSrc) || !bytes.Equal(frame[12:14], []byte{0x08, 0x00}) {
		t.Fatalf("bad OSPF Ethernet header: len=%d %x", len(frame), frame[:14])
	}
	ip := frame[14:34]
	if ip[8] != 1 || ip[9] != 89 || !bytes.Equal(ip[12:16], srcIP.To4()) || !bytes.Equal(ip[16:20], []byte{224, 0, 0, 5}) || checksum(ip) != 0 {
		t.Fatalf("bad OSPF IPv4 header: %x", ip)
	}
	h := frame[34:86]
	if h[0] != 2 || h[1] != 1 || binary.BigEndian.Uint16(h[2:4]) != 52 || !bytes.Equal(h[4:8], routerID.To4()) || !bytes.Equal(h[8:12], areaID.To4()) {
		t.Fatalf("bad OSPF header: %x", h[:24])
	}
	if checksum(h) != 0 {
		t.Fatalf("invalid OSPF checksum: %x", h[12:14])
	}
	if !bytes.Equal(h[24:28], mask.To4()) || binary.BigEndian.Uint16(h[28:30]) != 10 || h[30] != 0x02 || h[31] != 1 || binary.BigEndian.Uint32(h[32:36]) != 40 {
		t.Fatalf("bad OSPF Hello fixed fields: %x", h[24:36])
	}
	if !bytes.Equal(h[36:40], dr.To4()) || !bytes.Equal(h[40:44], bdr.To4()) || !bytes.Equal(h[44:48], []byte{192, 0, 2, 3}) || !bytes.Equal(h[48:52], []byte{192, 0, 2, 4}) {
		t.Fatalf("bad OSPF DR/BDR/neighbors: %x", h[36:52])
	}
	if _, err := buildOSPFHelloFrame(ethSrc, srcIP, routerID, areaID, mask, dr, bdr, 0, 40, 1, nil); err == nil {
		t.Fatal("zero OSPF hello interval accepted")
	}
	if _, err := buildOSPFHelloFrame(ethSrc, srcIP, routerID, areaID, mask, dr, bdr, 10, 0, 1, nil); err == nil {
		t.Fatal("zero OSPF dead interval accepted")
	}
	tooMany := make([]net.IP, 65)
	for i := range tooMany {
		tooMany[i] = net.ParseIP("192.0.2.99")
	}
	if _, err := buildOSPFHelloFrame(ethSrc, srcIP, routerID, areaID, mask, dr, bdr, 10, 40, 1, tooMany); err == nil {
		t.Fatal("65 OSPF neighbors accepted")
	}
}

func TestRoutingControlRequestValidation(t *testing.T) {
	vrrp := JobRequest{Target: "192.0.2.50:9", Options: map[string]any{
		"l2":   map[string]any{"interface": "eth0"},
		"vrrp": map[string]any{"vrid": float64(7), "priority": float64(120), "interval": float64(1), "auth": "secret", "addrs": []any{"192.0.2.1", "192.0.2.2"}},
	}}
	if err := ValidateL2Request(&vrrp, "vrrp_hsrp_flood"); err != nil {
		t.Fatal(err)
	}
	hsrp := JobRequest{Target: "192.0.2.50:9", Options: map[string]any{
		"l2":        map[string]any{"interface": "eth0"},
		"vrrp_hsrp": map[string]any{"protocol": "hsrp"},
		"hsrp":      map[string]any{"group": float64(5), "virtual_ip": "192.0.2.1", "auth": "cisco"},
	}}
	if err := ValidateL2Request(&hsrp, "vrrp_hsrp_flood"); err != nil {
		t.Fatal(err)
	}
	ospf := JobRequest{Target: "192.0.2.50:9", Options: map[string]any{
		"l2":   map[string]any{"interface": "eth0"},
		"ospf": map[string]any{"router_id": "1.1.1.1", "area_id": "0.0.0.1", "network_mask": "255.255.255.0", "hello_interval": float64(10), "dead_interval": float64(40), "neighbors": []any{"192.0.2.3"}},
	}}
	if err := ValidateL2Request(&ospf, "ospf_hello_flood"); err != nil {
		t.Fatal(err)
	}
	makeVRRP := func(section string, key string, value any) JobRequest {
		r := JobRequest{Target: "192.0.2.50:9", Options: map[string]any{"l2": map[string]any{"interface": "eth0"}, "vrrp": map[string]any{}}}
		if section == "vrrp_hsrp" {
			r.Options["vrrp_hsrp"] = map[string]any{key: value}
		} else {
			r.Options[section].(map[string]any)[key] = value
		}
		return r
	}
	vrrpBad := []JobRequest{
		makeVRRP("vrrp_hsrp", "protocol", "bogus"),
		makeVRRP("vrrp", "vrid", float64(0)),
		makeVRRP("vrrp", "priority", float64(256)),
		makeVRRP("vrrp", "interval", float64(0)),
		makeVRRP("vrrp", "auth", "123456789"),
		makeVRRP("vrrp", "addrs", []any{"2001:db8::1"}),
		makeVRRP("vrrp", "source_ip", "not-ip"),
	}
	for i := range vrrpBad {
		if err := ValidateL2Request(&vrrpBad[i], "vrrp_hsrp_flood"); err == nil {
			t.Fatalf("invalid VRRP request %d accepted", i)
		}
	}
	hsrpBad := []JobRequest{
		{Target: "192.0.2.50:9", Options: map[string]any{"l2": map[string]any{"interface": "eth0"}, "vrrp_hsrp": map[string]any{"protocol": "hsrp"}, "hsrp": map[string]any{}}},
		{Target: "192.0.2.50:9", Options: map[string]any{"l2": map[string]any{"interface": "eth0"}, "vrrp_hsrp": map[string]any{"protocol": "hsrp"}, "hsrp": map[string]any{"virtual_ip": "192.0.2.1", "group": float64(0)}}},
		{Target: "192.0.2.50:9", Options: map[string]any{"l2": map[string]any{"interface": "eth0"}, "vrrp_hsrp": map[string]any{"protocol": "hsrp"}, "hsrp": map[string]any{"virtual_ip": "192.0.2.1", "state": float64(3)}}},
		{Target: "192.0.2.50:9", Options: map[string]any{"l2": map[string]any{"interface": "eth0"}, "vrrp_hsrp": map[string]any{"protocol": "hsrp"}, "hsrp": map[string]any{"virtual_ip": "192.0.2.1", "auth": "123456789"}}},
	}
	for i := range hsrpBad {
		if err := ValidateL2Request(&hsrpBad[i], "vrrp_hsrp_flood"); err == nil {
			t.Fatalf("invalid HSRP request %d accepted", i)
		}
	}
	ospfBad := []JobRequest{
		{Target: "192.0.2.50:9", Options: map[string]any{"l2": map[string]any{"interface": "eth0"}, "ospf": map[string]any{"network_mask": "not-a-mask"}}},
		{Target: "192.0.2.50:9", Options: map[string]any{"l2": map[string]any{"interface": "eth0"}, "ospf": map[string]any{"hello_interval": float64(0)}}},
		{Target: "192.0.2.50:9", Options: map[string]any{"l2": map[string]any{"interface": "eth0"}, "ospf": map[string]any{"dead_interval": float64(65536)}}},
		{Target: "192.0.2.50:9", Options: map[string]any{"l2": map[string]any{"interface": "eth0"}, "ospf": map[string]any{"router_priority": float64(256)}}},
		{Target: "192.0.2.50:9", Options: map[string]any{"l2": map[string]any{"interface": "eth0"}, "ospf": map[string]any{"neighbors": []any{"2001:db8::1"}}}},
	}
	for i := range ospfBad {
		if err := ValidateL2Request(&ospfBad[i], "ospf_hello_flood"); err == nil {
			t.Fatalf("invalid OSPF request %d accepted", i)
		}
	}
}
