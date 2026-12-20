package agent

import (
	"io"
	"os"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

const (
	maxStdin     = 1 << 20
	stdinTimeout = time.Second
	hookBudget   = 2400 * time.Millisecond // whole hook run, worst case
)

// readStdin reads at most maxStdin bytes. Anything beyond is drained and
// discarded in the background so Claude Code never blocks writing to the
// pipe; the truncated prefix is still parsed (the fields we need come first).
// ok is false only if nothing usable arrived within stdinTimeout.
func readStdin(r io.Reader) (data []byte, ok bool) {
	type result struct {
		b   []byte
		err error
	}
	ch := make(chan result, 1)
	go func() {
		b, err := io.ReadAll(io.LimitReader(r, maxStdin))
		if len(b) == maxStdin {
			go func() { _, _ = io.Copy(io.Discard, r) }()
		}
		ch <- result{b, err}
	}()
	select {
	case res := <-ch:
		return res.b, len(res.b) > 0
	case <-time.After(stdinTimeout):
		return nil, false
	}
}

// HookOptions control how RunHook sends; the zero value is production.
type HookOptions struct {
	// Inline sends from this process instead of a detached child.
	Inline bool
	Env    *Env
}

// RunHook handles `branchwall-agent hook <event>`. It never fails, never
// writes to stdout, and returns as soon as the event is queued: sending
// happens in a detached child process so Claude Code never waits on the
// network. Errors are reported only on stderr behind BRANCHWALL_DEBUG=1.
func RunHook(hookName string, stdin io.Reader, opts HookOptions) {
	RunToolHook(claudeTool, hookName, stdin, opts)
}

// RunToolHook is RunHook for tool t (`hook --tool <id> <event>`).
func RunToolHook(t *Tool, hookName string, stdin io.Reader, opts HookOptions) {
	start := time.Now()
	defer func() {
		if r := recover(); r != nil {
			debugf("hook: recovered: %v", r)
		}
	}()
	dir, err := ConfigDir()
	if err != nil {
		return
	}
	cfg, err := LoadConfig(dir)
	// Not joined, paused or token rejected: exit at once without reading
	// stdin. Hooks that ignore their input are normal for Claude Code.
	if err != nil || cfg == nil || cfg.Paused || cfg.Token == "" || LoadState(dir).TokenRejected {
		return
	}
	data, ok := readStdin(stdin)
	if !ok {
		debugf("hook: no stdin; dropped")
		return
	}
	in, err := decodeHookInput(data)
	if err != nil {
		debugf("hook: bad JSON on stdin; dropped")
		return
	}
	env := DefaultEnv()
	if opts.Env != nil {
		env = *opts.Env
	}
	if env.Open == nil {
		env.Open = openRegular
	}
	if env.ReadDir == nil {
		env.ReadDir = os.ReadDir
	}
	ev, ok := BuildToolEvent(t, hookName, in, cfg, env)
	if !ok {
		debugf("hook: %s not sent", hookName)
		return
	}
	// The name goes on every event, so the server has it again after a
	// restart (it keeps sessions in memory only). With worker names off,
	// neither the saved name nor the chat title is read.
	if PrivacyFor(cfg, env.Getenv).Off(FieldWorker) {
		ev.Name = ""
	} else if t.Agent == protocol.AgentClaudeCode {
		ev.Name = WorkerName(dir, ev.Session, in, cfg, env)
	} else if protocol.ValidName(cfg.WorkerName) {
		// Chat titles are read from Claude Code's files only.
		ev.Name = cfg.WorkerName
	}
	ev.Hidden = cfg.Hidden
	if err := QueueAppend(dir, ev); err != nil {
		debugf("hook: queue: %v", err)
		return
	}
	if !opts.Inline && os.Getenv("BRANCHWALL_NO_DETACH") != "1" {
		// About once a day this starts a detached update check; otherwise
		// it only reads a small file.
		maybeAutoUpdate(dir, time.Now())
		if err := spawnSender(); err == nil {
			return
		} else {
			debugf("hook: detach failed (%v); sending inline", err)
		}
	}
	flushInline(dir, hookBudget-time.Since(start))
}

// spawnSender starts `<self> flush` fully detached, with no stdio, so it
// outlives the hook process and Claude Code stops waiting immediately.
func spawnSender() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return startDetached(exe, "flush")
}
