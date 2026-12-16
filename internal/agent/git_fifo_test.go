//go:build !windows

package agent

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A FIFO planted in .git (as HEAD, config, packed-refs or a pack) must not
// block the hook: ReadGit skips anything that is not a regular file.
func TestReadGitSkipsFIFOs(t *testing.T) {
	for _, fifo := range []string{"HEAD", "config", "commondir", "packed-refs", "refs/heads/main", "objects/pack/p.idx", "objects/pack/p.pack"} {
		t.Run(fifo, func(t *testing.T) {
			work := t.TempDir()
			git := filepath.Join(work, ".git")
			for _, d := range []string{"refs/heads", "objects/pack"} {
				os.MkdirAll(filepath.Join(git, d), 0o755)
			}
			files := map[string]string{
				"HEAD":               "ref: refs/heads/main\n",
				"config":             "[remote \"origin\"]\n\turl = https://github.com/acme/app.git\n",
				"refs/heads/main":    "0123456789012345678901234567890123456789\n",
				"objects/pack/p.idx": "", "objects/pack/p.pack": "",
			}
			for name, body := range files {
				if name != fifo {
					os.WriteFile(filepath.Join(git, name), []byte(body), 0o644)
				}
			}
			p := filepath.Join(git, fifo)
			if err := syscall.Mkfifo(p, 0o644); err != nil {
				t.Skipf("mkfifo: %v", err)
			}
			done := make(chan GitInfo, 1)
			go func() {
				info, _ := ReadGit(work)
				done <- info
			}()
			select {
			case info := <-done:
				if fifo == "HEAD" && info.Branch != "" || fifo == "config" && info.Origin != "" {
					t.Fatalf("read something from a FIFO: %+v", info)
				}
			case <-time.After(5 * time.Second):
				// Let the stuck open finish so the test binary can exit.
				if f, err := os.OpenFile(p, os.O_RDWR, 0); err == nil {
					f.Close()
				}
				t.Fatalf("ReadGit blocked on a FIFO named %s", fifo)
			}
		})
	}
}
