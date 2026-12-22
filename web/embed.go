// Package web holds the static pages served by branchwall-server: the TV page
// (web/tv), the settings page (web/settings) and the shared look of every
// Branchwall page (web/ui: branchwall.css, the mark, and theme.js, the
// Device / Light / Dark switch). Plain JS and CSS, no build step.
package web

import "embed"

// FS holds tv/, settings/ and ui/. Serve tv/ at /tv/ (index.html), settings/
// at /settings/ and ui/ at /ui/ (the settings page links ../ui/branchwall.css).
// The hosted service serves the same ui/branchwall.css and ui/theme.js on its
// own pages.
//
//go:embed tv settings ui
var FS embed.FS
