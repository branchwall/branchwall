package packs

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// Info describes one folder in the packs directory. A folder that failed
// validation has Error set, ID = the folder name, and nothing else useful.
type Info struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Author      string   `json:"author"`
	Description string   `json:"description"`
	Workers     bool     `json:"workers"`
	Scene       []string `json:"scene"`
	Directions  []string `json:"directions,omitempty"`
	Hash        string   `json:"hash"`
	Bytes       int64    `json:"bytes"`
	Files       []string `json:"files"`
	Error       string   `json:"error,omitempty"`
}

// Valid reports whether the pack passed validation.
func (i Info) Valid() bool { return i.Error == "" }

// Ref is the pack's entry in the TV state.
func (i Info) Ref() protocol.PackRef {
	ref := protocol.PackRef{ID: i.ID, Name: i.Name, Hash: i.Hash, Workers: i.Workers, Scene: append([]string{}, i.Scene...)}
	if i.Directions != nil {
		ref.Directions = append([]string{}, i.Directions...)
	}
	return ref
}

// ExistsError is returned by Install when a pack with the id is installed
// and replace was not asked for.
type ExistsError struct{ ID string }

func (e *ExistsError) Error() string {
	return fmt.Sprintf("a pack with the id %q is already installed", e.ID)
}

// Store keeps packs in a directory, one folder per pack id. It is safe for
// concurrent use.
type Store struct {
	dir string
	max int // most packs used; MaxPacks unless OpenLimit

	wmu sync.Mutex // serialises Install, Delete and Scan

	mu    sync.RWMutex
	packs map[string]Info // folder name -> info
}

// Open creates dir if needed and scans it. It holds at most MaxPacks packs.
func Open(dir string) (*Store, error) { return OpenLimit(dir, MaxPacks) }

// OpenLimit is Open with another limit on the number of packs (max <= 0
// means MaxPacks). Valid packs beyond it, in id order, are listed as broken.
func OpenLimit(dir string, max int) (*Store, error) {
	if max <= 0 {
		max = MaxPacks
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("packs dir: %w", err)
	}
	s := &Store{dir: dir, max: max, packs: map[string]Info{}}
	if err := s.Scan(); err != nil {
		return nil, err
	}
	return s, nil
}

// Dir is the packs directory.
func (s *Store) Dir() string { return s.dir }

// hash is sha256 over the sorted file names and contents, first 16 hex chars.
func hash(files map[string][]byte) string {
	names := sortedNames(files)
	h := sha256.New()
	var n [8]byte
	for _, name := range names {
		h.Write([]byte(name))
		h.Write([]byte{0})
		binary.BigEndian.PutUint64(n[:], uint64(len(files[name])))
		h.Write(n[:])
		h.Write(files[name])
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func sortedNames(files map[string][]byte) []string {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func infoFor(m *Manifest, files map[string][]byte) Info {
	in := Info{ID: m.ID, Name: m.Name, Author: m.Author, Description: m.Description,
		Workers: m.Workers, Scene: m.Scene, Directions: m.Directions, Hash: hash(files), Files: sortedNames(files)}
	for _, b := range files {
		in.Bytes += int64(len(b))
	}
	return in
}

func broken(name string, err error) Info {
	return Info{ID: name, Scene: []string{}, Files: []string{}, Error: err.Error()}
}

// Scan re-reads every pack folder. Folders that fail validation are kept
// in the list with their error. Leftovers of interrupted uploads are removed.
func (s *Store) Scan() error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return fmt.Errorf("packs dir: %w", err)
	}
	found := map[string]Info{}
	var valid []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			if strings.HasPrefix(name, ".upload-") || strings.HasPrefix(name, ".old-") {
				os.RemoveAll(filepath.Join(s.dir, name))
			}
			continue
		}
		if junk(name) {
			continue
		}
		if !e.IsDir() {
			if e.Type().IsRegular() {
				found[name] = broken(name, errf("%s is a file, not a pack folder; unzip it into a folder, or upload it on the Packs page", name))
			} else {
				found[name] = broken(name, errf("%s is not a plain folder (a link?)", name))
			}
			continue
		}
		in := s.load(name)
		found[name] = in
		if in.Valid() {
			valid = append(valid, name)
		}
	}
	sort.Strings(valid)
	for _, name := range valid[min(len(valid), s.max):] {
		found[name] = broken(name, errf("more than %d packs are installed; this one is ignored", s.max))
	}
	s.mu.Lock()
	s.packs = found
	s.mu.Unlock()
	return nil
}

