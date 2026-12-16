# Security

## Reporting a vulnerability

Please report security problems privately, not in a public issue or pull request:

- on GitHub, open the **Security** tab of this repository and press **Report a vulnerability**, or
- email security@branchwall.dev.

Say what you found, which version or commit, and how to reproduce it. A proof of concept helps but is not needed. Please don't include real tokens, join codes or other people's data.

## What to expect

- An acknowledgement within a few days.
- A fix, or an explanation of why it is not a vulnerability. Fixes go out as a new release, with a note in [CHANGELOG.md](CHANGELOG.md) and, where it is warranted, a GitHub security advisory.
- Credit in the advisory if you want it.

Branchwall is a small project with no bug bounty, so there is no payment for reports.

## Scope

- **`branchwall-server`**: the settings page and admin API, the agent endpoints, the TV stream, GitHub webhooks and sync, art pack uploads, and the privacy settings (a TV or API showing something the settings say it must hide counts).
- **`branchwall-agent`**: the hooks it adds to Claude Code, Codex CLI and Copilot CLI, its offline queue, and its self-update. It must send only the fields listed in [docs/privacy.md](docs/privacy.md); anything more (a path, a prompt, a command) is a vulnerability.
- **The install scripts** (`deploy/install-agent.sh` and `deploy/install-agent.ps1`, also served by the server as `/install.sh` and `/install.ps1`).
- **Release signing and builds**: the signed `checksums.txt`, the release workflow, and reproducible builds.

Out of scope: problems that need an admin password or a machine token you were given, a server deliberately exposed without HTTPS, and bugs in the AI tools themselves.

## Supported versions

Only the latest release gets security fixes. Please check that a problem still happens there (or on `main`) before reporting it.

## Signed releases

Every release publishes a `checksums.txt` signed with the Branchwall release key, plus GitHub build provenance for each binary and the container image, and the builds are reproducible. The install scripts and the agent's self-update check the signature before installing anything. To check a download yourself, see [Verifying a download](docs/releasing.md#verifying-a-download).
