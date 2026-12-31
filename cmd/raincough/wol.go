package main

import (
	"encoding/hex"
	"fmt"
	"net"
	"strings"
	"time"
)

const (
	wolPayloadLen = 6 + 16*6
	wolRepeats    = 2
)

// wolResult is returned to the UI so an operator can see whether packets were
// actually emitted and on which subnet broadcast address.
type wolResult struct {
	MAC         string   `json:"mac"`
	Host        string   `json:"host"`
	Targets     []string `json:"targets"`
	PacketsSent int      `json:"packets_sent"`
	Note        string   `json:"note,omitempty"`
}

type wolTarget struct {
	Broadcast net.IP
	LocalIP   net.IP
	Port      int
}

type wolInterface struct {
	Name  string
	Addrs []*net.IPNet
}

func buildWOLPacket(mac string) ([]byte, error) {
	raw := strings.NewReplacer(":", "", "-", "", ".", "", " ", "", "\t", "").Replace(strings.TrimSpace(mac))
	if len(raw) != 12 {
		return nil, fmt.Errorf("MAC 格式错误: %s", mac)
	}
	b, err := hex.DecodeString(raw)
	if err != nil || len(b) != 6 {
		return nil, fmt.Errorf("MAC 格式错误: %s", mac)
	}
	packet := make([]byte, wolPayloadLen)
	for i := 0; i < 6; i++ {
		packet[i] = 0xff
	}
	for i := 0; i < 16; i++ {
		copy(packet[6+i*6:], b)
	}
	return packet, nil
}

func wolBroadcastFor(ip net.IP, network *net.IPNet) net.IP {
	b := make(net.IP, len(ip.To4()))
	for i := range b {
		b[i] = ip.To4()[i] | ^network.Mask[i]
	}
	return b
}

// buildWOLTargets prefers the directed broadcast of each interface whose
// subnet contains the node. This avoids relying on the limited broadcast
// 255.255.255.255, which is commonly dropped or sent through the wrong NIC on
// multi-homed hosts. Only when no matching subnet exists does it fall back to
// limited broadcast.
func buildWOLTargets(host string, ifaces []wolInterface) []wolTarget {
	nodeIP := net.ParseIP(strings.TrimSpace(host)).To4()
	seen := map[string]bool{}
	targets := make([]wolTarget, 0, 4)
	add := func(bcast, local net.IP) {
		for _, port := range []int{9, 7} {
			key := bcast.String() + ":" + fmt.Sprint(port)
			if seen[key] {
				continue
			}
			seen[key] = true
			targets = append(targets, wolTarget{Broadcast: append(net.IP(nil), bcast...), LocalIP: append(net.IP(nil), local...), Port: port})
		}
	}
	if nodeIP != nil {
		for _, iface := range ifaces {
			for _, n := range iface.Addrs {
				if n == nil || n.IP.To4() == nil || len(n.Mask) != 4 || !n.Contains(nodeIP) {
					continue
				}
				bcast := wolBroadcastFor(n.IP, n)
				if bcast.Equal(net.IPv4bcast) {
					continue
				}
				add(bcast, n.IP.To4())
			}
		}
	}
	if len(targets) == 0 {
		add(net.IPv4bcast, nil)
	}
	return targets
}

func localWOLInterfaces() []wolInterface {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	out := make([]wolInterface, 0, len(ifaces))
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		wi := wolInterface{Name: iface.Name}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
				wi.Addrs = append(wi.Addrs, n)
			}
		}
		if len(wi.Addrs) > 0 {
			out = append(out, wi)
		}
	}
	return out
}

func writeWOLPacket(packet []byte, t wolTarget) error {
	network := "udp4"
	local := &net.UDPAddr{IP: t.LocalIP, Port: 0}
	conn, err := net.ListenUDP(network, local)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	dst := &net.UDPAddr{IP: t.Broadcast, Port: t.Port}
	for i := 0; i < wolRepeats; i++ {
		if _, err := conn.WriteToUDP(packet, dst); err != nil {
			return err
		}
	}
	return nil
}

// sendWOL sends repeated magic packets to directed subnet broadcast addresses
// on UDP 9 and 7. It reports an error if no write succeeded instead of
// pretending that an offline node was woken.
func sendWOL(mac, host string) (wolResult, error) {
	packet, err := buildWOLPacket(mac)
	if err != nil {
		return wolResult{}, err
	}
	targets := buildWOLTargets(host, localWOLInterfaces())
	res := wolResult{MAC: strings.TrimSpace(mac), Host: strings.TrimSpace(host)}
	var errs []string
	for _, t := range targets {
		if err := writeWOLPacket(packet, t); err != nil {
			errs = append(errs, fmt.Sprintf("%s:%d: %v", t.Broadcast, t.Port, err))
			continue
		}
		res.Targets = append(res.Targets, fmt.Sprintf("%s:%d", t.Broadcast, t.Port))
		res.PacketsSent += wolRepeats
	}
	if res.PacketsSent == 0 {
		detail := strings.Join(errs, "; ")
		if detail == "" {
			detail = "没有可用的 IPv4 广播接口"
		}
		return res, fmt.Errorf("Wake-on-LAN 魔术包发送失败: %s", detail)
	}
	res.Note = "魔术包已发出；目标机需启用主板/网卡 Wake-on-LAN，且正常关机后保持待机供电"
	return res, nil
}
