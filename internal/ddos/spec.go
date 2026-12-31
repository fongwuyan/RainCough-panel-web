package ddos

import (
	"net"
	"os"
	"runtime"
	"strings"
)

// OptionField describes one method-specific option.
type OptionField struct {
	Type        string   `json:"type"`
	Enum        []string `json:"enum,omitempty"`
	Min         *float64 `json:"min,omitempty"`
	Max         *float64 `json:"max,omitempty"`
	Default     any      `json:"default,omitempty"`
	Description string   `json:"description,omitempty"`
	Required    bool     `json:"required,omitempty"`
}

// MethodSpec is the metadata advertised by every node implementation.
type MethodSpec struct {
	ID           string                 `json:"id"`
	Name         string                 `json:"name"`
	Category     string                 `json:"category"`
	TargetKind   string                 `json:"target_kind"`
	Unit         string                 `json:"unit"`
	ParamsSchema map[string]OptionField `json:"params_schema"`
	Requires     []string               `json:"requires"`
	Defaults     map[string]any         `json:"defaults,omitempty"`
	Priority     string                 `json:"priority"`
	Description  string                 `json:"description"`
	ComingSoon   *bool                  `json:"coming_soon,omitempty"`
}

// DDoSCaps are runtime capabilities. Methods requiring a false flag are never
// advertised or accepted.
type DDoSCaps struct {
	HTTPServer             bool   `json:"http"`
	HTTP2                  bool   `json:"http2"`
	HTTP3                  bool   `json:"http3"`
	TLS                    bool   `json:"tls"`
	WebSocket              bool   `json:"websocket"`
	GRPC                   bool   `json:"grpc"`
	QUIC                   bool   `json:"quic"`
	RawSocket              bool   `json:"raw_socket"`
	CanSpoofSource         bool   `json:"can_spoof_source"`
	IPv6                   bool   `json:"ipv6"`
	IPv6Raw                bool   `json:"ipv6_raw"`
	IPv6RawHdrincl         bool   `json:"ipv6_raw_hdrincl"`
	L2Access               bool   `json:"l2_access"`
	Resource               bool   `json:"resource"`
	TLSRenegotiation       bool   `json:"tls_renegotiation"`
	RawSocketReason        string `json:"raw_socket_reason,omitempty"`
	SourceSpoofReason      string `json:"source_spoof_reason,omitempty"`
	L2Reason               string `json:"l2_reason,omitempty"`
	IPv6RawHdrinclReason   string `json:"ipv6_raw_hdrincl_reason,omitempty"`
	TLSRenegotiationReason string `json:"tls_renegotiation_reason,omitempty"`
}

type UnavailableMethod struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

func envOn(k string) bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(k)))
	return v == "1" || v == "true" || v == "on" || v == "yes"
}

// DetectCaps probes features actually available to this process. Raw sockets
// additionally require the explicit RC_DDOS_ENABLE_RAW management switch;
// source spoofing requires Linux IP_HDRINCL and RC_DDOS_ENABLE_SPOOF. This
// avoids false advertising on unprivileged hosts and containers.
func DetectCaps() DDoSCaps {
	c := DDoSCaps{HTTPServer: true, TLS: true, IPv6: runtime.GOOS != "windows" || true}
	c.HTTP2 = true
	c.GRPC = true
	c.WebSocket = true
	c.QUIC = true
	c.HTTP3 = true
	ipv6ProbeOK := false
	if conn, err := net.ListenPacket("ip6:58", "::"); err == nil {
		_ = conn.Close()
		ipv6ProbeOK = true
	}
	c.RawSocket = false
	probeOK := false
	probeReason := ""
	if conn, err := net.ListenPacket("ip4:icmp", "0.0.0.0"); err == nil {
		_ = conn.Close()
		probeOK = true
	} else {
		probeReason = "raw socket unavailable: " + err.Error()
	}
	if probeOK && envOn("RC_DDOS_ENABLE_RAW") {
		c.RawSocket = true
		c.RawSocketReason = ""
	} else if probeOK {
		c.RawSocketReason = "RC_DDOS_ENABLE_RAW is not enabled"
	} else {
		c.RawSocketReason = probeReason
	}
	c.IPv6Raw = c.RawSocket && ipv6ProbeOK
	c.IPv6RawHdrincl = c.RawSocket && fullRawIPv6Supported()
	if c.IPv6RawHdrincl {
		c.IPv6RawHdrinclReason = ""
	} else if !c.RawSocket {
		c.IPv6RawHdrinclReason = c.RawSocketReason
	} else {
		c.IPv6RawHdrinclReason = "full IPv6 header send requires Linux AF_INET6 raw socket with IPV6_HDRINCL"
	}
	c.CanSpoofSource = c.RawSocket && fullRawPacketSupported() && envOn("RC_DDOS_ENABLE_SPOOF")
	c.SourceSpoofReason = "source spoofing is disabled"
	if c.CanSpoofSource {
		c.SourceSpoofReason = ""
	} else if !c.RawSocket {
		c.SourceSpoofReason = c.RawSocketReason
	} else if !fullRawPacketSupported() {
		c.SourceSpoofReason = "source spoofing requires Linux IP_HDRINCL raw sockets"
	} else {
		c.SourceSpoofReason = "RC_DDOS_ENABLE_SPOOF is not enabled"
	}
	c.L2Access = c.RawSocket && l2RawSupported() && envOn("RC_DDOS_ENABLE_L2")
	c.L2Reason = "L2 methods are disabled"
	if c.L2Access {
		c.L2Reason = ""
	} else if !c.RawSocket {
		c.L2Reason = c.RawSocketReason
	} else if !l2RawSupported() {
		c.L2Reason = "L2 raw send requires Linux AF_PACKET"
	} else if !envOn("RC_DDOS_ENABLE_L2") {
		c.L2Reason = "RC_DDOS_ENABLE_L2 is not enabled"
	}
	c.Resource = envOn("RC_DDOS_ENABLE_RESOURCE")
	c.TLSRenegotiation = false
	c.TLSRenegotiationReason = "Go crypto/tls cannot initiate TLS 1.2 renegotiation; available on Python nodes with pyOpenSSL"
	return c
}

