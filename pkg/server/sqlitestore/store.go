// Package sqlitestore is the default server.Store: configuration and
// recent ticker events in one SQLite file. It is its own package so that
// embedders with another Store do not link SQLite.
package sqlitestore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
	"github.com/branchwall/branchwall/pkg/server"
	_ "modernc.org/sqlite" // database/sql driver "sqlite"
)

// Store is the default server.Store: configuration and recent ticker events
// in one SQLite file. Live sessions are never stored: they live in the
// server's Engine. It holds a single workspace and ignores the workspace ID
// in the context. It has the optional extensions server.AgentVersionStore,
// server.AgentUpdateStore, server.JoinCodeStore, server.PrivacyStore,
// server.ViewStore, server.NoticeStore and server.RetentionStore.
type Store struct {
	db *sql.DB
}

// migrations are applied in order; PRAGMA user_version records how many ran.
// Never edit an entry once released: append a new one.
var migrations = []string{
	// 1: initial schema
	`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
	CREATE TABLE people (
		id      TEXT PRIMARY KEY,
		name    TEXT NOT NULL,
		color   TEXT NOT NULL,
		created TEXT NOT NULL
	);
	CREATE TABLE tokens (
		id        TEXT PRIMARY KEY,
		person    TEXT NOT NULL REFERENCES people(id) ON DELETE CASCADE,
		label     TEXT NOT NULL,
		hash      BLOB NOT NULL UNIQUE,
		created   TEXT NOT NULL,
		last_used TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE repos (
		id    TEXT PRIMARY KEY,
		nick  TEXT NOT NULL,
		trunk TEXT NOT NULL,
		ord   INTEGER NOT NULL
	);
	CREATE TABLE ticker (
		seq  INTEGER PRIMARY KEY AUTOINCREMENT,
		at   TEXT NOT NULL,
		kind TEXT NOT NULL,
		repo TEXT NOT NULL,
		text TEXT NOT NULL
	);
	CREATE TABLE agents (
		person    TEXT PRIMARY KEY REFERENCES people(id) ON DELETE CASCADE,
		last_seen TEXT NOT NULL
	);`,
	// 2: worker design overrides per person and per token ("" = none)
	`ALTER TABLE people ADD COLUMN worker TEXT NOT NULL DEFAULT '';
	ALTER TABLE tokens ADD COLUMN worker TEXT NOT NULL DEFAULT '';`,
	// 3: how many branches the TV shows per repo (0 = default)
	`ALTER TABLE repos ADD COLUMN max_branches INTEGER NOT NULL DEFAULT 0;`,
	// 4: a worker name per token ("" = none), used when events carry none
	`ALTER TABLE tokens ADD COLUMN name TEXT NOT NULL DEFAULT '';`,
	// 5: the agent version and platform each token last reported, and
	// one-use join codes (hashed) that redeem to a token
	`ALTER TABLE tokens ADD COLUMN agent_version TEXT NOT NULL DEFAULT '';
	ALTER TABLE tokens ADD COLUMN agent_os TEXT NOT NULL DEFAULT '';
	CREATE TABLE join_codes (
		hash    BLOB PRIMARY KEY,
		token   TEXT NOT NULL UNIQUE REFERENCES tokens(id) ON DELETE CASCADE,
		expires INTEGER NOT NULL, -- unix seconds
		created TEXT NOT NULL
	);`,
	// 6: a repo can be disabled (kept in the list, left out everywhere else)
	`ALTER TABLE repos ADD COLUMN disabled INTEGER NOT NULL DEFAULT 0;`,
	// 7: privacy: each person's display mode, alias and hidden flag, and
	// the person a ticker line is about (the workspace's privacy settings
	// are in meta under "privacy")
	`CREATE TABLE person_privacy (
		person TEXT PRIMARY KEY REFERENCES people(id) ON DELETE CASCADE,
		mode   TEXT NOT NULL DEFAULT '',
		alias  TEXT NOT NULL DEFAULT '',
		hidden INTEGER NOT NULL DEFAULT 0
	);
	ALTER TABLE ticker ADD COLUMN person TEXT NOT NULL DEFAULT '';`,
	// 8: the build each token's agent reported: official or self-built,
	// and its commit
	`ALTER TABLE tokens ADD COLUMN agent_source TEXT NOT NULL DEFAULT '';
	ALTER TABLE tokens ADD COLUMN agent_commit TEXT NOT NULL DEFAULT '';`,
}

