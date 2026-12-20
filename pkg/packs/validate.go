// Package packs stores and validates art packs: a pack.json plus PNG sheets
// that replace a worker design or the scenery on the TV. docs/packs.md is
// the user-facing description of the format and the limits enforced here.
package packs

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// Limits, as documented in docs/packs.md.
const (
	MaxZipBytes      = 8 << 20  // uploaded zip
	MaxEntries       = 64       // files in a zip or a pack folder
	MaxPNGBytes      = 4 << 20  // one PNG file
	MaxPNGSide       = 2048     // PNG width and height
	MaxPixels        = 16 << 20 // decoded pixels over all PNGs in a pack
	MaxManifestBytes = 64 << 10 // pack.json
	MaxTextBytes     = 64 << 10 // README.md, README.txt, LICENSE*
	MaxUnpackedBytes = 24 << 20 // all files of a pack together
	MaxPacks         = 32       // packs on one server
	MaxRecolor       = 8
	MaxCell          = 512 // wide enough for a background tile
	MaxFrames        = 64
	MaxOrigin        = 256
	ChipSize         = 7 // workers.chip's cell when not given
	MinFPS, MaxFPS   = 0.5, 30
	DefaultFPS       = 6
)

// Poses are the worker pose names an animation may be given for. "walk" and
// "carry" are the small sub-agent helper; "stroll" is the full-size worker
// walking to new work (docs/packs.md).
var Poses = []string{"hammer", "think", "flag", "wave", "sit", "asleep", "pat", "wrench", "walk", "carry", "stroll"}

// Weathers are the values of a scene style's optional "weather".
var Weathers = []string{"snow"}

// Props are the scene prop names.
var Props = []string{"station", "snowman", "birdhouse", "rocket", "ground", "edge"}

// Directions are the ways a scene's lines can run on the screen (pack.json
// "directions"): right is the built-in scenes' own. A pack with lines of its
// own (scene.lines) may declare any of them; the TV falls back to the first.
var Directions = []string{"right", "up", "down", "left"}

// LineTiles are the tile kinds a pack's lines are drawn with (scene.lines.tiles),
// and LineVariants the states a kind may have its own tile for ("end.working"),
// then the lines ("straight.trunk"; "develop" also draws releases). "merging"
// tiles play once as a branch merges, then its .merged tiles take over.
var (
	LineTiles    = []string{"straight", "riser", "fork", "bend", "rejoin", "join", "end", "joint", "fill"}
	LineVariants = []string{"merging", "stale", "working", "merged", "local", "trunk", "develop"}
	AfterMerge   = []string{"keep", "fade", "fill"}
)

// Step limits for scene.lines.step: pixels along a line per commit.
const (
	MinLineStep, MaxLineStep = 6, 32
	DefaultLineStep          = 12
)

// DetailLevels are the levels a lines pack may add sheets for (scene.lines.detail):
// image pixels per scene pixel. Level 1 is the pack's own sheets.
var DetailLevels = []int{2, 3, 4}

// MaxMergeSweep limits scene.lines.merge.sweep: milliseconds per commit between
// one .merging tile starting and the next, from the fork towards the join.
const MaxMergeSweep = 1000

// MaxLampShift limits scene.lines.lamp.along and .across: how far, in scene
// pixels, a pack may move a branch's CI lamp from where the engine puts it.
const MaxLampShift = 64

// Error is a validation problem, written for the person who made the pack.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

func errf(format string, a ...any) *Error { return &Error{Msg: fmt.Sprintf(format, a...)} }

var (
	reID       = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)
	reFileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	reHex      = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// ValidID reports whether id is shaped like a pack id. It does not check
// for built-in worker names.
func ValidID(id string) bool { return reID.MatchString(id) }

type kind int

const (
	kindManifest kind = iota
	kindPNG
	kindText
)

// junk reports files that archivers and file managers add on their own.
// They are skipped rather than rejected.
func junk(name string) bool {
	return name == ".DS_Store" || name == "Thumbs.db" || name == "desktop.ini" || strings.HasPrefix(name, "._")
}

// classify says what a file in a pack is, by name, with its size limit.
func classify(name string) (kind, int64, error) {
	switch {
	case name == "pack.json":
		return kindManifest, MaxManifestBytes, nil
	case !reFileName.MatchString(name):
		return 0, 0, errf("file name %q: use only letters, digits, '.', '_' and '-' (at most 64 characters)", name)
	case strings.EqualFold(filepath.Ext(name), ".png"):
		return kindPNG, MaxPNGBytes, nil
	case name == "README.md" || name == "README.txt" || strings.HasPrefix(name, "LICENSE"):
		return kindText, MaxTextBytes, nil
	}
	return 0, 0, errf("%s: only pack.json, .png files, README.md, README.txt and LICENSE files are allowed in a pack", name)
}