func spec(id, name, category, target, unit, priority string, requires []string, options map[string]OptionField) MethodSpec {
	return MethodSpec{ID: id, Name: name, Category: category, TargetKind: target, Unit: unit,
		Requires: requires, Priority: priority, ParamsSchema: options, ComingSoon: boolPtr(false)}
}

func boolPtr(v bool) *bool { return &v }

var methodSpecs = []MethodSpec{
	spec("http_get", "HTTP GET / CC", "application", "url", "requests", "p0", []string{"http"}, map[string]OptionField{"http.keep_alive": {Type: "bool", Default: true}, "http.random_ua": {Type: "bool", Default: false}}),
	spec("http_post", "HTTP POST / CC", "application", "url", "requests", "p0", []string{"http"}, map[string]OptionField{"http.keep_alive": {Type: "bool", Default: true}}),
	spec("http_head", "HTTP HEAD Flood", "application", "url", "requests", "p1", []string{"http"}, map[string]OptionField{"http.keep_alive": {Type: "bool", Default: true}}),
	spec("http_options", "HTTP OPTIONS Flood", "application", "url", "requests", "p1", []string{"http"}, map[string]OptionField{"http.keep_alive": {Type: "bool", Default: true}}),
	spec("http_slowloris", "Slowloris", "slow", "url", "connections", "p1", []string{"http"}, map[string]OptionField{"slow.interval_ms": {Type: "int", Default: 800}, "slow.header_count": {Type: "int", Default: 30}, "slow.hold_seconds": {Type: "int", Default: 30}}),
	spec("http_slowpost", "Slow POST", "slow", "url", "connections", "p1", []string{"http"}, map[string]OptionField{"slow.interval_ms": {Type: "int", Default: 800}, "slow.chunk_size": {Type: "int", Default: 1}, "slow.hold_seconds": {Type: "int", Default: 30}}),
	spec("http_slowread", "Slow Read", "slow", "url", "connections", "p1", []string{"http"}, map[string]OptionField{"slow.interval_ms": {Type: "int", Default: 800}, "slow.hold_seconds": {Type: "int", Default: 30}}),
	spec("http_multipart_slow", "Slow Multipart Upload", "slow", "url", "connections", "p3", []string{"http"}, map[string]OptionField{"slow.hold_seconds": {Type: "int", Default: 30}, "slow.interval_ms": {Type: "int", Default: 800}}),
	spec("http_pipeline_flood", "HTTP/1.1 Pipelining Flood", "application", "url", "requests", "p2", []string{"http"}, map[string]OptionField{"http.pipeline_depth": {Type: "int", Default: 32}}),
	spec("http_range_flood", "Range Flood", "application", "url", "requests", "p2", []string{"http"}, map[string]OptionField{"http.range_count": {Type: "int", Default: 16}, "http.range_size": {Type: "int", Default: 1024}}),
	spec("http_cookie_bomb", "Cookie Bomb", "application", "url", "requests", "p2", []string{"http"}, map[string]OptionField{"http.cookie_count": {Type: "int", Default: 100}, "http.cookie_size": {Type: "int", Default: 256}}),
	spec("http_header_bomb", "Header Bomb", "application", "url", "requests", "p2", []string{"http"}, map[string]OptionField{"http.header_count": {Type: "int", Default: 100}, "http.header_size": {Type: "int", Default: 256}}),
	spec("http_junk", "Malformed HTTP", "application", "url", "requests", "p2", []string{"http"}, map[string]OptionField{"http.junk_line": {Type: "string", Default: "GET / HTTP/1.0"}}),
	spec("http_cc_multi", "Multi URL CC", "application", "url", "requests", "p2", []string{"http"}, map[string]OptionField{"http.urls": {Type: "string[]"}}),
	spec("graphql_complexity_flood", "GraphQL Complexity Flood", "application", "url", "requests", "p3", []string{"http"}, map[string]OptionField{"graphql.depth": {Type: "int", Default: 8}, "graphql.aliases": {Type: "int", Default: 32}}),
	spec("http2_rapid_reset", "HTTP/2 Rapid Reset", "application", "url", "streams", "p1", []string{"http2", "tls"}, map[string]OptionField{"http2.streams": {Type: "int", Default: 20}}),
	spec("http2_reset_stream_flood", "HTTP/2 RST_STREAM Flood", "application", "url", "frames", "p2", []string{"http2", "tls"}, map[string]OptionField{"http2.streams": {Type: "int", Default: 20}}),
	spec("http2_ping_flood", "HTTP/2 PING Flood", "application", "url", "frames", "p2", []string{"http2", "tls"}, map[string]OptionField{"http2.streams": {Type: "int", Default: 20}}),
	spec("http2_continuation_flood", "HTTP/2 CONTINUATION Flood", "application", "url", "frames", "p1", []string{"http2", "tls"}, map[string]OptionField{"http2.streams": {Type: "int", Default: 4}, "http2.continuation_count": {Type: "int", Default: 8}}),
	spec("http2_hpack_bomb", "HTTP/2 HPACK Bomb", "application", "url", "frames", "p2", []string{"http2", "tls"}, map[string]OptionField{"http2.header_count": {Type: "int", Default: 64}, "http2.value_size": {Type: "int", Default: 1024}}),
	spec("grpc_stream_flood", "gRPC Stream / Metadata Flood", "application", "url", "streams", "p2", []string{"grpc", "http2", "tls"}, map[string]OptionField{"grpc.streams": {Type: "int", Default: 20}, "grpc.metadata_size": {Type: "int", Default: 256}, "grpc.method": {Type: "string", Default: "/rain.Test/Flood"}}),
	spec("websocket_frame_flood", "WebSocket Frame Flood", "application", "url", "frames", "p2", []string{"websocket"}, map[string]OptionField{"websocket.payload_size": {Type: "int", Default: 64}}),
	spec("websocket_slowclose", "WebSocket Slow Close", "slow", "url", "connections", "p3", []string{"websocket"}, map[string]OptionField{"slow.hold_seconds": {Type: "int", Default: 20}}),
	spec("xml_billion_laughs", "XML Entity Expansion", "resource", "url", "requests", "p3", []string{"http", "resource"}, map[string]OptionField{"resource.entity_depth": {Type: "int", Default: 6}}),
	spec("regex_redos_flood", "ReDoS Trigger Flood", "resource", "url", "requests", "p3", []string{"http", "resource"}, map[string]OptionField{"resource.param": {Type: "string", Default: "q"}}),
	spec("zip_bomb_upload", "Compressed Bomb Upload", "resource", "url", "requests", "p3", []string{"http", "resource"}, map[string]OptionField{"resource.uncompressed_limit": {Type: "int", Default: 1048576}}),
	spec("tls_handshake_flood", "TLS Handshake Flood", "tls", "host_port", "handshakes", "p1", []string{"tls"}, map[string]OptionField{"tls.sni": {Type: "string"}, "tls.skip_verify": {Type: "bool", Default: true}}),
	spec("tls_clienthello_flood", "TLS ClientHello Flood", "tls", "host_port", "handshakes", "p1", []string{"tls"}, map[string]OptionField{"tls.sni_list": {Type: "string[]"}}),
	spec("tls_session_resumption_flood", "TLS Session Resumption Flood", "tls", "host_port", "handshakes", "p2", []string{"tls"}, map[string]OptionField{"tls.sni": {Type: "string"}}),
	spec("tls_record_flood", "TLS Record Flood", "tls", "host_port", "records", "p2", []string{"tls"}, map[string]OptionField{"tls.record_size": {Type: "int", Default: 512}}),
	spec("tls_slow_handshake", "TLS Slow Handshake", "slow", "host_port", "connections", "p2", []string{"tls"}, map[string]OptionField{"slow.hold_seconds": {Type: "int", Default: 20}}),
	spec("tls_renegotiation_flood", "TLS 1.2 Client Renegotiation Flood", "tls", "host_port", "handshakes", "p3", []string{"tls_renegotiation"}, map[string]OptionField{"tls.reneg_per_conn": {Type: "int", Default: 3}, "tls.hold_seconds": {Type: "int", Default: 0}}),
	spec("tcp_connect", "TCP Connect Exhaust", "transport", "host_port", "connections", "p0", []string{"socket"}, map[string]OptionField{"tcp.hold_seconds": {Type: "int", Default: 0}}),
	spec("tcp_syn_flood", "TCP SYN Flood", "transport", "host_port", "packets", "p1", []string{"raw_socket"}, map[string]OptionField{"tcp.payload_size": {Type: "int", Default: 0}}),
	spec("tcp_ack_flood", "TCP ACK Flood", "transport", "host_port", "packets", "p2", []string{"raw_socket"}, map[string]OptionField{"tcp.payload_size": {Type: "int", Default: 0}}),
	spec("tcp_rst_flood", "TCP RST Flood", "transport", "host_port", "packets", "p2", []string{"raw_socket"}, map[string]OptionField{"tcp.payload_size": {Type: "int", Default: 0}}),
	spec("tcp_fin_flood", "TCP FIN Flood", "transport", "host_port", "packets", "p2", []string{"raw_socket"}, map[string]OptionField{"tcp.payload_size": {Type: "int", Default: 0}}),
	spec("tcp_null_flood", "TCP NULL Flood", "transport", "host_port", "packets", "p2", []string{"raw_socket"}, map[string]OptionField{"tcp.payload_size": {Type: "int", Default: 0}}),
	spec("tcp_xmas_flood", "TCP Xmas Flood", "transport", "host_port", "packets", "p2", []string{"raw_socket"}, map[string]OptionField{"tcp.payload_size": {Type: "int", Default: 0}}),
	spec("gre_flood", "GRE Encapsulation Flood", "transport", "host_port", "packets", "p2", []string{"raw_socket"}, map[string]OptionField{"gre.payload_size": {Type: "int", Default: 64}}),
	spec("esp_flood", "IPsec ESP Flood", "transport", "host_port", "packets", "p2", []string{"raw_socket"}, map[string]OptionField{"esp.payload_size": {Type: "int", Default: 64}}),
	spec("raw_packet_flood", "Custom Raw Packet Flood", "custom", "host_port", "packets", "p3", []string{"raw_socket", "raw_hdrincl"}, map[string]OptionField{"raw.packet_hex": {Type: "string"}, "raw.packet_base64": {Type: "string"}}),
	spec("ipv6_icmp_flood", "IPv6 ICMPv6 Echo Flood", "ipv6", "host_port", "packets", "p2", []string{"ipv6_raw"}, map[string]OptionField{"ipv6.payload_size": {Type: "int", Default: 32}}),
	spec("ipv6_nd_flood", "IPv6 Neighbor Discovery Flood", "ipv6", "host_port", "packets", "p2", []string{"ipv6_raw"}, map[string]OptionField{"ipv6.target_addr": {Type: "string"}}),
	spec("ipv6_rs_flood", "IPv6 Router Solicitation Flood", "ipv6", "host_port", "packets", "p2", []string{"ipv6_raw"}, map[string]OptionField{"ipv6.payload_size": {Type: "int", Default: 16}}),
	spec("ipv6_mld_flood", "IPv6 MLD Flood", "ipv6", "host_port", "packets", "p2", []string{"ipv6_raw"}, map[string]OptionField{"ipv6.group": {Type: "string"}}),
	spec("ipv6_ra_flood", "IPv6 Router Advertisement Flood", "ipv6", "host_port", "packets", "p2", []string{"ipv6_raw"}, map[string]OptionField{"ipv6.payload_size": {Type: "int", Default: 32}}),
	spec("ipv6_dhcpv6_flood", "IPv6 DHCPv6 Flood", "ipv6", "host_port", "packets", "p2", []string{"udp", "ipv6"}, map[string]OptionField{"dhcpv6.msg_type": {Type: "int", Default: 1}}),
	spec("ipv6_fragment_flood", "IPv6 Fragmented UDP Flood", "ipv6", "host_port", "packets", "p3", []string{"ipv6_raw_hdrincl"}, map[string]OptionField{"ipv6.fragment_size": {Type: "int", Default: 1232}, "ipv6.fragment_count": {Type: "int", Default: 4}, "ipv6.hop_limit": {Type: "int", Default: 64}, "ipv6.source": {Type: "string"}}),
	spec("ipv6_extension_header_flood", "IPv6 Extension Header Chain Flood", "ipv6", "host_port", "packets", "p3", []string{"ipv6_raw_hdrincl"}, map[string]OptionField{"ipv6.header_count": {Type: "int", Default: 8}, "ipv6.header_types": {Type: "string[]"}, "ipv6.payload_size": {Type: "int", Default: 64}, "ipv6.hop_limit": {Type: "int", Default: 64}, "ipv6.source": {Type: "string"}}),
	spec("ip_fragment_flood", "IPv4 Fragmented UDP Flood", "transport", "host_port", "packets", "p3", []string{"raw_socket", "raw_hdrincl"}, map[string]OptionField{"ipv4.fragment_size": {Type: "int", Default: 1480}, "ipv4.fragment_count": {Type: "int", Default: 4}, "ipv4.ttl": {Type: "int", Default: 64}, "ipv4.source": {Type: "string"}}),
	spec("tcp_frag_overlap", "IPv4 Overlapping TCP Fragments", "transport", "host_port", "packets", "p3", []string{"raw_socket", "raw_hdrincl"}, map[string]OptionField{"ipv4.fragment_size": {Type: "int", Default: 64}, "ipv4.overlap_bytes": {Type: "int", Default: 8}, "ipv4.fragment_count": {Type: "int", Default: 4}, "ipv4.ttl": {Type: "int", Default: 64}, "ipv4.source": {Type: "string"}}),
	spec("icmp_fragment", "IPv4 Fragmented ICMP Echo Flood", "transport", "host_port", "packets", "p3", []string{"raw_socket", "raw_hdrincl"}, map[string]OptionField{"ipv4.fragment_size": {Type: "int", Default: 1480}, "ipv4.fragment_count": {Type: "int", Default: 4}, "ipv4.ttl": {Type: "int", Default: 64}, "ipv4.source": {Type: "string"}}),
	spec("tcp_synack_flood", "TCP SYN-ACK Flood", "transport", "host_port", "packets", "p3", []string{"raw_socket", "raw_hdrincl"}, map[string]OptionField{"tcp.window": {Type: "int", Default: 64240}, "tcp.ttl": {Type: "int", Default: 64}, "tcp.mss": {Type: "int", Default: 1460}, "ipv4.source": {Type: "string"}}),
	spec("tcp_persist_flood", "TCP Zero Window Persist Flood", "transport", "host_port", "packets", "p3", []string{"raw_socket", "raw_hdrincl"}, map[string]OptionField{"tcp.window": {Type: "int", Default: 0}, "tcp.ttl": {Type: "int", Default: 64}, "tcp.payload_size": {Type: "int", Default: 1}, "tcp.persist_interval_ms": {Type: "int", Default: 0}, "ipv4.source": {Type: "string"}}),
	spec("ip_option_flood", "IPv4 Options Header Flood", "transport", "host_port", "packets", "p3", []string{"raw_socket", "raw_hdrincl"}, map[string]OptionField{"ipv4.option_length": {Type: "int", Default: 40}, "ipv4.ttl": {Type: "int", Default: 64}, "ipv4.payload_size": {Type: "int", Default: 64}, "ipv4.source": {Type: "string"}}),
	spec("land_attack", "LAND Same Source/Destination SYN", "transport", "host_port", "packets", "p3", []string{"raw_socket", "raw_hdrincl", "source_spoof"}, map[string]OptionField{"land.port": {Type: "int", Default: 0}, "land.ttl": {Type: "int", Default: 64}, "land.window": {Type: "int", Default: 64240}}),
	spec("ipsec_sa_exhaust", "IKEv2 SA_INIT State Exhaustion", "protocol", "host_port", "packets", "p2", []string{"udp"}, map[string]OptionField{"ipsec.spi_range": {Type: "string", Default: "1-65535"}, "ipsec.transform": {Type: "enum", Enum: []string{"aes128-sha256", "aes256-sha256", "chacha20poly1305"}, Default: "aes128-sha256"}}),
	spec("tcp_connection_exhaust", "TCP Connection Exhaust", "transport", "host_port", "connections", "p1", []string{"socket"}, map[string]OptionField{"tcp.hold_seconds": {Type: "int", Default: 30}}),
	spec("tcp_zero_window", "TCP Zero Window Hold", "transport", "host_port", "connections", "p2", []string{"socket"}, map[string]OptionField{"tcp.hold_seconds": {Type: "int", Default: 30}}),
	spec("database_connection_exhaust", "Database Connection Exhaust", "protocol", "host_port", "connections", "p2", []string{"socket"}, map[string]OptionField{"tcp.hold_seconds": {Type: "int", Default: 30}}),
	spec("auth_handshake_exhaust", "Auth Handshake Exhaust", "protocol", "host_port", "connections", "p2", []string{"socket"}, map[string]OptionField{"tcp.hold_seconds": {Type: "int", Default: 30}}),
	spec("slow_tcp_connect", "Slow TCP Connect", "slow", "host_port", "connections", "p1", []string{"socket"}, map[string]OptionField{"slow.send_interval_ms": {Type: "int", Default: 800}, "slow.hold_seconds": {Type: "int", Default: 30}}),
	spec("udp_flood", "UDP Flood", "transport", "host_port", "packets", "p0", []string{"udp"}, map[string]OptionField{"udp.payload_size": {Type: "int", Default: 512}}),
	spec("udp_big_packet", "UDP Big Packet", "transport", "host_port", "packets", "p2", []string{"udp"}, map[string]OptionField{"udp.payload_size": {Type: "int", Default: 1400}}),
	spec("udp_raw", "UDP Custom Payload", "transport", "host_port", "packets", "p2", []string{"udp"}, map[string]OptionField{"udp.payloads_hex": {Type: "string[]"}}),
	spec("udp_keepalive_exhaust", "UDP Keepalive Exhaust", "transport", "host_port", "packets", "p2", []string{"udp"}, map[string]OptionField{"udp.payload_size": {Type: "int", Default: 64}}),
	spec("quic_version_negotiation_flood", "QUIC Version Negotiation Flood", "transport", "host_port", "packets", "p3", []string{"udp"}, map[string]OptionField{"quic.version": {Type: "string", Default: "00000001"}}),
	spec("http3_initial_flood", "HTTP/3 QUIC Initial Flood", "transport", "host_port", "packets", "p3", []string{"udp"}, map[string]OptionField{"quic.packet_size": {Type: "int", Default: 1200}}),
	spec("quic_handshake_exhaust", "QUIC Handshake Exhaust", "tls", "host_port", "connections", "p2", []string{"quic", "tls"}, map[string]OptionField{"quic.sni": {Type: "string"}}),
	spec("http3_request_flood", "HTTP/3 Request Flood", "application", "url", "requests", "p2", []string{"http3", "tls"}, map[string]OptionField{"http3.method": {Type: "string", Default: "GET"}}),
	spec("multi_vector", "Multi Vector Mix", "mixed", "url", "requests", "p1", []string{}, map[string]OptionField{"http.vector_count": {Type: "int", Default: 2}}),
	spec("reflection_multi", "Multi-Protocol Reflection Mix", "mixed", "host_port", "packets", "p3", []string{"raw_socket", "source_spoof"}, map[string]OptionField{"vectors": {Type: "object", Description: "1..32 weighted UDP reflection vectors"}}),
	spec("tcp_udp_mix", "TCP+UDP Mix", "mixed", "host_port", "packets", "p2", []string{"socket", "udp"}, map[string]OptionField{"mix.tcp_weight": {Type: "int", Default: 50}}),
	spec("slow_plus_flood", "Slow + HTTP Flood Mix", "mixed", "url", "requests", "p3", []string{"http"}, map[string]OptionField{"mixed.slow_ratio": {Type: "int", Default: 50}}),
	spec("tls_http2_mix", "TLS + HTTP/2 Mix", "mixed", "url", "requests", "p3", []string{"http", "http2", "tls"}, map[string]OptionField{"mixed.http2_ratio": {Type: "int", Default: 50}}),
	spec("icmp_flood", "ICMP Echo Flood", "transport", "host_port", "packets", "p1", []string{"raw_socket"}, map[string]OptionField{"udp.payload_size": {Type: "int", Default: 32}}),
	spec("icmp_big_packet", "ICMP Big Packet", "transport", "host_port", "packets", "p2", []string{"raw_socket"}, map[string]OptionField{"udp.payload_size": {Type: "int", Default: 1400}}),
	spec("icmp_type3_flood", "ICMP Destination Unreachable Flood", "transport", "host_port", "packets", "p2", []string{"raw_socket"}, map[string]OptionField{"udp.payload_size": {Type: "int", Default: 64}}),
	spec("icmp_frag_needed_flood", "ICMP Frag Needed Flood", "transport", "host_port", "packets", "p2", []string{"raw_socket"}, map[string]OptionField{"udp.payload_size": {Type: "int", Default: 64}}),
	spec("icmp_time_exceeded_flood", "ICMP Time Exceeded Flood", "transport", "host_port", "packets", "p2", []string{"raw_socket"}, map[string]OptionField{"udp.payload_size": {Type: "int", Default: 64}}),
	spec("dns_query_flood", "DNS Query Flood", "dns", "host_port", "packets", "p1", []string{"udp", "dns"}, map[string]OptionField{"dns.qtype": {Type: "string", Default: "A"}, "dns.qname": {Type: "string"}, "dns.random_subdomain": {Type: "bool", Default: false}}),
	spec("dns_nxdomain_flood", "DNS NXDOMAIN Flood", "dns", "host_port", "packets", "p1", []string{"udp", "dns"}, map[string]OptionField{"dns.base_domain": {Type: "string", Default: "example.com"}, "dns.labels": {Type: "int", Default: 1}, "dns.label_length": {Type: "int", Default: 12}}),
	spec("dns_random_subdomain", "DNS Random Subdomain", "dns", "host_port", "packets", "p1", []string{"udp", "dns"}, map[string]OptionField{"dns.base_domain": {Type: "string", Default: "example.com"}, "dns.random_labels": {Type: "int", Default: 2}}),
	spec("dns_water_torture", "DNS Water Torture", "dns", "host_port", "packets", "p2", []string{"udp", "dns"}, map[string]OptionField{"dns.base_domain": {Type: "string", Default: "example.com"}, "dns.labels": {Type: "int", Default: 3}, "dns.label_length": {Type: "int", Default: 12}}),
	spec("dns_amplification", "DNS Reflection / Amplification", "amplification", "host_port", "packets", "p3", []string{"raw_socket", "source_spoof"}, map[string]OptionField{"dns.qname": {Type: "string", Default: "example.com"}, "dns.qtype": {Type: "string", Default: "A"}}),
	spec("ntp_amplification", "NTP Mode 7 Reflection", "amplification", "host_port", "packets", "p3", []string{"raw_socket", "source_spoof"}, map[string]OptionField{"ntp.mode": {Type: "enum", Enum: []string{"monlist", "readvar"}, Default: "monlist"}}),
	spec("ssdp_amplification", "SSDP M-SEARCH Reflection", "amplification", "host_port", "packets", "p3", []string{"raw_socket", "source_spoof"}, map[string]OptionField{"ssdp.st": {Type: "string", Default: "ssdp:all"}, "ssdp.mx": {Type: "int", Default: 1}}),
	spec("memcached_amplification", "Memcached UDP Reflection", "amplification", "host_port", "packets", "p3", []string{"raw_socket", "source_spoof"}, map[string]OptionField{"memcached.key": {Type: "string", Default: "stats"}}),
	spec("chargen_amplification", "CHARGEN UDP Reflection", "amplification", "host_port", "packets", "p3", []string{"raw_socket", "source_spoof"}, map[string]OptionField{}),
	spec("qotd_amplification", "QOTD UDP Reflection", "amplification", "host_port", "packets", "p3", []string{"raw_socket", "source_spoof"}, map[string]OptionField{}),
	spec("tftp_amplification", "TFTP RRQ Reflection", "amplification", "host_port", "packets", "p3", []string{"raw_socket", "source_spoof"}, map[string]OptionField{"tftp.filename": {Type: "string", Default: "boot.bin"}, "tftp.mode": {Type: "enum", Enum: []string{"octet", "netascii", "mail"}, Default: "octet"}}),
	spec("mdns_amplification", "mDNS Reflection", "amplification", "host_port", "packets", "p3", []string{"raw_socket", "source_spoof"}, map[string]OptionField{"mdns.qname": {Type: "string", Default: "_services._dns-sd._udp.local"}, "mdns.qtype": {Type: "string", Default: "PTR"}}),
	spec("llmnr_amplification", "LLMNR Reflection", "amplification", "host_port", "packets", "p3", []string{"raw_socket", "source_spoof"}, map[string]OptionField{"llmnr.qname": {Type: "string", Default: "wpad"}, "llmnr.qtype": {Type: "string", Default: "A"}}),
	spec("portmapper_amplification", "Portmapper DUMP Reflection", "amplification", "host_port", "packets", "p3", []string{"raw_socket", "source_spoof"}, map[string]OptionField{"portmapper.program": {Type: "int", Default: 100000}, "portmapper.version": {Type: "int", Default: 2}, "portmapper.proc": {Type: "int", Default: 4}}),
	spec("cldap_amplification", "CLDAP Root DSE Reflection", "amplification", "host_port", "packets", "p3", []string{"raw_socket", "source_spoof"}, map[string]OptionField{"cldap.base_dn": {Type: "string", Default: ""}, "cldap.scope": {Type: "int", Default: 2}, "cldap.deref": {Type: "int", Default: 0}, "cldap.filter": {Type: "string", Default: "(objectClass=*)"}, "cldap.attributes": {Type: "string[]", Default: []string{"*"}}}),
	spec("snmp_amplification", "SNMPv2c GetBulk Reflection", "amplification", "host_port", "packets", "p3", []string{"raw_socket", "source_spoof"}, map[string]OptionField{"snmp.community": {Type: "string", Default: "public"}, "snmp.max_repetitions": {Type: "int", Default: 50}, "snmp.oids": {Type: "string[]", Default: []string{"1.3.6.1.2.1"}}}),
	spec("netbios_amplification", "NetBIOS Name Service Wildcard Reflection", "amplification", "host_port", "packets", "p3", []string{"raw_socket", "source_spoof"}, map[string]OptionField{"netbios.name": {Type: "string", Default: "*"}, "netbios.qtype": {Type: "enum", Enum: []string{"NBSTAT", "NB"}, Default: "NBSTAT"}, "netbios.suffix": {Type: "int", Default: 0}}),
	spec("coap_amplification", "CoAP Resource Discovery Reflection", "amplification", "host_port", "packets", "p3", []string{"raw_socket", "source_spoof"}, map[string]OptionField{"coap.uri": {Type: "string", Default: "/.well-known/core"}, "coap.method": {Type: "enum", Enum: []string{"GET", "POST", "PUT", "DELETE"}, Default: "GET"}, "coap.confirmable": {Type: "bool", Default: true}, "coap.payload": {Type: "string"}}),
	spec("arp_flood", "ARP Request / Reply Flood", "l2", "host_port", "packets", "p3", []string{"raw_socket", "l2_access"}, map[string]OptionField{"l2.interface": {Type: "string", Required: true}, "l2.src_mac": {Type: "string"}, "l2.dst_mac": {Type: "string"}, "arp.op": {Type: "enum", Enum: []string{"request", "reply"}, Default: "request"}, "arp.sender_mac": {Type: "string"}, "arp.sender_ip": {Type: "string"}}),
	spec("arp_cache_poison", "ARP Cache Poison Reply Flood", "l2", "host_port", "packets", "p3", []string{"raw_socket", "l2_access"}, map[string]OptionField{"l2.interface": {Type: "string", Required: true}, "l2.dst_mac": {Type: "string", Required: true, Description: "victim Ethernet MAC"}, "arp.gateway_ip": {Type: "string", Required: true}, "arp.victim_ip": {Type: "string", Description: "defaults to target host"}, "arp.spoof_mac": {Type: "string", Description: "defaults to interface source MAC"}}),
	spec("dhcp_starvation", "DHCPv4 Address Pool Starvation", "l2", "host_port", "packets", "p3", []string{"raw_socket", "l2_access"}, map[string]OptionField{"l2.interface": {Type: "string", Required: true}, "l2.src_mac": {Type: "string"}, "dhcp.client_mac": {Type: "string"}}),
	spec("stp_bpdu_flood", "STP Configuration BPDU Flood", "l2", "host_port", "packets", "p3", []string{"raw_socket", "l2_access"}, map[string]OptionField{"l2.interface": {Type: "string", Required: true}, "l2.src_mac": {Type: "string"}, "stp.root_mac": {Type: "string"}, "stp.root_priority": {Type: "int", Default: 32768}, "stp.bridge_priority": {Type: "int", Default: 32768}}),
	spec("lldp_flood", "LLDP Neighbor Table Exhaustion", "l2", "host_port", "packets", "p3", []string{"raw_socket", "l2_access"}, map[string]OptionField{"l2.interface": {Type: "string", Required: true}, "l2.src_mac": {Type: "string"}, "lldp.chassis_id": {Type: "string"}, "lldp.port_id": {Type: "string"}, "lldp.system_name": {Type: "string", Default: "RainCough"}, "lldp.ttl": {Type: "int", Default: 120}}),
	spec("cdp_flood", "CDP Neighbor Table Exhaustion", "l2", "host_port", "packets", "p3", []string{"raw_socket", "l2_access"}, map[string]OptionField{"l2.interface": {Type: "string", Required: true}, "l2.src_mac": {Type: "string"}, "cdp.device_id": {Type: "string", Default: "RainCough"}, "cdp.port_id": {Type: "string"}, "cdp.software_version": {Type: "string", Default: "RainCough CDP 1.0"}, "cdp.platform": {Type: "string", Default: "RainCough"}, "cdp.ttl": {Type: "int", Default: 180}, "cdp.capabilities": {Type: "int", Default: 8}}),
	spec("vrrp_hsrp_flood", "VRRPv2 / HSRPv1 First-Hop Redundancy Flood", "l2", "host_port", "packets", "p3", []string{"raw_socket", "l2_access"}, map[string]OptionField{"l2.interface": {Type: "string", Required: true}, "l2.src_mac": {Type: "string"}, "vrrp_hsrp.protocol": {Type: "enum", Enum: []string{"vrrp", "hsrp"}, Default: "vrrp"}, "vrrp.vrid": {Type: "int", Default: 1}, "vrrp.priority": {Type: "int", Default: 100}, "vrrp.interval": {Type: "int", Default: 1}, "vrrp.auth": {Type: "string"}, "vrrp.addrs": {Type: "string[]"}, "vrrp.source_ip": {Type: "string"}, "vrrp.src_mac": {Type: "string"}, "hsrp.group": {Type: "int", Default: 1}, "hsrp.priority": {Type: "int", Default: 100}, "hsrp.opcode": {Type: "int", Default: 0}, "hsrp.state": {Type: "int", Default: 16}, "hsrp.hellotime": {Type: "int", Default: 3}, "hsrp.holdtime": {Type: "int", Default: 10}, "hsrp.auth": {Type: "string", Default: "cisco"}, "hsrp.virtual_ip": {Type: "string", Required: true}, "hsrp.source_ip": {Type: "string"}}),
	spec("ospf_hello_flood", "OSPFv2 Hello Flood", "l2", "host_port", "packets", "p3", []string{"raw_socket", "l2_access"}, map[string]OptionField{"l2.interface": {Type: "string", Required: true}, "l2.src_mac": {Type: "string"}, "ospf.source_ip": {Type: "string"}, "ospf.router_id": {Type: "string"}, "ospf.area_id": {Type: "string", Default: "0.0.0.0"}, "ospf.network_mask": {Type: "string", Default: "255.255.255.0"}, "ospf.hello_interval": {Type: "int", Default: 10}, "ospf.dead_interval": {Type: "int", Default: 40}, "ospf.router_priority": {Type: "int", Default: 1}, "ospf.designated_router": {Type: "string", Default: "0.0.0.0"}, "ospf.backup_designated_router": {Type: "string", Default: "0.0.0.0"}, "ospf.neighbors": {Type: "string[]"}}),
	spec("smtp_handshake_flood", "SMTP Handshake Flood", "protocol", "host_port", "connections", "p2", []string{"socket"}, map[string]OptionField{"protocol.hold_seconds": {Type: "int", Default: 20}, "protocol.banner": {Type: "string", Default: "EHLO flood.test\\r\\n"}}),
	spec("ssh_handshake_flood", "SSH Handshake Flood", "protocol", "host_port", "connections", "p2", []string{"socket"}, map[string]OptionField{"protocol.hold_seconds": {Type: "int", Default: 20}}),
	spec("ftp_handshake_flood", "FTP Handshake Flood", "protocol", "host_port", "connections", "p2", []string{"socket"}, map[string]OptionField{"protocol.hold_seconds": {Type: "int", Default: 20}}),
	spec("redis_handshake_flood", "Redis Handshake Flood", "protocol", "host_port", "connections", "p2", []string{"socket"}, map[string]OptionField{"protocol.hold_seconds": {Type: "int", Default: 20}}),
	spec("mysql_handshake_flood", "MySQL Handshake Flood", "protocol", "host_port", "connections", "p2", []string{"socket"}, map[string]OptionField{"protocol.hold_seconds": {Type: "int", Default: 20}}),
	spec("mqtt_connect_flood", "MQTT Connect Flood", "protocol", "host_port", "connections", "p2", []string{"socket"}, map[string]OptionField{"protocol.hold_seconds": {Type: "int", Default: 20}}),
	spec("smb_negotiate_flood", "SMB Negotiate Flood", "protocol", "host_port", "connections", "p2", []string{"socket"}, map[string]OptionField{"protocol.hold_seconds": {Type: "int", Default: 20}}),
	spec("ldap_bind_flood", "LDAP Bind Flood", "protocol", "host_port", "connections", "p2", []string{"socket"}, map[string]OptionField{"protocol.hold_seconds": {Type: "int", Default: 20}}),
	spec("rdp_handshake_flood", "RDP Handshake Flood", "protocol", "host_port", "connections", "p2", []string{"socket"}, map[string]OptionField{"protocol.hold_seconds": {Type: "int", Default: 20}}),
	spec("sip_options_flood", "SIP OPTIONS Flood", "protocol", "host_port", "requests", "p2", []string{"udp"}, map[string]OptionField{"protocol.method": {Type: "string", Default: "OPTIONS"}}),
	spec("rtsp_describe_flood", "RTSP DESCRIBE Flood", "protocol", "host_port", "requests", "p2", []string{"socket"}, map[string]OptionField{"protocol.url": {Type: "string", Default: "rtsp://target/"}}),
	spec("radius_flood", "RADIUS Access-Request Flood", "protocol", "host_port", "packets", "p2", []string{"udp"}, map[string]OptionField{"protocol.username": {Type: "string", Default: "flood"}}),
	spec("sip_invite_flood", "SIP INVITE Flood", "protocol", "host_port", "requests", "p2", []string{"udp"}, map[string]OptionField{"protocol.caller": {Type: "string", Default: "flood"}}),
	spec("amqp_open_flood", "AMQP Open Flood", "protocol", "host_port", "connections", "p2", []string{"socket"}, map[string]OptionField{"protocol.hold_seconds": {Type: "int", Default: 20}}),
	spec("diameter_flood", "Diameter Flood", "protocol", "host_port", "packets", "p2", []string{"socket"}, map[string]OptionField{"protocol.command_code": {Type: "int", Default: 257}}),
	spec("kerberos_asreq_flood", "Kerberos AS-REQ Flood", "protocol", "host_port", "packets", "p2", []string{"udp"}, map[string]OptionField{"protocol.principal": {Type: "string", Default: "flood"}}),
	spec("ike_isakmp_flood", "IKE/ISAKMP Flood", "protocol", "host_port", "packets", "p2", []string{"udp"}, map[string]OptionField{"protocol.exchange_type": {Type: "int", Default: 2}}),
	spec("bgp_session_exhaust", "BGP Session Exhaust", "protocol", "host_port", "connections", "p2", []string{"socket"}, map[string]OptionField{"protocol.asn": {Type: "int", Default: 65000}}),
	spec("mongodb_handshake_flood", "MongoDB Handshake Flood", "protocol", "host_port", "connections", "p2", []string{"socket"}, map[string]OptionField{"protocol.hold_seconds": {Type: "int", Default: 20}}),
}