const tickerKeep = 200

// Open opens (creating if needed) branchwall.db in dir and migrates it.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("data dir: %w", err)
	}
	path := filepath.Join(dir, "branchwall.db")
	if err := restrictFiles(dir, path); err != nil {
		return nil, err
	}
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection: SQLite serialises writers anyway, and this keeps the
	// per-connection pragmas (foreign_keys) in force for every statement.
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	if _, err := s.Salt(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

// restrictFiles keeps the database, which holds token hashes, people's
// names and the admin's settings, to the server's own user: the data
// directory 0700 when this user owns it (MkdirAll leaves an existing one
// as it is), and the database files 0600. A new database file is created
// 0600 before SQLite opens it; SQLite gives its -wal and -shm files the
// same mode. Existing files this user owns lose group and other access.
func restrictFiles(dir, db string) error {
	if fi, err := os.Stat(dir); err == nil && ownedByMe(fi) && fi.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("data dir: %w", err)
		}
	}
	f, err := os.OpenFile(db, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	switch {
	case err == nil:
		f.Close()
	case !errors.Is(err, os.ErrExist):
		return fmt.Errorf("database: %w", err)
	}
	for _, p := range []string{db, db + "-wal", db + "-shm"} {
		if fi, err := os.Stat(p); err == nil && ownedByMe(fi) && fi.Mode().Perm()&0o077 != 0 {
			if err := os.Chmod(p, fi.Mode().Perm()&0o600); err != nil {
				return fmt.Errorf("database: %w", err)
			}
		}
	}
	return nil
}

func (s *Store) migrate() error {
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v > len(migrations) {
		return fmt.Errorf("database schema v%d is newer than this server (v%d)", v, len(migrations))
	}
	for i := v; i < len(migrations); i++ {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func parseTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, s)
	return t
}

// ------------------------------------------------------------------ meta

