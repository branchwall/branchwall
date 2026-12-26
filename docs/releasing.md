# Releasing Branchwall

How a release is cut, what the owner sets up once, how the signing key is rotated, and how anyone can check that a download is the real thing.

- [Cutting a release](#cutting-a-release)
- [What a release contains](#what-a-release-contains)
- [Official and self-built binaries](#official-and-self-built-binaries)
- [One-time setup](#one-time-setup)
- [Rotating the signing key](#rotating-the-signing-key)
- [Verifying a download](#verifying-a-download)

## Cutting a release

1. **Write the changelog.** Pull requests add their changelog lines as files in [`changelog.d/`](../changelog.d/README.md), not to `CHANGELOG.md`. On an up-to-date `main`, on a new branch:

   ```sh
   make changelog VERSION=vX.Y.Z DRY=1   # preview the entry
   make changelog VERSION=vX.Y.Z         # write it, dated today (UTC)
   ```

   That gathers every fragment into a `## vX.Y.Z (date)` section of [`CHANGELOG.md`](../CHANGELOG.md), grouped by heading, and deletes the fragments. Read it as a user would: what changed for them, not the commit list. Add a one-line summary under the version heading if you like, and edit or merge lines. Merge that to `main` like any other change. The section becomes the GitHub release notes.
2. **Tag it.** On an up-to-date `main` with a clean tree:

   ```sh
   git switch main && git pull --ff-only
   make release VERSION=vX.Y.Z
   ```

   `make release` (`tools/release`) checks that:

   - the work tree is clean and you are on `main`;
   - `vX.Y.Z` is valid [semver](https://semver.org/) and newer than every existing `v*` tag;
   - `CHANGELOG.md` has a non-empty `## vX.Y.Z` entry, and `changelog.d/` has no fragments left (one merged after the changelog pull request would otherwise miss the release notes);
   - `go test ./...` passes.

   Then it creates an annotated tag whose message is the changelog entry. **It never pushes.** To run the checks without tagging: `go run ./tools/release tag -dry-run vX.Y.Z`.
3. **Push the tag.** `make release` prints the exact command:

   ```sh
   git push origin vX.Y.Z
   ```

   That starts [`.github/workflows/release.yml`](../.github/workflows/release.yml). Follow it with `gh run watch`.

The workflow:

| Job | What it does |
|---|---|
| `tag` | fails unless the tag is a plain `vX.Y.Z` or `vX.Y.Z-pre` version; every other job needs it, so a tag name can never carry shell or make syntax into a build |
| `build` | runs the tests; `make dist OFFICIAL=1` with the Go version from `go.mod`; writes the release notes; uploads `dist/` and the notes as workflow artifacts. Read-only token, no secrets |
| `sign` | runs in the `release` environment; stops at once if the `BW_RELEASE_SIGNING_KEY` secret is missing; downloads `dist/`, checks `checksums.txt` against the binaries, adds a `# version:` line for the tag and signs the file into `checksums.txt.sig` with `tools/sign -version`; checks that signature, and that it names the tag, against `deploy/release-key.pub` (with `tools/sign` and with `openssl`, as the install scripts do); uploads the signed set. It builds only `tools/sign` (the standard library and `pkg/buildinfo` only) and runs nothing the build made |
| `tv-heavy` | the TV page's heavy size checks, `make tv-sizes SIZES=heavy`, shared between four machines: 16K in every style (run only here), and Ledger at 8K. Pull requests leave these out because they are slow ([tools/uitest/README.md](../tools/uitest/README.md#tv-page-at-many-screen-sizes)), so they run here on the tagged commit. No secrets |
| `image` | once `build` and `tv-heavy` have passed, builds `ghcr.io/branchwall/branchwall` for amd64 and arm64 with `SOURCE=official` and pushes it. No secrets |
| `attest` | attests build provenance for every binary and for the image by digest. The only job with the `id-token` and `attestations` permissions; it runs no repository code |
| `draft` | attaches the signed files to a **draft** release |
| `publish` | publishes the draft, only once every job above has passed |

**Why the split.** `go test ./...` and `make dist` run code from every dependency, test code included. Code running in a job can write to `$GITHUB_ENV` or `$GITHUB_PATH` and so reach every later step of that job. So the jobs that run it hold no secret and cannot mint provenance, and the job that holds the signing key runs only `tools/sign` on the files the build produced.

A tag with a hyphen (`v0.2.0-rc.1`) makes a pre-release and does not move the image's `latest` tag.

**If it fails**, nothing is published (a draft may be left behind). Fix the problem on `main`, then either tag the next patch version, or reuse the version: delete the draft release on GitHub, `git push origin :refs/tags/vX.Y.Z`, `git tag -d vX.Y.Z`, and run `make release` again. Never reuse a version whose release was published.

## What a release contains

| Asset | |
|---|---|
| `branchwall-agent_<os>_<arch>[.exe]` | the agent for linux, darwin (amd64, arm64) and windows (amd64) |
| `branchwall-server_linux_<arch>` | the server for amd64 and arm64 |
| `checksums.txt` | SHA-256 of every binary, in `sha256sum` format, after a first line `# version: vX.Y.Z` naming the release (a comment to `sha256sum --check`) |
| `checksums.txt.sig` | base64 of the Ed25519 signature over the exact bytes of `checksums.txt` |
| `LICENSE`, `NOTICE`, `THIRD_PARTY_LICENSES.txt` | Branchwall's licence, and the licence texts of everything built into the binaries (the Go standard library and each linked module), which their licences ask to ship with them. Generated by `tools/licenses` (`make licenses`); CI and the release build fail when it is out of date. The image has the same three files in `/usr/share/doc/branchwall/`. |
| `ghcr.io/branchwall/branchwall:<version>` | the server image |

The version line is there because the signature covers `checksums.txt` and nothing else: without it, an old release, genuinely signed, could be served as if it were the current one. `tools/sign` refuses to sign a `checksums.txt` without it (`-version vX.Y.Z` adds it; `-stamp vX.Y.Z` adds it without signing, for `make dist`). The agent and the server's `--agent-dist` refuse a release whose signed version is not the one they are installing or serving, and the install scripts check it against `--version`.

The public key is in [`deploy/release-key.pub`](../deploy/release-key.pub) (base64 of the raw 32-byte key) and is built into the binaries (`pkg/buildinfo.ReleaseKey`) and the install scripts. The install scripts check the signature after the SHA-256 check; see [deploy/README.md, "The install scripts"](../deploy/README.md#the-install-scripts).

## Official and self-built binaries

[`pkg/buildinfo`](../pkg/buildinfo/buildinfo.go) holds the version, the commit and the build source. The Makefile and the release workflow set them with `-ldflags -X`; the server's `version` and the agent's `Version` read them from there.

- `Source` is `self-built` for every `make` build and every local `make docker` image.
- The release workflow sets it to `official` (`make dist OFFICIAL=1`, and `SOURCE=official` for the image). `SOURCE=` on the `make` command line is ignored; `OFFICIAL=1` is the one switch in the Makefile.

**`Source` is a label, not proof.** Anyone can build a binary that says `official` (`OFFICIAL=1`, or `go build -ldflags '-X github.com/branchwall/branchwall/pkg/buildinfo.Source=official'`). It decides what a binary does (only `official` agents update themselves automatically, and the settings page shows the badge), not whether it is genuine. The only proof that a file is a release build is its SHA-256 listed in the release's signed `checksums.txt` (or its build provenance attestation); see [Verifying a download](#verifying-a-download). The agent's self-update checks exactly that before it installs anything.

**Builds are reproducible.** Every binary is built with `CGO_ENABLED=0`, `-trimpath`, `-buildvcs=false` (the commit comes from `-X` instead) and an empty build ID, for a fixed list of platforms, with the Go version named in `go.mod`. The same source, version, commit, `OFFICIAL` setting and Go version give the same bytes on any machine and in any directory.

`make verify-reproducible` checks this: it copies the tree to two directories with different paths, builds every dist binary in each with its own empty build cache, and compares SHA-256. CI runs it on every pull request and on `main` (the `reproducible` job in [`ci.yml`](../.github/workflows/ci.yml)). `make dist` warns when your Go is not the one in `go.mod` (`GOTOOLCHAIN=go1.27.5 make dist` fetches the right one), and `OFFICIAL=1` refuses to build with any other.

### Base images

[`deploy/Dockerfile`](../deploy/Dockerfile) pins both base images by digest, with the tag in the same `FROM` line: `golang:<go.mod's version>@sha256:…` for the build and `gcr.io/distroless/static-debian12:nonroot@sha256:…` for the image. A tag can be moved to other bytes; a digest cannot, so the same commit always builds on the same base.

Dependabot (the `docker` entry in [`.github/dependabot.yml`](../.github/dependabot.yml)) opens pull requests that refresh the digests and move golang's tag. To update by hand, take the digest of the multi-arch index for the tag and replace the one in the `FROM` line:

```sh
docker buildx imagetools inspect golang:1.27.5 | grep -m1 Digest
docker buildx imagetools inspect gcr.io/distroless/static-debian12:nonroot | grep -m1 Digest
```

The golang tag must equal the `go` line in `go.mod`: the image build checks this and stops otherwise, because only then is the image's server byte-for-byte the release binary. When moving to a new Go version, change `go.mod` and the `FROM` line in the same pull request.

## One-time setup

The owner does these once, before the first `v*` tag. None of them can be done from a pull request.

1. **Add the signing key as an Actions secret.** The private key (base64 of the 32-byte Ed25519 seed) is kept outside the repo (below, `~/.release-signing-key`; keep an offline backup). From a machine where `gh` is logged in as the owner:

   ```sh
   gh secret set BW_RELEASE_SIGNING_KEY --repo branchwall/branchwall < ~/.release-signing-key
   gh secret list --repo branchwall/branchwall     # shows BW_RELEASE_SIGNING_KEY, never its value
   ```

   Reading the file from stdin keeps the key out of the shell history and the process list. Then keep one offline backup of the key (a password manager entry, for example) and remove any other copies. Never commit it; that is why it lives outside the repo.

   To check that the secret and `deploy/release-key.pub` belong together before tagging, run locally: `go run ./tools/sign -public -key ~/.release-signing-key | diff - deploy/release-key.pub` (no output means they match; it prints only the public key).
2. **Give the signing key its own environment** (once the repo is public). The `sign` job declares `environment: release`. A job with an environment reads the environment's secrets *and* the repository's (an environment secret wins over a repository secret of the same name), so the workflow works today with the repository secret from step 1. GitHub creates the `release` environment, with no rules, the first time a job uses it.

   On GitHub Free, environment secrets and protection rules exist only in public repositories. Once the repo is public, in *Settings → Environments → release*:

   - **Deployment branches and tags**: *Selected branches and tags*, add the tag rule `v*` (and no branches);
   - **Required reviewers**: the owner, so each signing waits for an approval (optional, but it is the strongest guard);
   - then move the secret into the environment and remove the repository copy, so only the `sign` job can read it:

     ```sh
     gh secret set BW_RELEASE_SIGNING_KEY --env release --repo branchwall/branchwall < ~/.release-signing-key
     gh secret delete BW_RELEASE_SIGNING_KEY --repo branchwall/branchwall
     gh secret list --env release --repo branchwall/branchwall
     ```

   That is a settings change only; the workflow stays as it is.
3. **Protect release tags** (once the repo is public; rulesets need it on GitHub Free). *Settings → Rules → Rulesets → New ruleset → New tag ruleset*: enforcement *Active*; target tags matching `v*`; rules *Restrict creations*, *Restrict updates* and *Restrict deletions*; bypass list: the owner only. Anyone who can push a `v*` tag can make the workflow sign a release.
4. **Provenance attestations** need a public repository, or GitHub Enterprise Cloud for a private one. They run in this public repo with no change; a private fork skips them with a warning. On Enterprise Cloud, set the repository variable `BW_ATTEST` to `true` (*Settings → Secrets and variables → Actions → Variables*) to run them while private.
5. **Images.** The first release creates the `ghcr.io/branchwall/branchwall` package. If it should be public, change its visibility under the package's settings.

## Rotating the signing key

The public key lives in four places, which tests keep in step (`TestReleaseKeyMatchesFile`, `TestInstallScriptsCarryReleaseKey`): `deploy/release-key.pub`, `ReleaseKey` in `pkg/buildinfo/buildinfo.go`, `RELEASE_KEY` in `deploy/install-agent.sh` and `$ReleaseKey` in `deploy/install-agent.ps1`.

1. Make a new key, outside the repo:

   ```sh
   go run ./tools/sign -generate ~/new-release-signing-key   # mode 600; prints the new public key
   ```

2. Put the printed public key in the four places above, and merge that change.
3. Replace the secret: `gh secret set BW_RELEASE_SIGNING_KEY --repo branchwall/branchwall < ~/new-release-signing-key` (add `--env release` once the secret lives in the environment, step 2 of One-time setup). Back up the new key offline and destroy the old one.

Binaries trust only the key built into them, so the order matters.

- **Planned rotation.** Cut one release *signed with the old key* that already carries the new key (do steps 1 and 2, release, then step 3). Agents that update to it trust the new key, so the release after it, signed with the new key, still verifies for them. Machines that skip that bridge release reinstall with the install script.
- **Lost or leaked key.** Do all three steps at once, cut a new release, and tell users to reinstall with the install script (from GitHub or from an updated server, whose `/install.sh` carries the new key). Old binaries will refuse releases signed with the new key, which is what you want if the old key is in someone else's hands. Delete any release the leaked key may have signed that you did not make.

Old releases keep their old signatures: check them with the `deploy/release-key.pub` at that release's tag.

## Verifying a download

Download the files you want plus `checksums.txt` and `checksums.txt.sig` from the release, into one folder.

**1. SHA-256.** The file matches the release's list:

```sh
sha256sum --check --ignore-missing checksums.txt         # Linux
shasum -a 256 --check --ignore-missing checksums.txt     # macOS
```

On Windows: `(Get-FileHash branchwall-agent_windows_amd64.exe).Hash` and compare with its line in `checksums.txt`.

**2. The signature.** The list was signed by the release key. With OpenSSL 3 (macOS: `brew install openssl@3`; Windows: the `openssl.exe` in Git for Windows):

```sh
KEY=Pv4gMkEXK5aKo05q313k5J+sFwHKNKIz7rCg2ndthzk=     # deploy/release-key.pub
printf -- '-----BEGIN PUBLIC KEY-----\nMCowBQYDK2VwAyEA%s\n-----END PUBLIC KEY-----\n' "$KEY" > release-key.pem
tr -d ' \r\n' < checksums.txt.sig | openssl base64 -d -A > checksums.sig.bin
openssl pkeyutl -verify -pubin -inkey release-key.pem -rawin -in checksums.txt -sigfile checksums.sig.bin
# Signature Verified Successfully
```

(`MCowBQYDK2VwAyEA` is the fixed DER header of an Ed25519 public key; the raw key follows it.) Without OpenSSL 3, from a checkout of the repo: `go run ./tools/sign -verify -key deploy/release-key.pub -sig checksums.txt.sig checksums.txt`.

Take the key from more than one place (this page, `deploy/release-key.pub` on GitHub, an install script you already trust): a key fetched from the same place as the files proves less.

**3. Build provenance.** GitHub's attestation says which workflow run, commit and repository built the file:

```sh
gh attestation verify branchwall-agent_linux_amd64 --repo branchwall/branchwall
gh attestation verify oci://ghcr.io/branchwall/branchwall:0.1.0 --repo branchwall/branchwall
```

Attestations exist for releases made while the repo was public (see [One-time setup](#one-time-setup), step 4).

**4. Rebuild it yourself.** Because the build is reproducible, the release's hashes can be recreated from source. The release notes name the commit and the Go version.

```sh
git clone https://github.com/branchwall/branchwall && cd branchwall
git checkout vX.Y.Z
GOTOOLCHAIN=go1.27.5 make dist OFFICIAL=1 VERSION=vX.Y.Z COMMIT=$(git rev-parse HEAD)
cd dist && sha256sum --check /path/to/the/downloaded/checksums.txt
```

The image's server is the same build: [`deploy/Dockerfile`](../deploy/Dockerfile) builds with `go.mod`'s exact Go version (it stops if they differ), so `/usr/local/bin/branchwall-server` in the amd64 image has the same SHA-256 as `branchwall-server_linux_amd64` (`docker create` the image, `docker cp` the file out, and hash it).

Use the Go version from that tag's `go.mod` (it is in the release notes too). `OFFICIAL=1` is needed only because the build source is one of the embedded strings; it gives no special power, and a binary you built is yours to trust, not the project's.

## The hosted service

After a (non-pre-)release is published, the `dispatch-cloud` job asks the
hosted service's private repo to deploy it (its `deploy.yml`: test,
rolling deploy, smoke test, automatic rollback). It needs two settings, both
under *Settings → Secrets and variables → Actions*:

- the repository **variable** `CLOUD_DISPATCH_REPO`: that repo, as
  `owner/name`. It is a setting, not part of the workflow, so this public
  repo does not name it;
- the repository **secret** `CLOUD_DISPATCH_TOKEN`: a fine-grained personal
  access token with access to that repo only, Contents and Actions
  read/write.

```sh
gh variable set CLOUD_DISPATCH_REPO --repo branchwall/branchwall --body owner/name
gh secret set CLOUD_DISPATCH_TOKEN --repo branchwall/branchwall     # paste the token
```

Without either, the job leaves a notice and succeeds; the release is
unaffected.
