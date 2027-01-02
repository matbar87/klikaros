package netcfg

import (
	"strings"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func TestWifiTxt(t *testing.T) {
	c, ok := parseWifiTxt("\uFEFF# komentarz\r\nsiec = Mój dom \r\nhaslo=a=b cd12\r\n")
	if !ok || c.SSID != "Mój dom" || c.Password != "a=b cd12" {
		t.Fatalf("%+v %v", c, ok)
	}
	if _, ok := parseWifiTxt("nic"); ok {
		t.Fatal("pusty plik")
	}
}

func TestConf(t *testing.T) {
	s, err := clientConf(Creds{"zła\"\n}", "tajne\"haslo"})
	if err != nil || strings.Contains(s, "tajne") || strings.Count(s, "\n}") != 1 {
		t.Fatalf("%v\n%s", err, s)
	}
	// Wektor z normy IEEE 802.11i.
	if psk("IEEE", "password") != "f42c6fc52df0ebef9ebb4b90b38a5f902e83fe1b135a70e23aed762e9710a12e" {
		t.Fatal("psk")
	}
	for _, c := range []Creds{{"", "12345678"}, {"x", "krótkie"[:5]}, {strings.Repeat("x", 33), "12345678"}, {"x", "1234567\n8"}} {
		if _, err := clientConf(c); err == nil {
			t.Errorf("przyjęto %+v", c)
		}
	}
}

func TestScan(t *testing.T) {
	n := parseScan("bssid / frequency / signal level / flags / ssid\n" +
		"aa\t2412\t-70\t[WPA2-PSK-CCMP][ESS]\tM\\xc3\\xb3j dom\nbb\t2437\t-40\t[WPA2-PSK-CCMP][ESS]\tM\\xc3\\xb3j dom\n" +
		"cc\t5180\t-30\t[WPA2-PSK-CCMP][ESS]\tPiatka\ndd\t2462\t-80\t[ESS]\tKawiarnia\nee\t2462\t-80\t[ESS]\t\n")
	if len(n) != 3 || n[0].SSID != "Piatka" || n[1] != (Network{"Mój dom", -40, false}) || !n[2].Open {
		t.Fatalf("%+v", n)
	}
}

func TestDNS(t *testing.T) {
	q := dnsmessage.Message{Header: dnsmessage.Header{ID: 7}, Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName("connectivitycheck.gstatic.com."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET}}}
	b, _ := q.Pack()
	var r dnsmessage.Message
	if err := r.Unpack(dnsReply(b)); err != nil || r.ID != 7 || len(r.Answers) != 1 {
		t.Fatalf("%v %+v", err, r)
	}
	if dnsReply([]byte("smieci")) != nil {
		t.Fatal("odpowiedź na śmieci")
	}
}