func (s *Store) getMeta(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

func (s *Store) setMeta(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// Salt returns the per-server random salt, creating it on first use.
// Reserved for hashing anything server-side that must not be reversible
// across installations; nothing on the wire depends on it yet.
func (s *Store) Salt() (string, error) {
	ctx := context.Background()
	v, ok, err := s.getMeta(ctx, "salt")
	if err != nil || ok {
		return v, err
	}
	b := make([]byte, 32)
	rand.Read(b)
	v = hex.EncodeToString(b)
	return v, s.setMeta(ctx, "salt", v)
}

func (s *Store) Display(ctx context.Context) (protocol.Display, error) {
	v, ok, err := s.getMeta(ctx, "display")
	if err != nil || !ok {
		return server.DefaultDisplay(), err
	}
	d := server.DefaultDisplay()
	if err := json.Unmarshal([]byte(v), &d); err != nil {
		return server.DefaultDisplay(), nil
	}
	return d, nil
}

func (s *Store) SetDisplay(ctx context.Context, d protocol.Display) error {
	b, _ := json.Marshal(d)
	return s.setMeta(ctx, "display", string(b))
}

// AgentUpdatePolicy returns the saved agent update policy (meta
// "agent_update"), or the zero value.
func (s *Store) AgentUpdatePolicy(ctx context.Context) (protocol.AgentUpdatePolicy, error) {
	var p protocol.AgentUpdatePolicy
	v, ok, err := s.getMeta(ctx, "agent_update")
	if err != nil || !ok {
		return p, err
	}
	if json.Unmarshal([]byte(v), &p) != nil || p.Validate() != nil {
		return protocol.AgentUpdatePolicy{}, nil
	}
	return p, nil
}

func (s *Store) SetAgentUpdatePolicy(ctx context.Context, p protocol.AgentUpdatePolicy) error {
	b, _ := json.Marshal(p)
	return s.setMeta(ctx, "agent_update", string(b))
}

// ------------------------------------------------------------------ notices

// Notices returns the admin notices (server.NoticeStore), kept as JSON in
// the meta table.
func (s *Store) Notices(ctx context.Context) ([]protocol.Notice, error) {
	v, ok, err := s.getMeta(ctx, "notices")
	if err != nil || !ok {
		return []protocol.Notice{}, err
	}
	ns := []protocol.Notice{}
	if err := json.Unmarshal([]byte(v), &ns); err != nil {
		return []protocol.Notice{}, fmt.Errorf("notices: %w", err)
	}
	return ns, nil
}

// SetNotices replaces the admin notices.
func (s *Store) SetNotices(ctx context.Context, ns []protocol.Notice) error {
	if ns == nil {
		ns = []protocol.Notice{}
	}
	b, err := json.Marshal(ns)
	if err != nil {
		return err
	}
	return s.setMeta(ctx, "notices", string(b))
}

// ------------------------------------------------------------------ people and tokens

func (s *Store) People(ctx context.Context) ([]server.PersonInfo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, color, worker FROM people ORDER BY id`)
	if err != nil {
		return nil, err
	}
	var out []server.PersonInfo
	idx := map[string]int{}
	for rows.Next() {
		var p server.PersonInfo
		if err := rows.Scan(&p.ID, &p.Name, &p.Color, &p.Worker); err != nil {
			rows.Close()
			return nil, err
		}
		p.Tokens = []server.TokenInfo{}
		idx[p.ID] = len(out)
		out = append(out, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.db.QueryContext(ctx, `SELECT id, person, label, created, last_used, worker, name, agent_version, agent_os, agent_source, agent_commit FROM tokens ORDER BY created, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t server.TokenInfo
		var person, aver, aos, asrc, acommit string
		if err := rows.Scan(&t.ID, &person, &t.Label, &t.Created, &t.LastUsed, &t.Worker, &t.Name, &aver, &aos, &asrc, &acommit); err != nil {
			return nil, err
		}
		if aver != "" {
			t.Agent = &protocol.AgentInfo{Version: aver, Source: asrc, Commit: acommit}
			t.Agent.OS, t.Agent.Arch, _ = strings.Cut(aos, "/")
		}
		if i, ok := idx[person]; ok {
			out[i].Tokens = append(out[i].Tokens, t)
		}
	}
	if out == nil {
		out = []server.PersonInfo{}
	}
	return out, rows.Err()
}

func (s *Store) PersonExists(ctx context.Context, id string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM people WHERE id = ?`, id).Scan(&n)
	return n > 0, err
}

func (s *Store) UpsertPerson(ctx context.Context, id, name, color string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO people(id, name, color, created) VALUES(?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, color = excluded.color`,
		id, name, color, server.FormatTime(now))
	return err
}

