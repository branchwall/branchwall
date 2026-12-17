### Changed
- Agent: running `join` again (for example the install script, to update) on a machine that already reports from some AI tools now updates exactly those tools and no longer adds newly found ones. For each tool it found but left out it prints one line with the command that adds it (`branchwall-agent join <server> --tool copilot`). A first join still hooks every tool it finds, and `--tool` always wins.
- Agent: GitHub Copilot CLI counts as installed only when `COPILOT_HOME` is set, `copilot` is on `PATH`, or `~/.copilot` holds `config.json` or `session-state/` (or a hook file of your own). A `~/.copilot` folder holding only `logs/` no longer does.
- Agent: `status` lists each supported tool as hooked, found but not hooked (with why, and the command that adds it), or not found.

### Added
- Install scripts: `--tool` (`install-agent.sh`) and `-Tool` (`install-agent.ps1`) choose the AI tools to hook, as a comma list of `claude-code`, `codex`, `copilot`, passed to `join --tool`. Unknown names stop the script before it downloads anything.

### Fixed
- Agent: `leave --tool copilot` also removes the `~/.copilot/hooks` folder when `join` created it and it is now empty, and the agent no longer keeps a backup of its own Copilot hooks file.
