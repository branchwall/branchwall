package packs

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func pngBytes(t testing.TB, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.NRGBA{255, 0, 255, 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// goodManifest is a worker + scene pack using sheet.png (64×16) and props.png.
func goodManifest() map[string]any {
	return map[string]any{
		"format": 1, "id": "lumberjack", "name": "Lumberjack", "author": "Sam",
		"recolor": []any{map[string]any{"key": "#ff00ff", "shade": 0}, map[string]any{"key": "#c700c7", "shade": -0.22}},
		"workers": map[string]any{
			"pipes": map[string]any{
				"hammer": map[string]any{"sheet": "sheet.png", "at": []int{0, 0}, "cell": []int{16, 12}, "frames": 4, "fps": 12, "origin": []int{0, -2}},
				"sit":    map[string]any{"sheet": "sheet.png", "at": []int{0, 12}, "cell": []int{4, 4}},
			},
			"chip": map[string]any{"sheet": "sheet.png", "at": []int{60, 12}, "cell": []int{4, 4}},
		},
		"scene": map[string]any{
			"rail": map[string]any{"station": map[string]any{"sheet": "props.png", "at": []int{0, 0}, "cell": []int{32, 32}}},
		},
	}
}

func goodFiles(t testing.TB, mod func(m map[string]any)) map[string][]byte {
	t.Helper()
	m := goodManifest()
	if mod != nil {
		mod(m)
	}
	j, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return map[string][]byte{"pack.json": j, "sheet.png": pngBytes(t, 64, 16), "props.png": pngBytes(t, 32, 32), "README.md": []byte("hi")}
}

type zent struct {
	name string
	data []byte
	mode fs.FileMode
}

func zipOf(t testing.TB, ents ...zent) []byte {
	t.Helper()
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	for _, e := range ents {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mode != 0 {
			hdr.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(e.data)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func zipFiles(t testing.TB, prefix string, files map[string][]byte) []byte {
	var ents []zent
	if prefix != "" {
		ents = append(ents, zent{name: prefix + "/"})
	}
	for n, d := range files {
		p := n
		if prefix != "" {
			p = prefix + "/" + n
		}
		ents = append(ents, zent{name: p, data: d})
	}
	return zipOf(t, ents...)
}

func wantErr(t *testing.T, err error, sub string) {
	t.Helper()
	if err == nil {
		t.Fatalf("want an error containing %q, got none", sub)
	}
	var ve *Error
	if !errors.As(err, &ve) {
		t.Fatalf("want *Error, got %T %v", err, err)
	}
	if !strings.Contains(err.Error(), sub) {
		t.Fatalf("error %q does not contain %q", err, sub)
	}
}

func TestCheckGood(t *testing.T) {
	m, err := Check(goodFiles(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "lumberjack" || !m.Workers || len(m.Scene) != 1 || m.Scene[0] != "rail" {
		t.Fatalf("manifest = %+v", m)
	}
	// The full-size walk ("stroll") is a pose like any other.
	if _, err := Check(goodFiles(t, func(m map[string]any) {
		p := m["workers"].(map[string]any)["pipes"].(map[string]any)
		p["stroll"] = map[string]any{"sheet": "sheet.png", "at": []int{0, 0}, "cell": []int{16, 12}, "frames": 4, "fps": 8}
	})); err != nil {
		t.Fatalf("stroll: %v", err)
	}
	// A station may say where its door is, relative to its origin.
	if _, err := Check(goodFiles(t, func(m map[string]any) {
		st := m["scene"].(map[string]any)["rail"].(map[string]any)["station"].(map[string]any)
		st["door"] = []int{48, -1}
	})); err != nil {
		t.Fatalf("station door: %v", err)
	}
	// Weather next to the props, or on its own.
	if _, err := Check(goodFiles(t, func(m map[string]any) {
		m["scene"].(map[string]any)["rail"].(map[string]any)["weather"] = "snow"
	})); err != nil {
		t.Fatalf("weather: %v", err)
	}
	if m, err := Check(goodFiles(t, func(m map[string]any) {
		m["scene"].(map[string]any)["pipes"] = map[string]any{"weather": "snow"}
	})); err != nil || len(m.Scene) != 2 || m.Scene[0] != "pipes" {
		t.Fatalf("weather-only style: %+v %v", m, err)
	}
	for _, bad := range []any{"rain", 1, ""} {
		if _, err := Check(goodFiles(t, func(m map[string]any) {
			m["scene"].(map[string]any)["rail"].(map[string]any)["weather"] = bad
		})); err == nil || !strings.Contains(err.Error(), "scene.rail.weather: must be one of snow") {
			t.Errorf("weather %v: err = %v", bad, err)
		}
	}
	// Scene-only pack.
	m, err = Check(goodFiles(t, func(m map[string]any) { delete(m, "workers") }))
	if err != nil || m.Workers {
		t.Fatalf("scene-only: %+v %v", m, err)
	}
}

func TestCheckRejects(t *testing.T) {
	anim := func(m map[string]any, pose string) map[string]any {
		return m["workers"].(map[string]any)["pipes"].(map[string]any)[pose].(map[string]any)
	}
	cases := []struct {
		name string
		mod  func(m map[string]any)
		want string
	}{
		{"format", func(m map[string]any) { m["format"] = 2 }, "format: must be 1"},
		{"no format", func(m map[string]any) { delete(m, "format") }, "format: missing"},
		{"built-in id", func(m map[string]any) { m["id"] = "peg" }, "built-in worker"},
		{"bad id", func(m map[string]any) { m["id"] = "Lumber Jack" }, `id: "Lumber Jack"`},
		{"short id", func(m map[string]any) { m["id"] = "a" }, "id:"},
		{"no name", func(m map[string]any) { m["name"] = "" }, "name: must be 1 to 40"},
		{"long name", func(m map[string]any) { m["name"] = strings.Repeat("x", 41) }, "name: must be 1 to 40"},
		{"long author", func(m map[string]any) { m["author"] = strings.Repeat("x", 81) }, "author: must be at most 80"},
		{"long description", func(m map[string]any) { m["description"] = strings.Repeat("x", 201) }, "description: must be at most 200"},
		{"unknown top key", func(m map[string]any) { m["colour"] = 1 }, `pack.json: unknown key "colour"`},
		{"unknown pose", func(m map[string]any) {
			m["workers"].(map[string]any)["pipes"].(map[string]any)["jump"] = anim(m, "sit")
		}, `workers.pipes: unknown pose "jump"`},
		{"unknown prop", func(m map[string]any) {
			m["scene"].(map[string]any)["rail"].(map[string]any)["tree"] = anim(m, "sit")
		}, `scene.rail: unknown prop "tree"`},
		{"unknown anim field", func(m map[string]any) { anim(m, "sit")["loop"] = true }, `workers.pipes.sit: unknown field "loop"`},
		{"unknown workers key", func(m map[string]any) { m["workers"].(map[string]any)["big"] = map[string]any{} }, `workers: unknown key "big"`},
		{"neither", func(m map[string]any) { delete(m, "workers"); delete(m, "scene") }, "needs workers, scene or both"},
		{"no hammer", func(m map[string]any) {
			delete(m["workers"].(map[string]any)["pipes"].(map[string]any), "hammer")
		}, "needs a hammer"},
		{"missing sheet", func(m map[string]any) { anim(m, "sit")["sheet"] = "nope.png" }, `workers.pipes.sit.sheet: "nope.png" is not a PNG in the pack`},
		{"frame past right", func(m map[string]any) { anim(m, "hammer")["frames"] = 5 }, "workers.pipes.hammer: frame 5 runs past the right edge of sheet.png (64 px wide)"},
		{"frame past bottom", func(m map[string]any) { anim(m, "sit")["at"] = []int{0, 13} }, "frames run past the bottom edge of sheet.png (16 px high)"},
		{"negative at", func(m map[string]any) { anim(m, "sit")["at"] = []int{-1, 0} }, "at: must not be negative"},
		{"fractional at", func(m map[string]any) { anim(m, "sit")["at"] = []float64{0.5, 0} }, "whole pixels"},
		{"cell too big", func(m map[string]any) { anim(m, "sit")["cell"] = []int{513, 4} }, "cell: width and height must be 1 to 512"},
		{"cell zero", func(m map[string]any) { anim(m, "sit")["cell"] = []int{0, 4} }, "cell:"},
		{"frames too many", func(m map[string]any) { anim(m, "sit")["frames"] = 65 }, "frames: must be 1 to 64"},
		{"fps", func(m map[string]any) { anim(m, "sit")["fps"] = 31 }, "fps: must be 0.5 to 30"},
		{"origin", func(m map[string]any) { anim(m, "sit")["origin"] = []int{0, 300} }, "origin:"},
		{"recolor key", func(m map[string]any) { m["recolor"] = []any{map[string]any{"key": "magenta"}} }, `recolor[0].key: "magenta"`},
		{"recolor shade", func(m map[string]any) { m["recolor"] = []any{map[string]any{"key": "#ff00ff", "shade": 2}} }, "recolor[0].shade"},
		{"recolor many", func(m map[string]any) {
			var r []any
			for i := 0; i < 9; i++ {
				r = append(r, map[string]any{"key": "#ff00f" + string(rune('0'+i))})
			}
			m["recolor"] = r
		}, "recolor: at most 8"},
		{"door on a pose", func(m map[string]any) { anim(m, "sit")["door"] = []int{1, 1} }, `workers.pipes.sit: unknown field "door"`},
		{"door on another prop", func(m map[string]any) {
			m["scene"].(map[string]any)["rail"].(map[string]any)["rocket"] = map[string]any{"sheet": "props.png", "at": []int{0, 0}, "cell": []int{8, 8}, "door": []int{1, 1}}
		}, `scene.rail.rocket: unknown field "door"`},
		{"door not a pair", func(m map[string]any) {
			m["scene"].(map[string]any)["rail"].(map[string]any)["station"].(map[string]any)["door"] = []int{1}
		}, "scene.rail.station.door: must be [x, y] in whole pixels"},
		{"door fractional", func(m map[string]any) {
			m["scene"].(map[string]any)["rail"].(map[string]any)["station"].(map[string]any)["door"] = []float64{1.5, 0}
		}, "scene.rail.station.door: must be [x, y] in whole pixels"},
		{"door far away", func(m map[string]any) {
			m["scene"].(map[string]any)["rail"].(map[string]any)["station"].(map[string]any)["door"] = []int{0, -600}
		}, "scene.rail.station.door: x and y must be between -512 and 512"},
		{"empty scene", func(m map[string]any) { m["scene"] = map[string]any{} }, "scene: needs pipes, rail or lines"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Check(goodFiles(t, c.mod))
			wantErr(t, err, c.want)
		})
	}
}

func TestCheckPNGs(t *testing.T) {
	f := goodFiles(t, nil)
	f["sheet.png"] = []byte("\x89PNG\r\n\x1a\nnot really")
	_, err := Check(f)
	wantErr(t, err, "sheet.png is not a PNG")

	f = goodFiles(t, nil)
	f["huge.png"] = pngBytes(t, 2049, 1)
	_, err = Check(f)
	wantErr(t, err, "huge.png is 2049×1")

	f = goodFiles(t, nil)
	for _, n := range []string{"a.png", "b.png", "c.png", "d.png"} {
		f[n] = pngBytes(t, 2048, 2048)
	}
	_, err = Check(f)
	wantErr(t, err, "million pixels")

	f = goodFiles(t, nil)
	delete(f, "pack.json")
	_, err = Check(f)
	wantErr(t, err, "no pack.json")

	f = goodFiles(t, nil)
	f["pack.json"] = []byte(`{"format":1}{}`)
	_, err = Check(f)
	wantErr(t, err, "extra data")
}

func TestReadZip(t *testing.T) {
	files := goodFiles(t, nil)
	for _, prefix := range []string{"", "my-pack"} {
		got, err := ReadZip(zipFiles(t, prefix, files))
		if err != nil {
			t.Fatalf("prefix %q: %v", prefix, err)
		}
		if len(got) != len(files) || !bytes.Equal(got["pack.json"], files["pack.json"]) {
			t.Fatalf("prefix %q: got %d files", prefix, len(got))
		}
	}
	// macOS junk is skipped.
	if _, err := ReadZip(zipOf(t, zent{name: "pack.json", data: files["pack.json"]},
		zent{name: "__MACOSX/._pack.json", data: []byte("x")}, zent{name: ".DS_Store", data: []byte("x")})); err != nil {
		t.Fatalf("junk: %v", err)
	}

	pj := files["pack.json"]
	cases := []struct {
		name string
		zip  []byte
		want string
	}{
		{"zip slip", zipOf(t, zent{name: "../evil.png", data: pj}), "unsafe path"},
		{"zip slip nested", zipOf(t, zent{name: "a/../../evil.png", data: pj}), "unsafe path"},
		{"absolute", zipOf(t, zent{name: "/etc/passwd", data: pj}), "unsafe path"},
		{"backslash", zipOf(t, zent{name: "..\\evil.png", data: pj}), "unsafe path"},
		{"symlink", zipOf(t, zent{name: "link.png", data: []byte("/etc/passwd"), mode: fs.ModeSymlink | 0o777}), "is a link"},
		{"subdir", zipOf(t, zent{name: "a/b/pack.json", data: pj}), "subfolder"},
		{"two folders", zipOf(t, zent{name: "a/pack.json", data: pj}, zent{name: "b/x.png", data: pj}), "more than one folder"},
		{"mixed", zipOf(t, zent{name: "a/pack.json", data: pj}, zent{name: "x.png", data: pj}), "both inside and outside"},
		{"duplicate", zipOf(t, zent{name: "pack.json", data: pj}, zent{name: "pack.json", data: pj}), "two files named pack.json"},
		{"case duplicate", zipOf(t, zent{name: "a.png", data: pj}, zent{name: "A.png", data: pj}), "upper/lower case"},
		{"bad type", zipOf(t, zent{name: "run.sh", data: pj}), "run.sh: only pack.json"},
		{"bad name", zipOf(t, zent{name: "my sheet.png", data: pj}), "file name"},
		{"not a zip", []byte("hello"), "isn't a zip"},
		{"oversize zip", make([]byte, MaxZipBytes+1), "larger than 8 MiB"},
		{"big pack.json", zipOf(t, zent{name: "pack.json", data: bytes.Repeat([]byte(" "), MaxManifestBytes+1)}), "pack.json is larger than 64 KiB"},
		{"big png", zipOf(t, zent{name: "a.png", data: make([]byte, MaxPNGBytes+1)}), "a.png is larger than 4 MiB"},
	}
	var many []zent
	for i := 0; i < MaxEntries+1; i++ {
		many = append(many, zent{name: "f" + string(rune('a'+i%26)) + string(rune('a'+i/26)) + ".png", data: []byte("x")})
	}
	cases = append(cases, struct {
		name string
		zip  []byte
		want string
	}{"too many files", zipOf(t, many...), "at most 64 files"})
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := ReadZip(c.zip)
			wantErr(t, err, c.want)
		})
	}
}

// A zip whose header claims a small size but inflates to more is cut off
// at the limit, not trusted.
func TestReadZipLyingSize(t *testing.T) {
	z := zipOf(t, zent{name: "a.png", data: make([]byte, MaxPNGBytes+100)})
	// Patch the declared uncompressed sizes (local header and central dir) to 10.
	zr, _ := zip.NewReader(bytes.NewReader(z), int64(len(z)))
	_ = zr
	real := make([]byte, 4)
	put32 := func(b []byte, v uint32) { b[0], b[1], b[2], b[3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24) }
	put32(real, uint32(MaxPNGBytes+100))
	patched := bytes.ReplaceAll(z, real, []byte{10, 0, 0, 0})
	if bytes.Equal(patched, z) {
		t.Fatal("size not found to patch")
	}
	_, err := ReadZip(patched)
	if err == nil {
		t.Fatal("lying zip accepted")
	}
}

func TestStoreInstallReplaceDelete(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	z := zipFiles(t, "lumberjack", goodFiles(t, nil))
	in, err := s.Install(z, false)
	if err != nil {
		t.Fatal(err)
	}
	if in.ID != "lumberjack" || len(in.Hash) != 16 || in.Bytes == 0 || len(in.Files) != 4 {
		t.Fatalf("info = %+v", in)
	}
	if _, err := os.Stat(filepath.Join(dir, "lumberjack", "sheet.png")); err != nil {
		t.Fatal(err)
	}
	var ee *ExistsError
	if _, err := s.Install(z, false); !errors.As(err, &ee) || ee.ID != "lumberjack" {
		t.Fatalf("second install: %v", err)
	}
	z2 := zipFiles(t, "", goodFiles(t, func(m map[string]any) { m["name"] = "Lumberjack 2" }))
	in2, err := s.Install(z2, true)
	if err != nil || in2.Name != "Lumberjack 2" || in2.Hash == in.Hash {
		t.Fatalf("replace: %+v %v", in2, err)
	}
	if p, h, ok := s.File("lumberjack", "sheet.png"); !ok || h != in2.Hash || !strings.HasSuffix(p, "sheet.png") {
		t.Fatalf("File = %q %q %v", p, h, ok)
	}
	if _, _, ok := s.File("lumberjack", "README.md"); ok {
		t.Fatal("README served")
	}
	if _, _, ok := s.File("lumberjack", "../x.png"); ok {
		t.Fatal("bad name served")
	}
	// A rescan finds the same pack with the same hash.
	if err := s.Scan(); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get("lumberjack"); got.Hash != in2.Hash || !got.Valid() {
		t.Fatalf("after scan: %+v", got)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("leftovers in packs dir: %v", entries)
	}
	if ok, err := s.Delete("lumberjack"); !ok || err != nil {
		t.Fatalf("delete: %v %v", ok, err)
	}
	if ok, _ := s.Delete("lumberjack"); ok {
		t.Fatal("second delete reported ok")
	}
	if _, err := os.Stat(filepath.Join(dir, "lumberjack")); !os.IsNotExist(err) {
		t.Fatal("folder still there")
	}
}

func TestScanListsBrokenFolders(t *testing.T) {
	dir := t.TempDir()
	write := func(folder string, files map[string][]byte) {
		os.MkdirAll(filepath.Join(dir, folder), 0o755)
		for n, b := range files {
			os.WriteFile(filepath.Join(dir, folder, n), b, 0o644)
		}
	}
	write("lumberjack", goodFiles(t, nil))
	write("wrong-name", goodFiles(t, nil))
	write("broken", map[string][]byte{"pack.json": []byte("{")})
	write(".upload-123", map[string][]byte{"x": nil})
	os.MkdirAll(filepath.Join(dir, "nested", "sub"), 0o755)
	os.Symlink("/etc/passwd", filepath.Join(dir, "lumberjack-link"))

	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	list := s.List()
	got := map[string]string{}
	for _, in := range list {
		got[in.ID] = in.Error
	}
	if got["lumberjack"] != "" {
		t.Errorf("good pack: %q", got["lumberjack"])
	}
	for id, sub := range map[string]string{"wrong-name": "must match", "broken": "not valid JSON", "nested": "subfolder", "lumberjack-link": "not a plain folder"} {
		if !strings.Contains(got[id], sub) {
			t.Errorf("%s: error %q, want %q", id, got[id], sub)
		}
	}
	if _, ok := got[".upload-123"]; ok {
		t.Error("temp dir listed")
	}
	if _, err := os.Stat(filepath.Join(dir, ".upload-123")); !os.IsNotExist(err) {
		t.Error("temp dir not cleaned")
	}
	if v := s.Valid(); len(v) != 1 || v[0].ID != "lumberjack" {
		t.Errorf("valid = %+v", v)
	}
	// Broken folders can be deleted too.
	if ok, err := s.Delete("broken"); !ok || err != nil {
		t.Errorf("delete broken: %v %v", ok, err)
	}
}

func TestStoreMaxPacks(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < MaxPacks; i++ {
		os.MkdirAll(filepath.Join(dir, "p"+string(rune('a'+i%26))+string(rune('a'+i/26))), 0o755)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Install(zipFiles(t, "", goodFiles(t, nil)), false)
	wantErr(t, err, "delete one first")
}

func TestStoreOpenLimit(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"pa", "pb"} {
		os.MkdirAll(filepath.Join(dir, n), 0o755)
	}
	s, err := OpenLimit(dir, 2)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Install(zipFiles(t, "", goodFiles(t, nil)), false)
	wantErr(t, err, "2 packs are installed")
	s, err = OpenLimit(dir, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Install(zipFiles(t, "", goodFiles(t, nil)), false); err != nil {
		t.Fatal(err)
	}
}

// linesManifest is a scene pack with its own lines (scene.lines) for the up direction.
func linesManifest() map[string]any {
	tile := func(x, w, h int) map[string]any {
		return map[string]any{"sheet": "props.png", "at": []int{x, 0}, "cell": []int{w, h}, "origin": []int{w / 2, 0}}
	}
	return map[string]any{
		"format": 1, "id": "trees", "name": "Trees",
		"directions": []string{"up"},
		"scene": map[string]any{
			"lines": map[string]any{
				"after_merge": "fill", "step": 10, "weather": "snow",
				"tiles": map[string]any{
					"up": map[string]any{
						"straight": tile(0, 8, 12), "riser": tile(8, 12, 8), "fork": tile(20, 8, 8),
						"end": tile(0, 9, 9), "end.working": map[string]any{"sheet": "props.png", "at": []int{0, 16}, "cell": []int{8, 8}, "frames": 4, "fps": 6},
						"fill": tile(0, 16, 16),
					},
				},
				"props": map[string]any{"station": map[string]any{"sheet": "props.png", "at": []int{0, 0}, "cell": []int{32, 16}, "origin": []int{16, 15}, "door": []int{0, 0}}},
			},
		},
	}
}

func linesFiles(t *testing.T, mod func(m map[string]any)) map[string][]byte {
	t.Helper()
	m := linesManifest()
	if mod != nil {
		mod(m)
	}
	j, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return map[string][]byte{"pack.json": j, "props.png": pngBytes(t, 32, 32)}
}

func TestCheckLines(t *testing.T) {
	m, err := Check(linesFiles(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(m.Scene, ",") != "lines" || strings.Join(m.Directions, ",") != "up" {
		t.Fatalf("scene %v directions %v", m.Scene, m.Directions)
	}
	// The ref the TV gets carries the directions; a pack without any has none (right only).
	in := infoFor(m, linesFiles(t, nil))
	if ref := in.Ref(); strings.Join(ref.Directions, ",") != "up" {
		t.Fatalf("ref directions %v", ref.Directions)
	}
	g, err := Check(goodFiles(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if g.Directions != nil || infoFor(g, goodFiles(t, nil)).Ref().Directions != nil {
		t.Fatalf("a pack without directions got %v", g.Directions)
	}
	// Lines and the usual props together, any number of directions, no directions at all (right).
	for name, mod := range map[string]func(m map[string]any){
		"with rail props": func(m map[string]any) {
			m["scene"].(map[string]any)["rail"] = map[string]any{"station": map[string]any{"sheet": "props.png", "at": []int{0, 0}, "cell": []int{32, 32}}}
		},
		"four directions": func(m map[string]any) { m["directions"] = []string{"up", "right", "down", "left"} },
		"no directions, right tiles": func(m map[string]any) {
			delete(m, "directions")
			L := m["scene"].(map[string]any)["lines"].(map[string]any)
			L["tiles"] = map[string]any{"right": L["tiles"].(map[string]any)["up"]}
		},
		"keep, no fill tile": func(m map[string]any) {
			L := m["scene"].(map[string]any)["lines"].(map[string]any)
			L["after_merge"] = "keep"
			delete(L["tiles"].(map[string]any)["up"].(map[string]any), "fill")
		},
		"lamp moved": func(m map[string]any) {
			m["scene"].(map[string]any)["lines"].(map[string]any)["lamp"] = map[string]any{"along": -20, "across": 6}
		},
		"lamp moved along only": func(m map[string]any) {
			m["scene"].(map[string]any)["lines"].(map[string]any)["lamp"] = map[string]any{"along": 64}
		},
		"slant and line variants": func(m map[string]any) {
			lines := m["scene"].(map[string]any)["lines"].(map[string]any)
			lines["slant"] = true
			up := lines["tiles"].(map[string]any)["up"].(map[string]any)
			up["straight.trunk"] = up["straight"]
			up["fork.develop"] = up["fork"]
		},
		"merging tiles and a sweep": func(m map[string]any) {
			lines := m["scene"].(map[string]any)["lines"].(map[string]any)
			up := lines["tiles"].(map[string]any)["up"].(map[string]any)
			up["straight.merging"] = map[string]any{"sheet": "props.png", "at": []int{0, 16}, "cell": []int{8, 8}, "frames": 4, "fps": 10}
			up["joint.merging"] = up["fork"]
			lines["merge"] = map[string]any{"sweep": 100}
		},
		"merging tiles, no merge options": func(m map[string]any) {
			up := m["scene"].(map[string]any)["lines"].(map[string]any)["tiles"].(map[string]any)["up"].(map[string]any)
			up["end.merging"] = up["end"]
		},
		"sweep 0": func(m map[string]any) {
			lines := m["scene"].(map[string]any)["lines"].(map[string]any)
			lines["tiles"].(map[string]any)["up"].(map[string]any)["straight.merging"] = map[string]any{"sheet": "props.png", "at": []int{0, 0}, "cell": []int{8, 12}}
			lines["merge"] = map[string]any{"sweep": 0}
		},
		"sweep 1000": func(m map[string]any) {
			lines := m["scene"].(map[string]any)["lines"].(map[string]any)
			lines["tiles"].(map[string]any)["up"].(map[string]any)["fork.merging"] = map[string]any{"sheet": "props.png", "at": []int{0, 0}, "cell": []int{8, 12}}
			lines["merge"] = map[string]any{"sweep": 1000}
		},
		"right only, without lines": func(m map[string]any) {
			m["directions"] = []string{"right"}
			m["scene"] = map[string]any{"pipes": map[string]any{"weather": "snow"}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Check(linesFiles(t, mod)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCheckLinesRejects(t *testing.T) {
	lines := func(m map[string]any) map[string]any { return m["scene"].(map[string]any)["lines"].(map[string]any) }
	up := func(m map[string]any) map[string]any {
		return lines(m)["tiles"].(map[string]any)["up"].(map[string]any)
	}
	cases := []struct {
		name string
		mod  func(m map[string]any)
		want string
	}{
		{"directions not a list", func(m map[string]any) { m["directions"] = "up" }, "directions: must be a list"},
		{"directions empty", func(m map[string]any) { m["directions"] = []string{} }, "directions: must be a list"},
		{"unknown direction", func(m map[string]any) { m["directions"] = []string{"sideways"} }, `directions: unknown direction "sideways"`},
		{"direction twice", func(m map[string]any) { m["directions"] = []string{"up", "up"} }, `directions: "up" is listed twice`},
		{"turning without lines", func(m map[string]any) {
			m["scene"] = map[string]any{"rail": map[string]any{"weather": "snow"}}
		}, `directions: "up" needs the pack's own lines`},
		{"unknown lines key", func(m map[string]any) { lines(m)["speed"] = 2 }, `scene.lines: unknown key "speed"`},
		{"no tiles", func(m map[string]any) { delete(lines(m), "tiles") }, "scene.lines.tiles: missing"},
		{"empty tiles", func(m map[string]any) { lines(m)["tiles"] = map[string]any{} }, "at least one direction"},
		{"unknown tile direction", func(m map[string]any) { lines(m)["tiles"].(map[string]any)["north"] = up(m) }, `scene.lines.tiles: unknown direction "north"`},
		{"tiles for an undeclared direction", func(m map[string]any) { lines(m)["tiles"].(map[string]any)["left"] = up(m) }, "scene.lines.tiles.left: the pack's directions (up) don't include left"},
		{"tiles without directions are right", func(m map[string]any) { delete(m, "directions") }, "scene.lines.tiles.up: the pack's directions (right) don't include up"},
		{"no straight", func(m map[string]any) { delete(up(m), "straight") }, "scene.lines.tiles.up.straight: missing"},
		{"unknown tile", func(m map[string]any) { up(m)["crossing"] = up(m)["fork"] }, `scene.lines.tiles.up: unknown tile "crossing"`},
		{"unknown variant", func(m map[string]any) { up(m)["end.sleepy"] = up(m)["fork"] }, `scene.lines.tiles.up: unknown tile "end.sleepy"`},
		{"tile outside sheet", func(m map[string]any) { up(m)["fork"].(map[string]any)["at"] = []int{30, 0} }, "scene.lines.tiles.up.fork: frame 1 runs past the right edge of props.png"},
		{"after merge", func(m map[string]any) { lines(m)["after_merge"] = "vanish" }, "scene.lines.after_merge: must be one of keep, fade, fill"},
		{"fill without a fill tile", func(m map[string]any) { delete(up(m), "fill") }, `"fill" needs a fill tile`},
		{"step", func(m map[string]any) { lines(m)["step"] = 40 }, "scene.lines.step: must be 6 to 32"},
		{"step fractional", func(m map[string]any) { lines(m)["step"] = 10.5 }, "scene.lines.step: must be a whole number"},
		{"weather", func(m map[string]any) { lines(m)["weather"] = "rain" }, "scene.lines.weather: must be one of snow"},
		{"lamp not an object", func(m map[string]any) { lines(m)["lamp"] = 12 }, "scene.lines.lamp: must be an object"},
		{"lamp unknown key", func(m map[string]any) { lines(m)["lamp"] = map[string]any{"up": 3} }, `scene.lines.lamp: unknown key "up"`},
		{"lamp too far", func(m map[string]any) { lines(m)["lamp"] = map[string]any{"along": -65} }, "scene.lines.lamp.along: must be -64 to 64 pixels"},
		{"lamp fractional", func(m map[string]any) { lines(m)["lamp"] = map[string]any{"across": 2.5} }, "scene.lines.lamp.across: must be a whole number"},
		{"slant not a bool", func(m map[string]any) { lines(m)["slant"] = "yes" }, "scene.lines.slant: must be true or false"},
		{"unknown line variant", func(m map[string]any) { up(m)["straight.release"] = up(m)["straight"] }, `straight.release`},
		{"merge without merging tiles", func(m map[string]any) { lines(m)["merge"] = map[string]any{"sweep": 80} }, `scene.lines.merge: there is nothing to play; add ".merging" tiles`},
		{"merge not an object", func(m map[string]any) { up(m)["straight.merging"] = up(m)["fork"]; lines(m)["merge"] = 80 }, "scene.lines.merge: must be an object"},
		{"merge unknown key", func(m map[string]any) {
			up(m)["straight.merging"] = up(m)["fork"]
			lines(m)["merge"] = map[string]any{"speed": 3}
		}, `scene.lines.merge: unknown key "speed"`},
		{"sweep too slow", func(m map[string]any) {
			up(m)["straight.merging"] = up(m)["fork"]
			lines(m)["merge"] = map[string]any{"sweep": 1001}
		}, "scene.lines.merge.sweep: must be 0 to 1000 ms"},
		{"sweep negative", func(m map[string]any) {
			up(m)["straight.merging"] = up(m)["fork"]
			lines(m)["merge"] = map[string]any{"sweep": -5}
		}, "scene.lines.merge.sweep: must be 0 to 1000 ms"},
		{"sweep fractional", func(m map[string]any) {
			up(m)["straight.merging"] = up(m)["fork"]
			lines(m)["merge"] = map[string]any{"sweep": 12.5}
		}, "scene.lines.merge.sweep: must be a whole number"},
		{"merging tile outside sheet", func(m map[string]any) {
			up(m)["straight.merging"] = map[string]any{"sheet": "props.png", "at": []int{0, 16}, "cell": []int{8, 8}, "frames": 5}
		}, "scene.lines.tiles.up.straight.merging: frame 5 runs past the right edge"},
		{"unknown prop", func(m map[string]any) { lines(m)["props"].(map[string]any)["tree"] = up(m)["fork"] }, `scene.lines.props: unknown prop "tree"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Check(linesFiles(t, c.mod))
			wantErr(t, err, c.want)
		})
	}
}

// The example packs in the repo pass the server's checks.
func TestExamplePacksValid(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "..", "examples", "packs", "*"))
	if err != nil || len(dirs) == 0 {
		t.Fatalf("no example packs: %v", err)
	}
	for _, d := range dirs {
		files, err := readDir(d)
		if err != nil {
			t.Fatalf("%s: %v", d, err)
		}
		m, err := Check(files)
		if err != nil {
			t.Fatalf("%s: %v", d, err)
		}
		if m.ID != filepath.Base(d) {
			t.Errorf("%s: id %q is not the folder's name", d, m.ID)
		}
	}
}

// detailFiles: the lines pack with extra PNGs (name -> size) for detail levels.
func detailFiles(t *testing.T, mod func(m map[string]any), extra map[string][2]int) map[string][]byte {
	t.Helper()
	f := linesFiles(t, mod)
	for n, sz := range extra {
		f[n] = pngBytes(t, sz[0], sz[1])
	}
	return f
}

func TestCheckDetailLevels(t *testing.T) {
	lines := func(m map[string]any) map[string]any { return m["scene"].(map[string]any)["lines"].(map[string]any) }
	ok := []struct {
		name  string
		mod   func(m map[string]any)
		extra map[string][2]int
	}{
		{"2x", func(m map[string]any) {
			lines(m)["detail"] = map[string]any{"2": map[string]any{"props.png": "props-2x.png"}}
		}, map[string][2]int{"props-2x.png": {64, 64}}},
		{"2x, 3x and 4x", func(m map[string]any) {
			lines(m)["detail"] = map[string]any{
				"2": map[string]any{"props.png": "p2.png"}, "3": map[string]any{"props.png": "p3.png"}, "4": map[string]any{"props.png": "p4.png"},
			}
		}, map[string][2]int{"p2.png": {64, 64}, "p3.png": {96, 96}, "p4.png": {128, 128}}},
		{"a level for some sheets only", func(m map[string]any) {
			up := lines(m)["tiles"].(map[string]any)["up"].(map[string]any)
			up["straight"] = map[string]any{"sheet": "other.png", "at": []int{0, 0}, "cell": []int{8, 12}}
			lines(m)["detail"] = map[string]any{"2": map[string]any{"other.png": "other-2x.png"}}
		}, map[string][2]int{"other.png": {8, 12}, "other-2x.png": {16, 24}}},
	}
	for _, c := range ok {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Check(detailFiles(t, c.mod, c.extra)); err != nil {
				t.Fatal(err)
			}
		})
	}
	two := map[string][2]int{"props-2x.png": {64, 64}}
	bad := []struct {
		name  string
		mod   func(m map[string]any)
		extra map[string][2]int
		want  string
	}{
		{"not an object", func(m map[string]any) { lines(m)["detail"] = 2 }, nil, "scene.lines.detail: must be an object"},
		{"empty", func(m map[string]any) { lines(m)["detail"] = map[string]any{} }, nil, "scene.lines.detail: add a level"},
		{"level 1", func(m map[string]any) {
			lines(m)["detail"] = map[string]any{"1": map[string]any{"props.png": "props-2x.png"}}
		}, two, `scene.lines.detail: unknown level "1" (allowed: 2, 3, 4)`},
		{"level 8", func(m map[string]any) {
			lines(m)["detail"] = map[string]any{"8": map[string]any{"props.png": "props-2x.png"}}
		}, two, `unknown level "8"`},
		{"level not a map", func(m map[string]any) { lines(m)["detail"] = map[string]any{"2": "props-2x.png"} }, two, "scene.lines.detail.2: must be an object of sheet names"},
		{"level empty", func(m map[string]any) { lines(m)["detail"] = map[string]any{"2": map[string]any{}} }, two, "scene.lines.detail.2: list at least one sheet"},
		{"unknown base sheet", func(m map[string]any) {
			lines(m)["detail"] = map[string]any{"2": map[string]any{"nope.png": "props-2x.png"}}
		}, two, `scene.lines.detail.2: "nope.png" is not a PNG in the pack`},
		{"base sheet not used by the lines", func(m map[string]any) {
			lines(m)["detail"] = map[string]any{"2": map[string]any{"spare.png": "props-2x.png"}}
		}, map[string][2]int{"spare.png": {32, 32}, "props-2x.png": {64, 64}}, "scene.lines.detail.2: spare.png is not used by the lines' tiles or props"},
		{"missing level sheet", func(m map[string]any) {
			lines(m)["detail"] = map[string]any{"2": map[string]any{"props.png": "props-2x.png"}}
		}, nil, `scene.lines.detail.2.props.png: "props-2x.png" is not a PNG in the pack`},
		{"level sheet not a string", func(m map[string]any) { lines(m)["detail"] = map[string]any{"2": map[string]any{"props.png": 2}} }, two, "scene.lines.detail.2.props.png: must be a string"},
		{"wrong size", func(m map[string]any) {
			lines(m)["detail"] = map[string]any{"2": map[string]any{"props.png": "props-2x.png"}}
		},
			map[string][2]int{"props-2x.png": {64, 63}}, "scene.lines.detail.2.props.png: props-2x.png is 64×63; at level 2 it must be 64×64 (2 times props.png's 32×32)"},
		{"3x size for 2x", func(m map[string]any) {
			lines(m)["detail"] = map[string]any{"2": map[string]any{"props.png": "props-2x.png"}}
		},
			map[string][2]int{"props-2x.png": {96, 96}}, "at level 2 it must be 64×64"},
		{"a level sheet that is also a base sheet", func(m map[string]any) {
			lines(m)["detail"] = map[string]any{"2": map[string]any{"props.png": "props.png"}}
		}, nil, "props.png is one of the lines' own sheets"},
		{"one level sheet twice", func(m map[string]any) {
			lines(m)["detail"] = map[string]any{"2": map[string]any{"props.png": "p.png"}, "3": map[string]any{"props.png": "p.png"}}
		}, map[string][2]int{"p.png": {64, 64}}, "scene.lines.detail.3.props.png: p.png is already listed for scene.lines.detail.2.props.png"},
	}
	for _, c := range bad {
		t.Run(c.name, func(t *testing.T) {
			_, err := Check(detailFiles(t, c.mod, c.extra))
			wantErr(t, err, c.want)
		})
	}
}
