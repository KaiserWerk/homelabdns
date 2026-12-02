package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"
)

func TestBuildDNSResponseForKnownHost(t *testing.T) {
	srv := testServer()
	query := layers.DNS{
		ID: 0x1234,
		RD: true,
		Questions: []layers.DNSQuestion{{
			Name:  []byte("myhost"),
			Type:  layers.DNSTypeA,
			Class: layers.DNSClassIN,
		}},
	}

	response := responseForQuery(t, srv, query)
	if response.ID != query.ID || !response.QR {
		t.Fatalf("response did not preserve query identity: %#v", response)
	}
	if response.ResponseCode != layers.DNSResponseCodeNoErr {
		t.Fatalf("unexpected response code: %s", response.ResponseCode)
	}
	if len(response.Answers) != 1 {
		t.Fatalf("got %d answers, want 1", len(response.Answers))
	}
	if got := response.Answers[0].IP.String(); got != "127.0.0.1" {
		t.Fatalf("got address %q, want 127.0.0.1", got)
	}
	if got := response.Answers[0].TTL; got != srv.ttl {
		t.Fatalf("got TTL %d, want %d", got, srv.ttl)
	}
}

func TestBuildDNSResponseUsesRecordTTLWhenSet(t *testing.T) {
	recordTTL := uint32(42)
	srv := &server{
		ttl: 300,
		records: map[string]Record{
			"myhost": {Addresses: Addresses{net.ParseIP("127.0.0.1")}, TTL: &recordTTL},
		},
	}

	response := responseForQuery(t, srv, layers.DNS{
		Questions: []layers.DNSQuestion{{
			Name:  []byte("myhost"),
			Type:  layers.DNSTypeA,
			Class: layers.DNSClassIN,
		}},
	})

	if len(response.Answers) != 1 {
		t.Fatalf("got %d answers, want 1", len(response.Answers))
	}
	if got := response.Answers[0].TTL; got != recordTTL {
		t.Fatalf("got TTL %d, want %d", got, recordTTL)
	}
}

func TestBuildDNSResponseForUnknownHost(t *testing.T) {
	response := responseForQuery(t, testServer(), layers.DNS{
		Questions: []layers.DNSQuestion{{
			Name:  []byte("unknown"),
			Type:  layers.DNSTypeA,
			Class: layers.DNSClassIN,
		}},
	})

	if response.ResponseCode != layers.DNSResponseCodeNXDomain {
		t.Fatalf("got response code %s, want NXDOMAIN", response.ResponseCode)
	}
	if len(response.Answers) != 0 {
		t.Fatalf("got %d answers for an unknown host", len(response.Answers))
	}
}

func TestBuildDNSResponseIgnoresHostNameCase(t *testing.T) {
	response := responseForQuery(t, testServer(), layers.DNS{
		Questions: []layers.DNSQuestion{{
			Name:  []byte("MYHOST"),
			Type:  layers.DNSTypeA,
			Class: layers.DNSClassIN,
		}},
	})

	if len(response.Answers) != 1 {
		t.Fatalf("got %d answers, want 1", len(response.Answers))
	}
	if !response.Answers[0].IP.Equal(net.ParseIP("127.0.0.1")) {
		t.Fatalf("got address %s", response.Answers[0].IP)
	}
}

func TestBuildDNSResponseForIPv6(t *testing.T) {
	response := responseForQuery(t, testServer(), layers.DNS{
		Questions: []layers.DNSQuestion{{
			Name:  []byte("dual"),
			Type:  layers.DNSTypeAAAA,
			Class: layers.DNSClassIN,
		}},
	})

	if len(response.Answers) != 1 {
		t.Fatalf("got %d answers, want 1", len(response.Answers))
	}
	if got := response.Answers[0].IP.String(); got != "2001:db8::10" {
		t.Fatalf("got address %q", got)
	}
}

func TestBuildDNSResponseHasNoDataForDifferentAddressType(t *testing.T) {
	response := responseForQuery(t, testServer(), layers.DNS{
		Questions: []layers.DNSQuestion{{
			Name:  []byte("myhost"),
			Type:  layers.DNSTypeAAAA,
			Class: layers.DNSClassIN,
		}},
	})

	if response.ResponseCode != layers.DNSResponseCodeNoErr {
		t.Fatalf("got response code %s, want NOERROR", response.ResponseCode)
	}
	if len(response.Answers) != 0 {
		t.Fatalf("got %d answers, want 0", len(response.Answers))
	}
}

func TestBuildDNSResponseForCNAME(t *testing.T) {
	response := responseForQuery(t, testServer(), layers.DNS{
		Questions: []layers.DNSQuestion{{
			Name:  []byte("alias"),
			Type:  layers.DNSTypeA,
			Class: layers.DNSClassIN,
		}},
	})

	if len(response.Answers) != 2 {
		t.Fatalf("got %d answers, want CNAME and A", len(response.Answers))
	}
	if got := string(response.Answers[0].CNAME); got != "myhost" {
		t.Fatalf("got CNAME %q, want myhost", got)
	}
	if got := response.Answers[1].IP.String(); got != "127.0.0.1" {
		t.Fatalf("got address %q, want 127.0.0.1", got)
	}
	if got := string(response.Answers[1].Name); got != "myhost" {
		t.Fatalf("got target owner %q, want myhost", got)
	}
}

