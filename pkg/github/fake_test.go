package github

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	keyOnce sync.Once
	testKey *rsa.PrivateKey
)

func rsaKey(t testing.TB) *rsa.PrivateKey {
	keyOnce.Do(func() {
		k, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		testKey = k
	})
	return testKey
}

func pkcs1PEM(k *rsa.PrivateKey) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})
}

// testNow is the fixtures' "now".
var testNow = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func sha40(p string) string { return p + strings.Repeat("0", 40-len(p)) }

const testToken = "ghs_testinstallationtoken"

// fakeGitHub serves recorded-style fixtures from testdata/widgets, checks
// auth like GitHub does (App JWT for /app and /installation, installation
// token for the rest) and answers If-None-Match with 304.
type fakeGitHub struct {
	t   testing.TB
	srv *httptest.Server
	pub *rsa.PublicKey

	mu         sync.Mutex
	routes     map[string]string // route key -> fixture file (relative to testdata)
	hits       map[string]int
	notMod     int
	tokenPosts int
	fail401    int // reject this many installation-token requests with 401
	unknown    []string
	extra      func(w http.ResponseWriter, r *http.Request) bool
}

func routeKey(r *http.Request) string {
	k := r.Method + " " + r.URL.Path
	q := r.URL.Query()
	if v := q.Get("sha"); v != "" {
		k += "?sha=" + v
	}
	if v := q.Get("state"); v != "" {
		k += "?state=" + v
	}
	return k
}

func widgetsRoutes() map[string]string {
	p := "/repos/acme/widgets"
	return map[string]string{
		"GET " + p + "/installation":                 "widgets/installation.json",
		"POST /app/installations/4242/access_tokens": "widgets/access_token.json",
		"GET " + p:                                                  "widgets/repo.json",
		"GET " + p + "/commits?sha=main":                            "widgets/commits_main.json",
		"GET " + p + "/branches":                                    "widgets/branches.json",
		"GET " + p + "/pulls?state=open":                            "widgets/pulls_open.json",
		"GET " + p + "/pulls?state=closed":                          "widgets/pulls_closed.json",
		"GET " + p + "/pulls/11/commits":                            "widgets/pull_11_commits.json",
		"GET " + p + "/pulls/12/commits":                            "widgets/pull_12_commits.json",
		"GET " + p + "/pulls/13/commits":                            "widgets/pull_13_commits.json",
		"GET " + p + "/pulls/14/reviews":                            "widgets/pull_14_reviews.json",
		"GET " + p + "/pulls/14":                                    "widgets/pull_14.json",
		"GET " + p + "/commits?sha=" + sha40("d000002"):             "widgets/commit_d000002.json",
		"GET " + p + "/commits?sha=" + sha40("e000001"):             "widgets/commit_e000001.json",
		"GET " + p + "/commits?sha=" + sha40("a140002"):             "widgets/commit_a140002.json",
		"GET " + p + "/commits?sha=" + sha40("57a1e01"):             "widgets/commit_57a1e01.json",
		gqlCompareKey("acme", "widgets", "main", "d000002"):         "widgets/gql_compare_main_develop.json",
		gqlCompareKey("acme", "widgets", "main", "a140002"):         "widgets/gql_compare_main_pay.json",
		gqlCompareKey("acme", "widgets", "main", "e000001"):         "widgets/gql_compare_main_devthing.json",
		gqlCompareKey("acme", "widgets", "develop", "e000001"):      "widgets/gql_compare_develop_devthing.json",
		"GET " + p + "/commits/" + sha40("c000007") + "/check-runs": "widgets/checks_c000007.json",
		"GET " + p + "/commits/" + sha40("d000002") + "/check-runs": "widgets/checks_d000002.json",
		"GET " + p + "/commits/" + sha40("a140002") + "/check-runs": "widgets/checks_a140002.json",
		"GET " + p + "/commits/" + sha40("e000001") + "/check-runs": "widgets/checks_empty.json",
		"GET " + p + "/commits/" + sha40("c000007") + "/status":     "widgets/status_empty_c000007.json",
		"GET " + p + "/commits/" + sha40("d000002") + "/status":     "widgets/status_empty_c000007.json",
		"GET " + p + "/commits/" + sha40("a140002") + "/status":     "widgets/status_a140002.json",
		"GET " + p + "/commits/" + sha40("e000001") + "/status":     "widgets/status_empty_c000007.json",
		"GET " + p + "/tags":                                        "widgets/tags.json",
		"GET " + p + "/releases":                                    "widgets/releases.json",
	}
}

// gqlCompareKey is the fake's route key for compareQuery: the branch
// compared against and the head commit (short form, padded).
func gqlCompareKey(owner, name, base, head string) string {
	return "POST /graphql compare " + owner + "/" + name + " refs/heads/" + base + "..." + sha40(head)
}

// graphqlKey reads a GraphQL request body into a route key. Only
// compareQuery is known; anything else gets a key no route has.
func graphqlKey(body []byte) string {
	var req struct {
		Query     string
		Variables struct{ Owner, Name, Base, Head string }
	}
	if json.Unmarshal(body, &req) != nil || req.Query != compareQuery {
		return "POST /graphql ?"
	}
	v := req.Variables
	return "POST /graphql compare " + v.Owner + "/" + v.Name + " " + v.Base + "..." + v.Head
}