func sizeError(name string, k kind) *Error {
	switch k {
	case kindManifest:
		return errf("pack.json is larger than 64 KiB")
	case kindPNG:
		return errf("%s is larger than 4 MiB", name)
	}
	return errf("%s is larger than 64 KiB", name)
}

// files collects a pack's contents while enforcing the per-file and total
// size limits and rejecting duplicate names.
type files struct {
	data  map[string][]byte
	lower map[string]string
	total int64
}

func newFiles() *files { return &files{data: map[string][]byte{}, lower: map[string]string{}} }

// add reads one file through a limit, so a declared size can't lie.
func (fs *files) add(name string, r io.Reader) error {
	k, limit, err := classify(name)
	if err != nil {
		return err
	}
	if prev, ok := fs.lower[strings.ToLower(name)]; ok {
		if prev == name {
			return errf("the pack holds two files named %s", name)
		}
		return errf("the pack holds both %s and %s; names must differ by more than upper/lower case", prev, name)
	}
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return errf("%s: could not read it (%v)", name, err)
	}
	if int64(len(b)) > limit {
		return sizeError(name, k)
	}
	fs.total += int64(len(b))
	if fs.total > MaxUnpackedBytes {
		return errf("the pack's files add up to more than %d MiB", MaxUnpackedBytes>>20)
	}
	fs.lower[strings.ToLower(name)] = name
	fs.data[name] = b
	return nil
}

// ReadZip unpacks an uploaded zip into memory, enforcing the layout rules:
// pack files either at the top of the zip or inside one folder, no other
// folders, no links, no unsafe paths.
func ReadZip(b []byte) (map[string][]byte, error) {
	if len(b) > MaxZipBytes {
		return nil, errf("the zip is larger than %d MiB", MaxZipBytes>>20)
	}
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, errf("that isn't a zip file that can be read (%v)", err)
	}
	if len(zr.File) > MaxEntries {
		return nil, errf("the zip has %d entries; a pack has at most %d files", len(zr.File), MaxEntries)
	}
	type entry struct {
		f     *zip.File
		parts []string
	}
	var ents []entry
	tops := map[string]bool{}
	rootFiles := false
	for _, f := range zr.File {
		name := f.Name
		if strings.HasPrefix(name, "__MACOSX/") {
			continue // macOS resource forks; never extracted
		}
		if name == "" || strings.ContainsAny(name, "\\\x00:") || strings.HasPrefix(name, "/") {
			return nil, errf("the zip has an unsafe path %q", name)
		}
		isDir := strings.HasSuffix(name, "/") || f.Mode().IsDir()
		parts := strings.Split(strings.TrimSuffix(name, "/"), "/")
		for _, p := range parts {
			if p == "" || p == "." || p == ".." {
				return nil, errf("the zip has an unsafe path %q", name)
			}
		}
		if f.Mode()&fs.ModeSymlink != 0 {
			return nil, errf("%s is a link; a pack may only hold plain files", name)
		}
		if isDir {
			if len(parts) != 1 {
				return nil, errf("the zip has a subfolder %s; put every file in one folder or at the top of the zip", strings.TrimSuffix(name, "/"))
			}
			tops[parts[0]] = true
			continue
		}
		if !f.Mode().IsRegular() {
			return nil, errf("%s is not a plain file", name)
		}
		if junk(parts[len(parts)-1]) {
			continue
		}
		switch len(parts) {
		case 1:
			rootFiles = true
		case 2:
			tops[parts[0]] = true
		default:
			return nil, errf("the zip has a subfolder in %s; put every file in one folder or at the top of the zip", name)
		}
		ents = append(ents, entry{f, parts})
	}
	if len(tops) > 1 {
		names := make([]string, 0, len(tops))
		for t := range tops {
			names = append(names, t)
		}
		sort.Strings(names)
		return nil, errf("the zip holds more than one folder (%s); zip just the pack folder or its contents", strings.Join(names, ", "))
	}
	if len(tops) == 1 && rootFiles {
		return nil, errf("the zip has files both inside and outside a folder; put every file in one folder or at the top of the zip")
	}
	out := newFiles()
	for _, e := range ents {
		name := e.parts[len(e.parts)-1]
		k, limit, err := classify(name)
		if err != nil {
			return nil, err
		}
		if e.f.UncompressedSize64 > uint64(limit) {
			return nil, sizeError(name, k)
		}
		rc, err := e.f.Open()
		if err != nil {
			return nil, errf("%s: could not unpack it (%v)", name, err)
		}
		err = out.add(name, rc)
		rc.Close()
		if err != nil {
			return nil, err
		}
	}
	return out.data, nil
}

