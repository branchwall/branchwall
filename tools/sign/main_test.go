package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSignVerifyRoundTrip(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "key")
	var out, errb bytes.Buffer
	if code := run([]string{"-generate", keyFile}, &out, &errb); code != 0 {
		t.Fatalf("generate: %d %s", code, errb.String())
	}
	if fi, _ := os.Stat(keyFile); fi.Mode().Perm() != 0o600 {
		t.Fatalf("key file mode %v", fi.Mode().Perm())
	}
	pubFile := filepath.Join(dir, "release-key.pub")
	os.WriteFile(pubFile, out.Bytes(), 0o644)

	out.Reset()
	if code := run([]string{"-public", "-key", keyFile}, &out, &errb); code != 0 {
		t.Fatal("public failed")
	}
	if want, _ := os.ReadFile(pubFile); out.String() != string(want) {
		t.Fatalf("-public %q, generate printed %q", out.String(), want)
	}

	sums := filepath.Join(dir, "checksums.txt")
	body := "# version: v0.5.0\nabc  branchwall-agent_linux_amd64\n"
	os.WriteFile(sums, []byte(body), 0o644)
	// The key from the environment, as in the release workflow.
	seed, _ := os.ReadFile(keyFile)
	t.Setenv("BW_RELEASE_SIGNING_KEY", string(seed))
	if code := run([]string{sums}, &out, &errb); code != 0 {
		t.Fatalf("sign: %s", errb.String())
	}
	sig, _ := os.ReadFile(sums + ".sig")
	if !strings.HasSuffix(string(sig), "\n") || len(strings.TrimSpace(string(sig))) != 88 {
		t.Fatalf("signature file %q", sig)
	}
	if code := run([]string{"-verify", "-key", pubFile, sums}, &out, &errb); code != 0 {
		t.Fatalf("verify: %s", errb.String())
	}

	// Same bytes as buildinfo.VerifyChecksums checks: plain Ed25519 over the file.
	pubB, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(readFile(t, pubFile)))
	rawSig, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if !ed25519.Verify(pubB, []byte(body), rawSig) {
		t.Fatal("signature is not a plain Ed25519 signature over the file")
	}

	if code := run([]string{"-verify", "-key", pubFile, "-version", "v0.4.0", sums}, &out, &errb); code != 1 {
		t.Fatal("verified as another version")
	}
	os.WriteFile(sums, []byte(strings.Replace(body, "abc", "abd", 1)), 0o644)
	if code := run([]string{"-verify", "-key", pubFile, sums}, &out, &errb); code != 1 {
		t.Fatal("tampered file verified")
	}
}

// The version line: written by -stamp or -version, never changed to
// another version, and required for signing.
func TestSignedVersion(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "key")
	var out, errb bytes.Buffer
	if code := run([]string{"-generate", keyFile}, &out, &errb); code != 0 {
		t.Fatal("generate")
	}
	pubFile := filepath.Join(dir, "pub")
	os.WriteFile(pubFile, out.Bytes(), 0o644)
	sums := filepath.Join(dir, "checksums.txt")
	list := "abc  branchwall-agent_linux_amd64\n"
	sign := func(args ...string) (int, string) {
		errb.Reset()
		code := run(append(append([]string{"-key", keyFile}, args...), sums), &out, &errb)
		return code, errb.String()
	}

	os.WriteFile(sums, []byte(list), 0o644)
	if code, e := sign(); code == 0 || !strings.Contains(e, "names no release version") {
		t.Fatalf("signed without a version: %d %s", code, e)
	}
	if code, e := sign("-version", "dev"); code == 0 || !strings.Contains(e, "not a release tag") {
		t.Fatalf("signed a dev version: %d %s", code, e)
	}
	if code, e := sign("-version", "v1.2.0"); code != 0 {
		t.Fatalf("-version: %s", e)
	}
	if got := readFile(t, sums); got != "# version: v1.2.0\n"+list {
		t.Fatalf("stamped %q", got)
	}
	if code := run([]string{"-verify", "-key", pubFile, "-version", "v1.2.0", sums}, &out, &errb); code != 0 {
		t.Fatalf("verify: %s", errb.String())
	}
	// Signing again with the same version changes nothing; another fails.
	if code, e := sign("-version", "v1.2.0"); code != 0 || readFile(t, sums) != "# version: v1.2.0\n"+list {
		t.Fatalf("again: %s", e)
	}
	if code, e := sign("-version", "v1.1.0"); code == 0 || !strings.Contains(e, "already names version") {
		t.Fatalf("re-versioned: %d %s", code, e)
	}

	// -stamp, as make dist would run it: no key, any build version (here
	// git describe in a clone without tags).
	os.WriteFile(sums, []byte(list), 0o644)
	errb.Reset()
	if code := run([]string{"-stamp", "f0d4330", sums}, &out, &errb); code != 0 {
		t.Fatalf("stamp: %s", errb.String())
	}
	if got := readFile(t, sums); got != "# version: f0d4330\n"+list {
		t.Fatalf("stamped %q", got)
	}
	// Such a build is never signed as a release.
	if code, e := sign(); code == 0 || !strings.Contains(e, "release needs a tag") {
		t.Fatalf("signed a build version: %d %s", code, e)
	}
	if code := run([]string{"-stamp", "v1.3.0", sums}, &out, &errb); code == 0 {
		t.Fatal("stamp changed the version")
	}
	if code := run([]string{"-stamp", "bad version", sums}, &out, &errb); code == 0 {
		t.Fatal("stamped a non-version")
	}
}

func TestMissingKeyFailsLoudly(t *testing.T) {
	dir := t.TempDir()
	sums := filepath.Join(dir, "checksums.txt")
	os.WriteFile(sums, []byte("x\n"), 0o644)
	t.Setenv("BW_RELEASE_SIGNING_KEY", "")
	var out, errb bytes.Buffer
	if code := run([]string{sums}, &out, &errb); code == 0 || !strings.Contains(errb.String(), "no signing key") {
		t.Fatalf("code %d, %q", code, errb.String())
	}
	if _, err := os.Stat(sums + ".sig"); err == nil {
		t.Fatal("wrote a signature without a key")
	}
	t.Setenv("BW_RELEASE_SIGNING_KEY", "not base64 secret-ish")
	errb.Reset()
	if code := run([]string{sums}, &out, &errb); code == 0 || strings.Contains(errb.String(), "secret-ish") {
		t.Fatalf("bad key: code %d, error echoes the key: %q", code, errb.String())
	}
}

func TestReleaseKeyFileParses(t *testing.T) {
	if _, err := readKey("../../deploy/release-key.pub", ed25519.PublicKeySize); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
