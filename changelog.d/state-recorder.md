### Added
- For programs that embed the server: `Options.Recorder` is given the wall's state as it changes, with the privacy settings applied, so an embedder can record it, for example to show it later ([docs/embedding.md](docs/embedding.md#recording-the-wall)). Without a recorder nothing is recorded, and `branchwall-server` does not set one.
