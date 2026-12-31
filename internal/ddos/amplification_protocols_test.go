package ddos

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"testing"
)

func readBER(data []byte) (byte, []byte, []byte, error) {
	if len(data) < 2 {
		return 0, nil, nil, fmt.Errorf("short BER")
	}
	tag := data[0]
	l := int(data[1])
	off := 2
	if l&0x80 != 0 {
		n := l & 0x7f
		if n == 0 || n > 4 || len(data) < 2+n {
			return 0, nil, nil, fmt.Errorf("bad BER length")
		}
		l = 0
		for _, b := range data[2 : 2+n] {
			l = l<<8 | int(b)
		}
		off += n
	}
	if l < 0 || len(data) < off+l {
		return 0, nil, nil, fmt.Errorf("truncated BER value len=%d have=%d", l, len(data)-off)
	}
	return tag, data[off : off+l], data[off+l:], nil
}

func mustBER(t *testing.T, data []byte, wantTag byte) ([]byte, []byte) {
	t.Helper()
	tag, content, rest, err := readBER(data)
	if err != nil {
		t.Fatal(err)
	}
	if wantTag != 0 && tag != wantTag {
		t.Fatalf("BER tag=%02x want=%02x data=%x", tag, wantTag, data)
	}
	return content, rest
}

func berIntegerValue(t *testing.T, data []byte) (int64, []byte) {
	t.Helper()
	content, rest := mustBER(t, data, 0x02)
	if len(content) == 0 || len(content) > 8 {
		t.Fatalf("bad BER integer content %x", content)
	}
	var v int64
	for _, b := range content {
		v = v<<8 | int64(b)
	}
	return v, rest
}

func TestCLDAPSearchRequestEncoding(t *testing.T) {
	p, err := buildAmplificationPayload(ampJob("cldap_amplification", nil))
	if err != nil {
		t.Fatal(err)
	}
	// Deterministic messageID 1 makes the default root-DSE query a stable
	// golden vector shared with the Python implementation.
	const wantHex = "302d020101632804000a01020a0100020100020100010100a310040b6f626a656374436c61737304012a300304012a"
	if hex.EncodeToString(p) != wantHex {
		t.Fatalf("CLDAP golden mismatch:\n got %x\nwant %s", p, wantHex)
	}
	outer, rest := mustBER(t, p, 0x30)
	if len(rest) != 0 {
		t.Fatalf("trailing bytes after LDAPMessage: %x", rest)
	}
	messageID, outer := berIntegerValue(t, outer)
	if messageID != 1 {
		t.Fatalf("messageID=%d", messageID)
	}
	search, outer := mustBER(t, outer, 0x63)
	if len(outer) != 0 {
		t.Fatalf("trailing bytes after SearchRequest: %x", outer)
	}
	base, search := mustBER(t, search, 0x04)
	if len(base) != 0 {
		t.Fatalf("default baseObject=%q", base)
	}
	scope, search := mustBER(t, search, 0x0a)
	if !bytes.Equal(scope, []byte{2}) {
		t.Fatalf("scope=%x", scope)
	}
	deref, search := mustBER(t, search, 0x0a)
	if !bytes.Equal(deref, []byte{0}) {
		t.Fatalf("deref=%x", deref)
	}
	if v, r := berIntegerValue(t, search); v != 0 {
		t.Fatalf("sizeLimit=%d", v)
	} else {
		search = r
	}
	if v, r := berIntegerValue(t, search); v != 0 {
		t.Fatalf("timeLimit=%d", v)
	} else {
		search = r
	}
	typesOnly, search := mustBER(t, search, 0x01)
	if !bytes.Equal(typesOnly, []byte{0}) {
		t.Fatalf("typesOnly=%x", typesOnly)
	}
	filter, search := mustBER(t, search, 0xa3)
	fAttr, filter := mustBER(t, filter, 0x04)
	fVal, filter := mustBER(t, filter, 0x04)
	if string(fAttr) != "objectClass" || string(fVal) != "*" || len(filter) != 0 {
		t.Fatalf("filter attr=%q value=%q rest=%x", fAttr, fVal, filter)
	}
	attributes, search := mustBER(t, search, 0x30)
	attr, attributes := mustBER(t, attributes, 0x04)
	if string(attr) != "*" || len(attributes) != 0 || len(search) != 0 {
		t.Fatalf("attributes=%q rest=%x searchRest=%x", attr, attributes, search)
	}
}

