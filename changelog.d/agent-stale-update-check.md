### Fixed
- Agent: after a reinstall or a manual swap, `branchwall-agent status` no longer shows the replaced binary's last update check (such as "v0.1.3 is available (this agent runs v0.1.1)" on v0.1.3); it says no check has been made by this binary yet. Joining a different server also clears the last server's update check and policy.
