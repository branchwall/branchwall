### Added
- Settings: every TV preview (animations and art packs) has a Screen picker: 720p, 1080p
  (also at 125% and 150% display scaling), 1440p, 4K (also at 200%), 8K, ultrawide and
  portrait. The preview draws the board as a TV of that size and scaling would, with the
  same zoom and whole-number pixel scale, shrunk to fit.
- Embedding: `Options.SettingsLinks` adds links to the settings page's header, next to
  Sign out (for example a hosted service's billing and display pages); `GET /admin/api/me`
  carries them as `links`. See docs/embedding.md, "Settings page links".
