### Added
- Embedding: `Limits.OneStreamPerDisplay`. With per-display credentials (`Options.Displays`),
  each display holds one live TV stream: a newer stream from the same display ends the older
  one, so a reloading TV takes its own place and one display link cannot run several screens.
  The replaced stream gets `event: replaced`. Off by default; self-hosted servers are unchanged.
- TV: a stream replaced that way shows "This display is open on another screen", stops polling
  and tries again about a minute later instead of reconnecting at once.
