package protocol

import (
	"strings"
	"testing"
	"time"
)

func TestNormalizeName(t *testing.T) {
	cases := []struct {
		in, want string
		ok       bool
	}{
		{"Bret", "Bret", true},
		{"  Bret  ", "Bret", true},
		{"Mary  Jo", "Mary Jo", true},
		{"O'Neil", "O'Neil", true},
		{"r2-d2_v1.0", "r2-d2_v1.0", true},
		{"Zoë", "Zoë", true},
		{"山田", "山田", true},
		{"٣", "٣", true}, // Arabic-Indic digit
		{strings.Repeat("a", 24), strings.Repeat("a", 24), true},
		{strings.Repeat("é", 24), strings.Repeat("é", 24), true}, // runes, not bytes
		{"a" + strings.Repeat(" ", 30) + "b", "a b", true},       // collapsed before counting
		{"", "", false},
		{"   ", "", false},
		{strings.Repeat("a", 25), "", false},
		{"Bret!", "", false},
		{"a/b", "", false},
		{"<b>", "", false},
		{"tab\there", "", false},
		{"new\nline", "", false},
		{"emoji 🙂", "", false},
		{"[Bret]", "", false},
		{"\xff", "", false},
		{"a​b", "", false}, // zero-width space
	}
	for _, c := range cases {
		got, err := NormalizeName(c.in)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("NormalizeName(%q) = %q, %v; want %q ok=%v", c.in, got, err, c.want, c.ok)
		}
	}
	if !ValidName("Mary Jo") || ValidName("Mary  Jo") || ValidName(" Bret") || ValidName("") {
		t.Error("ValidName must accept only the canonical form")
	}
}

func TestEventNameValidation(t *testing.T) {
	e := Event{Session: strings.Repeat("a", 64), Kind: KindTool, OS: OSLinux, At: time.Now()}
	for name, ok := range map[string]bool{"": true, "Bret": true, "Mary Jo": true, " Bret": false, "a  b": false, "x!": false} {
		e.Name = name
		if (e.Validate() == nil) != ok {
			t.Errorf("name %q: valid=%v, want %v", name, e.Validate() == nil, ok)
		}
	}
}

func TestEventUnpushedValidation(t *testing.T) {
	for _, c := range []struct {
		branch string
		n      int
		ok     bool
	}{{"", 0, true}, {"feat", 0, true}, {"feat", 3, true}, {"feat", MaxUnpushed, true}, {"feat", -1, false}, {"feat", MaxUnpushed + 1, false}, {"", 2, false}} {
		e := Event{Session: strings.Repeat("a", 64), Kind: KindTool, OS: OSLinux, At: time.Now(), Branch: c.branch, Unpushed: c.n}
		if (e.Validate() == nil) != c.ok {
			t.Errorf("branch %q unpushed %d: valid=%v, want %v", c.branch, c.n, e.Validate() == nil, c.ok)
		}
	}
}
