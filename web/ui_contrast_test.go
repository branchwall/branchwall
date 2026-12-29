package web

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// stripComments reads a style sheet from FS without its comments.
func stripComments(t *testing.T, name string) string {
	t.Helper()
	data, err := FS.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(string(data), "")
}

// The shared look's colour tokens (ui/branchwall.css) in each scheme.
// lookTokens returns the light block (plain :root, which is also what
// data-theme="light" gets), the dark block in the prefers-color-scheme: dark
// media query (for :root:not([data-theme="light"])), and the
// data-theme="dark" block (a forced Dark, and TV screens).
func lookTokens(t *testing.T) (light, darkMedia, darkAttr map[string]string) {
	t.Helper()
	css := stripComments(t, "ui/branchwall.css")
	block := func(after, open string) map[string]string {
		i := strings.Index(css, after)
		if i < 0 {
			t.Fatalf("branchwall.css: no %q", after)
		}
		j := strings.Index(css[i:], open)
		if j < 0 {
			t.Fatalf("branchwall.css: no %q after %q", open, after)
		}
		body := css[i+j+len(open):]
		body = body[:strings.Index(body, "}")]
		m := map[string]string{}
		for _, d := range strings.Split(body, ";") {
			k, v, ok := strings.Cut(d, ":")
			if k = strings.TrimSpace(k); ok && strings.HasPrefix(k, "--") {
				m[k] = strings.TrimSpace(v)
			}
		}
		return m
	}
	return block(":root {", "{"), block("@media (prefers-color-scheme: dark)", `:root:not([data-theme="light"]) {`), block(`[data-theme="dark"]:not(.top) {`, "{")
}

// TestThemeChoiceWins: the theme switch (ui/theme.js) sets data-theme on
// <html>, and a choice must beat the device. So every rule under
// prefers-color-scheme: dark, here and in the settings page's style sheet,
// must step aside for data-theme="light", or a person who chose Light would
// get parts of the dark scheme. And no rule may set colour tokens for
// data-theme="light" beside the one light block (a second copy could drift).
func TestThemeChoiceWins(t *testing.T) {
	media := regexp.MustCompile(`@media\s*\(prefers-color-scheme:\s*dark\)\s*\{`)
	for _, name := range []string{"ui/branchwall.css", "settings/style.css"} {
		css := stripComments(t, name)
		locs := media.FindAllStringIndex(css, -1)
		if name == "ui/branchwall.css" && len(locs) != 1 {
			t.Errorf("%s: %d prefers-color-scheme: dark blocks, want the one with the dark tokens", name, len(locs))
		}
		for _, loc := range locs {
			// The rules inside the query, up to its closing brace.
			depth, body := 1, css[loc[1]:]
			end := 0
			for end < len(body) && depth > 0 {
				switch body[end] {
				case '{':
					depth++
				case '}':
					depth--
				}
				end++
			}
			body = body[:end-1]
			for _, rule := range regexp.MustCompile(`([^{}]+)\{[^{}]*\}`).FindAllStringSubmatch(body, -1) {
				for _, sel := range strings.Split(rule[1], ",") {
					if sel = strings.TrimSpace(sel); !strings.HasPrefix(sel, `:root:not([data-theme="light"])`) {
						t.Errorf("%s: %q under prefers-color-scheme: dark does not start with :root:not([data-theme=\"light\"]), so it would also apply after choosing Light", name, sel)
					}
				}
			}
		}
		if strings.Contains(css, `[data-theme="light"]`) {
			for _, m := range regexp.MustCompile(`([^{}]*\[data-theme="light"\][^{}]*)\{([^{}]*)\}`).FindAllStringSubmatch(css, -1) {
				if strings.Contains(m[1], ":not(") {
					continue
				}
				if strings.Contains(m[2], "--") {
					t.Errorf("%s: %q sets tokens for data-theme=\"light\"; light has one block, :root", name, strings.TrimSpace(m[1]))
				}
			}
		}
	}
}

