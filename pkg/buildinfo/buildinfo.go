// Package buildinfo says which build of Branchwall this is. Release builds
// set the variables with -ldflags -X (see the Makefile); anything else is a
// self-built binary, which never auto-updates.
package buildinfo

import (
	"crypto/ed25519"
	"encoding/base64"
	"runtime/debug"
	"strings"
)

// Set at build time: -X github.com/branchwall/branchwall/pkg/buildinfo.Version=v0.2.0 …
var (
	// Version is the release tag (v0.2.0) or "dev".
	Version = "dev"
	// Commit is the full git commit the binary was built from; when unset
	// it falls back to the Go toolchain's vcs.revision stamp.
	Commit = ""
	// Source is "official" in binaries built by the release workflow. It is
	// a label, not proof: anyone can set it with -X. Only a sha256 listed
	// in a release's signed checksums.txt proves a release build.
	Source = SourceSelfBuilt
)

const (
	SourceOfficial  = "official"
	SourceSelfBuilt = "self-built"
)

// ReleaseKey is the Ed25519 public key (base64) that signs checksums.txt
// in official releases (checksums.txt.sig: base64 of the signature over
// the file's exact bytes). The private key is a release-workflow secret.
// The same key is in deploy/release-key.pub.
const ReleaseKey = "Pv4gMkEXK5aKo05q313k5J+sFwHKNKIz7rCg2ndthzk="

// Official reports whether this is a release-workflow build.
func Official() bool { return Source == SourceOfficial }

// CommitHash returns Commit, or the toolchain's vcs.revision, or "".
func CommitHash() string {
	if Commit != "" {
		return Commit
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, s := range bi.Settings {
			if s.Key == "vcs.revision" {
				return s.Value
			}
		}
	}
	return ""
}

// VerifyChecksums checks sig (base64, as in checksums.txt.sig) over the
// exact bytes of checksums.txt with ReleaseKey.
func VerifyChecksums(checksums []byte, sig string) bool {
	return verify(ReleaseKey, checksums, sig)
}

func verify(keyB64 string, msg []byte, sigB64 string) bool {
	key, err := base64.StdEncoding.DecodeString(keyB64)
	if err != nil || len(key) != ed25519.PublicKeySize {
		return false
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sigB64))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(key), msg, sig)
}