func TestCLDAPOptionsAndValidation(t *testing.T) {
	p, err := buildAmplificationPayload(ampJob("cldap_amplification", map[string]any{
		"cldap": map[string]any{
			"base_dn": "dc=example,dc=com", "scope": float64(1), "deref": float64(3),
			"filter": "(cn=admin)", "attributes": []any{"cn", "mail"},
		},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, rest, err := readBER(p); err != nil || len(rest) != 0 {
		t.Fatalf("invalid custom CLDAP BER: %v rest=%x", err, rest)
	}
	for _, want := range []string{"dc=example,dc=com", "cn", "admin", "mail"} {
		if !bytes.Contains(p, []byte(want)) {
			t.Fatalf("custom CLDAP payload missing %q: %x", want, p)
		}
	}
	bad := []map[string]any{
		{"cldap": map[string]any{"scope": float64(3)}},
		{"cldap": map[string]any{"deref": float64(4)}},
		{"cldap": map[string]any{"filter": "(&(a=b)(c=d))"}},
		{"cldap": map[string]any{"filter": "(noequals)"}},
		{"cldap": map[string]any{"attributes": []any{""}}},
		{"cldap": map[string]any{"attributes": makeAnySlice(33, "x")}},
	}
	for i, opts := range bad {
		if _, err := buildAmplificationPayload(ampJob("cldap_amplification", opts)); err == nil {
			t.Fatalf("invalid CLDAP option set %d accepted", i)
		}
	}
}

func makeAnySlice(n int, v any) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = v
	}
	return out
}

func parseSNMPRequest(t *testing.T, p []byte) (version int64, community string, requestID, nonRep, maxRep int64, oids [][]byte) {
	t.Helper()
	msg, rest := mustBER(t, p, 0x30)
	if len(rest) != 0 {
		t.Fatalf("trailing SNMP bytes: %x", rest)
	}
	version, msg = berIntegerValue(t, msg)
	comm, msg := mustBER(t, msg, 0x04)
	pdu, rest := mustBER(t, msg, 0xa5)
	if len(rest) != 0 {
		t.Fatalf("unexpected trailing bytes after SNMP GetBulk PDU: %x", rest)
	}
	requestID, pdu = berIntegerValue(t, pdu)
	nonRep, pdu = berIntegerValue(t, pdu)
	maxRep, pdu = berIntegerValue(t, pdu)
	bindings, rest := mustBER(t, pdu, 0x30)
	if len(rest) != 0 {
		t.Fatalf("bad SNMP varbind container")
	}
	for len(bindings) > 0 {
		var vb []byte
		vb, bindings = mustBER(t, bindings, 0x30)
		oid, vb := mustBER(t, vb, 0x06)
		null, vb := mustBER(t, vb, 0x05)
		if len(vb) != 0 || len(null) != 0 {
			t.Fatalf("bad SNMP varbind remainder: %x", vb)
		}
		oids = append(oids, append([]byte(nil), oid...))
	}
	return version, string(comm), requestID, nonRep, maxRep, oids
}

func TestSNMPGetBulkEncoding(t *testing.T) {
	p, err := buildAmplificationPayload(ampJob("snmp_amplification", nil))
	if err != nil {
		t.Fatal(err)
	}
	version, community, reqID, nonRep, maxRep, oids := parseSNMPRequest(t, p)
	if version != 1 || community != "public" || reqID < 0 || reqID > 0x7fffffff || nonRep != 0 || maxRep != 50 {
		t.Fatalf("bad SNMP defaults: version=%d community=%q req=%d nonRep=%d maxRep=%d", version, community, reqID, nonRep, maxRep)
	}
	if len(oids) != 1 || !bytes.Equal(oids[0], []byte{0x2b, 0x06, 0x01, 0x02, 0x01}) {
		t.Fatalf("default OID encoding: %x", oids)
	}
	p, err = buildAmplificationPayload(ampJob("snmp_amplification", map[string]any{
		"snmp": map[string]any{"community": "monitor", "max_repetitions": float64(100), "oids": []any{"1.3.6.1.4.1.9.9.46.1.3.1.1.4", "1.3.6.1.2.1.1.5.0"}},
	}))
	if err != nil {
		t.Fatal(err)
	}
	version, community, _, _, maxRep, oids = parseSNMPRequest(t, p)
	if version != 1 || community != "monitor" || maxRep != 100 || len(oids) != 2 {
		t.Fatalf("bad custom SNMP request: version=%d community=%q maxRep=%d oids=%x", version, community, maxRep, oids)
	}
	// 1.3.6.1.4.1.9.9.46.1.3.1.1.4 -> 2b 06 01 04 01 09 09 2e 01 03 01 01 04
	if !bytes.Equal(oids[0], []byte{0x2b, 0x06, 0x01, 0x04, 0x01, 0x09, 0x09, 0x2e, 0x01, 0x03, 0x01, 0x01, 0x04}) {
		t.Fatalf("custom OID encoding: %x", oids[0])
	}
	bad := []map[string]any{
		{"snmp": map[string]any{"max_repetitions": float64(0)}},
		{"snmp": map[string]any{"max_repetitions": float64(1001)}},
		{"snmp": map[string]any{"oids": []any{"1.40.1"}}},
		{"snmp": map[string]any{"oids": []any{"3.1"}}},
		{"snmp": map[string]any{"oids": []any{"1.2.notanumber"}}},
		{"snmp": map[string]any{"oids": []any{"1"}}},
		{"snmp": map[string]any{"community": string(bytes.Repeat([]byte{'x'}, 256))}},
	}
	for i, opts := range bad {
		if _, err := buildAmplificationPayload(ampJob("snmp_amplification", opts)); err == nil {
			t.Fatalf("invalid SNMP option set %d accepted", i)
		}
	}
}

func decodeFirstLevelNetBIOS(t *testing.T, qname []byte) []byte {
	t.Helper()
	if len(qname) != 34 || qname[0] != 32 || qname[33] != 0 {
		t.Fatalf("bad first-level NetBIOS name: %x", qname)
	}
	raw := make([]byte, 16)
	for i := range raw {
		hi, lo := qname[1+i*2]-'A', qname[2+i*2]-'A'
		if hi > 15 || lo > 15 {
			t.Fatalf("bad NetBIOS half-byte: %x", qname)
		}
		raw[i] = hi<<4 | lo
	}
	return raw
}

func TestNetBIOSWildcardQuery(t *testing.T) {
	p, err := buildAmplificationPayload(ampJob("netbios_amplification", nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(p) != 50 || p[2] != 0x01 || p[3] != 0x10 || !bytes.Equal(p[4:12], []byte{0, 1, 0, 0, 0, 0, 0, 0}) {
		t.Fatalf("bad NBNS header: %x", p)
	}
	raw := decodeFirstLevelNetBIOS(t, p[12:46])
	if !bytes.Equal(raw, append([]byte{'*'}, make([]byte, 15)...)) {
		t.Fatalf("bad wildcard NetBIOS name: %x", raw)
	}
	if !bytes.Equal(p[46:50], []byte{0x00, 0x21, 0x00, 0x01}) {
		t.Fatalf("bad QTYPE/QCLASS: %x", p[46:50])
	}
	p, err = buildAmplificationPayload(ampJob("netbios_amplification", map[string]any{"netbios": map[string]any{"name": "FILESRV", "suffix": float64(0x1b), "qtype": "NB"}}))
	if err != nil {
		t.Fatal(err)
	}
	raw = decodeFirstLevelNetBIOS(t, p[12:46])
	want := append([]byte("FILESRV"), make([]byte, 8)...)
	want = append(want, 0x1b)
	if !bytes.Equal(raw, want) {
		t.Fatalf("custom NetBIOS name: got %x want %x", raw, want)
	}
	if !bytes.Equal(p[46:50], []byte{0x00, 0x20, 0x00, 0x01}) {
		t.Fatalf("bad NB QTYPE: %x", p[46:50])
	}
	bad := []map[string]any{
		{"netbios": map[string]any{"name": "1234567890123456"}},
		{"netbios": map[string]any{"suffix": float64(256)}},
		{"netbios": map[string]any{"qtype": "A"}},
	}
	for i, opts := range bad {
		if _, err := buildAmplificationPayload(ampJob("netbios_amplification", opts)); err == nil {
			t.Fatalf("invalid NetBIOS option set %d accepted", i)
		}
	}
}

func TestCoAPRequestOptions(t *testing.T) {
	p, err := buildAmplificationPayload(ampJob("coap_amplification", nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(p) != 21 || p[0] != 0x40 || p[1] != 1 {
		t.Fatalf("bad CoAP default header: %x", p)
	}
	want := append([]byte{0xbb}, []byte(".well-known")...)
	want = append(want, 0x04)
	want = append(want, []byte("core")...)
	if !bytes.Equal(p[4:], want) {
		t.Fatalf("bad CoAP Uri-Path options: got %x want %x", p[4:], want)
	}
	p, err = buildAmplificationPayload(ampJob("coap_amplification", map[string]any{"coap": map[string]any{
		"uri": "/sensors/temp?unit=C&limit=5", "method": "POST", "confirmable": false, "payload": "hi",
	}}))
	if err != nil {
		t.Fatal(err)
	}
	if p[0] != 0x50 || p[1] != 2 || !bytes.Equal(p[4:], []byte{0xb7, 's', 'e', 'n', 's', 'o', 'r', 's', 0x04, 't', 'e', 'm', 'p', 0x46, 'u', 'n', 'i', 't', '=', 'C', 0x07, 'l', 'i', 'm', 'i', 't', '=', '5', 0xff, 'h', 'i'}) {
		t.Fatalf("bad custom CoAP request: %x", p)
	}
	p, err = buildAmplificationPayload(ampJob("coap_amplification", map[string]any{"coap": map[string]any{"uri": "/abcdefghijklmnop"}}))
	if err != nil || !bytes.Equal(p[4:], append([]byte{0xbd, 0x03}, []byte("abcdefghijklmnop")...)) {
		t.Fatalf("bad extended CoAP option length: %x err=%v", p, err)
	}
	bad := []map[string]any{
		{"coap": map[string]any{"uri": "no-leading-slash"}},
		{"coap": map[string]any{"method": "PATCH"}},
		{"coap": map[string]any{"payload": string(bytes.Repeat([]byte{'x'}, 1025))}},
	}
	for i, opts := range bad {
		if _, err := buildAmplificationPayload(ampJob("coap_amplification", opts)); err == nil {
			t.Fatalf("invalid CoAP option set %d accepted", i)
		}
	}
}
