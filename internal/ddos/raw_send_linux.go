//go:build linux

package ddos

import (
	"fmt"
	"net"
	"syscall"
)

func fullRawPacketSupported() bool { return true }

// Linux IPV6_HDRINCL (not exported by the frozen Go syscall package).
const linuxIPv6HdrIncl = 36

// sendRawIPv4Full sends an exact IPv4 packet through SOCK_RAW/IPPROTO_RAW with
// IP_HDRINCL enabled. The caller must have root or CAP_NET_RAW.
func sendRawIPv4Full(packet []byte, dst net.IP) error {
	d4 := dst.To4()
	if d4 == nil {
		return fmt.Errorf("IPv4 destination required")
	}
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_RAW, syscall.IPPROTO_RAW)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	if err := syscall.SetsockoptInt(fd, syscall.IPPROTO_IP, syscall.IP_HDRINCL, 1); err != nil {
		return err
	}
	sa := &syscall.SockaddrInet4{Port: 0}
	copy(sa.Addr[:], d4)
	return syscall.Sendto(fd, packet, 0, sa)
}

func fullRawIPv6Supported() bool {
	fd, err := syscall.Socket(syscall.AF_INET6, syscall.SOCK_RAW, syscall.IPPROTO_RAW)
	if err != nil {
		return false
	}
	defer syscall.Close(fd)
	return syscall.SetsockoptInt(fd, syscall.IPPROTO_IPV6, linuxIPv6HdrIncl, 1) == nil
}

// sendRawIPv6Full sends an exact IPv6 packet (40-byte IPv6 header plus any
// extension headers and payload) through AF_INET6/SOCK_RAW/IPPROTO_RAW with
// IPV6_HDRINCL enabled. Requires root or CAP_NET_RAW.
func sendRawIPv6Full(packet []byte, dst net.IP) error {
	d16 := dst.To16()
	if d16 == nil || dst.To4() != nil {
		return fmt.Errorf("native IPv6 destination required")
	}
	fd, err := syscall.Socket(syscall.AF_INET6, syscall.SOCK_RAW, syscall.IPPROTO_RAW)
	if err != nil {
		return err
	}
	defer syscall.Close(fd)
	if err := syscall.SetsockoptInt(fd, syscall.IPPROTO_IPV6, linuxIPv6HdrIncl, 1); err != nil {
		return err
	}
	sa := &syscall.SockaddrInet6{Port: 0}
	copy(sa.Addr[:], d16)
	return syscall.Sendto(fd, packet, 0, sa)
}
