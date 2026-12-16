package server

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// plainWrapper hides the wrapped store's extensions; unwrapping restores them.
type plainWrapper struct{ Store }

type unwrappingWrapper struct{ Store }

func (u unwrappingWrapper) Unwrap() Store { return u.Store }

// touchCounter implements AgentVersionStore itself, so it wins over the
// store it wraps.
type touchCounter struct {
	unwrappingWrapper
	n int
}

func (c *touchCounter) TouchAgent(ctx context.Context, tokenID, person string, a protocol.AgentInfo, now time.Time) error {
	c.n++
	return nil
}

func TestStoreAsFollowsUnwrap(t *testing.T) {
	st, err := openTestStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, ok := StoreAs[JoinCodeStore](plainWrapper{st}); ok {
		t.Fatal("found through a wrapper without Unwrap")
	}
	if js, ok := StoreAs[JoinCodeStore](unwrappingWrapper{unwrappingWrapper{st}}); !ok || js != JoinCodeStore(st) {
		t.Fatal("not found through two Unwraps")
	}
	tc := &touchCounter{unwrappingWrapper: unwrappingWrapper{st}}
	if vs, ok := StoreAs[AgentVersionStore](tc); !ok || vs != AgentVersionStore(tc) {
		t.Fatal("the outer store's own extension should win")
	}
	if _, ok := StoreAs[JoinCodeStore](nil); ok {
		t.Fatal("nil store")
	}
}

func TestJoinCodesThroughWrapper(t *testing.T) {
	f := newFixture(t, nil)
	a := newAdmin(f)
	a.do("POST", "login", `{"password":"hunter2"}`, true)

	f.srv.store = plainWrapper{f.store}
	if code, body := a.do("GET", "status", "", false); code != 200 || !strings.Contains(body, `"join_codes":false`) {
		t.Fatalf("plain wrapper: %d %s", code, body)
	}
	f.srv.store = unwrappingWrapper{f.store}
	if code, body := a.do("GET", "status", "", false); code != 200 || !strings.Contains(body, `"join_codes":true`) {
		t.Fatalf("unwrapping wrapper: %d %s", code, body)
	}
	tc := &touchCounter{unwrappingWrapper: unwrappingWrapper{f.store}}
	f.srv.store = tc
	f.do("GET", "/api/v1/whoami", f.token, "")
	if tc.n != 1 {
		t.Fatalf("TouchAgent on the wrapper called %d times", tc.n)
	}
}
