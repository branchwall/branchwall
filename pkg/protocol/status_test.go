package protocol

import (
	"testing"
	"time"
)

func TestNoticeLink(t *testing.T) {
	for link, ok := range map[string]bool{
		"":                                 true,
		"https://status.example.com/x?y=1": true,
		"http://intranet/status":           true,
		"/settings/#status":                true,
		"/status/../help":                  true,
		"/\\evil.example":                  false, // browsers treat \ as /
		"/\\/evil.example":                 false,
		"\\\\evil.example":                 false,
		"//evil.example":                   false,
		"/ok\\path":                        false,
		"https://status.example.com@evil.example/": false,
		"https://user:pw@status.example.com/":      false,
		"javascript:alert(1)":                      false,
		"https:///nohost":                          false,
		"/tab\there":                               false,
		"/nul\x00":                                 false,
		"status":                                   false,
	} {
		n := Notice{ID: "n", Severity: NoticeInfo, Text: "hi", Link: link, Start: time.Unix(1, 0)}
		if err := n.Validate(); (err == nil) != ok {
			t.Errorf("link %q: err %v, want ok=%v", link, err, ok)
		}
	}
}

func TestStripInvisible(t *testing.T) {
	for in, want := range map[string]string{
		"main":                      "main",
		"Zoë 🚧":                     "Zoë 🚧",
		"fix\u202egnp.exe":          "fixgnp.exe",
		"\u2066admin\u2069":         "admin",
		"a\u200bb\u200cc\u200dd":    "abcd",
		"\u200e\u200f\u061c\ufeffx": "x",
		"word\u2060joiner":          "wordjoiner",
		"\u202a\u202b\u202c\u202d":  "",
	} {
		if got := StripInvisible(in); got != want {
			t.Errorf("StripInvisible(%q) = %q, want %q", in, got, want)
		}
	}
}