func TestBuildDNSResponseForTXT(t *testing.T) {
	response := responseForQuery(t, testServer(), layers.DNS{
		Questions: []layers.DNSQuestion{{
			Name:  []byte("info"),
			Type:  layers.DNSTypeTXT,
			Class: layers.DNSClassIN,
		}},
	})

	if len(response.Answers) != 1 {
		t.Fatalf("got %d answers, want 1", len(response.Answers))
	}
	got := response.Answers[0].TXTs
	if len(got) != 2 || string(got[0]) != "home lab" || string(got[1]) != "v=1" {
		t.Fatalf("got TXT values %q", got)
	}
}

func TestLoadServer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "records.yaml")
	err := os.WriteFile(path, []byte(`
ttl: 120
records:
  Router.Home.: 192.168.1.1
  nas.home:
    - 192.168.1.2
    - 2001:db8::2
  alias.home:
    cname: nas.home
    ttl: 30
  info.home:
    txt:
      - "home lab"
      - "v=1"
`), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	srv, err := loadServer(path)
	if err != nil {
		t.Fatalf("load server: %v", err)
	}
	if srv.ttl != 120 {
		t.Fatalf("got TTL %d, want 120", srv.ttl)
	}
	if got := srv.records["router.home"].Addresses[0].String(); got != "192.168.1.1" {
		t.Fatalf("got router address %q", got)
	}
	if got := len(srv.records["nas.home"].Addresses); got != 2 {
		t.Fatalf("got %d NAS addresses, want 2", got)
	}
	if got := srv.records["alias.home"].CNAME; got != "nas.home" {
		t.Fatalf("got CNAME %q", got)
	}
	if got := srv.records["alias.home"].TTL; got == nil || *got != 30 {
		t.Fatalf("got TTL %v, want 30", got)
	}
	if got := len(srv.records["info.home"].TXT); got != 2 {
		t.Fatalf("got %d TXT values, want 2", got)
	}
}

func TestLoadServerRejectsCNAMEWithOtherRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "records.yaml")
	if err := os.WriteFile(path, []byte(`
records:
  bad.home:
    cname: target.home
    addresses: 192.168.1.2
`), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := loadServer(path); err == nil {
		t.Fatal("expected CNAME combined with addresses to fail")
	}
}

func TestLoadServerRejectsLongTXT(t *testing.T) {
	path := filepath.Join(t.TempDir(), "records.yaml")
	data := "records:\n  bad.home:\n    txt: " + strings.Repeat("x", 256) + "\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := loadServer(path); err == nil {
		t.Fatal("expected long TXT value to fail")
	}
}

func TestLoadServerRejectsUnknownRecordField(t *testing.T) {
	path := filepath.Join(t.TempDir(), "records.yaml")
	if err := os.WriteFile(path, []byte("records:\n  bad.home:\n    typo: value\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := loadServer(path); err == nil {
		t.Fatal("expected unknown field to fail")
	}
}

func TestAddressRecordShorthandStillLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "records.yaml")
	if err := os.WriteFile(path, []byte("records:\n  host.home: 192.168.1.2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv, err := loadServer(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(srv.records["host.home"].Addresses); got != 1 {
		t.Fatalf("got %d addresses, want 1", got)
	}
}

func TestLoadServerRejectsInvalidAddress(t *testing.T) {
	path := filepath.Join(t.TempDir(), "records.yaml")
	if err := os.WriteFile(path, []byte("records:\n  bad.home: not-an-ip\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := loadServer(path); err == nil {
		t.Fatal("expected invalid address to fail")
	}
}

func testServer() *server {
	return &server{
		ttl: 300,
		records: map[string]Record{
			"myhost": {Addresses: Addresses{net.ParseIP("127.0.0.1")}},
			"dual": {Addresses: Addresses{
				net.ParseIP("192.0.2.10"),
				net.ParseIP("2001:db8::10"),
			}},
			"alias": {CNAME: "myhost"},
			"info": {
				TXT: TextValues{"home lab", "v=1"},
			},
		},
	}
}

func responseForQuery(t *testing.T, srv *server, query layers.DNS) *layers.DNS {
	t.Helper()
	buffer := gopacket.NewSerializeBuffer()
	if err := query.SerializeTo(buffer, gopacket.SerializeOptions{FixLengths: true}); err != nil {
		t.Fatalf("serialize query: %v", err)
	}

	wireResponse, err := srv.buildDNSResponse(buffer.Bytes())
	if err != nil {
		t.Fatalf("build response: %v", err)
	}
	response := &layers.DNS{}
	if err := response.DecodeFromBytes(wireResponse, gopacket.NilDecodeFeedback); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	return response
}
