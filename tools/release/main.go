// Command release tags a Branchwall release, after checking it is ready.
// Standard library only. `make release VERSION=vX.Y.Z` runs it.
//
//	release tag [-dry-run] vX.Y.Z
//	    check that the tree is clean and on main, that vX.Y.Z is valid semver
//	    and newer than every existing v* tag, that CHANGELOG.md has an entry
//	    for it, that changelog.d/ has no fragments left and that
//	    `go test ./...` passes; then create the annotated tag (message: the
//	    CHANGELOG entry). It never pushes: it prints the
//	    `git push origin vX.Y.Z` that starts the release workflow.
//	release notes vX.Y.Z
//	    print the CHANGELOG.md entry for vX.Y.Z (the release workflow uses it
//	    as the release notes). Fails if there is none.
//	release changelog [-dry-run] [-date YYYY-MM-DD] vX.Y.Z
//	    gather the items under Unreleased and the fragments in changelog.d/
//	    into a "## vX.Y.Z (date)" entry, by heading, and delete the
//	    fragments. `make changelog VERSION=vX.Y.Z` runs it.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const changelog = "CHANGELOG.md"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	usage := func() int {
		fmt.Fprintln(stderr, "usage: release tag [-dry-run] vX.Y.Z | release notes vX.Y.Z | release changelog [-dry-run] [-date YYYY-MM-DD] vX.Y.Z")
		return 2
	}
	if len(args) == 0 {
		return usage()
	}
	switch args[0] {
	case "notes":
		if len(args) != 2 {
			return usage()
		}
		notes, err := readNotes(changelog, args[1])
		if err != nil {
			fmt.Fprintln(stderr, "release:", err)
			return 1
		}
		fmt.Fprintln(stdout, notes)
		return 0
	case "changelog":
		fs := flag.NewFlagSet("changelog", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dry := fs.Bool("dry-run", false, "print the entry; change nothing")
		date := fs.String("date", time.Now().UTC().Format("2006-01-02"), "the release date, YYYY-MM-DD")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 1 {
			return usage()
		}
		if err := gather(changelog, fragmentDir, fs.Arg(0), *date, *dry, stdout); err != nil {
			fmt.Fprintln(stderr, "release:", err)
			return 1
		}
		return 0
	case "tag":
		fs := flag.NewFlagSet("tag", flag.ContinueOnError)
		fs.SetOutput(stderr)
		dry := fs.Bool("dry-run", false, "run every check, but do not tag")
		if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 1 {
			return usage()
		}
		if err := tag(fs.Arg(0), *dry, stdout, stderr); err != nil {
			fmt.Fprintln(stderr, "release:", err)
			return 1
		}
		return 0
	}
	return usage()
}

func tag(version string, dry bool, stdout, stderr io.Writer) error {
	step := func(format string, a ...any) { fmt.Fprintf(stdout, "  ok  "+format+"\n", a...) }

	v, ok := parseSemver(version)
	if !ok {
		return fmt.Errorf("%q is not a semver tag like v1.2.3 or v1.2.3-rc.1", version)
	}
	step("%s is valid semver", version)

	branch, err := git("rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return err
	}
	if branch != "main" {
		return fmt.Errorf("on %q; releases are tagged on main", branch)
	}
	step("on main")

	status, err := git("status", "--porcelain")
	if err != nil {
		return err
	}
	if status != "" {
		return fmt.Errorf("the work tree is not clean:\n%s", status)
	}
	step("work tree is clean")

	if head, err := git("rev-parse", "HEAD"); err == nil {
		if remote, err := git("rev-parse", "-q", "--verify", "origin/main"); err == nil && remote != head {
			fmt.Fprintln(stderr, "  note: HEAD is not origin/main (as of the last fetch); push main before the tag")
		}
	}

	if _, err := git("rev-parse", "-q", "--verify", "refs/tags/"+version); err == nil {
		return fmt.Errorf("tag %s already exists", version)
	}
	tags, err := git("tag", "--list", "v*")
	if err != nil {
		return err
	}
	latest, latestName := semver{}, ""
	for _, t := range strings.Fields(tags) {
		if tv, ok := parseSemver(t); ok && (latestName == "" || compare(tv, latest) > 0) {
			latest, latestName = tv, t
		}
	}
	if latestName != "" && compare(v, latest) <= 0 {
		return fmt.Errorf("%s is not newer than the latest tag %s", version, latestName)
	}
	if latestName == "" {
		step("first release tag")
	} else {
		step("newer than %s", latestName)
	}

	notes, err := readNotes(changelog, version)
	if err != nil {
		return err
	}
	step("%s has an entry for %s", changelog, version)

	left, err := fragments(fragmentDir)
	if err != nil {
		return err
	}
	if len(left) > 0 {
		return fmt.Errorf("%s/ still has %d fragment(s) not in the changelog: run make changelog VERSION=%s, merge that, then tag", fragmentDir, len(left), version)
	}
	step("no fragments left in %s/", fragmentDir)

	fmt.Fprintln(stdout, "  ..  go test ./...")
	cmd := exec.Command("go", "test", "./...")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		stderr.Write(out.Bytes())
		return fmt.Errorf("go test failed: %w", err)
	}
	step("go test passes")

	if dry {
		fmt.Fprintf(stdout, "\ndry run: every check passed; %s not tagged\n", version)
		return nil
	}
	msg := "Branchwall " + version + "\n\n" + notes + "\n"
	if _, err := git("tag", "--annotate", "--cleanup=verbatim", "--message", msg, version); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "\nTagged %s (annotated, not pushed). To publish the release, run:\n\n  git push origin %s\n\n", version, version)
	fmt.Fprintln(stdout, "The release workflow then builds, signs and uploads it (docs/releasing.md).")
	fmt.Fprintf(stdout, "Changed your mind? git tag -d %s\n", version)
	return nil
}

