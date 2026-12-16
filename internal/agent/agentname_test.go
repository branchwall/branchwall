package agent

import "testing"

func init() {
	// cmdJoin runs here inside agent.test; the name check is tested end to
	// end in cmd/branchwall-agent.
	agentNameOK = func(string) bool { return true }
}

func TestIsAgentName(t *testing.T) {
	for _, n := range []string{"branchwall-agent", "branchwall-agent.exe", "Branchwall-Agent.EXE", "branchwall-agent_linux_amd64", "branchwall-agent_windows_amd64.exe", "branchwall-agent-dev"} {
		if !isAgentName(n) {
			t.Errorf("%s: want agent", n)
		}
	}
	for _, n := range []string{"bwa", "agent.test", "branchwall", "my-branchwall-agent", "branchwall-agent x"} {
		if isAgentName(n) {
			t.Errorf("%s: want not agent", n)
		}
	}
}
