package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const testChangelog = "# Changelog\n\nIntro.\n\n## Unreleased\n\nPending changes are in [changelog.d/](changelog.d/).\n\n### Fixed\n- left over from before fragments\n\n## v0.1.0 (2026-12-16)\n\n### Added\n- one\n"

func TestGatherFragments(t *testing.T) {
	dir := t.TempDir()
	cl, frag := filepath.Join(dir, "CHANGELOG.md"), filepath.Join(dir, "changelog.d")
	writeFiles(t, dir, map[string]string{
		"CHANGELOG.md":           testChangelog,
		"changelog.d/README.md":  "### Fixed\n- not a fragment\n",
		"changelog.d/b-zoom.md":  "### Changed\n- zoom stops at x3\n  on 1440p\n\n### Fixed\n- b fix\n",
		"changelog.d/a-icon.md":  "### Fixed\n- a fix\n",
		"changelog.d/c-build.md": "### Build\n- Go 1.28\n",
	})
	var out strings.Builder
	if err := gather(cl, frag, "v0.2.0", "2026-12-20", false, &out); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(cl)
	want := "# Changelog\n\nIntro.\n\n## Unreleased\n\nPending changes are in [changelog.d/](changelog.d/).\n\n" +
		"## v0.2.0 (2026-12-20)\n\n### Changed\n- zoom stops at x3\n  on 1440p\n\n### Fixed\n- left over from before fragments\n- a fix\n- b fix\n\n### Build\n- Go 1.28\n\n" +
		"## v0.1.0 (2026-12-16)\n\n### Added\n- one\n"
	if string(b) != want {
		t.Errorf("CHANGELOG.md:\n%s\nwant:\n%s", b, want)
	}
	left, _ := fragments(frag)
	if len(left) != 0 {
		t.Errorf("fragments left: %v", left)
	}
	if _, err := os.Stat(filepath.Join(frag, "README.md")); err != nil {
		t.Error("README.md was removed")
	}
	if got, ok := section(string(b), "v0.2.0"); !ok || !strings.HasPrefix(got, "### Changed") {
		t.Errorf("notes: %q", got)
	}
	// Gathering the same version again is refused.
	if err := gather(cl, frag, "v0.2.0", "2026-12-20", false, &out); err == nil {
		t.Error("second gather of v0.2.0 accepted")
	}
}

func TestGatherDryRunChangesNothing(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"CHANGELOG.md": testChangelog, "changelog.d/x.md": "### Fixed\n- x\n"})
	var out strings.Builder
	if err := gather(filepath.Join(dir, "CHANGELOG.md"), filepath.Join(dir, "changelog.d"), "v0.2.0", "2026-12-20", true, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "## v0.2.0 (2026-12-20)\n\n### Fixed\n- left over from before fragments\n- x") {
		t.Errorf("dry run printed:\n%s", out.String())
	}
	b, _ := os.ReadFile(filepath.Join(dir, "CHANGELOG.md"))
	if string(b) != testChangelog {
		t.Error("dry run changed CHANGELOG.md")
	}
	if _, err := os.Stat(filepath.Join(dir, "changelog.d/x.md")); err != nil {
		t.Error("dry run removed a fragment")
	}
}

func TestGatherRefusesBadFragments(t *testing.T) {
	for name, body := range map[string]string{
		"no heading":      "- orphan\n",
		"unknown heading": "### Misc\n- x\n",
		"no items":        "### Fixed\n",
	} {
		dir := t.TempDir()
		writeFiles(t, dir, map[string]string{"CHANGELOG.md": testChangelog, "changelog.d/bad.md": body})
		var out strings.Builder
		if err := gather(filepath.Join(dir, "CHANGELOG.md"), filepath.Join(dir, "changelog.d"), "v0.2.0", "2026-12-20", false, &out); err == nil {
			t.Errorf("%s: accepted", name)
		}
		b, _ := os.ReadFile(filepath.Join(dir, "CHANGELOG.md"))
		if string(b) != testChangelog {
			t.Errorf("%s: CHANGELOG.md changed despite the error", name)
		}
	}
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"CHANGELOG.md": "# Changelog\n\n## Unreleased\n\nNothing yet.\n"})
	var out strings.Builder
	if err := gather(filepath.Join(dir, "CHANGELOG.md"), filepath.Join(dir, "changelog.d"), "v0.2.0", "2026-12-20", false, &out); err == nil {
		t.Error("empty release accepted")
	}
}
