// Package agent implements branchwall-agent: it installs hooks into AI
// coding tools (Claude Code, Codex, GitHub Copilot CLI),
// turns hook firings into protocol.Event values that carry no private data,
// and sends them to the Branchwall server with a small offline queue.
package agent

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Config is the agent's saved state from `join`. It lives in
// <UserConfigDir>/branchwall/config.json with mode 0600 (dir 0700). On
// Windows the file modes are mostly ignored and the user profile's ACLs are
// what keeps the token private.
type Config struct {
	Server string `json:"server"` // base URL, no trailing slash
	Token  string `json:"token"`
	Salt   string `json:"salt"` // 32 random bytes, hex; never sent
	Person string `json:"person,omitempty"`
	Name   string `json:"name,omitempty"` // the person's name, from the server
	// WorkerName is this machine's default worker name ("join --name",
	// "branchwall-agent name"), sent as Event.Name. "" = none.
	WorkerName   string    `json:"worker_name,omitempty"`
	Repos        []string  `json:"repos"`
	ReposFetched time.Time `json:"repos_fetched"`
	// ChatNames is the server's display.chat_names, fetched with the repos.
	ChatNames bool `json:"chat_names,omitempty"`
	// AgentMin is the server's minimum agent version, fetched with the
	// repos; status warns when this agent is older.
	AgentMin string `json:"agent_min,omitempty"`
	Paused   bool   `json:"paused,omitempty"`
	// Hidden asks the server to keep this machine's sessions off the TV
	// (`branchwall-agent hide`): every event carries Event.Hidden.
	Hidden bool `json:"hidden,omitempty"`
	// ShareFolders, when true, sends the folder name, branch and unpushed
	// count for work outside the server's repo list
	// (`branchwall-agent folders share`). Off by default: such work is
	// then reported only as a session somewhere else, with no repo,
	// folder or branch. Kept across joins.
	ShareFolders bool `json:"share_folders,omitempty"`
	// PrivacyOff lists the optional fields this machine does not send
	// (`branchwall-agent privacy off <field>`; see PrivacyFields). Folder
	// names are ShareFolders, never listed here. Kept across joins.
	PrivacyOff []string `json:"privacy_off,omitempty"`
	// PolicyOff is the team policy, the server's RepoList.CollectOff,
	// fetched with the repos: fields no agent of the workspace sends,
	// whatever PrivacyOff says. It can only turn fields off.
	PolicyOff []string `json:"policy_off,omitempty"`
	// ServerAccepts is the server's RepoList.Accepts, fetched with the
	// repos: what it lets events leave out (protocol.AcceptNoOS).
	ServerAccepts []string `json:"server_accepts,omitempty"`
	Settings      string   `json:"settings"` // Claude Code's settings.json we installed hooks into
	// Tools maps each tool we installed hooks for ("claude-code", "codex",
	// …) to its hooks file. Missing in configs from older agents, which
	// only hooked Claude Code (Settings).
	Tools map[string]string `json:"tools,omitempty"`
	// CreatedDirs are folders join created to hold a hooks file (such as
	// ~/.copilot/hooks). leave removes one once it is empty, never a
	// folder that was there before or that holds anything.
	CreatedDirs []string  `json:"created_dirs,omitempty"`
	JoinedAt    time.Time `json:"joined_at"`
	// AutoUpdate false stops this machine installing updates on its own
	// even when the server's policy is auto (it still checks and says so
	// in status). Missing or true: follow the server. Kept across joins.
	AutoUpdate *bool `json:"auto_update,omitempty"`
	// AutoDowngrade true lets the automatic update move this machine to an
	// older version when the server pins one. Off by default: the server
	// (or anyone between it and this machine on plain http) could
	// otherwise move every agent back to an old release with known bugs.
	// `branchwall-agent update` run by hand follows a pin either way.
	// Kept across joins.
	AutoDowngrade bool `json:"auto_downgrade,omitempty"`
}

// State is written by the sender; status reads it.
type State struct {
	LastSendAt    time.Time `json:"last_send_at,omitempty"`
	LastResult    string    `json:"last_result,omitempty"` // "ok (n events)", "offline: …", "rejected (400)…"
	LastOKAt      time.Time `json:"last_ok_at,omitempty"`
	TokenRejected bool      `json:"token_rejected,omitempty"`
}

const (
	configFile = "config.json"
	stateFile  = "state.json"
	queueFile  = "queue.jsonl"
	queueLock  = "queue.lock"
	flushLock  = "flush.lock"
	configLock = "config.lock"
)

// ConfigDir returns the agent's directory. BRANCHWALL_CONFIG_DIR overrides
// it (tests, and people who want it elsewhere).
func ConfigDir() (string, error) {
	if d := os.Getenv("BRANCHWALL_CONFIG_DIR"); d != "" {
		return d, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "branchwall"), nil
}

func ensureDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

// LoadConfig returns (nil, nil) when the agent has not joined.
func LoadConfig(dir string) (*Config, error) {
	b, err := os.ReadFile(filepath.Join(dir, configFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

func SaveConfig(dir string, c *Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(dir, configFile), append(b, '\n'), 0o600)
}

// updateConfig applies fn to the saved config under the config lock.
func updateConfig(dir string, wait time.Duration, fn func(*Config)) error {
	unlock, err := acquireLock(filepath.Join(dir, configLock), wait)
	if err != nil {
		return err
	}
	defer unlock()
	c, err := LoadConfig(dir)
	if err != nil || c == nil {
		return errors.New("not joined")
	}
	fn(c)
	return SaveConfig(dir, c)
}

func LoadState(dir string) State {
	var s State
	b, err := os.ReadFile(filepath.Join(dir, stateFile))
	if err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

// updateState is called by the sender while it holds the flush lock, so
// there is one writer at a time.
func updateState(dir string, fn func(*State)) {
	s := LoadState(dir)
	fn(&s)
	b, err := json.Marshal(s)
	if err == nil {
		_ = writeFileAtomic(filepath.Join(dir, stateFile), b, 0o600)
	}
}

func newSalt() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// writeFileAtomic writes to a temp file in the same directory and renames it
// over path, so readers never see a half-written file.
func writeFileAtomic(path string, data []byte, perm fs.FileMode) error {
	return writeAtomic(path, data, perm, true)
}

// writeFileAtomicNoSync skips fsync: for the queue, where speed under
// concurrent hooks matters more than surviving a power cut.
func writeFileAtomicNoSync(path string, data []byte, perm fs.FileMode) error {
	return writeAtomic(path, data, perm, false)
}

func writeAtomic(path string, data []byte, perm fs.FileMode, sync bool) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	if err := f.Chmod(perm); err != nil && !isWindows {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if sync {
		if err := f.Sync(); err != nil {
			f.Close()
			return err
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	ok = true
	return nil
}