func (s *Store) load(name string) Info {
	files, err := readDir(filepath.Join(s.dir, name))
	if err != nil {
		return broken(name, err)
	}
	m, err := Check(files)
	if err != nil {
		return broken(name, err)
	}
	if m.ID != name {
		return broken(name, errf("the folder is named %q but pack.json says the id is %q; they must match", name, m.ID))
	}
	return infoFor(m, files)
}

// List returns every pack folder, valid or not, sorted by id.
func (s *Store) List() []Info {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Info, 0, len(s.packs))
	for _, in := range s.packs {
		out = append(out, in)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Valid returns the packs that passed validation, sorted by id.
func (s *Store) Valid() []Info {
	all := s.List()
	out := all[:0]
	for _, in := range all {
		if in.Valid() {
			out = append(out, in)
		}
	}
	return out
}

// Get returns one pack folder's info.
func (s *Store) Get(id string) (Info, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	in, ok := s.packs[id]
	return in, ok
}

// File returns the path and pack hash of a servable file (pack.json or a
// PNG) of a valid pack.
func (s *Store) File(id, name string) (path, hash string, ok bool) {
	in, found := s.Get(id)
	if !found || !in.Valid() {
		return "", "", false
	}
	if name != "pack.json" && !strings.EqualFold(filepath.Ext(name), ".png") {
		return "", "", false
	}
	i := sort.SearchStrings(in.Files, name)
	if i == len(in.Files) || in.Files[i] != name {
		return "", "", false
	}
	return filepath.Join(s.dir, id, name), in.Hash, true
}

// Install validates an uploaded zip and stores it as <dir>/<id>/. With
// replace false, an existing pack of the same id gives *ExistsError.
// Validation problems are *Error.
func (s *Store) Install(zipData []byte, replace bool) (Info, error) {
	files, err := ReadZip(zipData)
	if err != nil {
		return Info{}, err
	}
	m, err := Check(files)
	if err != nil {
		return Info{}, err
	}
	s.wmu.Lock()
	defer s.wmu.Unlock()

	s.mu.RLock()
	_, exists := s.packs[m.ID]
	count := len(s.packs)
	s.mu.RUnlock()
	if exists && !replace {
		return Info{}, &ExistsError{ID: m.ID}
	}
	if !exists && count >= s.max {
		return Info{}, errf("%d packs are installed, the most this server holds; delete one first", s.max)
	}

	tmp, err := os.MkdirTemp(s.dir, ".upload-")
	if err != nil {
		return Info{}, err
	}
	defer os.RemoveAll(tmp) // a no-op once renamed
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(tmp, name), b, 0o644); err != nil {
			return Info{}, err
		}
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return Info{}, err
	}
	target := filepath.Join(s.dir, m.ID)
	var old string
	if _, err := os.Lstat(target); err == nil {
		old = filepath.Join(s.dir, ".old-"+m.ID+"-"+filepath.Base(tmp)[len(".upload-"):])
		if err := os.Rename(target, old); err != nil {
			return Info{}, err
		}
	}
	if err := os.Rename(tmp, target); err != nil {
		if old != "" {
			os.Rename(old, target)
		}
		return Info{}, err
	}
	if old != "" {
		os.RemoveAll(old)
	}
	in := infoFor(m, files)
	s.mu.Lock()
	s.packs[m.ID] = in
	s.mu.Unlock()
	return in, nil
}

// Delete removes a pack folder (valid or not). Reports whether it existed.
func (s *Store) Delete(id string) (bool, error) {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	s.mu.RLock()
	_, ok := s.packs[id]
	s.mu.RUnlock()
	// Only names that came from a scan are accepted, so id can't escape dir.
	if !ok {
		return false, nil
	}
	target := filepath.Join(s.dir, id)
	gone := filepath.Join(s.dir, ".old-"+id+"-del")
	os.RemoveAll(gone)
	if err := os.Rename(target, gone); err != nil && !os.IsNotExist(err) {
		return false, err
	}
	if err := os.RemoveAll(gone); err != nil {
		return false, err
	}
	s.mu.Lock()
	delete(s.packs, id)
	s.mu.Unlock()
	return true, nil
}
