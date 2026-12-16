package server

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/branchwall/branchwall/internal/releasetest"
)

// A release folder is served only when the version signed in its
// checksums.txt is the folder's: an old signed release copied under a newer
// name, or one whose checksums.txt names no version, is skipped.
func TestAgentDistNeedsSignedVersion(t *testing.T) {
	dist := t.TempDir()
	key := releasetest.NewKey()
	files := map[string][]byte{"branchwall-agent_linux_amd64": []byte("bin")}
	if _, err := releasetest.Write(dist, "v0.5.0", files, &key); err != nil {
		t.Fatal(err)
	}
	// v0.4.0's signed files, renamed to v0.9.0.
	if _, err := releasetest.Write(dist, "v0.4.0", files, &key); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dist, "v0.4.0"), filepath.Join(dist, "v0.9.0")); err != nil {
		t.Fatal(err)
	}
	// Signed, but with no version line.
	d := filepath.Join(dist, "v1.0.0")
	os.MkdirAll(d, 0o755)
	os.WriteFile(filepath.Join(d, "branchwall-agent_linux_amd64"), files["branchwall-agent_linux_amd64"], 0o755)
	sums := releasetest.Checksums(files)
	os.WriteFile(filepath.Join(d, "checksums.txt"), sums, 0o644)
	os.WriteFile(filepath.Join(d, "checksums.txt.sig"), []byte(key.Sign(sums)+"\n"), 0o644)

	ad := newAgentDist(os.DirFS(dist), slog.New(slog.NewTextHandler(io.Discard, nil)), time.Now)
	ad.setVerifier(key.Verify)
	vs := ad.snapshot()
	if len(vs) != 1 || vs["v0.5.0"] == nil {
		names := []string{}
		for n := range vs {
			names = append(names, n)
		}
		t.Fatalf("served %v, want only v0.5.0", names)
	}
}
