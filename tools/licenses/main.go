// Command licenses writes THIRD_PARTY_LICENSES.txt: the licence texts of
// everything built into the release binaries, which their licences (MIT,
// BSD and others) ask to ship with them. Standard library only.
//
//	go run ./tools/licenses            write THIRD_PARTY_LICENSES.txt
//	go run ./tools/licenses -check     fail if the file is out of date (CI)
//
// It lists the modules linked into branchwall-agent and branchwall-server
// for every release platform (`go list -deps`), then copies each module's
// licence files from the module cache: LICENSE*, LICENCE*, COPYING*,
// NOTICE*, PATENTS* and AUTHORS* at the module root. The Go standard
// library and runtime, which are in every binary, come first, then the
// third-party files the server embeds (assets, such as the TV's font). A
// module without a licence file is an error.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// The platforms `make dist` builds (AGENT_TARGETS and SERVER_TARGETS in the
// Makefile cover a subset of these).
var platforms = []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64"}

var commands = []string{"./cmd/branchwall-agent", "./cmd/branchwall-server"}

const out = "THIRD_PARTY_LICENSES.txt"

// assets are the third-party files in the repo that the server embeds, each
// with its licence file (LICENSE*) in its folder. Paths are from the repo root.
var assets = []struct{ name, version, dir string }{
	{name: "Inter typeface (web/tv/fonts/inter-ledger.woff2, a subset; the Ledger TV style)", version: "4.1", dir: "web/tv/fonts"},
}

type module struct{ path, version, dir string }

func main() {
	check := flag.Bool("check", false, "compare with "+out+" instead of writing it; exit 1 if it differs")
	flag.Parse()
	text, err := generate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "licenses:", err)
		os.Exit(1)
	}
	if *check {
		have, _ := os.ReadFile(out)
		if !bytes.Equal(have, text) {
			fmt.Fprintf(os.Stderr, "licenses: %s is out of date: run `make licenses` and commit it\n", out)
			os.Exit(1)
		}
		return
	}
	if err := os.WriteFile(out, text, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "licenses:", err)
		os.Exit(1)
	}
}

func generate() ([]byte, error) {
	mods := map[string]module{}
	for _, p := range platforms {
		goos, goarch, _ := strings.Cut(p, "/")
		cmd := exec.Command("go", append([]string{"list", "-tags", "timetzdata", "-deps", "-f",
			"{{with .Module}}{{if not .Main}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{if .Replace}}\t{{.Replace.Dir}}{{end}}{{end}}{{end}}"}, commands...)...)
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0", "GOFLAGS=-mod=readonly")
		cmd.Stderr = os.Stderr
		b, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("go list for %s: %w", p, err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			f := strings.Split(line, "\t")
			if len(f) < 3 {
				continue
			}
			m := module{path: f[0], version: f[1], dir: f[2]}
			if len(f) == 4 && f[3] != "" {
				m.dir = f[3]
			}
			mods[m.path] = m
		}
	}
	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return nil, fmt.Errorf("go env GOROOT: %w", err)
	}

	var buf bytes.Buffer
	buf.WriteString(`Third-party licences for Branchwall

The Branchwall binaries (branchwall-agent and branchwall-server) and the
container image include the code below; the server also includes the
font listed after the Go standard library. Branchwall itself is licensed
under the Apache License 2.0 (LICENSE and NOTICE). This file is generated
by tools/licenses; do not edit it by hand.
`)
	if err := section(&buf, "Go standard library and runtime", "", strings.TrimSpace(string(goroot))); err != nil {
		return nil, err
	}
	// Files that are not Go code but are built into the server (web/embed.go).
	for _, a := range assets {
		if err := section(&buf, a.name, a.version, a.dir); err != nil {
			return nil, err
		}
	}
	paths := make([]string, 0, len(mods))
	for p := range mods {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		m := mods[p]
		if err := section(&buf, m.path, m.version, m.dir); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}

// section appends one module's licence files.
func section(buf *bytes.Buffer, name, version, dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	var files []string
	for _, e := range entries {
		n := strings.ToUpper(e.Name())
		if e.IsDir() {
			continue
		}
		for _, pre := range []string{"LICENSE", "LICENCE", "COPYING", "NOTICE", "PATENTS", "AUTHORS"} {
			if strings.HasPrefix(n, pre) {
				files = append(files, e.Name())
				break
			}
		}
	}
	if len(files) == 0 {
		return fmt.Errorf("%s %s: no licence file in %s", name, version, dir)
	}
	sort.Strings(files)
	title := name
	if version != "" {
		title += " " + version
	}
	fmt.Fprintf(buf, "\n%s\n%s\n", strings.Repeat("=", 78), title)
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			return err
		}
		fmt.Fprintf(buf, "%s\n--- %s\n\n%s\n", strings.Repeat("=", 78), f, strings.TrimRight(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n"))
	}
	return nil
}
