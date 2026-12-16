// Package deploy holds the agent install scripts, so branchwall-server can
// serve them at /install.sh and /install.ps1 (server.Options.InstallScripts).
// The rest of this folder is deployment files, not Go.
package deploy

import "embed"

// InstallScripts holds install-agent.sh and install-agent.ps1.
//
//go:embed install-agent.sh install-agent.ps1
var InstallScripts embed.FS
