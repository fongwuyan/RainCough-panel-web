package ddos

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"
)

// BuildRawTemplate decodes packet_hex/packet_base64 and validates a complete
// IPv4 packet (including its IP header). The caller sends these exact bytes via
// an IP_HDRINCL raw socket; no kernel-generated header is substituted.
func BuildRawTemplate(hexStr, b64 string) ([]byte, error) {
	var data []byte
	var err error
	if h := strings.TrimSpace(hexStr); h != "" {
		data, err = hex.DecodeString(strings.ReplaceAll(strings.TrimSpace(h), " ", ""))
	} else if b := strings.TrimSpace(b64); b != "" {
		data, err = base64.StdEncoding.DecodeString(b)
	} else {
		return nil, fmt.Errorf("raw.packet_hex or raw.packet_base64 required")
	}
	if err != nil { return nil, fmt.Errorf("decode raw packet: %w", err) }
	if len(data) < 20 || len(data) > 65535 { return nil, fmt.Errorf("raw packet length out of range") }
	pkt := gopacket.NewPacket(data, layers.LayerTypeIPv4, gopacket.Default)
	ip, _ := pkt.Layer(layers.LayerTypeIPv4).(*layers.IPv4)
	if ip == nil { return nil, fmt.Errorf("packet is not valid IPv4 with header") }
	if int(ip.Length) != len(data) { return nil, fmt.Errorf("IPv4 total length %d does not match packet %d", ip.Length, len(data)) }
	if ip.Protocol == layers.IPProtocolTCP {
		if pkt.Layer(layers.LayerTypeTCP) == nil { return nil, fmt.Errorf("invalid TCP header") }
	}
	return data, nil
}
