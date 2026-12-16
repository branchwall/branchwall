// Package releasetest builds signed agent release folders for tests, with
// a throwaway Ed25519 key in place of the release key. Only tests import it.
package releasetest

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Key is a test signing key.
type Key struct {
	Pub  ed25519.PublicKey
	Priv ed25519.PrivateKey
}

// NewKey makes a fresh key.
func NewKey() Key {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	return Key{pub, priv}
}

// Sign returns the base64 signature over msg, as in checksums.txt.sig.
func (k Key) Sign(msg []byte) string {
	return base64.StdEncoding.EncodeToString(ed25519.Sign(k.Priv, msg))
}

// Verify checks like buildinfo.VerifyChecksums, with this key.
func (k Key) Verify(checksums []byte, sig string) bool {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sig))
	return err == nil && len(b) == ed25519.SignatureSize && ed25519.Verify(k.Pub, checksums, b)
}

// ChecksumsFor returns checksums.txt for a release: its signed version line
// ("# version: …", as tools/sign writes it), then the files' sums.
func ChecksumsFor(version string, files map[string][]byte) []byte {
	return append([]byte("# version: "+version+"\n"), Checksums(files)...)
}

// Checksums returns checksums.txt for files, in `sha256sum` format, with no
// version line (as a release signed before the line existed would be).
func Checksums(files map[string][]byte) []byte {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		h := sha256.Sum256(files[n])
		fmt.Fprintf(&b, "%s  %s\n", hex.EncodeToString(h[:]), n)
	}
	return []byte(b.String())
}

// Write makes dir/<version>/ with files, checksums.txt (naming version) and,
// when signer is not nil, checksums.txt.sig. It returns checksums.txt.
func Write(dir, version string, files map[string][]byte, signer *Key) ([]byte, error) {
	d := filepath.Join(dir, version)
	if err := os.MkdirAll(d, 0o755); err != nil {
		return nil, err
	}
	for n, b := range files {
		if err := os.WriteFile(filepath.Join(d, n), b, 0o755); err != nil {
			return nil, err
		}
	}
	sums := ChecksumsFor(version, files)
	if err := os.WriteFile(filepath.Join(d, "checksums.txt"), sums, 0o644); err != nil {
		return nil, err
	}
	if signer != nil {
		if err := os.WriteFile(filepath.Join(d, "checksums.txt.sig"), []byte(signer.Sign(sums)+"\n"), 0o644); err != nil {
			return nil, err
		}
	}
	return sums, nil
}

// FakeAgent is a shell script that answers `version` like the agent does.
// Unix only.
func FakeAgent(version, goos, goarch string) []byte {
	return []byte(fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = version ]; then echo 'branchwall-agent %s (%s/%s)'; fi\nexit 0\n", version, goos, goarch))
}
