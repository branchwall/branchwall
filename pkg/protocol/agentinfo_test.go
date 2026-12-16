package protocol

import (
	"strings"
	"testing"
)

func TestAgentHeader(t *testing.T) {
	h := FormatAgentHeader("v0.4.1", "linux", "amd64")
	a, ok := ParseAgentHeader(h)
	if !ok || a != (AgentInfo{Version: "v0.4.1", OS: "linux", Arch: "amd64"}) {
		t.Fatalf("%q -> %+v %v", h, a, ok)
	}
	if a, ok := ParseAgentHeader("dev"); !ok || a.Version != "dev" || a.OS != "" {
		t.Fatalf("bare version: %+v %v", a, ok)
	}
	for _, bad := range []string{"", " ", "<b>", "v1 linux", "v1 Linux/amd64", "v1 linux/amd64/x", "v1 linux/" + string(make([]byte, 20))} {
		if _, ok := ParseAgentHeader(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
		ok   bool
	}{
		{"0.4.1", "0.4.0", 1, true},
		{"v0.4.0", "0.4.0", 0, true},
		{"0.3.9", "0.4.0", -1, true},
		{"0.10.0", "0.9.0", 1, true},
		{"1", "0.9.9", 1, true},
		{"v0.4.0-rc.1", "0.4.0", 0, true},
		{"v0.4.0-3-gabc123-dirty", "0.4.0", 0, true},
		{"dev", "0.4.0", 0, false},
		{"eb9d5bb", "0.4.0", 0, false},
		{"0.4.0", "", 0, false},
		{"01.2.3", "1.2.3", 0, false},
		{"1.2.3.4", "1.2.3", 0, false},
	}
	for _, c := range cases {
		got, ok := CompareVersions(c.a, c.b)
		if got != c.want || ok != c.ok {
			t.Errorf("CompareVersions(%q, %q) = %d, %v; want %d, %v", c.a, c.b, got, ok, c.want, c.ok)
		}
	}
	if !AgentOutdated("v0.3.0", "0.4.0") || AgentOutdated("dev", "9.9.9") || AgentOutdated("v0.4.0", "0.4.0") || AgentOutdated("v0.1.0", "") {
		t.Fatal("AgentOutdated")
	}
}

func TestJoinCodes(t *testing.T) {
	b := make([]byte, JoinCodeGroups*JoinCodeGroupLen)
	for i := range b {
		b[i] = byte(i * 37)
	}
	c := FormatJoinCode(b)
	if len(c) != len("BWJ-XXXX-XXXX-XXXX") {
		t.Fatalf("code %q", c)
	}
	n, ok := NormalizeJoinCode(c)
	if !ok || n != c {
		t.Fatalf("normalize %q -> %q %v", c, n, ok)
	}
	for in, want := range map[string]string{
		"bwj-abcd-efgh-jkmn":  "BWJ-ABCD-EFGH-JKMN",
		"abcdefghjkmn":        "BWJ-ABCD-EFGH-JKMN",
		" BWJ abcd efgh jkmn": "BWJ-ABCD-EFGH-JKMN",
		"BWJ-OOOO-IIII-LLLL":  "BWJ-0000-1111-1111",
	} {
		if got, ok := NormalizeJoinCode(in); !ok || got != want {
			t.Errorf("%q -> %q %v, want %q", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "BWJ-ABCD", "BWJ-ABCD-EFGH-JKMU", "BWJ-ABCD-EFGH-JKMN-P", "bw_token",
		"BWJ-ACME-ABCD-EFGH-JKM", "BWJ-AC_ME-ABCD-EFGH-JKMN", "BWJ-ABCDEFGHIJKLMNOPQ-ABCD-EFGH-JKMN", "BWJ-ACME"} {
		if _, ok := NormalizeJoinCode(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}

	// Routed codes.
	rc := FormatRoutedJoinCode("K3P", b)
	if rc != "BWJ-K3P-"+strings.TrimPrefix(c, "BWJ-") {
		t.Fatalf("routed code %q", rc)
	}
	for in, want := range map[string]string{
		rc:                        rc,
		"bwj-acme-abcd-efgh-jkmn": "BWJ-ACME-ABCD-EFGH-JKMN",
		"acme abcdefghjkmn":       "BWJ-ACME-ABCD-EFGH-JKMN",
		"BWJ-ACME-OOOO-IIII-LLLL": "BWJ-ACME-0000-1111-1111",
		"BWJ-OIL-ABCD-EFGH-JKMN":  "BWJ-OIL-ABCD-EFGH-JKMN", // the route is not read as digits
	} {
		if got, ok := NormalizeJoinCode(in); !ok || got != want {
			t.Errorf("%q -> %q %v, want %q", in, got, ok, want)
		}
	}
	for in, want := range map[string]string{rc: "K3P", c: "", "acme abcdefghjkmn": "ACME", "abcdefghjkmn": ""} {
		if got, ok := JoinCodeRoute(in); !ok || got != want {
			t.Errorf("JoinCodeRoute(%q) = %q %v, want %q", in, got, ok, want)
		}
	}
	if _, ok := JoinCodeRoute("nope"); ok {
		t.Error("JoinCodeRoute accepted junk")
	}
}
