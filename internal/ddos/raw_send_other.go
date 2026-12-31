//go:build !linux

package ddos

import (
	"fmt"
	"net"
)

func fullRawPacketSupported() bool { return false }
func fullRawIPv6Supported() bool   { return false }

func sendRawIPv4Full(packet []byte, dst net.IP) error {
	return fmt.Errorf("full custom IPv4 header send is supported only on Linux with IP_HDRINCL")
}

func sendRawIPv6Full(packet []byte, dst net.IP) error {
	return fmt.Errorf("full custom IPv6 header send is supported only on Linux with IPV6_HDRINCL")
}
