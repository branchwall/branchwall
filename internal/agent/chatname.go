package agent

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// Worker names from chat titles.
//
// When the server's display.chat_names is on, a chat titled "Fix login
// [Bret]" makes the session's worker "Bret". The title comes from Claude
// Code's own files, which are an internal format that can change, so every
// step here fails quietly to "no name".
//
// PRIVACY: the title is read into memory only to find the first "[...]".
// The title itself is never sent, logged or written anywhere; only the
// validated name inside the brackets is used, and only that name is cached.

const (
	titleTail      = 256 << 10 // read at most this much of a transcript per hook
	namesFile      = "names.json"
	namesKeep      = 200                // sessions kept in the cache
	namesMaxAge    = 7 * 24 * time.Hour // cache entries unused this long are dropped
	sessionsRetry  = 15 * time.Second   // how often the sessions/*.json fallback is re-read
	sessionsMax    = 256                // files looked at in sessions/
	sessionFileMax = 64 << 10           // bytes read from one sessions/*.json
)

// nameEntry is one session's cached result. It holds sizes and times, a
// flag and the extracted name; never the title.
type nameEntry struct {
	Size    int64  `json:"size"`              // transcript size when last read
	Mtime   int64  `json:"mtime"`             // transcript mtime (unix ns) when last read
	Scanned int64  `json:"scanned"`           // offset just past the last complete line read
	Title   bool   `json:"title,omitempty"`   // the transcript had a custom title
	Name    string `json:"name,omitempty"`    // name from the brackets, "" = none
	SessAt  int64  `json:"sess_at,omitempty"` // when sessions/*.json was last read (unix ns)
	SessNm  string `json:"sess_nm,omitempty"` // name found there
	Seen    int64  `json:"seen"`              // last use (unix s), for pruning
}

// NameFromTitle returns the validated text inside the first "[...]" of a
// chat title, or "" when there is none or it is not a valid name.
func NameFromTitle(title string) string {
	i := strings.IndexByte(title, '[')
	if i < 0 {
		return ""
	}
	j := strings.IndexByte(title[i+1:], ']')
	if j < 0 {
		return ""
	}
	n, err := protocol.NormalizeName(title[i+1 : i+1+j])
	if err != nil {
		return ""
	}
	return n
}

// claudeDir is Claude Code's config folder: $CLAUDE_CONFIG_DIR or ~/.claude.
func claudeDir(env Env) string {
	if d := env.Getenv("CLAUDE_CONFIG_DIR"); d != "" {
		return d
	}
	if env.Home == "" {
		return ""
	}
	return filepath.Join(env.Home, ".claude")
}

// ChatName finds the worker name in the session's chat title, using and
// updating the cache in dir. key is the session's hash. Call it only when
// the server enabled chat names: it opens Claude Code's files.
func ChatName(dir, key string, in *HookInput, env Env) (name string) {
	defer func() {
		if recover() != nil {
			name = ""
		}
	}()
	cache := loadNames(dir)
	old, had := cache[key]
	e := old
	now := env.Now()
	e.Seen = now.Unix()

	found := false
	if in.TranscriptPath != "" && filepath.IsAbs(in.TranscriptPath) {
		e, found = scanTranscript(in.TranscriptPath, e, env)
	}
	if found || e.Title {
		name = e.Name
	} else {
		// No title in the transcript: try sessions/<pid>.json, at most every
		// sessionsRetry.
		if e.SessAt == 0 || now.Sub(time.Unix(0, e.SessAt)) >= sessionsRetry || now.Before(time.Unix(0, e.SessAt)) {
			e.SessNm = sessionFileName(env, in.SessionID)
			e.SessAt = now.UnixNano()
		}
		name = e.SessNm
	}
	// Seen is coarse (seconds) so a busy session rewrites the cache only
	// when something else changed or a second passed.
	if !had || e != old {
		cache[key] = e
		saveNames(dir, cache, now)
	}
	return name
}

