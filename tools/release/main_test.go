package main

import "testing"

func TestSemverOrder(t *testing.T) {
	// Increasing precedence, from semver.org section 11.
	order := []string{"v0.9.9", "v1.0.0-alpha", "v1.0.0-alpha.1", "v1.0.0-alpha.beta", "v1.0.0-beta",
		"v1.0.0-beta.2", "v1.0.0-beta.11", "v1.0.0-rc.1", "v1.0.0", "v1.0.1", "v1.2.0", "v1.10.0", "v2.0.0"}
	for i := range order {
		for j := range order {
			a, okA := parseSemver(order[i])
			b, okB := parseSemver(order[j])
			if !okA || !okB {
				t.Fatalf("parse %s %s", order[i], order[j])
			}
			want := cmpUint(uint64(i), uint64(j))
			if got := compare(a, b); got != want {
				t.Errorf("compare(%s, %s) = %d, want %d", order[i], order[j], got, want)
			}
		}
	}
	a, _ := parseSemver("v1.0.0+build.5")
	b, _ := parseSemver("v1.0.0")
	if compare(a, b) != 0 {
		t.Error("build metadata must not affect precedence")
	}
}

func TestSemverRejects(t *testing.T) {
	for _, s := range []string{"1.0.0", "v1.0", "v01.0.0", "v1.0.0-", "v1.0.0-01", "v1.0.0-a..b", "v1.0.0 ", "vx.y.z", "v1.0.0-rc.1+"} {
		if _, ok := parseSemver(s); ok {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestSection(t *testing.T) {
	text := "# Changelog\n\n## Unreleased\n\n- next\n\n## [v0.2.0] - 2026-12-20\n\n- two\n\n## v0.1.0\n\n### Added\n- one\n"
	if got, ok := section(text, "v0.2.0"); !ok || got != "- two" {
		t.Errorf("v0.2.0: %q %v", got, ok)
	}
	if got, ok := section(text, "v0.1.0"); !ok || got != "### Added\n- one" {
		t.Errorf("v0.1.0: %q %v", got, ok)
	}
	if _, ok := section(text, "v0.1"); ok {
		t.Error("v0.1 matched v0.1.0")
	}
	if _, ok := section(text, "v0.3.0"); ok {
		t.Error("missing version found")
	}
}
