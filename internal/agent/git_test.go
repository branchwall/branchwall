package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeRemote(t *testing.T) {
	cases := map[string]string{
		"https://github.com/Acme/Storefront.git":           "github.com/acme/storefront",
		"https://github.com/acme/repo":                     "github.com/acme/repo",
		"https://github.com/acme/repo/":                    "github.com/acme/repo",
		"https://github.com/acme/repo.git/":                "github.com/acme/repo",
		"http://GitHub.com/acme/repo.git":                  "github.com/acme/repo",
		"https://user:secret@github.com/acme/repo.git":     "github.com/acme/repo",
		"https://x-access-token:ghs_abc@github.com/acme/r": "github.com/acme/r",
		"git@github.com:acme/repo.git":                     "github.com/acme/repo",
		"git@github.com:Acme/Repo":                         "github.com/acme/repo",
		"github.com:acme/repo.git":                         "github.com/acme/repo",
		"ssh://git@github.com/acme/repo.git":               "github.com/acme/repo",
		"ssh://git@github.com:22/acme/repo.git":            "github.com/acme/repo",
		"ssh://github.com/acme/repo":                       "github.com/acme/repo",
		"git+ssh://git@github.com/acme/repo.git":           "github.com/acme/repo",
		"git://github.com/acme/repo.git":                   "github.com/acme/repo",
		"  https://github.com/acme/repo.git \n":            "github.com/acme/repo",
		"https://gitlab.example.com:8443/team/proj.git":    "gitlab.example.com/team/proj",
		"https://gitlab.com/group/subgroup/proj.git":       "", // not owner/name
		"https://github.com/acme":                          "",
		"/srv/git/repo.git":                                "",
		"../other/repo":                                    "",
		`C:\repos\thing`:                                   "",
		"file:///srv/git/acme/repo.git":                    "",
		"":                                                 "",
		"git@github.com:":                                  "",
		"https://github.com/acme/re po.git":                "",
		"https://github.com/acme/repo%2Fevil":              "",
		"git@github.com:acme/repo.git?x":                   "",
	}
	for in, want := range cases {
		if got := NormalizeRemote(in); got != want {
			t.Errorf("NormalizeRemote(%q) = %q, want %q", in, got, want)
		}
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const gitConfig = `[core]
	repositoryformatversion = 0
	bare = false
[remote "upstream"]
	url = git@github.com:someone/else.git
[Remote "origin"]
	URL = "git@github.com:Acme/Storefront.git" ; comment
	fetch = +refs/heads/*:refs/remotes/origin/*
[branch "main"]
	remote = origin
`

func TestReadGitPlainRepo(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/feat/product-list\n")
	write(t, filepath.Join(root, ".git", "config"), gitConfig)
	sub := filepath.Join(root, "src", "deep")
	_ = os.MkdirAll(sub, 0o755)
	for _, dir := range []string{root, sub} {
		gi, ok := ReadGit(dir)
		if !ok || gi.Branch != "feat/product-list" || gi.Origin != "git@github.com:Acme/Storefront.git" {
			t.Fatalf("%s: %+v %v", dir, gi, ok)
		}
	}
	// Detached HEAD.
	write(t, filepath.Join(root, ".git", "HEAD"), "3f2a9c0d1e2f3a4b5c6d7e8f9a0b1c2d3e4f5a6b\n")
	gi, ok := ReadGit(root)
	if !ok || gi.Branch != "" || gi.Origin == "" {
		t.Fatalf("detached: %+v", gi)
	}
	// Not a repo.
	if _, ok := ReadGit(t.TempDir()); ok {
		t.Fatal("temp dir is not a repo")
	}
}

func TestReadGitWorktreeAndSubmodule(t *testing.T) {
	root := t.TempDir()
	main := filepath.Join(root, "main")
	write(t, filepath.Join(main, ".git", "HEAD"), "ref: refs/heads/main\n")
	write(t, filepath.Join(main, ".git", "config"), "[remote \"origin\"]\n\turl = https://github.com/acme/app.git\n")

	// Linked worktree: .git file with an absolute gitdir, commondir relative.
	wtGit := filepath.Join(main, ".git", "worktrees", "feature")
	write(t, filepath.Join(wtGit, "HEAD"), "ref: refs/heads/feature/x\r\n")
	write(t, filepath.Join(wtGit, "commondir"), "../..\n")
	wt := filepath.Join(root, "wt-feature")
	write(t, filepath.Join(wt, ".git"), "gitdir: "+wtGit+"\n")
	gi, ok := ReadGit(filepath.Join(wt))
	if !ok || gi.Branch != "feature/x" || gi.Origin != "https://github.com/acme/app.git" {
		t.Fatalf("worktree: %+v %v", gi, ok)
	}

	// Submodule: relative gitdir into the parent's .git/modules.
	modGit := filepath.Join(main, ".git", "modules", "lib")
	write(t, filepath.Join(modGit, "HEAD"), "ref: refs/heads/dev\n")
	write(t, filepath.Join(modGit, "config"), "[remote \"origin\"]\n\turl = git@github.com:acme/lib.git\n")
	write(t, filepath.Join(main, "lib", ".git"), "gitdir: ../.git/modules/lib\n")
	gi, ok = ReadGit(filepath.Join(main, "lib"))
	if !ok || gi.Branch != "dev" || NormalizeRemote(gi.Origin) != "github.com/acme/lib" {
		t.Fatalf("submodule: %+v %v", gi, ok)
	}

	// Broken .git file: keep walking up rather than fail.
	write(t, filepath.Join(main, "broken", ".git"), "nonsense\n")
	gi, ok = ReadGit(filepath.Join(main, "broken"))
	if !ok || gi.Branch != "main" {
		t.Fatalf("broken .git file: %+v %v", gi, ok)
	}
}

func TestParseOriginURL(t *testing.T) {
	cases := map[string]string{
		gitConfig: "git@github.com:Acme/Storefront.git",
		"[remote.origin]\nurl=https://github.com/a/b\n":                     "https://github.com/a/b",
		"[remote \"Origin\"]\nurl=https://github.com/a/b\n":                 "", // subsection is case-sensitive
		"[remote \"origin\"] url = x:a/b\n":                                 "x:a/b",
		"# [remote \"origin\"]\n[core]\nurl = nope\n":                       "",
		"[remote \"origin\"]\n\tfetch = x\n[core]\n\turl = https://n/o/p\n": "",
	}
	for in, want := range cases {
		if got := parseOriginURL([]byte(in)); got != want {
			t.Errorf("parseOriginURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseHEAD(t *testing.T) {
	cases := map[string]string{
		"ref: refs/heads/main\n": "main",
		"ref:refs/heads/a/b":     "a/b",
		"ref: refs/tags/v1\n":    "",
		"0123456789abcdef\n":     "",
		"":                       "",
		"ref: refs/heads/x\r\n":  "x",
	}
	for in, want := range cases {
		if got := parseHEAD([]byte(in)); got != want {
			t.Errorf("parseHEAD(%q) = %q, want %q", in, got, want)
		}
	}
}
