# Security

How to report a vulnerability in Branchwall, and what happens next. For how Branchwall protects your data (what the agent sends, how releases are signed, how tokens are stored), see [docs/security.md](docs/security.md).

## Reporting a vulnerability

Please report security problems privately, not in a public issue, discussion or pull request.

- **On GitHub (preferred):** open the [Security tab](https://github.com/branchwall/branchwall/security) of this repository and press **Report a vulnerability**. Only the maintainers see the report, and we can work on a fix and an advisory with you there.
- **By email,** if you don't use GitHub: security@branchwall.dev.

Say what you found, which version or commit, and how to reproduce it. A proof of concept helps but is not needed. Please don't include real tokens, join codes or other people's data.

## What to expect

- **An acknowledgement within a few days.**
- **An assessment.** We'll confirm the problem or explain why we don't think it is a vulnerability, and keep you posted while we work on it.
- **A fix and an advisory.** Fixes go out as a new release, with a note in [CHANGELOG.md](CHANGELOG.md) and, where it is warranted, a GitHub security advisory. We'll agree a disclosure date with you; please give us a reasonable time to ship the fix before you publish.
- **Credit,** in the advisory and the changelog, if you want it. Tell us the name or handle to use, or that you'd rather stay anonymous.

Branchwall is a small project with no bug bounty, so there is no payment for reports.

## Supported versions

Releases come often, so only the latest minor version gets security fixes. A fix ships as a new patch release of that version (for example `v0.4.2` after `v0.4.1`), and older versions do not get backports: please update. Official agents update themselves; servers update by pulling the new image or binary.

| Version | Security fixes |
|---|---|
| The latest minor release (its newest patch) | yes |
| Anything older | no |

Please check that a problem still happens on the latest release (or on `main`) before reporting it.

## Scope

In scope:

- **`branchwall-server`**: the settings page and admin API, the agent endpoints, the TV page, its state and stream, GitHub webhooks and sync, art pack uploads, and the privacy settings (a TV or API showing something the settings say it must hide counts).
- **`branchwall-agent`**: the hooks it adds to Claude Code, Codex CLI and Copilot CLI, its offline queue, and its self-update. It must send only the fields listed in [docs/privacy.md](docs/privacy.md); anything more (a path, a prompt, a command) is a vulnerability.
- **The TV page** (`web/tv/`), including anything a branch name, worker name or art pack could make it do.
- **The install scripts** (`deploy/install-agent.sh` and `deploy/install-agent.ps1`, also served by the server as `/install.sh` and `/install.ps1`).
- **Release signing and builds**: the signed `checksums.txt`, the release workflow, build provenance and reproducible builds.
- **The hosted service at branchwall.dev**, with the rules below.

Out of scope: problems that need an admin password or a machine token you were given, a server deliberately exposed without HTTPS, missing hardening with no way to exploit it, and bugs in the AI tools themselves.

### Testing the hosted service

- Test only against **your own team**, or better, a server you run yourself: the hosted service is built on the server in this repository, so most problems show up there too.
- **Don't access, change or delete another team's data.** If you find you can, stop, don't keep or share what you saw, and tell us.
- **Don't disrupt the service for others**: no denial-of-service or load testing, no spam, and no automated scanning heavy enough to slow it down.
- No social engineering or phishing of anyone, and no physical attacks.

## Safe harbour

If you act in good faith and follow this policy, we will not take legal action against you or ask anyone else to, and we will treat your research as authorised. Good faith means: you look for problems to get them fixed, you avoid harming users and their data, you stop and report as soon as you find something, and you give us a chance to fix it before telling anyone else. If you are unsure whether something is allowed, ask us first at the addresses above.

## Signed releases

Every release publishes a `checksums.txt` signed with the Branchwall release key, plus GitHub build provenance for each binary and the container image, and the builds are reproducible. The install scripts and the agent's self-update check the signature before installing anything. To check a download yourself, see [Verifying a download](docs/releasing.md#verifying-a-download).
