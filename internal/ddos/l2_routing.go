package ddos

import (
	"encoding/binary"
	"fmt"
	"net"
)

func buildIPv4RawPacket(src, dst net.IP, protocol, ttl byte, payload []byte, id uint16) ([]byte, error) {
	s4, d4 := src.To4(), dst.To4()
	if s4 == nil || d4 == nil {
		return nil, fmt.Errorf("IPv4 source and destination required")
	}
	total := 20 + len(payload)
	if total > 65535 {
		return nil, fmt.Errorf("IPv4 payload too large")
	}
	pkt := make([]byte, total)
	pkt[0], pkt[1] = 0x45, 0
	binary.BigEndian.PutUint16(pkt[2:4], uint16(total))
	binary.BigEndian.PutUint16(pkt[4:6], id)
	binary.BigEndian.PutUint16(pkt[6:8], 0)
	pkt[8], pkt[9] = ttl, protocol
	copy(pkt[12:16], s4)
	copy(pkt[16:20], d4)
	binary.BigEndian.PutUint16(pkt[10:12], checksum(pkt[:20]))
	copy(pkt[20:], payload)
	return pkt, nil
}

func ethernetIPv4Frame(dstMAC, srcMAC net.HardwareAddr, ipPacket []byte) ([]byte, error) {
	if len(dstMAC) != 6 || len(srcMAC) != 6 || len(ipPacket) < 20 {
		return nil, fmt.Errorf("invalid Ethernet/IPv4 frame inputs")
	}
	frame := make([]byte, 14+len(ipPacket))
	copy(frame[0:6], dstMAC)
	copy(frame[6:12], srcMAC)
	binary.BigEndian.PutUint16(frame[12:14], 0x0800)
	copy(frame[14:], ipPacket)
	return padEthernet(frame), nil
}

func vrrpVirtualMAC(vrid byte) net.HardwareAddr {
	return net.HardwareAddr{0x00, 0x00, 0x5e, 0x00, 0x01, vrid}
}

func hsrpVirtualMAC(group byte) net.HardwareAddr {
	return net.HardwareAddr{0x00, 0x00, 0x0c, 0x07, 0xac, group}
}

// buildVRRPFrame builds an Ethernet/IPv4/VRRPv2 advertisement. VRRP checksum
// covers the VRRP message only. Ethernet destination is the VRRP virtual MAC;
// ethSrc may also be the virtual MAC (default caller choice) or an override.
func buildVRRPFrame(ethSrc net.HardwareAddr, srcIP net.IP, vrid, priority, advertInterval byte, addrs []net.IP, auth string) ([]byte, error) {
	if len(ethSrc) != 6 {
		return nil, fmt.Errorf("VRRP requires a 6-byte Ethernet source MAC")
	}
	if vrid == 0 {
		return nil, fmt.Errorf("VRRP VRID must be in 1..255")
	}
	if len(addrs) == 0 || len(addrs) > 255 {
		return nil, fmt.Errorf("VRRP requires 1..255 IPv4 addresses")
	}
	if advertInterval == 0 {
		return nil, fmt.Errorf("VRRP advertisement interval must be in 1..255")
	}
	if len(auth) > 8 {
		return nil, fmt.Errorf("VRRP simple auth password must be at most 8 bytes")
	}
	authType := byte(0)
	if auth != "" {
		authType = 1
	}
	// VRRPv2 always carries the 8-octet Authentication Data field; it is all
	// zeroes when auth type is 0 and holds the zero-padded password when type 1.
	v := make([]byte, 8+4*len(addrs)+8)
	v[0] = 0x21 // version 2, type 1 Advertisement
	v[1] = vrid
	v[2] = priority
	v[3] = byte(len(addrs))
	v[4] = authType
	v[5] = advertInterval
	for i, a := range addrs {
		a4 := a.To4()
		if a4 == nil {
			return nil, fmt.Errorf("VRRP address %d must be IPv4", i)
		}
		copy(v[8+i*4:12+i*4], a4)
	}
	if auth != "" {
		copy(v[len(v)-8:], []byte(auth))
	}
	binary.BigEndian.PutUint16(v[6:8], checksum(v))
	ip, err := buildIPv4RawPacket(srcIP, net.IPv4(224, 0, 0, 18), 112, 255, v, randomUDPID())
	if err != nil {
		return nil, err
	}
	return ethernetIPv4Frame(vrrpVirtualMAC(vrid), ethSrc, ip)
}

