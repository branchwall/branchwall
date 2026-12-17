package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// fragmentDir holds one file per change waiting for the next release, so
// pull requests never edit the same lines of CHANGELOG.md.
const fragmentDir = "changelog.d"

// headings are the sections a release entry may have, in the order they are
// written (Keep a Changelog's, then Build).
var headings = []string{"Added", "Changed", "Deprecated", "Removed", "Fixed", "Security", "Build"}

// fragments lists the fragment files, sorted by name. README.md is the
// folder's own explanation, not a fragment.
func fragments(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") || strings.EqualFold(e.Name(), "README.md") {
			continue
		}
		files = append(files, filepath.Join(dir, e.Name()))
	}
	slices.Sort(files)
	return files, nil
}

// parseItems reads "### Heading" lines and the list items under them. A list
// item is a "- " line and any indented lines after it. Other text (the
// pointer to changelog.d/ under Unreleased, blank lines) is ignored.
func parseItems(name, text string, into map[string][]string) error {
	heading := ""
	var item []string
	flush := func() {
		if len(item) > 0 {
			into[heading] = append(into[heading], strings.Join(item, "\n"))
			item = nil
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "### "):
			flush()
			heading = strings.TrimSpace(strings.TrimPrefix(line, "### "))
			if !slices.Contains(headings, heading) {
				return fmt.Errorf("%s: unknown heading %q; use one of %s", name, heading, strings.Join(headings, ", "))
			}
		case strings.HasPrefix(line, "- "):
			flush()
			if heading == "" {
				return fmt.Errorf("%s: %q has no \"### Heading\" above it", name, line)
			}
			item = []string{line}
		case len(item) > 0 && (strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t")):
			item = append(item, line)
		default:
			flush()
		}
	}
	flush()
	return nil
}

// unreleased returns the line range [start, end) of the body of the
// "## Unreleased" section, and false if there is none.
func unreleased(lines []string) (start, end int, ok bool) {
	for i, line := range lines {
		if strings.HasPrefix(line, "## ") {
			if ok {
				return start, i, true
			}
			if strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(line, "## ")), "Unreleased") {
				start, ok = i+1, true
			}
		}
	}
	return start, len(lines), ok
}

// gather writes the "## vX.Y.Z (date)" entry from the items under
// Unreleased and every fragment, keeps Unreleased's own text (the pointer to
// changelog.d/), and deletes the fragments. With dry, it prints the entry and
// changes nothing.
func gather(changelogFile, dir, version, date string, dry bool, stdout io.Writer) error {
	if _, ok := parseSemver(version); !ok {
		return fmt.Errorf("%q is not a semver tag like v1.2.3 or v1.2.3-rc.1", version)
	}
	if _, err := time.Parse("2006-01-02", date); err != nil {
		return fmt.Errorf("date %q is not YYYY-MM-DD", date)
	}
	b, err := os.ReadFile(changelogFile)
	if err != nil {
		return err
	}
	text := strings.ReplaceAll(string(b), "\r\n", "\n")
	if _, found := section(text, version); found {
		return fmt.Errorf("%s already has a %s entry", changelogFile, version)
	}
	lines := strings.Split(text, "\n")
	start, end, ok := unreleased(lines)
	if !ok {
		return fmt.Errorf("%s has no \"## Unreleased\" heading", changelogFile)
	}

	items := map[string][]string{}
	if err := parseItems(changelogFile+" (Unreleased)", strings.Join(lines[start:end], "\n"), items); err != nil {
		return err
	}
	files, err := fragments(dir)
	if err != nil {
		return err
	}
	for _, f := range files {
		fb, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		before := total(items)
		if err := parseItems(f, string(fb), items); err != nil {
			return err
		}
		if total(items) == before {
			return fmt.Errorf("%s has no list items", f)
		}
	}

	var entry []string
	for _, h := range headings {
		if len(items[h]) == 0 {
			continue
		}
		if len(entry) > 0 {
			entry = append(entry, "")
		}
		entry = append(entry, "### "+h)
		entry = append(entry, items[h]...)
	}
	if len(entry) == 0 {
		return fmt.Errorf("nothing to release: no items under Unreleased in %s and no fragments in %s/", changelogFile, dir)
	}

	// Unreleased keeps its own text without the items; the new entry follows.
	keep := keepText(lines[start:end])
	var out []string
	out = append(out, lines[:start]...)
	out = append(out, "")
	if len(keep) > 0 {
		out = append(out, keep...)
		out = append(out, "")
	}
	out = append(out, "## "+version+" ("+date+")", "")
	out = append(out, entry...)
	out = append(out, "")
	rest := lines[end:]
	out = append(out, rest...)
	result := strings.Join(out, "\n")

	if dry {
		fmt.Fprintf(stdout, "## %s (%s)\n\n%s\n\n(dry run: %s and %s/ unchanged; %d fragment(s))\n",
			version, date, strings.Join(entry, "\n"), changelogFile, dir, len(files))
		return nil
	}
	if err := os.WriteFile(changelogFile, []byte(result), 0o644); err != nil {
		return err
	}
	for _, f := range files {
		if err := os.Remove(f); err != nil {
			return err
		}
	}
	fmt.Fprintf(stdout, "Wrote the %s entry to %s from %d fragment(s) and removed them.\n", version, changelogFile, len(files))
	fmt.Fprintln(stdout, "Read it, add a one-line summary under the heading if you like, and open the changelog pull request.")
	return nil
}

// keepText returns Unreleased's lines that are not headings or list items:
// its explanation, trimmed of blank lines at either end.
func keepText(body []string) []string {
	var keep []string
	inItem := false
	for _, line := range body {
		switch {
		case strings.HasPrefix(line, "### "), strings.HasPrefix(line, "- "):
			inItem = strings.HasPrefix(line, "- ")
			continue
		case inItem && (strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t")):
			continue
		}
		inItem = false
		keep = append(keep, line)
	}
	for len(keep) > 0 && strings.TrimSpace(keep[0]) == "" {
		keep = keep[1:]
	}
	for len(keep) > 0 && strings.TrimSpace(keep[len(keep)-1]) == "" {
		keep = keep[:len(keep)-1]
	}
	return keep
}

func total(items map[string][]string) int {
	n := 0
	for _, v := range items {
		n += len(v)
	}
	return n
}
