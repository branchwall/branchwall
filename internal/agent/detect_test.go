package agent

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// isolate points HOME, the tools' folder variables and PATH at empty
// places, so detection sees only what the test makes.
func isolateTools(t *testing.T) (home string) {
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", t.TempDir())
	for _, v := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "COPILOT_HOME"} {
		t.Setenv(v, "")
	}
	return home
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Copilot CLI counts as installed only on a sign it really ran here: a
// bare ~/.copilot, a logs/ folder, or a hooks/ folder holding only our
// own file is not enough (seen on a Windows machine with no Copilot CLI).
func TestDetectCopilotStrict(t *testing.T) {
	ours := filepath.Join(".copilot", "hooks", copilotFile)
	for _, c := range []struct {
		name  string
		files []string
		dirs  []string
		env   string
		want  string // substring of the reason; "" = not detected
	}{
		{name: "nothing"},
		{name: "bare folder", dirs: []string{".copilot"}},
		{name: "logs only", files: []string{".copilot/logs/a.log", ".copilot/logs/b.log"}},
		{name: "our hooks file only", files: []string{ours}},
		{name: "our file and its old backup", files: []string{ours, ours + backupSuffix}},
		{name: "empty hooks folder", dirs: []string{".copilot/hooks"}},
		{name: "config.json", files: []string{".copilot/config.json"}, want: "found ~/.copilot/config.json"},
		{name: "session-state", dirs: []string{".copilot/session-state"}, want: "found ~/.copilot/session-state"},
		{name: "a hook file of the user's", files: []string{ours, ".copilot/hooks/mine.json"}, want: "found ~/.copilot/hooks/mine.json"},
		{name: "COPILOT_HOME", env: "set", want: "COPILOT_HOME is set"},
	} {
		t.Run(c.name, func(t *testing.T) {
			home := isolateTools(t)
			for _, f := range c.files {
				writeFile(t, filepath.Join(home, f), "{}")
			}
			for _, d := range c.dirs {
				os.MkdirAll(filepath.Join(home, d), 0o700)
			}
			if c.env != "" {
				t.Setenv("COPILOT_HOME", filepath.Join(home, "elsewhere"))
			}
			got := copilotTool.Detect()
			if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
				t.Fatalf("Detect() = %q, want %q", got, c.want)
			}
		})
	}
	t.Run("copilot on PATH", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("PATHEXT")
		}
		isolateTools(t)
		bin := t.TempDir()
		writeFile(t, filepath.Join(bin, "copilot"), "#!/bin/sh\n")
		os.Chmod(filepath.Join(bin, "copilot"), 0o755)
		t.Setenv("PATH", bin)
		if got := copilotTool.Detect(); !strings.Contains(got, "found "+bin) {
			t.Fatalf("Detect() = %q", got)
		}
	})
}

// pickTools: a first join takes every tool found; once any tool has
// Branchwall hooks, a join without --tool takes exactly the hooked ones.
func TestPickTools(t *testing.T) {
	names := func(ts []*Tool) string {
		var s []string
		for _, x := range ts {
			s = append(s, string(x.Agent))
		}
		return strings.Join(s, ",")
	}
	t.Run("first join takes every tool found", func(t *testing.T) {
		home := isolateTools(t)
		os.MkdirAll(filepath.Join(home, ".claude"), 0o700)
		writeFile(t, filepath.Join(home, ".copilot", "config.json"), "{}")
		p := pickTools(nil, "")
		if names(p.tools) != "claude-code,copilot" || len(p.held) != 0 || names(p.skipped) != "codex" {
			t.Fatalf("tools %s held %s skipped %s", names(p.tools), names(p.held), names(p.skipped))
		}
	})
	t.Run("nothing found: Claude Code by default", func(t *testing.T) {
		isolateTools(t)
		p := pickTools(nil, "")
		if names(p.tools) != "claude-code" || len(p.held) != 0 {
			t.Fatalf("tools %s held %s", names(p.tools), names(p.held))
		}
	})
	t.Run("re-join keeps the hooked tools, holds the new one", func(t *testing.T) {
		home := isolateTools(t)
		settings := filepath.Join(home, ".claude", "settings.json")
		ch, err := claudeTool.Plan(settings, "/opt/bin/branchwall-agent", "linux")
		if err != nil || ch.Apply() != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(home, ".copilot", "config.json"), "{}")
		// No config: the hooks in the file are enough (another server's
		// join, or a config folder that was removed).
		p := pickTools(nil, "")
		if names(p.tools) != "claude-code" || names(p.held) != "copilot" || names(p.skipped) != "codex" {
			t.Fatalf("tools %s held %s skipped %s", names(p.tools), names(p.held), names(p.skipped))
		}
		if !strings.HasPrefix(p.why[claudeTool], "already hooked in ") || p.heldWhy[copilotTool] != "found ~/.copilot/config.json" {
			t.Fatalf("why %q held %q", p.why[claudeTool], p.heldWhy[copilotTool])
		}
		// A config that names the tool counts as hooked too.
		cfg := &Config{Tools: map[string]string{"codex": filepath.Join(home, ".codex", "hooks.json")}}
		p = pickTools(cfg, "")
		if names(p.tools) != "claude-code,codex" || p.why[codexTool] != "hooked by an earlier join" {
			t.Fatalf("with config: tools %s why %q", names(p.tools), p.why[codexTool])
		}
	})
	t.Run("--settings adds Claude Code", func(t *testing.T) {
		home := isolateTools(t)
		cfg := &Config{Tools: map[string]string{"codex": filepath.Join(home, ".codex", "hooks.json")}}
		p := pickTools(cfg, filepath.Join(home, "alt.json"))
		if names(p.tools) != "claude-code,codex" || p.why[claudeTool] != "--settings given" {
			t.Fatalf("tools %s why %q", names(p.tools), p.why[claudeTool])
		}
	})
}

