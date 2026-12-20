package server

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/branchwall/branchwall/pkg/protocol"
)

func TestLimitsDefaults(t *testing.T) {
	if got := (Limits{}).withDefaults(); !reflect.DeepEqual(got, DefaultLimits()) {
		t.Fatalf("zero Limits: %+v", got)
	}
	got := (Limits{MaxRepos: 3, AgentRate: 1}).withDefaults()
	if got.MaxRepos != 3 || got.AgentRate != 1 || got.MaxStreams != 50 || got.TickerKeep != 200 {
		t.Fatalf("partial Limits: %+v", got)
	}
	// MaxViews: zero takes the default, negative turns views off.
	if got := (Limits{MaxViews: -5}).withDefaults().MaxViews; got != -1 {
		t.Fatalf("views off: %d", got)
	}
	if got := (Limits{MaxViews: 3}).withDefaults().MaxViews; got != 3 {
		t.Fatalf("max views: %d", got)
	}
}

func TestLimitsOptions(t *testing.T) {
	st, err := openTestStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	clk := &clock{}
	srv, err := New(Options{Store: st, Now: clk.Now, Logger: quietLog(), Config: Config{DataDir: t.TempDir()},
		Limits: Limits{MaxRepos: 2, MaxStreams: 1, TickerKeep: 3, AgentRate: 1, AgentBurst: 2, JoinPerMinute: 1, MaxPacks: 1}})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close(context.Background())

	if err := validateRepos(make([]RepoConfig, 3), srv.limits.MaxRepos); err == nil || !strings.Contains(err.Error(), "at most 2") {
		t.Fatalf("max repos: %v", err)
	}
	if srv.maxStreams != 1 {
		t.Fatalf("max streams %d", srv.maxStreams)
	}
	for i := range 5 {
		srv.addTicker(protocol.TickerEvent{Kind: "info", Text: fmt.Sprint(i)})
	}
	if n := len(srv.recentTicker(100)); n != 3 {
		t.Fatalf("ticker keeps %d", n)
	}
	if !srv.agentLimit.allow("t") || !srv.agentLimit.allow("t") || srv.agentLimit.allow("t") {
		t.Fatal("agent burst is not 2")
	}
	if !srv.joinLimit.allow("ip") || srv.joinLimit.allow("ip") {
		t.Fatal("join limit is not 1 a minute")
	}
	if dp, ok := srv.packs.(DiskPacks); !ok || dp.Store == nil {
		t.Fatalf("default packs: %T", srv.packs)
	}
}
