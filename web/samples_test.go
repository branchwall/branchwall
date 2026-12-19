package web

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// The sample states must decode strictly into protocol.State, so the TV page
// and the server's --state-file mode agree with the Go types.
func TestSampleStates(t *testing.T) {
	files := []string{"tv/sample-state.json"}
	more, err := filepath.Glob("tv/samples/*.json")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, more...)
	if len(files) < 5 {
		t.Fatalf("expected sample-state.json and 4 samples, found %v", files)
	}
	for _, f := range files {
		data, err := FS.ReadFile(f)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		var s protocol.State
		if err := dec.Decode(&s); err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		if dec.More() {
			t.Errorf("%s: trailing data", f)
		}
		if s.V != protocol.Version {
			t.Errorf("%s: v = %d, want %d", f, s.V, protocol.Version)
		}
		if s.GeneratedAt.IsZero() {
			t.Errorf("%s: missing generated_at", f)
		}
		for _, r := range s.Repos {
			if len(r.Commits) > 60 {
				t.Errorf("%s: %s has %d commits, at most 60", f, r.ID, len(r.Commits))
			}
			for _, ss := range r.Sessions {
				if ss.Repo != r.ID {
					t.Errorf("%s: session %s repo %q is not its lane %q", f, ss.ID, ss.Repo, r.ID)
				}
			}
		}
		for _, ss := range s.OddJobs {
			// No folder is fine: a session elsewhere, the agent's default
			// for work outside the listed repos.
			if ss.Repo != "" {
				t.Errorf("%s: odd job %s has a repo", f, ss.ID)
			}
		}
	}
}