// leave takes away only the folders join made, and only when empty.
func TestRemoveEmptyDirs(t *testing.T) {
	root := t.TempDir()
	hooks := filepath.Join(root, ".copilot", "hooks")
	file := filepath.Join(hooks, copilotFile)
	ch, err := copilotTool.Plan(file, "/opt/bin/branchwall-agent", "linux")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{hooks, filepath.Join(root, ".copilot")}; strings.Join(ch.NewDirs, "|") != strings.Join(want, "|") {
		t.Fatalf("NewDirs %v, want %v", ch.NewDirs, want)
	}
	if err := ch.Apply(); err != nil {
		t.Fatal(err)
	}
	// Our file is still there: nothing goes.
	removed, rest := removeEmptyDirs(ch.NewDirs, file)
	if len(removed) != 0 || len(rest) != 2 {
		t.Fatalf("removed %v rest %v", removed, rest)
	}
	// Something of the user's in ~/.copilot: hooks/ goes, ~/.copilot stays.
	writeFile(t, filepath.Join(root, ".copilot", "config.json"), "{}")
	os.Remove(file)
	removed, rest = removeEmptyDirs(ch.NewDirs, file)
	if len(removed) != 1 || removed[0] != hooks || len(rest) != 1 {
		t.Fatalf("removed %v rest %v", removed, rest)
	}
	if _, err := os.Stat(filepath.Join(root, ".copilot", "config.json")); err != nil {
		t.Fatal("user file removed")
	}
	// A folder not on the list is never touched.
	other := filepath.Join(root, "other")
	os.MkdirAll(other, 0o700)
	removeEmptyDirs(nil, filepath.Join(other, "x"))
	if _, err := os.Stat(other); err != nil {
		t.Fatal("unlisted folder removed")
	}
}

// Our own Copilot file gets no backup, and removing it removes an old one.
func TestCopilotOwnFileNoBackup(t *testing.T) {
	file := filepath.Join(t.TempDir(), "hooks", copilotFile)
	for i := 0; i < 2; i++ {
		ch, err := copilotTool.Plan(file, "/opt/bin/branchwall-agent"+strings.Repeat("x", i), "linux")
		if err != nil || ch.Apply() != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(file + backupSuffix); !os.IsNotExist(err) {
		t.Fatal("backup of our own file written")
	}
	writeFile(t, file+backupSuffix, "{}") // from an older agent
	ch, err := copilotTool.Plan(file, "", "linux")
	if err != nil || !ch.Remove || ch.Apply() != nil {
		t.Fatalf("%+v %v", ch, err)
	}
	for _, p := range []string{file, file + backupSuffix} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s left", p)
		}
	}
}

// The install scripts check --tool / -Tool against their own copy of the
// ids join accepts: every id there must work with join, and every tool
// must be there.
func TestInstallScriptsKnowTheTools(t *testing.T) {
	for file, re := range map[string]*regexp.Regexp{
		"install-agent.sh":  regexp.MustCompile(`(?m)^TOOL_IDS="([^"]*)"$`),
		"install-agent.ps1": regexp.MustCompile(`(?m)^\$ToolIds = @\(([^)]*)\)$`),
	} {
		b, err := os.ReadFile(filepath.Join("..", "..", "deploy", file))
		if err != nil {
			t.Fatal(err)
		}
		m := re.FindSubmatch(b)
		if m == nil {
			t.Fatalf("%s: no tool id list", file)
		}
		ids := strings.Fields(strings.NewReplacer(",", " ", `"`, " ").Replace(string(m[1])))
		for _, id := range ids {
			if ToolByID(id) == nil {
				t.Errorf("%s accepts %q, which join does not", file, id)
			}
		}
		for _, tool := range Tools {
			if !slices.Contains(ids, string(tool.Agent)) {
				t.Errorf("%s does not accept %q", file, tool.Agent)
			}
		}
	}
}