// MethodSpecs returns only specs whose requirements are actually available.
func MethodSpecs(caps DDoSCaps) []MethodSpec {
	out := make([]MethodSpec, 0, len(methodSpecs))
	for _, sp := range methodSpecs {
		if methodAvailable(sp, caps) {
			out = append(out, sp)
		}
	}
	return out
}

func methodAvailable(sp MethodSpec, c DDoSCaps) bool {
	for _, r := range sp.Requires {
		switch r {
		case "http":
			if !c.HTTPServer {
				return false
			}
		case "tls":
			if !c.TLS {
				return false
			}
		case "socket", "udp", "dns", "websocket":
			if r == "udp" && runtime.GOOS == "windows" { /* UDP is available on Windows */
			}
		case "http2":
			if !c.HTTP2 {
				return false
			}
		case "grpc":
			if !c.GRPC {
				return false
			}
		case "raw_socket":
			if !c.RawSocket {
				return false
			}
		case "raw_hdrincl":
			if !c.RawSocket || !fullRawPacketSupported() {
				return false
			}
		case "ipv6_raw":
			if !c.IPv6Raw {
				return false
			}
		case "ipv6_raw_hdrincl":
			if !c.IPv6RawHdrincl {
				return false
			}
		case "source_spoof":
			if !c.CanSpoofSource {
				return false
			}
		case "ipv6":
			if !c.IPv6 {
				return false
			}
		case "l2_access":
			if !c.L2Access {
				return false
			}
		case "quic":
			if !c.QUIC {
				return false
			}
		case "http3":
			if !c.HTTP3 {
				return false
			}
		case "resource":
			if !c.Resource {
				return false
			}
		case "tls_renegotiation":
			if !c.TLSRenegotiation {
				return false
			}
		}
	}
	return true
}

