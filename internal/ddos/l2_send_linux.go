//go:build linux

package ddos

import (
	"fmt"
	"net"
	"syscall"
)

func l2RawSupported() bool { return true }

func htons16(v uint16) uint16 { return v<<8 | v>>8 }

// sendRawL2 transmits one complete Ethernet frame with AF_PACKET/SOCK_RAW.
// The caller must have CAP_NET_RAW; L2Access is separately gated by
// RC_DDOS_ENABLE_L2. Frames must already include their Ethernet header.
func sendRawL2(iface string, frame []byte) error {
	if len(frame) < 14 {
		return fmt.Errorf("L2 frame too short")
	}
	ifi, err := net.InterfaceByName(iface)
	if err != nil {
		return err
	}
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_RAW, int(htons16(0x0003)))
	if err != nil {
		return fmt.Errorf("AF_PACKET socket: %w", err)
	}
	defer syscall.Close(fd)
	sa := &syscall.SockaddrLinklayer{Protocol: htons16(0x0003), Ifindex: ifi.Index}
	if err := syscall.Bind(fd, sa); err != nil {
		return fmt.Errorf("bind AF_PACKET %s: %w", iface, err)
	}
	if err := syscall.Sendto(fd, frame, 0, sa); err != nil {
		return fmt.Errorf("send AF_PACKET %s: %w", iface, err)
	}
	return nil
}
