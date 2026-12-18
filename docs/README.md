# Documentation

| Doc | What it covers |
|---|---|
| [privacy.md](privacy.md) | what is collected, kept and shown, and the privacy controls |
| [security.md](security.md) | the security model: what the agent sends, signed releases, tokens, server hardening |
| [architecture.md](architecture.md) | how the agent, the server and the TV page fit together |
| [protocol.md](protocol.md) | wire formats, routes, server flags and environment variables, the admin API |
| [embedding.md](embedding.md) | running the server inside another Go program, and running many in one process |
| [packs.md](packs.md) | making an art pack: workers and scenery as PNG sheets |
| [workers.md](workers.md) | Peg, Bolt and Digby, the built-in worker designs |
| [releasing.md](releasing.md) | cutting a release, the signing key, verifying a download |

Elsewhere in the repo:

| Doc | What it covers |
|---|---|
| [deploy/README.md](../deploy/README.md) | running the server (Docker, systemd), GitHub access, adding machines, backups |
| [deploy/tv/README.md](../deploy/tv/README.md) | choosing and setting up the device that shows the TV page |
| [internal/agent/README.md](../internal/agent/README.md) | installing and using `branchwall-agent` |
| [internal/agent/HOOKS.md](../internal/agent/HOOKS.md) | the Claude Code hooks the agent relies on |
| [internal/agent/TOOLS.md](../internal/agent/TOOLS.md) | the Codex CLI and Copilot CLI hooks |
| [pkg/github/README.md](../pkg/github/README.md) | the GitHub source: the App, webhooks, polling and the API call budget |
| [web/tv/README.md](../web/tv/README.md) | the TV page: files, address options, how the state is drawn |
| [tools/shots/README.md](../tools/shots/README.md) | re-making the screenshots |
| [tools/uitest/README.md](../tools/uitest/README.md) | browser checks: the TV page at screen sizes from 720p to 16K, the settings page's update parts |
| [tools/export-pack/README.md](../tools/export-pack/README.md) | exporting the built-in art as a template pack |
| [CHANGELOG.md](../CHANGELOG.md) | what changed in each release |
| [CONTRIBUTING.md](../CONTRIBUTING.md) | building, testing and pull requests |
| [SECURITY.md](../SECURITY.md) | reporting a vulnerability, supported versions, scope, safe harbour |
| [CODE_OF_CONDUCT.md](../CODE_OF_CONDUCT.md) | the Contributor Covenant 2.1 |
| [LICENSE](../LICENSE), [NOTICE](../NOTICE) | the Apache License 2.0 and the copyright notice |