// readDir reads a pack folder from disk with the same rules as a zip.
func readDir(dir string) (map[string][]byte, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, errf("could not read the folder (%v)", err)
	}
	if len(entries) > MaxEntries {
		return nil, errf("the folder has %d entries; a pack has at most %d files", len(entries), MaxEntries)
	}
	out := newFiles()
	for _, e := range entries {
		name := e.Name()
		switch {
		case e.Type()&fs.ModeSymlink != 0:
			return nil, errf("%s is a link; a pack may only hold plain files", name)
		case e.IsDir():
			return nil, errf("%s is a subfolder; a pack folder may only hold files", name)
		case !e.Type().IsRegular():
			return nil, errf("%s is not a plain file", name)
		case junk(name):
			continue
		}
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return nil, errf("%s: could not read it (%v)", name, err)
		}
		err = out.add(name, f)
		f.Close()
		if err != nil {
			return nil, err
		}
	}
	return out.data, nil
}

// Manifest is the part of pack.json the server needs after validation.
type Manifest struct {
	ID          string
	Name        string
	Author      string
	Description string
	Workers     bool
	Scene       []string // "pipes", "rail" and/or "lines", in that order
	// Directions the pack's scene can be drawn in, from pack.json; nil when the
	// pack declares none (it is then drawn as the built-in scenes are: right).
	Directions []string
}

type size struct{ w, h int }