// SetPersonWorker sets or clears ("") the person's worker design.
func (s *Store) SetPersonWorker(ctx context.Context, id, worker string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE people SET worker = ? WHERE id = ?`, worker, id)
	return err
}

// SetTokenWorker sets or clears ("") one token's worker design. Reports
// whether the token exists.
func (s *Store) SetTokenWorker(ctx context.Context, id, worker string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE tokens SET worker = ? WHERE id = ?`, worker, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// SetTokenName sets or clears ("") one token's worker name. Reports whether
// the token exists.
func (s *Store) SetTokenName(ctx context.Context, id, name string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE tokens SET name = ? WHERE id = ?`, name, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DeletePerson removes the person; their tokens and last-seen row go with
// them (ON DELETE CASCADE). Reports whether the person existed.
func (s *Store) DeletePerson(ctx context.Context, id string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM people WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// CreateToken makes a new token for an existing person. The plain token is
// returned once; only its SHA-256 is stored.
func (s *Store) CreateToken(ctx context.Context, person, label string, now time.Time) (id, token string, err error) {
	id = "t_" + server.RandomString(12)
	token = "bw_" + server.RandomString(32)
	_, err = s.db.ExecContext(ctx, `INSERT INTO tokens(id, person, label, hash, created) VALUES(?, ?, ?, ?, ?)`,
		id, person, label, hashToken(token), server.FormatTime(now))
	if err != nil {
		return "", "", err
	}
	return id, token, nil
}

func (s *Store) DeleteToken(ctx context.Context, id string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM tokens WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// TokenOwner looks a presented token up by its hash. The lookup is an index
// probe on a SHA-256 of the input, so it leaks nothing useful about stored
// tokens through timing.
func (s *Store) TokenOwner(ctx context.Context, token string) (tokenID, person string, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT id, person FROM tokens WHERE hash = ?`, hashToken(token)).Scan(&tokenID, &person)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return tokenID, person, true, nil
}

// Touch records that a token was used and its person's agent was seen.
func (s *Store) Touch(ctx context.Context, tokenID, person string, now time.Time) error {
	t := server.FormatTime(now)
	if _, err := s.db.ExecContext(ctx, `UPDATE tokens SET last_used = ? WHERE id = ?`, t, tokenID); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO agents(person, last_seen) VALUES(?, ?)
		ON CONFLICT(person) DO UPDATE SET last_seen = excluded.last_seen`, person, t)
	return err
}

// TouchAgent is Touch that also records the agent's version, platform and
// build (source and commit; "" from agents too old to send them).
func (s *Store) TouchAgent(ctx context.Context, tokenID, person string, a protocol.AgentInfo, now time.Time) error {
	if a.Version != "" {
		plat := ""
		if a.OS != "" {
			plat = a.OS + "/" + a.Arch
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE tokens SET agent_version = ?, agent_os = ?, agent_source = ?, agent_commit = ? WHERE id = ?`,
			a.Version, plat, a.Source, a.Commit, tokenID); err != nil {
			return err
		}
	}
	return s.Touch(ctx, tokenID, person, now)
}

// ------------------------------------------------------------------ join codes

// CreateJoinCode saves a code's hash for a token, replacing any earlier
// code for it, and drops expired codes.
func (s *Store) CreateJoinCode(ctx context.Context, tokenID string, codeHash []byte, expires, now time.Time) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM join_codes WHERE expires <= ?`, now.Unix()); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO join_codes(hash, token, expires, created) VALUES(?, ?, ?, ?)
		ON CONFLICT(token) DO UPDATE SET hash = excluded.hash, expires = excluded.expires, created = excluded.created`,
		codeHash, tokenID, expires.Unix(), server.FormatTime(now))
	return err
}