func AvailableMethodIDs(caps DDoSCaps) []string {
	specs := MethodSpecs(caps)
	out := make([]string, 0, len(specs))
	for _, sp := range specs {
		out = append(out, sp.ID)
	}
	return out
}

func UnavailableMethods(caps DDoSCaps) []UnavailableMethod {
	avail := map[string]bool{}
	for _, sp := range MethodSpecs(caps) {
		avail[sp.ID] = true
	}
	out := []UnavailableMethod{}
	for _, sp := range methodSpecs {
		if !avail[sp.ID] {
			reason := "required capability unavailable"
			for _, r := range sp.Requires {
				switch r {
				case "raw_socket":
					reason = caps.RawSocketReason
				case "source_spoof":
					reason = caps.SourceSpoofReason
				case "l2_access":
					reason = caps.L2Reason
				case "ipv6_raw_hdrincl":
					reason = caps.IPv6RawHdrinclReason
				case "tls_renegotiation":
					reason = caps.TLSRenegotiationReason
				}
			}
			out = append(out, UnavailableMethod{ID: sp.ID, Reason: reason})
		}
	}
	return out
}

func AllMethodSpecs() []MethodSpec {
	return append([]MethodSpec(nil), methodSpecs...)
}

func LookupSpec(id string) (MethodSpec, bool) {
	for _, sp := range methodSpecs {
		if sp.ID == id {
			return sp, true
		}
	}
	return MethodSpec{}, false
}
