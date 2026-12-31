package ddos

import (
	"encoding/binary"
	"fmt"
)

func appendCDPTLV(dst []byte, typ uint16, value []byte) ([]byte, error) {
	length := 4 + len(value)
	if length > 65535 {
		return nil, fmt.Errorf("CDP TLV too long")
	}
	var h [4]byte
	binary.BigEndian.PutUint16(h[0:2], typ)
	binary.BigEndian.PutUint16(h[2:4], uint16(length))
	dst = append(dst, h[:]...)
	return append(dst, value...), nil
}

// buildCDPFrame builds an Ethernet 802.3 LLC/SNAP Cisco Discovery Protocol
// frame. The 16-bit CDP checksum covers version, TTL, checksum field and all
// TLVs with the checksum field zeroed during calculation.
func buildCDPFrame(srcMAC []byte, deviceID, portID, softwareVersion, platform string, ttl uint8, capabilities uint32) ([]byte, error) {
	if len(srcMAC) != 6 {
		return nil, fmt.Errorf("CDP requires a 6-byte source MAC")
	}
	if ttl == 0 {
		return nil, fmt.Errorf("cdp.ttl must be in 1..255")
	}
	for name, s := range map[string]string{"device_id": deviceID, "port_id": portID, "software_version": softwareVersion, "platform": platform} {
		if len(s) == 0 || len(s) > 255 {
			return nil, fmt.Errorf("cdp.%s must contain 1..255 bytes", name)
		}
	}
	cdp := make([]byte, 4)
	cdp[0] = 2   // CDP version
	cdp[1] = ttl // advertisement hold time
	var err error
	if cdp, err = appendCDPTLV(cdp, 0x0001, []byte(deviceID)); err != nil {
		return nil, err
	}
	if cdp, err = appendCDPTLV(cdp, 0x0003, []byte(portID)); err != nil {
		return nil, err
	}
	var capBytes [4]byte
	binary.BigEndian.PutUint32(capBytes[:], capabilities)
	if cdp, err = appendCDPTLV(cdp, 0x0004, capBytes[:]); err != nil {
		return nil, err
	}
	if cdp, err = appendCDPTLV(cdp, 0x0005, []byte(softwareVersion)); err != nil {
		return nil, err
	}
	if cdp, err = appendCDPTLV(cdp, 0x0006, []byte(platform)); err != nil {
		return nil, err
	}
	cs := checksum(cdp)
	binary.BigEndian.PutUint16(cdp[2:4], cs)

	// LLC: DSAP=SSAP=0xAA, control=0x03. SNAP: OUI 00:00:0c, PID 0x2000.
	llcSnap := []byte{0xaa, 0xaa, 0x03, 0x00, 0x00, 0x0c, 0x20, 0x00}
	payload := append(llcSnap, cdp...)
	if len(payload) > 65535 {
		return nil, fmt.Errorf("CDP 802.3 payload too large")
	}
	frame := make([]byte, 14+len(payload))
	copy(frame[0:6], []byte{0x01, 0x00, 0x0c, 0xcc, 0xcc, 0xcc})
	copy(frame[6:12], srcMAC)
	binary.BigEndian.PutUint16(frame[12:14], uint16(len(payload)))
	copy(frame[14:], payload)
	return padEthernet(frame), nil
}
