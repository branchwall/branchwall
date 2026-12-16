# Contributing to Branchwall

Thanks for helping. Bug reports, fixes, docs and art packs are all welcome. For anything bigger than a small fix, open an issue first so we can agree on the approach before you write the code.

Security problems go through [SECURITY.md](SECURITY.md), not public issues. Everyone taking part follows the [Code of Conduct](CODE_OF_CONDUCT.md).

## Building and testing

You need Go 1.27 or later (releases use the exact version in `go.mod`) and `make`.

```sh
make build        # bin/branchwall-agent and bin/branchwall-server for this machine
make test         # go test -race ./...
make vet          # go vet ./...
```

To try the TV page without agents or GitHub:

```sh
go run ./cmd/branchwall-server --state-file web/tv/sample-state.json
```

and open http://localhost:8080/tv/.

CI ([`.github/workflows/ci.yml`](.github/workflows/ci.yml)) runs these on every pull request, and all must pass:

```sh
gofmt -l $(git ls-files '*.go')     # must print nothing
go vet ./...
go test -race ./...
make build
make agents                         # cross-compiles the agent for every OS
make verify-reproducible            # builds dist twice and compares the hashes
shellcheck -s sh deploy/install-agent.sh deploy/tv/setup-pi-kiosk.sh tools/reproducible.sh
```

It also builds the Docker image from [`deploy/Dockerfile`](deploy/Dockerfile) without pushing it.

The TV and settings pages are plain JavaScript with no build step: edit the files in `web/` and reload. Docs for each part are listed in [docs/README.md](docs/README.md). After a change to the TV page's layout, zoom or text, run `make tv-sizes` (the page at screen sizes from 720p to 8K, ultrawide, portrait and high DPR in headless Chromium; CI runs it too); [tools/uitest/README.md](tools/uitest/README.md) says how to set it up.

## Pull requests

- **Small and focused.** One change per pull request: a fix, a feature or a refactor, not all three. Branch off `main`.
- **Squash merges.** Each pull request lands on `main` as one commit, so its title and description should say what changed and why.
- **Tests** for new behaviour and for bug fixes, where the code can be tested.
- **Docs** updated in the same pull request when behaviour, flags, routes or commands change. For a change users will notice, add a line under *Unreleased* in [CHANGELOG.md](CHANGELOG.md), written for users rather than as a commit list (see [docs/releasing.md](docs/releasing.md)).
- **Screenshots.** If the TV or settings page looks different, re-make the affected pictures with [tools/shots](tools/shots/README.md) rather than adding them by hand.
- **Dependencies.** Branchwall keeps them few (the only direct one is `modernc.org/sqlite`). Ask in an issue before adding one. After any change to `go.mod` (or Go's version), run `make licenses` and commit `THIRD_PARTY_LICENSES.txt`; CI checks it.

## Privacy rule

The agent sends metadata only. It must never send prompts, the AI's replies, chat titles, code, diffs, file names or paths, commands, tool names, or tool input or output, and the server rejects any field it does not expect. A change that adds a field to what the agent sends, or that shows something new on the TV, needs a good reason, an update to [docs/privacy.md](docs/privacy.md), and a way for the admin to hide it where that makes sense. Nothing may rank or compare people.

## Licence

Branchwall is licensed under the [Apache License 2.0](LICENSE). As its section 5 says, anything you submit for inclusion is licensed under it too, unless you say otherwise when you submit it. Only send work you have the right to contribute: your own, or code under a licence that allows it (say which, and keep its notices).