func newFake(t testing.TB) *fakeGitHub {
	f := &fakeGitHub{t: t, pub: &rsaKey(t).PublicKey, routes: widgetsRoutes(), hits: map[string]int{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGitHub) setRoute(key, file string) {
	f.mu.Lock()
	f.routes[key] = file
	f.mu.Unlock()
}

func (f *fakeGitHub) hit(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[key]
}

func (f *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	key := routeKey(r)
	gql := r.URL.Path == "/graphql"
	if gql {
		b, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(b)) // for extra
		key = graphqlKey(b)
	}
	f.mu.Lock()
	f.hits[key]++
	extra := f.extra
	f.mu.Unlock()

	w.Header().Set("X-RateLimit-Limit", "5000")
	w.Header().Set("X-RateLimit-Remaining", "4990")
	w.Header().Set("X-RateLimit-Reset", fmt.Sprint(testNow.Add(time.Hour).Unix()))

	auth := r.Header.Get("Authorization")
	appAuth := strings.HasPrefix(r.URL.Path, "/app/") || strings.HasSuffix(r.URL.Path, "/installation")
	if appAuth {
		if err := verifyJWT(f.pub, strings.TrimPrefix(auth, "Bearer ")); err != nil || !strings.HasPrefix(auth, "Bearer ") {
			http.Error(w, `{"message":"A JSON web token could not be decoded"}`, http.StatusUnauthorized)
			return
		}
	} else if auth != "token "+testToken {
		http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
		return
	} else {
		f.mu.Lock()
		reject := f.fail401 > 0
		if reject {
			f.fail401--
		}
		f.mu.Unlock()
		if reject {
			http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
			return
		}
	}
	if extra != nil && extra(w, r) {
		return
	}
	f.mu.Lock()
	file, ok := f.routes[key]
	if !ok {
		f.unknown = append(f.unknown, key)
	}
	if r.Method == http.MethodPost && !gql {
		f.tokenPosts++
	}
	f.mu.Unlock()
	if !ok {
		http.Error(w, `{"message":"Not Found"}`, http.StatusNotFound)
		return
	}
	body, etag, err := fixture(file)
	if err != nil {
		f.t.Errorf("fixture: %v", err)
		http.Error(w, "fixture", 500)
		return
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method == http.MethodGet && r.Header.Get("If-None-Match") == etag {
		f.mu.Lock()
		f.notMod++
		f.mu.Unlock()
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if r.Method == http.MethodPost && !gql {
		w.WriteHeader(http.StatusCreated)
	}
	w.Write(body)
}

var fixtures sync.Map // file -> fixtureBody

type fixtureBody struct {
	body []byte
	etag string
}

// fixture reads a testdata file and its ETag once.
func fixture(file string) ([]byte, string, error) {
	if v, ok := fixtures.Load(file); ok {
		fb := v.(fixtureBody)
		return fb.body, fb.etag, nil
	}
	body, err := os.ReadFile(filepath.Join("testdata", file))
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(body)
	fb := fixtureBody{body, `"` + hex.EncodeToString(sum[:8]) + `"`}
	fixtures.Store(file, fb)
	return fb.body, fb.etag, nil
}

func (f *fakeGitHub) unknownRoutes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.unknown...)
}

// verifyJWT checks an RS256 JWT's signature and its iat/exp/iss claims.
func verifyJWT(pub *rsa.PublicKey, tok string) error {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return fmt.Errorf("want 3 parts, got %d", len(parts))
	}
	enc := base64.RawURLEncoding
	hdr, err := enc.DecodeString(parts[0])
	if err != nil {
		return err
	}
	var h struct{ Alg, Typ string }
	if err := json.Unmarshal(hdr, &h); err != nil || h.Alg != "RS256" {
		return fmt.Errorf("bad header %s", hdr)
	}
	sig, err := enc.DecodeString(parts[2])
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig); err != nil {
		return err
	}
	cl, err := enc.DecodeString(parts[1])
	if err != nil {
		return err
	}
	var c struct {
		IAT, EXP int64
		ISS      string
	}
	if err := json.Unmarshal(cl, &c); err != nil {
		return err
	}
	if c.ISS != "77" || c.EXP-c.IAT != 600 {
		return fmt.Errorf("bad claims %s", cl)
	}
	return nil
}

// newTestSource builds a Source against the fake, following acme/widgets.
func newTestSource(t testing.TB, f *fakeGitHub, clk *clock) *Source {
	return newTestSourceWith(t, f, clk, nil)
}

// newTestSourceWith is newTestSource with a hook to change the Config.
func newTestSourceWith(t testing.TB, f *fakeGitHub, clk *clock, mod func(*Config)) *Source {
	cfg := Config{
		AppID: 77, PrivateKeyPEM: pkcs1PEM(rsaKey(t)), WebhookSecret: "s3cret",
		APIBase: f.srv.URL, HTTPClient: f.srv.Client(), ResyncEvery: time.Hour,
	}
	if mod != nil {
		mod(&cfg)
	}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s.now = clk.Now
	s.rand = func() float64 { return 0 } // no start delay; deterministic polls
	s.debounce = 20 * time.Millisecond
	s.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	s.c.log = s.log
	return s
}

func signBody(secret string, body []byte) string {
	m := hmacSHA256(secret, body)
	return "sha256=" + hex.EncodeToString(m)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (f *fakeGitHub) totalHits() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, v := range f.hits {
		n += v
	}
	return n
}
