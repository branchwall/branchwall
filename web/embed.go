// Package web holds the static pages served by branchwall-server: the TV page
// (web/tv), the settings page (web/settings) and the shared look of every
// Branchwall page (web/ui: branchwall.css and the mark). Plain JS and CSS, no
// build step.
package web

import "embed"

// FS holds tv/, settings/ and ui/. Serve tv/ at /tv/ (index.html), settings/
// at /settings/ and ui/ at /ui/ (the settings page links ../ui/branchwall.css).
// The hosted service serves the same ui/branchwall.css on its own pages.
//
//go:embed tv settings ui
var FS embed.FS
