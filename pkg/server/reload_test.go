package server

import (
	"context"
	"testing"
	"time"
)

func TestReloadAfterOutsideWrite(t *testing.T) {
	f := newFixture(t, nil)
	ch, _ := openStream(t, f.ts.URL+"/api/v1/stream")
	next(t, ch)

	// Written behind the server's back.
	if err := f.store.SetRepos(tctx, []RepoConfig{{ID: "github.com/acme/app"}, {ID: "github.com/acme/api", Nick: "API"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.store.UpsertPerson(tctx, "sam", "Sam", "#ff0000", time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(f.srv.repoIDs()) != 1 {
		t.Fatal("snapshot changed before Reload")
	}
	if err := f.srv.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	if ids := f.srv.repoIDs(); len(ids) != 2 {
		t.Fatalf("repos after Reload: %v", ids)
	}
	if _, ok := f.srv.snap.Load().people["sam"]; !ok {
		t.Fatal("person not reloaded")
	}
	deadline := time.After(5 * time.Second)
	for len(next(t, ch).Repos) != 2 {
		select {
		case <-deadline:
			t.Fatal("no state with both repos was pushed")
		default:
		}
	}

	// State-file mode has nothing to reload.
	sf := newFixture(t, func(c *Config) { c.StateFile = t.TempDir() + "/s.json" })
	if err := sf.srv.Reload(context.Background()); err == nil {
		t.Fatal("Reload in state-file mode should fail")
	}
}