func git(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %v %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return strings.TrimRight(string(out), "\n"), nil
}

// readNotes returns the body of the "## vX.Y.Z" (or "## [vX.Y.Z]") section
// of the changelog file.
func readNotes(file, version string) (string, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	notes, ok := section(string(b), version)
	if !ok {
		return "", fmt.Errorf("%s has no \"## %s\" entry", file, version)
	}
	if notes == "" {
		return "", fmt.Errorf("the %s entry for %s is empty", file, version)
	}
	return notes, nil
}

func section(text, version string) (string, bool) {
	head := regexp.MustCompile(`^##\s+\[?` + regexp.QuoteMeta(version) + `\]?(\s|$)`)
	var body []string
	in, found := false, false
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(line, "## ") {
			if in {
				break
			}
			if head.MatchString(line) {
				in, found = true, true
				continue
			}
		}
		if in {
			body = append(body, line)
		}
	}
	return strings.TrimSpace(strings.Join(body, "\n")), found
}

type semver struct {
	core [3]uint64
	pre  []string // dot-separated pre-release identifiers; nil for a release
}

var reSemver = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)` +
	`(?:-((?:0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)(?:\.(?:0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*))*))?` +
	`(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

// parseSemver reads a "v"-prefixed semantic version (semver.org 2.0.0).
func parseSemver(s string) (semver, bool) {
	m := reSemver.FindStringSubmatch(s)
	if m == nil {
		return semver{}, false
	}
	var v semver
	for i := range 3 {
		n, err := strconv.ParseUint(m[i+1], 10, 64)
		if err != nil {
			return semver{}, false
		}
		v.core[i] = n
	}
	if m[4] != "" {
		v.pre = strings.Split(m[4], ".")
	}
	return v, true
}

// compare orders versions by semver precedence: -1, 0 or 1.
func compare(a, b semver) int {
	for i := range a.core {
		if a.core[i] != b.core[i] {
			return cmpUint(a.core[i], b.core[i])
		}
	}
	switch {
	case a.pre == nil && b.pre == nil:
		return 0
	case a.pre == nil:
		return 1 // a release is newer than its pre-releases
	case b.pre == nil:
		return -1
	}
	for i := 0; i < len(a.pre) && i < len(b.pre); i++ {
		x, y := a.pre[i], b.pre[i]
		nx, errX := strconv.ParseUint(x, 10, 64)
		ny, errY := strconv.ParseUint(y, 10, 64)
		switch {
		case errX == nil && errY == nil:
			if nx != ny {
				return cmpUint(nx, ny)
			}
		case errX == nil:
			return -1 // numeric identifiers sort before alphanumeric ones
		case errY == nil:
			return 1
		default:
			if c := strings.Compare(x, y); c != 0 {
				return c
			}
		}
	}
	return cmpUint(uint64(len(a.pre)), uint64(len(b.pre)))
}

func cmpUint(a, b uint64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