// Check validates a pack's files: every PNG decodes within the limits, and
// pack.json is well formed with every animation inside its sheet.
func Check(files map[string][]byte) (*Manifest, error) {
	mj, ok := files["pack.json"]
	if !ok {
		return nil, errf("the pack has no pack.json")
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	sheets := map[string]size{}
	pixels := 0
	for _, n := range names {
		if k, _, _ := classify(n); k != kindPNG {
			continue
		}
		b := files[n]
		cfg, err := png.DecodeConfig(bytes.NewReader(b))
		if err != nil {
			return nil, errf("%s is not a PNG image that can be read (%v)", n, err)
		}
		if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > MaxPNGSide || cfg.Height > MaxPNGSide {
			return nil, errf("%s is %d×%d; images may be at most %d×%d", n, cfg.Width, cfg.Height, MaxPNGSide, MaxPNGSide)
		}
		pixels += cfg.Width * cfg.Height
		if pixels > MaxPixels {
			return nil, errf("the pack's images add up to more than %d million pixels", MaxPixels>>20)
		}
		if _, err := png.Decode(bytes.NewReader(b)); err != nil {
			return nil, errf("%s is not a PNG image that can be read (%v)", n, err)
		}
		sheets[n] = size{cfg.Width, cfg.Height}
	}
	return parseManifest(mj, sheets)
}

// ------------------------------------------------------------------ pack.json

type obj map[string]json.RawMessage

func decodeObj(path string, raw json.RawMessage) (obj, error) {
	var o obj
	if err := json.Unmarshal(raw, &o); err != nil || o == nil {
		return nil, errf("%s: must be an object { … }", path)
	}
	return o, nil
}

// onlyKeys rejects keys not in allowed, naming the first unknown one.
func onlyKeys(path string, o obj, what string, allowed []string) error {
	var bad []string
	for k := range o {
		if !contains(allowed, k) {
			bad = append(bad, k)
		}
	}
	if len(bad) == 0 {
		return nil
	}
	sort.Strings(bad)
	return errf("%s: unknown %s %q (allowed: %s)", path, what, bad[0], strings.Join(allowed, ", "))
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func decodeString(path string, raw json.RawMessage) (string, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", errf("%s: must be a string", path)
	}
	return s, nil
}

func decodeNumber(path string, raw json.RawMessage) (float64, error) {
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil {
		return 0, errf("%s: must be a number", path)
	}
	return f, nil
}

func decodeInt(path string, raw json.RawMessage) (int, error) {
	f, err := decodeNumber(path, raw)
	if err != nil || f != math.Trunc(f) || math.Abs(f) > 1e6 {
		return 0, errf("%s: must be a whole number", path)
	}
	return int(f), nil
}

func decodePair(path, shape string, raw json.RawMessage) (int, int, error) {
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil || len(arr) != 2 {
		return 0, 0, errf("%s: must be %s in whole pixels", path, shape)
	}
	a, err1 := decodeInt(path, arr[0])
	b, err2 := decodeInt(path, arr[1])
	if err1 != nil || err2 != nil {
		return 0, 0, errf("%s: must be %s in whole pixels", path, shape)
	}
	return a, b, nil
}

func checkText(path, s string, min, max int) error {
	n := utf8.RuneCountInString(s)
	if !utf8.ValidString(s) || n < min || n > max {
		if min > 0 {
			return errf("%s: must be %d to %d characters", path, min, max)
		}
		return errf("%s: must be at most %d characters", path, max)
	}
	for _, c := range s {
		if c < 0x20 || c == 0x7f {
			return errf("%s: must not contain control characters or line breaks", path)
		}
	}
	return nil
}

func parseManifest(b []byte, sheets map[string]size) (*Manifest, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	var top obj
	if err := dec.Decode(&top); err != nil || top == nil {
		msg := "must be a JSON object"
		if err != nil {
			msg = err.Error()
		}
		return nil, errf("pack.json is not valid JSON: %s", msg)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errf("pack.json has extra data after the closing }")
	}
	if err := onlyKeys("pack.json", top, "key", []string{"format", "id", "name", "author", "description", "recolor", "workers", "scene", "directions"}); err != nil {
		return nil, err
	}
	m := &Manifest{}

	raw, ok := top["format"]
	if !ok {
		return nil, errf(`format: missing; add "format": 1`)
	}
	if f, err := decodeNumber("format", raw); err != nil || f != 1 {
		return nil, errf("format: must be 1")
	}

	raw, ok = top["id"]
	if !ok {
		return nil, errf("id: missing")
	}
	id, err := decodeString("id", raw)
	if err != nil {
		return nil, err
	}
	if !reID.MatchString(id) {
		return nil, errf("id: %q must be 2 to 32 characters of a-z, 0-9 and -, starting with a letter", id)
	}
	if protocol.ValidWorker(id) {
		return nil, errf("id: %q is the name of a built-in worker; choose another", id)
	}
	m.ID = id

	raw, ok = top["name"]
	if !ok {
		return nil, errf("name: missing")
	}
	if m.Name, err = decodeString("name", raw); err != nil {
		return nil, err
	}
	if strings.TrimSpace(m.Name) == "" {
		return nil, errf("name: must be 1 to 40 characters")
	}
	if err := checkText("name", m.Name, 1, 40); err != nil {
		return nil, err
	}
	for _, f := range []struct {
		key string
		dst *string
		max int
	}{{"author", &m.Author, 80}, {"description", &m.Description, 200}} {
		raw, ok := top[f.key]
		if !ok {
			continue
		}
		if *f.dst, err = decodeString(f.key, raw); err != nil {
			return nil, err
		}
		if err := checkText(f.key, *f.dst, 0, f.max); err != nil {
			return nil, err
		}
	}

	if raw, ok := top["recolor"]; ok {
		if err := checkRecolor(raw); err != nil {
			return nil, err
		}
	}

	rawW, hasW := top["workers"]
	rawS, hasS := top["scene"]
	if !hasW && !hasS {
		return nil, errf("pack.json: needs workers, scene or both")
	}
	if hasW {
		if err := checkWorkers(rawW, sheets); err != nil {
			return nil, err
		}
		m.Workers = true
	}
	if raw, ok := top["directions"]; ok {
		if m.Directions, err = checkDirections(raw); err != nil {
			return nil, err
		}
	}
	if hasS {
		if m.Scene, err = checkScene(rawS, sheets, m.Directions); err != nil {
			return nil, err
		}
	}
	if m.Scene == nil {
		m.Scene = []string{}
	}
	if m.Directions != nil && !contains(m.Scene, "lines") {
		for _, d := range m.Directions {
			if d != "right" {
				return nil, errf(`directions: %q needs the pack's own lines (scene.lines); without them a scene is drawn left to right only`, d)
			}
		}
	}
	return m, nil
}

// checkDirections validates pack.json "directions": one to four of Directions, each once.
func checkDirections(raw json.RawMessage) ([]string, error) {
	var arr []string
	if err := json.Unmarshal(raw, &arr); err != nil || len(arr) == 0 {
		return nil, errf("directions: must be a list of one or more of %s, e.g. [\"up\"]", strings.Join(Directions, ", "))
	}
	seen := map[string]bool{}
	for _, d := range arr {
		if !contains(Directions, d) {
			return nil, errf("directions: unknown direction %q (allowed: %s)", d, strings.Join(Directions, ", "))
		}
		if seen[d] {
			return nil, errf("directions: %q is listed twice", d)
		}
		seen[d] = true
	}
	return arr, nil
}

func checkRecolor(raw json.RawMessage) error {
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil {
		return errf("recolor: must be a list of { \"key\": \"#rrggbb\", \"shade\": 0 }")
	}
	if len(arr) > MaxRecolor {
		return errf("recolor: at most %d keys", MaxRecolor)
	}
	seen := map[string]bool{}
	for i, r := range arr {
		path := fmt.Sprintf("recolor[%d]", i)
		o, err := decodeObj(path, r)
		if err != nil {
			return err
		}
		if err := onlyKeys(path, o, "key", []string{"key", "shade"}); err != nil {
			return err
		}
		kraw, ok := o["key"]
		if !ok {
			return errf("%s.key: missing", path)
		}
		k, err := decodeString(path+".key", kraw)
		if err != nil {
			return err
		}
		if !reHex.MatchString(k) {
			return errf("%s.key: %q must look like \"#ff00ff\"", path, k)
		}
		k = strings.ToLower(k)
		if seen[k] {
			return errf("%s.key: %s is listed twice", path, k)
		}
		seen[k] = true
		if sraw, ok := o["shade"]; ok {
			s, err := decodeNumber(path+".shade", sraw)
			if err != nil {
				return err
			}
			if s < -1 || s > 1 {
				return errf("%s.shade: must be between -1 and 1", path)
			}
		}
	}
	return nil
}

func checkWorkers(raw json.RawMessage, sheets map[string]size) error {
	o, err := decodeObj("workers", raw)
	if err != nil {
		return err
	}
	if err := onlyKeys("workers", o, "key", []string{"pipes", "rail", "chip"}); err != nil {
		return err
	}
	hammer := false
	for _, style := range []string{"pipes", "rail"} {
		r, ok := o[style]
		if !ok {
			continue
		}
		path := "workers." + style
		poses, err := checkAnimMap(path, r, "pose", Poses, "", sheets)
		if err != nil {
			return err
		}
		if poses["hammer"] {
			hammer = true
		}
	}
	if !hammer {
		return errf("workers: needs a hammer animation in workers.pipes or workers.rail")
	}
	if r, ok := o["chip"]; ok {
		if err := checkAnim("workers.chip", r, sheets, ChipSize, false); err != nil {
			return err
		}
	}
	return nil
}

func checkScene(raw json.RawMessage, sheets map[string]size, dirs []string) ([]string, error) {
	o, err := decodeObj("scene", raw)
	if err != nil {
		return nil, err
	}
	if err := onlyKeys("scene", o, "key", []string{"pipes", "rail", "lines"}); err != nil {
		return nil, err
	}
	out := []string{}
	for _, style := range []string{"pipes", "rail"} {
		r, ok := o[style]
		if !ok {
			continue
		}
		// "weather" sits next to the props: an effect the TV draws over the lanes.
		so, err := decodeObj("scene."+style, r)
		if err != nil {
			return nil, err
		}
		if w, ok := so["weather"]; ok {
			var s string
			if json.Unmarshal(w, &s) != nil || !contains(Weathers, s) {
				return nil, errf("scene.%s.weather: must be one of %s", style, strings.Join(Weathers, ", "))
			}
			delete(so, "weather")
			if len(so) == 0 { // weather alone is enough
				out = append(out, style)
				continue
			}
			r, _ = json.Marshal(so)
		}
		if _, err := checkAnimMap("scene."+style, r, "prop", Props, "station", sheets); err != nil {
			return nil, err
		}
		out = append(out, style)
	}
	if r, ok := o["lines"]; ok {
		if err := checkLines(r, sheets, dirs); err != nil {
			return nil, err
		}
		out = append(out, "lines")
	}
	if len(out) == 0 {
		return nil, errf("scene: needs pipes, rail or lines")
	}
	return out, nil
}

// lineTileNames is every allowed key of a tile set: each kind, and each kind.variant.
func lineTileNames() []string {
	out := append([]string{}, LineTiles...)
	for _, k := range LineTiles {
		for _, v := range LineVariants {
			out = append(out, k+"."+v)
		}
	}
	return out
}

// checkLines validates scene.lines: the pack's own lines, drawn by the scene engine
// (docs/packs.md, "Lines"). Tile sets are per direction, and only for directions the
// pack declares (right when it declares none); each needs a straight tile.
func checkLines(raw json.RawMessage, sheets map[string]size, dirs []string) error {
	o, err := decodeObj("scene.lines", raw)
	if err != nil {
		return err
	}
	if err := onlyKeys("scene.lines", o, "key", []string{"tiles", "props", "after_merge", "step", "slant", "weather", "lamp", "merge", "detail"}); err != nil {
		return err
	}
	if dirs == nil {
		dirs = []string{"right"}
	}
	after := "keep"
	if r, ok := o["after_merge"]; ok {
		if json.Unmarshal(r, &after) != nil || !contains(AfterMerge, after) {
			return errf("scene.lines.after_merge: must be one of %s", strings.Join(AfterMerge, ", "))
		}
	}
	if r, ok := o["step"]; ok {
		n, err := decodeInt("scene.lines.step", r)
		if err != nil {
			return err
		}
		if n < MinLineStep || n > MaxLineStep {
			return errf("scene.lines.step: must be %d to %d pixels", MinLineStep, MaxLineStep)
		}
	}
	if r, ok := o["slant"]; ok {
		var b bool
		if json.Unmarshal(r, &b) != nil {
			return errf("scene.lines.slant: must be true or false")
		}
	}
	if r, ok := o["weather"]; ok {
		var s string
		if json.Unmarshal(r, &s) != nil || !contains(Weathers, s) {
			return errf("scene.lines.weather: must be one of %s", strings.Join(Weathers, ", "))
		}
	}
	if r, ok := o["lamp"]; ok {
		if err := checkLamp(r); err != nil {
			return err
		}
	}
	if r, ok := o["props"]; ok {
		if _, err := checkAnimMap("scene.lines.props", r, "prop", Props, "station", sheets); err != nil {
			return err
		}
	}
	r, ok := o["tiles"]
	if !ok {
		return errf(`scene.lines.tiles: missing; add a tile set for a direction, e.g. "tiles": { %q: { "straight": { … } } }`, dirs[0])
	}
	sets, err := decodeObj("scene.lines.tiles", r)
	if err != nil {
		return err
	}
	if err := onlyKeys("scene.lines.tiles", sets, "direction", Directions); err != nil {
		return err
	}
	if len(sets) == 0 {
		return errf("scene.lines.tiles: add a tile set for at least one direction")
	}
	fill, merging := false, false
	for _, d := range Directions { // fixed order, so the first error is stable
		r, ok := sets[d]
		if !ok {
			continue
		}
		path := "scene.lines.tiles." + d
		if !contains(dirs, d) {
			return errf("%s: the pack's directions (%s) don't include %s", path, strings.Join(dirs, ", "), d)
		}
		got, err := checkAnimMap(path, r, "tile", lineTileNames(), "", sheets)
		if err != nil {
			return err
		}
		if !got["straight"] {
			return errf("%s.straight: missing; every tile set needs a straight tile", path)
		}
		if got["fill"] {
			fill = true
		}
		for name := range got {
			if strings.HasSuffix(name, ".merging") {
				merging = true
			}
		}
	}
	if after == "fill" && !fill {
		return errf(`scene.lines.after_merge: "fill" needs a fill tile`)
	}
	if r, ok := o["merge"]; ok {
		if err := checkMerge(r, merging); err != nil {
			return err
		}
	}
	if r, ok := o["detail"]; ok {
		used := map[string]bool{}
		sheetsIn(o["tiles"], used)
		sheetsIn(o["props"], used)
		if err := checkDetail(r, sheets, used); err != nil {
			return err
		}
	}
	return nil
}

// sheetsIn adds every "sheet" named in raw (animations, nested at any depth) to out.
func sheetsIn(raw json.RawMessage, out map[string]bool) {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return
	}
	var walk func(v any)
	walk = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			if s, ok := t["sheet"].(string); ok {
				out[s] = true
			}
			for _, x := range t {
				walk(x)
			}
		case []any:
			for _, x := range t {
				walk(x)
			}
		}
	}
	walk(v)
}

