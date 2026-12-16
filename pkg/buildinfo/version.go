package buildinfo

import (
	"bufio"
	"bytes"
	"regexp"
	"strconv"
	"strings"
)

// VersionLinePrefix starts the line of checksums.txt that names the release
// ("# version: v0.5.0"). checksums.txt is what the release key signs, so
// this line is the only signed statement of which release the files belong
// to: without it, a server or a man in the middle could hand out an older,
// genuinely signed release as if it were another. It is a comment for
// `sha256sum --check`, which skips it.
const VersionLinePrefix = "# version: "

var reReleaseVersion = regexp.MustCompile(`^v?[0-9A-Za-z][0-9A-Za-z._+-]{0,39}$`)

// ChecksumsVersion returns the release version named in checksums.txt. ok
// is false when there is no version line, more than one, or one that is
// not a version: callers must then refuse the release.
func ChecksumsVersion(checksums []byte) (version string, ok bool) {
	n := 0
	sc := bufio.NewScanner(bytes.NewReader(checksums))
	for sc.Scan() {
		line := strings.TrimSuffix(sc.Text(), "\r")
		if v, found := strings.CutPrefix(line, VersionLinePrefix); found {
			version = strings.TrimSpace(v)
			n++
		}
	}
	if n != 1 || !reReleaseVersion.MatchString(version) {
		return "", false
	}
	return version, true
}

// SameVersion reports whether a and b name the same release, with or
// without the leading "v".
func SameVersion(a, b string) bool {
	return a != "" && strings.TrimPrefix(a, "v") == strings.TrimPrefix(b, "v")
}

// CompareSemver compares a and b by semver precedence (semver.org, item
// 11): major, minor and patch numerically, then a pre-release ranks below
// the release it precedes (v0.5.0-rc.1 < v0.5.0), pre-release identifiers
// compare numerically when both are numbers, else as text, numbers below
// text, and a shorter list below a longer one it starts. Build metadata
// (+…) is ignored. A leading "v" is allowed. ok is false when either is not
// a full major.minor.patch version ("dev", a commit hash): such versions
// are never ordered.
func CompareSemver(a, b string) (cmp int, ok bool) {
	pa, okA := parseSemver(a)
	pb, okB := parseSemver(b)
	if !okA || !okB {
		return 0, false
	}
	for i := range 3 {
		if c := compareInt(pa.core[i], pb.core[i]); c != 0 {
			return c, true
		}
	}
	switch {
	case len(pa.pre) == 0 && len(pb.pre) == 0:
		return 0, true
	case len(pa.pre) == 0:
		return 1, true
	case len(pb.pre) == 0:
		return -1, true
	}
	for i := 0; i < len(pa.pre) && i < len(pb.pre); i++ {
		x, y := pa.pre[i], pb.pre[i]
		nx, errX := strconv.ParseUint(x, 10, 64)
		ny, errY := strconv.ParseUint(y, 10, 64)
		var c int
		switch {
		case errX == nil && errY == nil:
			c = compareInt(nx, ny)
		case errX == nil:
			c = -1 // numbers rank below text
		case errY == nil:
			c = 1
		default:
			c = strings.Compare(x, y)
		}
		if c != 0 {
			return c, true
		}
	}
	return compareInt(len(pa.pre), len(pb.pre)), true
}

type semver struct {
	core [3]uint64
	pre  []string
}

var reSemverIdent = regexp.MustCompile(`^[0-9A-Za-z-]+$`)

func parseSemver(v string) (semver, bool) {
	var s semver
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexByte(v, '+'); i >= 0 {
		if !validIdents(v[i+1:], false) {
			return s, false
		}
		v = v[:i]
	}
	core, pre, hasPre := strings.Cut(v, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return s, false
	}
	for i, p := range parts {
		n, ok := parseNumber(p)
		if !ok {
			return s, false
		}
		s.core[i] = n
	}
	if hasPre {
		if !validIdents(pre, true) {
			return s, false
		}
		s.pre = strings.Split(pre, ".")
	}
	return s, true
}

// validIdents checks dot-separated identifiers; numeric pre-release
// identifiers must not have leading zeros.
func validIdents(s string, pre bool) bool {
	if s == "" {
		return false
	}
	for _, id := range strings.Split(s, ".") {
		if !reSemverIdent.MatchString(id) {
			return false
		}
		if pre && strings.Trim(id, "0123456789") == "" {
			if _, ok := parseNumber(id); !ok {
				return false
			}
		}
	}
	return true
}

func parseNumber(p string) (uint64, bool) {
	if p == "" || (len(p) > 1 && p[0] == '0') {
		return 0, false
	}
	n, err := strconv.ParseUint(p, 10, 64)
	return n, err == nil
}

func compareInt[T int | uint64](a, b T) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
