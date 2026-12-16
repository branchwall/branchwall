package agent

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"time"
)

var isWindows = runtime.GOOS == "windows"

// staleLock is how old a lock file must be before another process may break
// it. Every holder finishes well within this (the sender's whole run is
// bounded to a few seconds), so an older lock means its holder crashed.
const staleLock = 15 * time.Second

var errLockTimeout = errors.New("lock busy")

// acquireLock takes a cross-process lock by creating path exclusively. It is
// portable (no flock/LockFileEx needed, so stdlib only) and safe on every OS
// Go supports. It waits at most wait.
func acquireLock(path string, wait time.Duration) (func(), error) {
	return acquireLockStale(path, wait, staleLock)
}

// acquireLockStale is acquireLock for a holder that may run longer than
// staleLock (the self-update, which downloads); stale is how old the lock
// must be before it is broken.
func acquireLockStale(path string, wait, stale time.Duration) (func(), error) {
	deadline := time.Now().Add(wait)
	delay := 2 * time.Millisecond
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintf(f, "%d\n", os.Getpid())
			f.Close()
			return func() { _ = os.Remove(path) }, nil
		}
		if !errors.Is(err, os.ErrExist) && !(isWindows && os.IsPermission(err)) {
			return nil, err
		}
		if fi, serr := os.Stat(path); serr == nil && time.Since(fi.ModTime()) > stale {
			// Break it by renaming first, so only one breaker wins.
			tmp := fmt.Sprintf("%s.stale.%d", path, os.Getpid())
			if os.Rename(path, tmp) == nil {
				_ = os.Remove(tmp)
			}
			continue
		}
		if time.Now().After(deadline) {
			return nil, errLockTimeout
		}
		time.Sleep(delay)
		if delay < 25*time.Millisecond {
			delay *= 2
		}
	}
}
