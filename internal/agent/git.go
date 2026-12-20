package agent

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// GitInfo is what the agent reads from a working folder's repository. It is
// read straight from the files under .git, never by running git: that is
// fast, cannot hang on a credential prompt or a slow filesystem hook, and
// works when git is not installed.
type GitInfo struct {
	Origin   string // raw remote.origin.url, "" if none
	Branch   string // "" if detached or unknown
	Unpushed int    // commits on Branch not on origin (see unpushed.go); 0 if none or unknown
}

const maxGitFile = 256 << 10

var errNotRegular = errors.New("not a regular file")

// openRegular opens path for reading only when it is a regular file. Files
// under .git come from whoever made the repository: a FIFO named HEAD or
// config would block a plain open until something writes to it, and a
// device would never end. So the open does not block (O_NONBLOCK; it has
// no effect on Windows, where a named pipe cannot live in a folder) and the
// type is checked on the open file, not on the name.
func openRegular(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = errNotRegular
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func readSmall(path string) ([]byte, error) {
	f, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var buf bytes.Buffer
	_, err = buf.ReadFrom(io.LimitReader(f, maxGitFile))
	return buf.Bytes(), err
}

// GitWant says what to read beyond the origin URL. A field the person
// turned off (privacy off branch / unpushed) is not read at all.
type GitWant struct {
	Branch   bool // read HEAD
	Unpushed bool // count unpushed commits (needs Branch)
}

// gitWantAll reads everything.
var gitWantAll = GitWant{Branch: true, Unpushed: true}

// ReadGit walks up from dir to the first .git (directory, or file holding
// "gitdir: …" for worktrees and submodules) and reads HEAD and the origin URL.
// ok is false when dir is not inside a repository.
func ReadGit(dir string) (info GitInfo, ok bool) { return ReadGitWant(dir, gitWantAll) }

// ReadGitWant is ReadGit reading only what want asks for besides the
// origin URL.
func ReadGitWant(dir string, want GitWant) (info GitInfo, ok bool) {
	dir = filepath.Clean(dir)
	for i := 0; i < 64; i++ {
		dotgit := filepath.Join(dir, ".git")
		if fi, err := os.Stat(dotgit); err == nil {
			gitDir := ""
			if fi.IsDir() {
				gitDir = dotgit
			} else if fi.Mode().IsRegular() {
				gitDir = readGitdirFile(dotgit)
			}
			if gitDir != "" {
				return readGitDir(gitDir, want), true
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return GitInfo{}, false
}

// readGitdirFile parses a ".git" file: "gitdir: <path>", path relative to
// the file's directory when not absolute.
func readGitdirFile(path string) string {
	b, err := readSmall(path)
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(firstLine(b))
	rest, found := strings.CutPrefix(line, "gitdir:")
	if !found {
		return ""
	}
	p := strings.TrimSpace(rest)
	if p == "" {
		return ""
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(filepath.Dir(path), p)
	}
	return filepath.Clean(p)
}

func readGitDir(gitDir string, want GitWant) GitInfo {
	var info GitInfo
	if want.Branch {
		if b, err := readSmall(filepath.Join(gitDir, "HEAD")); err == nil {
			info.Branch = parseHEAD(b)
		}
	}
	// A linked worktree's gitdir has a "commondir" file pointing at the main
	// repository's .git, which holds the shared config.
	common := gitDir
	if b, err := readSmall(filepath.Join(gitDir, "commondir")); err == nil {
		p := strings.TrimSpace(firstLine(b))
		if p != "" {
			if !filepath.IsAbs(p) {
				p = filepath.Join(gitDir, p)
			}
			common = filepath.Clean(p)
		}
	}
	if b, err := readSmall(filepath.Join(common, "config")); err == nil {
		info.Origin = parseOriginURL(b)
	}
	if want.Unpushed && info.Branch != "" && info.Origin != "" {
		info.Unpushed = countUnpushed(common, info.Branch)
	}
	return info
}

// parseHEAD returns the branch for "ref: refs/heads/<name>", else "".
func parseHEAD(b []byte) string {
	line := strings.TrimSpace(firstLine(b))
	ref, ok := strings.CutPrefix(line, "ref:")
	if !ok {
		return "" // detached: a bare commit id
	}
	name, ok := strings.CutPrefix(strings.TrimSpace(ref), "refs/heads/")
	if !ok {
		return ""
	}
	return name
}

func firstLine(b []byte) string {
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		b = b[:i]
	}
	return strings.TrimSuffix(string(b), "\r")
}

// parseOriginURL finds url in [remote "origin"] in a git config file. It
// handles the common syntax (section case-insensitive, subsection exact,
// keys case-insensitive, quoted values, comments). It does not follow
// [include] or apply url.<x>.insteadOf rewrites.
func parseOriginURL(b []byte) string {
	inOrigin := false
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 4096), maxGitFile)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if line[0] == '[' {
			end := strings.IndexByte(line, ']')
			if end < 0 {
				inOrigin = false
				continue
			}
			inOrigin = isOriginSection(line[1:end])
			line = strings.TrimSpace(line[end+1:])
			if line == "" {
				continue
			}
		}
		if !inOrigin {
			continue
		}
		key, val, found := strings.Cut(line, "=")
		if !found || !strings.EqualFold(strings.TrimSpace(key), "url") {
			continue
		}
		return gitConfigValue(strings.TrimSpace(val))
	}
	return ""
}

