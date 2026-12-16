// Package web holds the static pages served by branchwall-server: the TV page
// (web/tv) and the settings page (web/settings). Plain JS, no build step.
package web

import "embed"

// FS holds tv/ and settings/. Serve tv/ at /tv/ (index.html) and settings/ at /settings/.
//
//go:embed tv settings
var FS embed.FS