// checkDetail validates scene.lines.detail: sheets drawn at more image pixels per
// scene pixel, for screens that show the scene larger (docs/packs.md, "Detail
// levels"). Each level ("2", "3", "4") maps sheets the lines use to a PNG exactly
// that many times their size, drawn in their place, so every tile, frame and origin
// stays as pack.json gives it. A level may leave sheets out (they are scaled up).
func checkDetail(raw json.RawMessage, sheets map[string]size, used map[string]bool) error {
	o, err := decodeObj("scene.lines.detail", raw)
	if err != nil {
		return err
	}
	keys := make([]string, len(DetailLevels))
	for i, l := range DetailLevels {
		keys[i] = fmt.Sprint(l)
	}
	if err := onlyKeys("scene.lines.detail", o, "level", keys); err != nil {
		return err
	}
	if len(o) == 0 {
		return errf(`scene.lines.detail: add a level, e.g. "2": { "lines.png": "lines-2x.png" }`)
	}
	hi := map[string]string{} // level sheet -> where it is listed
	for _, l := range DetailLevels {
		r, ok := o[fmt.Sprint(l)]
		if !ok {
			continue
		}
		path := fmt.Sprintf("scene.lines.detail.%d", l)
		var m map[string]json.RawMessage
		if err := json.Unmarshal(r, &m); err != nil || m == nil {
			return errf(`%s: must be an object of sheet names, e.g. { "lines.png": "lines-%dx.png" }`, path, l)
		}
		if len(m) == 0 {
			return errf("%s: list at least one sheet", path)
		}
		names := make([]string, 0, len(m))
		for k := range m {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, base := range names {
			p := path + "." + base
			to, err := decodeString(p, m[base])
			if err != nil {
				return err
			}
			bs, ok := sheets[base]
			if !ok {
				return errf("%s: %q is not a PNG in the pack", path, base)
			}
			if !used[base] {
				return errf("%s: %s is not used by the lines' tiles or props", path, base)
			}
			ts, ok := sheets[to]
			if !ok {
				return errf("%s: %q is not a PNG in the pack", p, to)
			}
			if used[to] {
				return errf("%s: %s is one of the lines' own sheets; a level needs a sheet of its own", p, to)
			}
			if prev, ok := hi[to]; ok {
				return errf("%s: %s is already listed for %s", p, to, prev)
			}
			hi[to] = p
			if ts.w != bs.w*l || ts.h != bs.h*l {
				return errf("%s: %s is %d×%d; at level %d it must be %d×%d (%d times %s's %d×%d)", p, to, ts.w, ts.h, l, bs.w*l, bs.h*l, l, base, bs.w, bs.h)
			}
		}
	}
	return nil
}

// checkMerge validates scene.lines.merge: how a pack's .merging tiles play when a
// branch merges. sweep: ms per commit between one tile starting and the next, from
// the fork towards the join (0: all at once).
func checkMerge(raw json.RawMessage, merging bool) error {
	o, err := decodeObj("scene.lines.merge", raw)
	if err != nil {
		return err
	}
	if err := onlyKeys("scene.lines.merge", o, "key", []string{"sweep"}); err != nil {
		return err
	}
	if !merging {
		return errf(`scene.lines.merge: there is nothing to play; add ".merging" tiles (e.g. "straight.merging")`)
	}
	if r, ok := o["sweep"]; ok {
		n, err := decodeInt("scene.lines.merge.sweep", r)
		if err != nil {
			return err
		}
		if n < 0 || n > MaxMergeSweep {
			return errf("scene.lines.merge.sweep: must be 0 to %d ms", MaxMergeSweep)
		}
	}
	return nil
}

// checkLamp validates scene.lines.lamp: where a branch's CI lamp goes, as a shift
// from the engine's spot (a little before the tip, beside the line), so a pack can
// keep it off its own tip art. along: + towards the tip; across: + further from the line.
func checkLamp(raw json.RawMessage) error {
	o, err := decodeObj("scene.lines.lamp", raw)
	if err != nil {
		return err
	}
	if err := onlyKeys("scene.lines.lamp", o, "key", []string{"along", "across"}); err != nil {
		return err
	}
	for _, k := range []string{"along", "across"} {
		r, ok := o[k]
		if !ok {
			continue
		}
		n, err := decodeInt("scene.lines.lamp."+k, r)
		if err != nil {
			return err
		}
		if n < -MaxLampShift || n > MaxLampShift {
			return errf("scene.lines.lamp.%s: must be %d to %d pixels", k, -MaxLampShift, MaxLampShift)
		}
	}
	return nil
}

// checkAnimMap validates an object of name → animation and returns the names.
// The animation named withDoor (if any) may also say where its door is.
func checkAnimMap(path string, raw json.RawMessage, what string, allowed []string, withDoor string, sheets map[string]size) (map[string]bool, error) {
	o, err := decodeObj(path, raw)
	if err != nil {
		return nil, err
	}
	if err := onlyKeys(path, o, what, allowed); err != nil {
		return nil, err
	}
	if len(o) == 0 {
		return nil, errf("%s: list at least one %s", path, what)
	}
	got := map[string]bool{}
	for _, name := range allowed { // fixed order, so the first error is stable
		r, ok := o[name]
		if !ok {
			continue
		}
		if err := checkAnim(join(path, name), r, sheets, 0, name == withDoor); err != nil {
			return nil, err
		}
		got[name] = true
	}
	return got, nil
}

// checkAnim validates one animation and that every frame fits in its sheet.
// defCell, when not 0, is the default square cell size (the chip's). door allows
// the station's optional "door": where workers walk out of it, relative to the origin.
func checkAnim(path string, raw json.RawMessage, sheets map[string]size, defCell int, door bool) error {
	o, err := decodeObj(path, raw)
	if err != nil {
		return err
	}
	fields := []string{"sheet", "at", "cell", "frames", "fps", "origin"}
	if door {
		fields = append(fields, "door")
	}
	if err := onlyKeys(path, o, "field", fields); err != nil {
		return err
	}
	if r, ok := o["door"]; ok {
		dx, dy, err := decodePair(path+".door", "[x, y]", r)
		if err != nil {
			return err
		}
		if dx < -MaxCell || dx > MaxCell || dy < -MaxCell || dy > MaxCell {
			return errf("%s.door: x and y must be between -%d and %d", path, MaxCell, MaxCell)
		}
	}
	r, ok := o["sheet"]
	if !ok {
		return errf("%s.sheet: missing", path)
	}
	sheet, err := decodeString(path+".sheet", r)
	if err != nil {
		return err
	}
	sz, ok := sheets[sheet]
	if !ok {
		return errf("%s.sheet: %q is not a PNG in the pack", path, sheet)
	}
	r, ok = o["at"]
	if !ok {
		return errf("%s.at: missing", path)
	}
	x, y, err := decodePair(path+".at", "[x, y]", r)
	if err != nil {
		return err
	}
	if x < 0 || y < 0 {
		return errf("%s.at: must not be negative", path)
	}
	w, h := defCell, defCell
	if r, ok := o["cell"]; ok {
		if w, h, err = decodePair(path+".cell", "[width, height]", r); err != nil {
			return err
		}
	} else if defCell == 0 {
		return errf("%s.cell: missing", path)
	}
	if w < 1 || h < 1 || w > MaxCell || h > MaxCell {
		return errf("%s.cell: width and height must be 1 to %d", path, MaxCell)
	}
	frames := 1
	if r, ok := o["frames"]; ok {
		if frames, err = decodeInt(path+".frames", r); err != nil {
			return err
		}
		if frames < 1 || frames > MaxFrames {
			return errf("%s.frames: must be 1 to %d", path, MaxFrames)
		}
	}
	if r, ok := o["fps"]; ok {
		fps, err := decodeNumber(path+".fps", r)
		if err != nil {
			return err
		}
		if fps < MinFPS || fps > MaxFPS {
			return errf("%s.fps: must be %g to %g", path, MinFPS, float64(MaxFPS))
		}
	}
	if r, ok := o["origin"]; ok {
		ox, oy, err := decodePair(path+".origin", "[x, y]", r)
		if err != nil {
			return err
		}
		if ox < -MaxOrigin || ox > MaxOrigin || oy < -MaxOrigin || oy > MaxOrigin {
			return errf("%s.origin: x and y must be between -%d and %d", path, MaxOrigin, MaxOrigin)
		}
	}
	if y+h > sz.h {
		return errf("%s: frames run past the bottom edge of %s (%d px high)", path, sheet, sz.h)
	}
	for i := 0; i < frames; i++ {
		if x+(i+1)*w > sz.w {
			return errf("%s: frame %d runs past the right edge of %s (%d px wide)", path, i+1, sheet, sz.w)
		}
	}
	return nil
}
