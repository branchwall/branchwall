// Command branchwall-agent reports AI coding sessions (Claude Code, Codex,
// GitHub Copilot CLI) to a Branchwall server. See internal/agent/README.md.
package main

import (
	"os"

	"github.com/branchwall/branchwall/internal/agent"
)

func main() {
	// `hook` must never fail Claude Code: recover anything and exit 0.
	if len(os.Args) > 1 && (os.Args[1] == "hook" || os.Args[1] == "flush") {
		defer func() {
			_ = recover()
			os.Exit(0)
		}()
	}
	os.Exit(agent.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