// buildHSRPFrame builds an Ethernet/IPv4/UDP(1985)/HSRPv1 message. HSRP uses
// the Cisco virtual MAC 00:00:0c:07:ac:<group> as Ethernet destination.
func buildHSRPFrame(ethSrc net.HardwareAddr, srcIP, virtualIP net.IP, group, opcode, state, helloTime, holdTime, priority byte, auth string) ([]byte, error) {
	if len(ethSrc) != 6 {
		return nil, fmt.Errorf("HSRP requires a 6-byte Ethernet source MAC")
	}
	if group == 0 {
		return nil, fmt.Errorf("HSRP group must be in 1..255")
	}
	if state != 0 && state != 1 && state != 2 && state != 4 && state != 8 && state != 16 {
		return nil, fmt.Errorf("HSRP state must be 0, 1, 2, 4, 8 or 16")
	}
	if opcode > 2 {
		return nil, fmt.Errorf("HSRP opcode must be 0..2")
	}
	if helloTime == 0 || holdTime == 0 {
		return nil, fmt.Errorf("HSRP hello/hold times must be in 1..255")
	}
	if len(auth) > 8 {
		return nil, fmt.Errorf("HSRP auth password must be at most 8 bytes")
	}
	vip := virtualIP.To4()
	if vip == nil {
		return nil, fmt.Errorf("HSRP virtual_ip must be IPv4")
	}
	h := make([]byte, 20)
	h[0], h[1], h[2], h[3], h[4], h[5], h[6], h[7] = 0, opcode, state, helloTime, holdTime, priority, group, 0
	copy(h[8:16], []byte(auth))
	copy(h[16:20], vip)
	ip, err := buildIPv4UDPPacket(srcIP, net.IPv4(224, 0, 0, 2), 1985, 1985, h, randomUDPID())
	if err != nil {
		return nil, err
	}
	// HSRP packets are sent with TTL 1. Recompute the IPv4 header checksum
	// after changing TTL; UDP checksum is independent of TTL.
	ip[8] = 1
	ip[10], ip[11] = 0, 0
	binary.BigEndian.PutUint16(ip[10:12], checksum(ip[:20]))
	return ethernetIPv4Frame(hsrpVirtualMAC(group), ethSrc, ip)
}

// buildOSPFHelloFrame builds an Ethernet/IPv4/OSPFv2 Hello with TTL 1,
// destination 224.0.0.5 and Ethernet multicast 01:00:5e:00:00:05.
func buildOSPFHelloFrame(ethSrc net.HardwareAddr, srcIP, routerID, areaID, mask, dr, bdr net.IP, helloInterval, deadInterval uint16, priority byte, neighbors []net.IP) ([]byte, error) {
	if len(ethSrc) != 6 {
		return nil, fmt.Errorf("OSPF requires a 6-byte Ethernet source MAC")
	}
	router4, area4 := routerID.To4(), areaID.To4()
	mask4, dr4, bdr4 := mask.To4(), dr.To4(), bdr.To4()
	if srcIP.To4() == nil || router4 == nil || area4 == nil || mask4 == nil || dr4 == nil || bdr4 == nil {
		return nil, fmt.Errorf("OSPF addresses and network mask must be IPv4")
	}
	if helloInterval == 0 || deadInterval == 0 {
		return nil, fmt.Errorf("OSPF hello/dead intervals must be in 1..65535")
	}
	if len(neighbors) > 64 {
		return nil, fmt.Errorf("OSPF neighbor list supports at most 64 entries")
	}
	h := make([]byte, 44+4*len(neighbors))
	h[0], h[1] = 2, 1 // OSPFv2 Hello
	binary.BigEndian.PutUint16(h[2:4], uint16(len(h)))
	copy(h[4:8], router4)
	copy(h[8:12], area4)
	// h[12:14] checksum, h[14:16] AuType=0, h[16:24] auth data zero.
	copy(h[24:28], mask4)
	binary.BigEndian.PutUint16(h[28:30], helloInterval)
	h[30] = 0x02 // Options: E-bit (external routing capability)
	h[31] = priority
	binary.BigEndian.PutUint32(h[32:36], uint32(deadInterval))
	copy(h[36:40], dr4)
	copy(h[40:44], bdr4)
	for i, n := range neighbors {
		n4 := n.To4()
		if n4 == nil {
			return nil, fmt.Errorf("OSPF neighbor %d must be IPv4", i)
		}
		copy(h[44+i*4:48+i*4], n4)
	}
	binary.BigEndian.PutUint16(h[12:14], checksum(h))
	ip, err := buildIPv4RawPacket(srcIP, net.IPv4(224, 0, 0, 5), 89, 1, h, randomUDPID())
	if err != nil {
		return nil, err
	}
	return ethernetIPv4Frame(net.HardwareAddr{0x01, 0x00, 0x5e, 0x00, 0x00, 0x05}, ethSrc, ip)
}
