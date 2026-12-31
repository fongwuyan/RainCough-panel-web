//go:build !linux

package ddos

import "fmt"

func l2RawSupported() bool { return false }

func sendRawL2(iface string, frame []byte) error {
	return fmt.Errorf("L2 raw send requires Linux AF_PACKET")
}
