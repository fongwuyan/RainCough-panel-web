package main

import (
	"bytes"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestBuildWOLPacket(t *testing.T) {
	wantMAC := []byte{0x14, 0xdd, 0xa9, 0x52, 0xc3, 0x95}
	for _, input := range []string{"14:dd:a9:52:c3:95", "14-DD-A9-52-C3-95", "14dd.a952.c395", "14dda952c395"} {
		packet, err := buildWOLPacket(input)
		if err != nil {
			t.Fatalf("%q: %v", input, err)
		}
		if len(packet) != wolPayloadLen {
			t.Fatalf("%q: len=%d", input, len(packet))
		}
		if !bytes.Equal(packet[:6], bytes.Repeat([]byte{0xff}, 6)) {
			t.Fatalf("%q: bad sync stream", input)
		}
		for i := 0; i < 16; i++ {
			if !bytes.Equal(packet[6+i*6:6+(i+1)*6], wantMAC) {
				t.Fatalf("%q: bad MAC copy %d", input, i)
			}
		}
	}
	for _, bad := range []string{"", "14:dd:a9:52:c3", "zz:dd:a9:52:c3:95", "14:dd:a9:52:c3:95:00"} {
		if _, err := buildWOLPacket(bad); err == nil {
			t.Fatalf("invalid MAC accepted: %q", bad)
		}
	}
}

func TestBuildWOLTargetsUsesDirectedBroadcastOnNodeSubnet(t *testing.T) {
	_, dockerParsed, _ := net.ParseCIDR("172.17.0.1/16")
	_, lanParsed, _ := net.ParseCIDR("192.168.2.200/24")
	dockerNet := &net.IPNet{IP: net.ParseIP("172.17.0.1").To4(), Mask: dockerParsed.Mask}
	lanNet := &net.IPNet{IP: net.ParseIP("192.168.2.200").To4(), Mask: lanParsed.Mask}
	ifaces := []wolInterface{
		{Name: "docker0", Addrs: []*net.IPNet{dockerNet}},
		{Name: "enp1s0", Addrs: []*net.IPNet{lanNet}},
	}
	targets := buildWOLTargets("192.168.2.143", ifaces)
	if len(targets) != 2 {
		t.Fatalf("want 2 targets, got %d: %+v", len(targets), targets)
	}
	for i, wantPort := range []int{9, 7} {
		got := targets[i]
		if got.Broadcast.String() != "192.168.2.255" || got.LocalIP.String() != "192.168.2.200" || got.Port != wantPort {
			t.Fatalf("target %d = %+v", i, got)
		}
	}
}

func TestBuildWOLTargetsFallsBackToLimitedBroadcast(t *testing.T) {
	_, otherNet, _ := net.ParseCIDR("10.20.30.40/24")
	targets := buildWOLTargets("192.168.2.143", []wolInterface{{Name: "other", Addrs: []*net.IPNet{otherNet}}})
	if len(targets) != 2 {
		t.Fatalf("want 2 fallback targets, got %d", len(targets))
	}
	for _, got := range targets {
		if got.Broadcast.String() != "255.255.255.255" || got.LocalIP != nil {
			t.Fatalf("bad fallback target: %+v", got)
		}
	}
	if got := buildWOLTargets("node.example", nil); len(got) != 2 || got[0].Broadcast.String() != "255.255.255.255" {
		t.Fatalf("hostname target should use limited broadcast: %+v", got)
	}
}

func TestWriteWOLPacketSendsRepeatedMagicPackets(t *testing.T) {
	pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	packet, _ := buildWOLPacket("14:dd:a9:52:c3:95")
	target := wolTarget{Broadcast: net.IPv4(127, 0, 0, 1), LocalIP: net.IPv4(127, 0, 0, 1), Port: pc.LocalAddr().(*net.UDPAddr).Port}
	if err := writeWOLPacket(packet, target); err != nil {
		t.Fatal(err)
	}
	_ = pc.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 256)
	for i := 0; i < wolRepeats; i++ {
		n, _, err := pc.ReadFromUDP(buf)
		if err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
		if n != wolPayloadLen || !bytes.Equal(buf[:n], packet) {
			t.Fatalf("packet %d mismatch len=%d", i, n)
		}
	}
}

// TestSendWOLLive is opt-in because it emits real broadcast packets. It is used
// on the production panel with RC_WOL_TEST_HOST=192.168.2.143 to prove the
// selected NIC, directed broadcast and write path.
func TestSendWOLLive(t *testing.T) {
	host := strings.TrimSpace(os.Getenv("RC_WOL_TEST_HOST"))
	if host == "" {
		t.Skip("live WOL test disabled")
	}
	mac := strings.TrimSpace(os.Getenv("RC_WOL_TEST_MAC"))
	if mac == "" {
		mac = "14:dd:a9:52:c3:95"
	}
	res, err := sendWOL(mac, host)
	if err != nil {
		t.Fatal(err)
	}
	if res.PacketsSent != 2*len(res.Targets) || len(res.Targets) == 0 {
		t.Fatalf("unexpected WOL result: %+v", res)
	}
	t.Logf("live WOL sent=%d targets=%s", res.PacketsSent, strings.Join(res.Targets, ","))
}
