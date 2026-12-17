package server_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/branchwall/branchwall/pkg/server"
)

// me asks GET /admin/api/me of a server with these options and headers.
func me(t *testing.T, o server.Options, hdr map[string]string) (int, map[string]any) {
	t.Helper()
	o.Store = newMemStore()
	o.Config.AllowedHosts = []string{"example.com"}
	o.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	srv, err := server.New(o)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/admin/api/me", nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	var body map[string]any
	json.Unmarshal(rec.Body.Bytes(), &body)
	return rec.Code, body
}

func linksOf(body map[string]any) []server.SettingsLink {
	raw, _ := json.Marshal(body["links"])
	var out []server.SettingsLink
	json.Unmarshal(raw, &out)
	return out
}

func TestSettingsLinks(t *testing.T) {
	admin := map[string]string{"X-Test-Admin": "yes", "X-Test-Login": "alexd"}
	want := []server.SettingsLink{{Label: "Billing and account", URL: "/account/"}, {Label: "Displays", URL: "/displays/"}}
	calls := 0
	links := func(r *http.Request) []server.SettingsLink {
		calls++
		// It runs after Check: the request is a signed-in one.
		if r.Header.Get("X-Test-Admin") != "yes" {
			t.Error("SettingsLinks called for a request that is not signed in")
		}
		return want
	}

	// With an Identity: its fields and the links side by side.
	code, body := me(t, server.Options{Auth: &ssoAuth{}, SettingsLinks: links}, admin)
	if code != 200 || body["login"] != "alexd" || body["role"] != "owner" || !reflect.DeepEqual(linksOf(body), want) {
		t.Fatalf("me with identity and links: %d %v", code, body)
	}
	// Without an Identity (the password sign-in): the links alone, no empty login.
	code, body = me(t, server.Options{Auth: &headerAuth{}, SettingsLinks: links}, map[string]string{"X-Test-Admin": "yes"})
	if _, has := body["login"]; code != 200 || has || !reflect.DeepEqual(linksOf(body), want) {
		t.Fatalf("me with links only: %d %v", code, body)
	}
	// Signed out: 401, and the embedder's func is not asked.
	calls = 0
	code, body = me(t, server.Options{Auth: &ssoAuth{}, SettingsLinks: links}, nil)
	if code != 401 || body["links"] != nil || calls != 0 {
		t.Fatalf("signed out: %d %v, %d calls", code, body, calls)
	}
	// Per request: the func sees who is asking and may return none.
	perRole := func(r *http.Request) []server.SettingsLink {
		if r.Header.Get("X-Test-Login") == "owner" {
			return want[:1]
		}
		return nil
	}
	_, body = me(t, server.Options{Auth: &ssoAuth{}, SettingsLinks: perRole}, map[string]string{"X-Test-Admin": "yes", "X-Test-Login": "owner"})
	if !reflect.DeepEqual(linksOf(body), want[:1]) {
		t.Fatalf("owner's links: %v", body)
	}
	_, body = me(t, server.Options{Auth: &ssoAuth{}, SettingsLinks: perRole}, admin)
	if _, has := body["links"]; has {
		t.Fatalf("no links: the field is left out: %v", body)
	}
	// No SettingsLinks: me is as before.
	_, body = me(t, server.Options{Auth: &headerAuth{}}, map[string]string{"X-Test-Admin": "yes"})
	if len(body) != 0 {
		t.Fatalf("no links option: %v", body)
	}
}

func TestSettingsLinksDropsUnsafe(t *testing.T) {
	ok := []server.SettingsLink{
		{Label: "Account", URL: "/account/"},
		{Label: "  Displays  ", URL: "/displays/?tab=1#top"},
		{Label: "Status page", URL: "https://status.example.com/"},
		{Label: "Docs", URL: "http://docs.example.com/x"},
	}
	bad := []server.SettingsLink{
		{Label: "", URL: "/account/"},
		{Label: "   ", URL: "/account/"},
		{Label: strings.Repeat("x", 41), URL: "/account/"},
		{Label: "new\nline", URL: "/account/"},
		{Label: "Relative", URL: "account/"},
		{Label: "Empty", URL: ""},
		{Label: "Protocol-relative", URL: "//evil.example/"},
		{Label: "Backslash", URL: "/\\evil.example/"},
		{Label: "Script", URL: "javascript:alert(1)"},
		{Label: "Data", URL: "data:text/html,hi"},
		{Label: "Mail", URL: "mailto:a@example.com"},
		{Label: "No host", URL: "https:///path"},
		{Label: "User info", URL: "https://user:pw@example.com/"},
		{Label: "Space", URL: "/a b"},
		{Label: "Tab", URL: "/a\tb"},
		{Label: "Too long", URL: "/" + strings.Repeat("a", 2048)},
	}
	links := func(*http.Request) []server.SettingsLink {
		return append(append([]server.SettingsLink{}, bad...), ok...)
	}
	_, body := me(t, server.Options{Auth: &headerAuth{}, SettingsLinks: links}, map[string]string{"X-Test-Admin": "yes"})
	got := linksOf(body)
	want := append([]server.SettingsLink{}, ok...)
	want[1].Label = "Displays" // trimmed
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("links kept:\n got %v\nwant %v", got, want)
	}

	// At most six.
	many := func(*http.Request) []server.SettingsLink {
		var out []server.SettingsLink
		for i := 0; i < 10; i++ {
			out = append(out, server.SettingsLink{Label: "Link", URL: "/x/"})
		}
		return out
	}
	_, body = me(t, server.Options{Auth: &headerAuth{}, SettingsLinks: many}, map[string]string{"X-Test-Admin": "yes"})
	if n := len(linksOf(body)); n != 6 {
		t.Fatalf("%d links shown, want 6", n)
	}
}