// scanTranscript reads the part of the transcript not read before (at most
// the last titleTail bytes) and looks for the newest custom title.
// found is true when the result in e comes from the transcript.
func scanTranscript(path string, e nameEntry, env Env) (nameEntry, bool) {
	f, err := env.Open(path)
	if err != nil {
		return e, false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return e, false
	}
	size, mtime := fi.Size(), fi.ModTime().UnixNano()
	if size == e.Size && mtime == e.Mtime && e.Scanned <= size {
		return e, e.Title // unchanged since the last hook
	}
	start := e.Scanned
	if size < e.Scanned || e.Scanned == 0 {
		// New to us, or rewritten (shorter): forget what we knew.
		e.Title, e.Name, start = false, "", 0
	}
	partial := false
	if size-start > titleTail {
		start, partial = size-titleTail, true
	}
	buf := make([]byte, size-start)
	n, err := f.ReadAt(buf, start)
	if err != nil && err != io.EOF {
		return e, e.Title
	}
	buf = buf[:n]
	if partial {
		// We jumped into the middle of a line: skip to the next one.
		if i := bytes.IndexByte(buf, '\n'); i >= 0 {
			buf, start = buf[i+1:], start+int64(i)+1
		} else {
			buf = nil
		}
	}
	// Only complete lines; a line still being written is read next time.
	end := bytes.LastIndexByte(buf, '\n')
	if end < 0 {
		e.Size, e.Mtime = size, mtime
		if e.Scanned < start {
			e.Scanned = start
		}
		return e, e.Title
	}
	if title, ok := lastCustomTitle(buf[:end]); ok {
		e.Title, e.Name = true, NameFromTitle(title)
	}
	e.Size, e.Mtime, e.Scanned = size, mtime, start+int64(end)+1
	return e, e.Title
}

// lastCustomTitle returns the customTitle of the last line that is a JSON
// object with "type":"custom-title" and a string "customTitle".
func lastCustomTitle(b []byte) (string, bool) {
	marker := []byte(`custom-title`)
	for len(b) > 0 {
		i := bytes.LastIndexByte(b, '\n')
		line := b[i+1:]
		if i < 0 {
			b = nil
		} else {
			b = b[:i]
		}
		if !bytes.Contains(line, marker) {
			continue
		}
		var v struct {
			Type        string          `json:"type"`
			CustomTitle json.RawMessage `json:"customTitle"`
		}
		if json.Unmarshal(line, &v) != nil || v.Type != "custom-title" {
			continue
		}
		var s string
		if json.Unmarshal(v.CustomTitle, &s) != nil {
			continue
		}
		return s, true
	}
	return "", false
}

// sessionFileName looks through <claude dir>/sessions/*.json for the file
// of this session and returns the name from its "name" field's brackets.
func sessionFileName(env Env, sessionID string) string {
	base := claudeDir(env)
	if base == "" || sessionID == "" {
		return ""
	}
	dir := filepath.Join(base, "sessions")
	ents, err := env.ReadDir(dir)
	if err != nil {
		return ""
	}
	want := []byte(sessionID)
	n := 0
	for _, de := range ents {
		if !strings.HasSuffix(de.Name(), ".json") || !de.Type().IsRegular() {
			continue
		}
		if n++; n > sessionsMax {
			break
		}
		f, err := env.Open(filepath.Join(dir, de.Name()))
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(f, sessionFileMax))
		f.Close()
		if !bytes.Contains(b, want) {
			continue
		}
		var v struct {
			SessionID string          `json:"sessionId"`
			Name      json.RawMessage `json:"name"`
		}
		if json.Unmarshal(b, &v) != nil || v.SessionID != sessionID {
			continue
		}
		var s string
		if json.Unmarshal(v.Name, &s) != nil {
			return ""
		}
		return NameFromTitle(s)
	}
	return ""
}

func loadNames(dir string) map[string]nameEntry {
	m := map[string]nameEntry{}
	b, err := os.ReadFile(filepath.Join(dir, namesFile))
	if err == nil {
		_ = json.Unmarshal(b, &m)
	}
	if m == nil {
		m = map[string]nameEntry{}
	}
	return m
}

// saveNames writes the cache, dropping old entries. Concurrent hooks may
// race; the loser's update is lost, which only costs a rescan.
func saveNames(dir string, m map[string]nameEntry, now time.Time) {
	cut := now.Add(-namesMaxAge).Unix()
	keys := make([]string, 0, len(m))
	for k, e := range m {
		if e.Seen < cut {
			delete(m, k)
			continue
		}
		keys = append(keys, k)
	}
	if len(keys) > namesKeep {
		sort.Slice(keys, func(i, j int) bool { return m[keys[i]].Seen > m[keys[j]].Seen })
		for _, k := range keys[namesKeep:] {
			delete(m, k)
		}
	}
	b, err := json.Marshal(m)
	if err == nil {
		_ = writeFileAtomicNoSync(filepath.Join(dir, namesFile), b, 0o600)
	}
}

// WorkerName picks the name sent with an event: the chat title's name when
// the server enabled chat names and one is found, else the machine's
// default from `branchwall-agent name`, else "".
func WorkerName(dir, key string, in *HookInput, cfg *Config, env Env) string {
	if cfg.ChatNames {
		if n := ChatName(dir, key, in, env); n != "" {
			return n
		}
	}
	if protocol.ValidName(cfg.WorkerName) {
		return cfg.WorkerName
	}
	return ""
}
