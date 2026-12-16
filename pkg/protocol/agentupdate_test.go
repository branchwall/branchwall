package protocol

import "testing"

func TestAgentBuildHeader(t *testing.T) {
	h := FormatAgentBuildHeader(AgentSourceOfficial, "0123456789ABCDEF0123456789abcdef01234567")
	if h != "official 0123456789ab" {
		t.Fatalf("format: %q", h)
	}
	if FormatAgentBuildHeader(AgentSourceSelfBuilt, "not-hex") != "self-built" {
		t.Fatal("bad commit kept")
	}
	src, c, ok := ParseAgentBuildHeader(h)
	if !ok || src != "official" || c != "0123456789ab" {
		t.Fatalf("parse: %q %q %v", src, c, ok)
	}
	for _, bad := range []string{"", "pirate", "official xyz", "official 01234567 x", "official <b>"} {
		if _, _, ok := ParseAgentBuildHeader(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestAgentAssetsAndChecksums(t *testing.T) {
	for _, c := range [][2]string{{"linux", "amd64"}, {"windows", "amd64"}, {"darwin", "arm64"}} {
		n := AgentAssetName(c[0], c[1])
		if os, arch, ok := ParseAgentAssetName(n); !ok || os != c[0] || arch != c[1] {
			t.Errorf("%s: %s %s %v", n, os, arch, ok)
		}
	}
	for _, bad := range []string{"branchwall-agent_windows_amd64", "branchwall-agent_linux_amd64.exe", "branchwall-server_linux_amd64", "branchwall-agent_linux_amd64/../x"} {
		if _, _, ok := ParseAgentAssetName(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
	sums := ParseChecksums([]byte("ABCDEF0123456789abcdef0123456789abcdef0123456789abcdef0123456789  a\n" +
		"0000000000000000000000000000000000000000000000000000000000000000 *b\nshort  c\n\n"))
	if len(sums) != 2 || sums["a"] != "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789" || sums["b"] == "" {
		t.Fatalf("%v", sums)
	}
	for p, ok := range map[AgentUpdatePolicy]bool{{}: true, {Mode: "notify"}: true, {Mode: "off", Pin: "v1.2.3"}: true,
		{Mode: "never"}: false, {Pin: "latest"}: false, {Pin: "v1.2.3 x"}: false} {
		if (p.Validate() == nil) != ok {
			t.Errorf("%+v: %v", p, p.Validate())
		}
	}
	if !IsPrerelease("v1.0.0-rc.1") || IsPrerelease("v1.0.0") {
		t.Fatal("IsPrerelease")
	}
}