func (s *Store) PeekJoinCode(ctx context.Context, codeHash []byte, now time.Time) (tokenID, person, label string, ok bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT t.id, t.person, t.label FROM join_codes c JOIN tokens t ON t.id = c.token
		WHERE c.hash = ? AND c.expires > ?`, codeHash, now.Unix()).Scan(&tokenID, &person, &label)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", "", false, nil
	}
	if err != nil {
		return "", "", "", false, err
	}
	return tokenID, person, label, true, nil
}

// RedeemJoinCode deletes the code and gives its token a new secret, in one
// transaction, so a code can never be used twice.
func (s *Store) RedeemJoinCode(ctx context.Context, codeHash []byte, now time.Time) (tokenID, person, label, token string, ok bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", "", "", "", false, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT t.id, t.person, t.label FROM join_codes c JOIN tokens t ON t.id = c.token
		WHERE c.hash = ? AND c.expires > ?`, codeHash, now.Unix()).Scan(&tokenID, &person, &label)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", "", "", false, nil
	}
	if err != nil {
		return "", "", "", "", false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM join_codes WHERE hash = ?`, codeHash); err != nil {
		return "", "", "", "", false, err
	}
	token = "bw_" + server.RandomString(32)
	if _, err := tx.ExecContext(ctx, `UPDATE tokens SET hash = ? WHERE id = ?`, hashToken(token), tokenID); err != nil {
		return "", "", "", "", false, err
	}
	if err := tx.Commit(); err != nil {
		return "", "", "", "", false, err
	}
	return tokenID, person, label, token, true, nil
}

func (s *Store) Agents(ctx context.Context) ([]server.AgentSeen, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT person, last_seen FROM agents ORDER BY last_seen DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []server.AgentSeen{}
	for rows.Next() {
		var a server.AgentSeen
		if err := rows.Scan(&a.Person, &a.LastSeen); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ------------------------------------------------------------------ repos

func (s *Store) Repos(ctx context.Context) ([]server.RepoConfig, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, nick, trunk, max_branches, disabled FROM repos ORDER BY ord, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []server.RepoConfig{}
	for rows.Next() {
		var r server.RepoConfig
		if err := rows.Scan(&r.ID, &r.Nick, &r.Trunk, &r.MaxBranches, &r.Disabled); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetRepos replaces the whole list; order is kept.
func (s *Store) SetRepos(ctx context.Context, repos []server.RepoConfig) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM repos`); err != nil {
		return err
	}
	for i, r := range repos {
		if _, err := tx.ExecContext(ctx, `INSERT INTO repos(id, nick, trunk, max_branches, disabled, ord) VALUES(?, ?, ?, ?, ?, ?)`, r.ID, r.Nick, r.Trunk, r.MaxBranches, r.Disabled, i); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ------------------------------------------------------------------ ticker

func (s *Store) AddTicker(ctx context.Context, ev protocol.TickerEvent) error {
	if _, err := s.db.ExecContext(ctx, `INSERT INTO ticker(at, kind, repo, text, person) VALUES(?, ?, ?, ?, ?)`,
		server.FormatTime(ev.At), ev.Kind, ev.Repo, ev.Text, ev.Person); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM ticker WHERE seq <= (SELECT MAX(seq) FROM ticker) - ?`, tickerKeep)
	return err
}

// Ticker returns up to n events, newest first.
func (s *Store) Ticker(ctx context.Context, n int) ([]protocol.TickerEvent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT at, kind, repo, text, person FROM ticker ORDER BY seq DESC LIMIT ?`, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.TickerEvent{}
	for rows.Next() {
		var ev protocol.TickerEvent
		var at string
		if err := rows.Scan(&at, &ev.Kind, &ev.Repo, &ev.Text, &ev.Person); err != nil {
			return nil, err
		}
		ev.At = parseTime(at)
		out = append(out, ev)
	}
	return out, rows.Err()
}

// ------------------------------------------------------------------ retention

// PruneBefore removes at most limit records dated before cutoff
// (server.RetentionStore): ticker lines, then agents' last-seen rows, then
// tokens' last use and last reported agent build (the token itself stays).
// Each kind is one statement of its own, so the write lock is held only
// for that batch. Times are stored as RFC 3339 text, compared through
// julianday() (good to well under a millisecond) so that "…00Z" and
// "…00.5Z" sort right; a value SQLite cannot read is left alone.
func (s *Store) PruneBefore(ctx context.Context, cutoff time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	cut := server.FormatTime(cutoff)
	total := 0
	for _, q := range []string{
		`DELETE FROM ticker WHERE seq IN (
			SELECT seq FROM ticker WHERE julianday(at) < julianday(?1) ORDER BY seq LIMIT ?2)`,
		`DELETE FROM agents WHERE person IN (
			SELECT person FROM agents WHERE julianday(last_seen) < julianday(?1) LIMIT ?2)`,
		`UPDATE tokens SET last_used = '', agent_version = '', agent_os = '', agent_source = '', agent_commit = ''
			WHERE id IN (SELECT id FROM tokens WHERE last_used != '' AND julianday(last_used) < julianday(?1) LIMIT ?2)`,
	} {
		if total >= limit {
			break
		}
		res, err := s.db.ExecContext(ctx, q, cut, limit-total)
		if err != nil {
			return total, err
		}
		n, _ := res.RowsAffected()
		total += int(n)
	}
	return total, nil
}

// ------------------------------------------------------------------ privacy

// workspacePrivacy is what meta "privacy" holds; people are in person_privacy.
type workspacePrivacy struct {
	DefaultMode    string   `json:"default_mode,omitempty"`
	HiddenRepos    []string `json:"hidden_repos"`
	HiddenBranches []string `json:"hidden_branches"`
	CollectOff     []string `json:"collect_off,omitempty"`
}

// Privacy returns the privacy settings; the zero value when none were saved.
func (s *Store) Privacy(ctx context.Context) (server.Privacy, error) {
	p := server.Privacy{HiddenRepos: []string{}, HiddenBranches: []string{}, People: map[string]server.PersonPrivacy{}, CollectOff: []string{}}
	v, ok, err := s.getMeta(ctx, "privacy")
	if err != nil {
		return p, err
	}
	if ok {
		var w workspacePrivacy
		if json.Unmarshal([]byte(v), &w) == nil {
			p.DefaultMode = w.DefaultMode
			if w.HiddenRepos != nil {
				p.HiddenRepos = w.HiddenRepos
			}
			if w.HiddenBranches != nil {
				p.HiddenBranches = w.HiddenBranches
			}
			if w.CollectOff != nil {
				p.CollectOff = w.CollectOff
			}
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT person, mode, alias, hidden FROM person_privacy ORDER BY person`)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var pp server.PersonPrivacy
		if err := rows.Scan(&id, &pp.Mode, &pp.Alias, &pp.Hidden); err != nil {
			return p, err
		}
		p.People[id] = pp
	}
	return p, rows.Err()
}

// SetPrivacy replaces the privacy settings. Entries for people who do not
// exist are skipped; deleting a person deletes their entry.
func (s *Store) SetPrivacy(ctx context.Context, p server.Privacy) error {
	b, err := json.Marshal(workspacePrivacy{DefaultMode: p.DefaultMode, HiddenRepos: p.HiddenRepos, HiddenBranches: p.HiddenBranches, CollectOff: p.CollectOff})
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES('privacy', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, string(b)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM person_privacy`); err != nil {
		return err
	}
	for id, pp := range p.People {
		if _, err := tx.ExecContext(ctx, `INSERT INTO person_privacy(person, mode, alias, hidden)
			SELECT ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM people WHERE id = ?)`, id, pp.Mode, pp.Alias, pp.Hidden, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ------------------------------------------------------------------ views

// Views returns the views (server.ViewStore), kept as JSON in the meta
// table.
func (s *Store) Views(ctx context.Context) ([]server.View, error) {
	v, ok, err := s.getMeta(ctx, "views")
	if err != nil || !ok {
		return []server.View{}, err
	}
	vs := []server.View{}
	if err := json.Unmarshal([]byte(v), &vs); err != nil {
		return []server.View{}, fmt.Errorf("views: %w", err)
	}
	return vs, nil
}

// SetViews replaces the views. A self-hosted server assigns no views to
// displays (TVs name theirs with ?view=), so renamed is not needed.
func (s *Store) SetViews(ctx context.Context, views []server.View, _ map[string]string) error {
	if views == nil {
		views = []server.View{}
	}
	b, err := json.Marshal(views)
	if err != nil {
		return err
	}
	return s.setMeta(ctx, "views", string(b))
}

var (
	_ server.Store             = (*Store)(nil)
	_ server.ViewStore         = (*Store)(nil)
	_ server.AgentVersionStore = (*Store)(nil)
	_ server.NoticeStore       = (*Store)(nil)
	_ server.JoinCodeStore     = (*Store)(nil)
	_ server.PrivacyStore      = (*Store)(nil)
	_ server.RetentionStore    = (*Store)(nil)
)
