package deploy

import (
	"strings"
	"testing"

	"github.com/branchwall/branchwall/pkg/buildinfo"
)

// The install scripts check checksums.txt.sig with a copy of the release
// key; after a key rotation all copies must change together.
func TestInstallScriptsCarryReleaseKey(t *testing.T) {
	for name, want := range map[string]string{
		"install-agent.sh":  `RELEASE_KEY="` + buildinfo.ReleaseKey + `"`,
		"install-agent.ps1": `$ReleaseKey = "` + buildinfo.ReleaseKey + `"`,
	} {
		b, err := InstallScripts.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), want) {
			t.Errorf("%s does not embed buildinfo.ReleaseKey (want %s)", name, want)
		}
	}
}

// The scripts require a signature for every source (--from included) and,
// unless the URL given is http://, refuse plain http downloads. Served by a
// server, they still try GitHub first and keep that server as the fallback
// (pkg/server runs the sh script against a fake GitHub; the ps1 is not run).
func TestInstallScriptsRequireSignature(t *testing.T) {
	for name, checks := range map[string]struct{ want, never []string }{
		"install-agent.sh": {
			want:  []string{"REQUIRE_SIG=1", "--proto '=https' --proto-redir '=https'", "--https-only", `SIGNED_VER=$(sed -n 's/^# version: //p'`},
			never: []string{"REQUIRE_SIG:=0", `REQUIRE_SIG=""`, `FROM="$SERVED_BY`},
		},
		"install-agent.ps1": {
			want: []string{"$sigRequired = -not $NoRequireSignature", `-like "# version: *"`,
				`try { Get-FromGitHub $D } catch { $ghErr = $_ }`, `if (-not $From -and $ServedBy -and $ServedDist -eq "1")`,
				`GitHub could not be reached`, `$D = New-AttemptDir "dl2"`},
			never: []string{"$sigRequired = [bool]$RequireSignature", `$From = "$ServedBy`},
		},
	} {
		b, err := InstallScripts.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range checks.want {
			if !strings.Contains(string(b), w) {
				t.Errorf("%s lacks %s", name, w)
			}
		}
		for _, n := range checks.never {
			if strings.Contains(string(b), n) {
				t.Errorf("%s still has %s", name, n)
			}
		}
	}
}