func luminance(t *testing.T, hex string) float64 {
	t.Helper()
	if !regexp.MustCompile(`^#[0-9a-fA-F]{6}$`).MatchString(hex) {
		t.Fatalf("not a #rrggbb colour: %q", hex)
	}
	var c [3]float64
	for i := range c {
		n, _ := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		v := float64(n) / 255
		if v <= 0.03928 {
			c[i] = v / 12.92
		} else {
			c[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return 0.2126*c[0] + 0.7152*c[1] + 0.0722*c[2]
}

func contrast(t *testing.T, a, b string) float64 {
	la, lb := luminance(t, a), luminance(t, b)
	return (math.Max(la, lb) + 0.05) / (math.Min(la, lb) + 0.05)
}

// TestSharedLookContrast: every text colour meets WCAG AA (4.5:1) on each
// surface the shared look and the settings page put it on, in both schemes;
// field borders, the focus ring and the switch knob meet 3:1 (non-text). The
// two copies of the dark tokens must not drift apart.
func TestSharedLookContrast(t *testing.T) {
	light, dark, darkAttr := lookTokens(t)
	if len(light) < 30 {
		t.Fatalf("light tokens: found only %d", len(light))
	}
	for k, v := range dark {
		if darkAttr[k] != v {
			t.Errorf("dark tokens differ: %s is %q in the media query, %q under data-theme=\"dark\"", k, v, darkAttr[k])
		}
	}
	for k := range darkAttr {
		if _, ok := dark[k]; !ok {
			t.Errorf("dark tokens differ: %s only under data-theme=\"dark\"", k)
		}
	}
	for k := range light {
		if _, ok := dark[k]; !ok {
			t.Errorf("%s is set in light but not in dark", k)
		}
	}
	for k := range dark {
		if _, ok := light[k]; !ok {
			t.Errorf("%s is set in dark but not in light", k)
		}
	}

	pages := []string{"--bg", "--panel", "--panel-2"}
	with := func(base []string, more ...string) []string { return append(append([]string{}, base...), more...) }
	checks := []struct {
		fg  string
		on  []string
		min float64
	}{
		// Text (the theme switch: --muted on --head, --text on --panel and --bg-2).
		{"--text", with(pages, "--head", "--field", "--bg-2", "--warn-bg", "--accent-bg", "--ok-tint", "--bad-tint"), 4.5},
		{"--muted", with(pages, "--head", "--field", "--bg-2", "--warn-bg", "--accent-bg"), 4.5},
		{"--dim", with(pages, "--head", "--field", "--accent-bg"), 4.5},
		{"--placeholder", []string{"--field"}, 4.5},
		{"--link", with(pages, "--warn-bg"), 4.5},
		{"--accent-text", with(pages, "--head", "--warn-bg"), 4.5},
		{"--warn-text", with(pages, "--warn-bg"), 4.5},
		{"--info", pages, 4.5},
		{"--ok", with(pages, "--ok-tint"), 4.5},
		{"--bad", with(pages, "--bad-tint"), 4.5},
		// Buttons: the text on each.
		{"--accent-ink", []string{"--accent", "--accent-hover"}, 4.5},
		{"#ffffff", []string{"--ok-bg", "--bad-bg", "--bad-hover"}, 4.5},
		// Non-text: control edges, the focus ring, the switch knob.
		{"--field-line", with(pages, "--field"), 3},
		{"--focus", with(pages, "--head", "--field", "--bg-2"), 3}, // and the theme switch on hover
		{"--line-3", []string{"--panel-2"}, 3},
		{"--accent-line", []string{"--head", "--panel"}, 3}, // the mark beside the sidebar's current link
	}
	for _, scheme := range []struct {
		name string
		tok  map[string]string
	}{{"light", light}, {"dark", dark}} {
		val := func(k string) string {
			if strings.HasPrefix(k, "#") {
				return k
			}
			v, ok := scheme.tok[k]
			if !ok {
				t.Fatalf("%s: no %s", scheme.name, k)
			}
			return v
		}
		for _, c := range checks {
			for _, bg := range c.on {
				if r := contrast(t, val(c.fg), val(bg)); r < c.min {
					t.Errorf("%s: %s (%s) on %s (%s) is %.2f:1, want %.1f:1", scheme.name, c.fg, val(c.fg), bg, val(bg), r, c.min)
				} else if testing.Verbose() {
					t.Logf("%s: %s on %s %.2f:1", scheme.name, c.fg, bg, r)
				}
			}
		}
	}
}