func isOriginSection(s string) bool {
	s = strings.TrimSpace(s)
	sec, sub, found := strings.Cut(s, " ")
	if found {
		return strings.EqualFold(sec, "remote") && strings.TrimSpace(sub) == `"origin"`
	}
	// Old syntax [remote.origin].
	return strings.EqualFold(s, "remote.origin")
}

// gitConfigValue strips quotes, inline comments and simple escapes.
func gitConfigValue(v string) string {
	var out strings.Builder
	inQuote := false
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c == '"':
			inQuote = !inQuote
		case c == '\\' && i+1 < len(v):
			i++
			switch v[i] {
			case 'n':
				out.WriteByte('\n')
			case 't':
				out.WriteByte('\t')
			default:
				out.WriteByte(v[i])
			}
		case (c == '#' || c == ';') && !inQuote:
			return strings.TrimSpace(out.String())
		default:
			out.WriteByte(c)
		}
	}
	return strings.TrimSpace(out.String())
}

// NormalizeRemote turns a remote URL into "host/owner/name", lowercase, or ""
// if it is not of that shape. Handles https://, http://, ssh://, git://,
// scp-like "git@host:owner/name.git", user info, ports and a trailing .git.
func NormalizeRemote(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var host, path string
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil {
			return ""
		}
		switch strings.ToLower(u.Scheme) {
		case "https", "http", "ssh", "git", "git+ssh", "ssh+git":
		default:
			return ""
		}
		host = u.Hostname()
		path = u.Path
	} else {
		// scp-like: [user@]host:path. A colon before any slash is required,
		// and a Windows drive ("C:\…") or local path is not a remote.
		colon := strings.IndexByte(raw, ':')
		slash := strings.IndexAny(raw, `/\`)
		if colon <= 0 || (slash >= 0 && slash < colon) {
			return ""
		}
		host = raw[:colon]
		if at := strings.LastIndexByte(host, '@'); at >= 0 {
			host = host[at+1:]
		}
		if len(host) == 1 { // drive letter
			return ""
		}
		path = raw[colon+1:]
	}
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, "/")
	path = strings.TrimSuffix(strings.TrimSuffix(path, ".git"), "/")
	parts := strings.Split(path, "/")
	if host == "" || len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return ""
	}
	id := strings.ToLower(host + "/" + parts[0] + "/" + parts[1])
	if !protocol.ValidRepoID(id) {
		return ""
	}
	return id
}
