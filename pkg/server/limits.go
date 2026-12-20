package server

import (
	"github.com/branchwall/branchwall/pkg/packs"
	"github.com/branchwall/branchwall/pkg/protocol"
)

// Limits are a Server's own limits (Options.Limits). A zero field takes its
// default from DefaultLimits, so Limits{MaxRepos: 3} changes only that.
type Limits struct {
	// MaxRepos is the longest repo list PUT /admin/api/repos accepts.
	MaxRepos int
	// MaxStreams is how many state streams (open TVs) may be connected at
	// once; more get 503.
	MaxStreams int
	// MaxStreamsPerClient is how many of those one client address (an
	// IPv6 /64 counts as one) may hold; a new stream past it closes that
	// client's oldest, so one client cannot take every slot.
	MaxStreamsPerClient int
	// OneStreamPerDisplay, with Options.Displays, lets each display hold
	// one stream: a newer stream from the same display (the same ID from
	// Displays, from any address) ends the older one, which is sent an
	// "event: replaced" first so its TV backs off (docs/protocol.md). A
	// TV that reloads takes its own place; one display link open on two
	// screens keeps one of them off. Viewers that are not a display (a
	// settings preview pass) count only against MaxStreams. Off by
	// default; without Displays it has no effect.
	OneStreamPerDisplay bool
	// TickerKeep is how many ticker events the server keeps in memory and
	// asks the Store for at start. sqlitestore.Store keeps 200 whatever this is.
	TickerKeep int
	// AgentRate (requests a second) and AgentBurst limit each agent token.
	AgentRate  float64
	AgentBurst int
	// JoinPerMinute limits POST /api/v1/join per client address (an IPv6
	// /64 counts as one), JoinGlobalPerMinute the failed ones (bad, used or
	// expired codes) from all addresses together.
	JoinPerMinute       int
	JoinGlobalPerMinute int
	// MaxPacks is how many art packs the default PackStore (DiskPacks in
	// <DataDir>/packs) holds. A PackStore of your own enforces its own.
	MaxPacks int
	// MaxViews is how many views (named subsets of the repos a display can
	// show instead of all of them; views.go) PUT /admin/api/views
	// accepts. Unlike the other fields, a negative value means something:
	// views are off (the settings page hides them, saved ones are not
	// loaded, and a TV that asks for one gets the unknown-view notice).
	// Zero takes the default. Views also need a Store that is a ViewStore.
	MaxViews int
	// WebhookFailuresPerMinute is how many deliveries with a bad or missing
	// signature POST /github/webhook takes per client address; beyond it
	// the route answers 429 without reading the body.
	WebhookFailuresPerMinute int
	// Markers are the marker kinds (protocol.MarkerKinds) the TV may draw:
	// nil (the default) allows every kind; an empty, non-nil list allows
	// none. The others are left out of the state, listed in
	// display.markers.off, and shown as not included on the settings page,
	// so a hosted service can offer some kinds on higher plans only.
	Markers []protocol.MarkerKind
}

// DefaultLimits are the limits of a self-hosted server.
func DefaultLimits() Limits {
	return Limits{
		MaxRepos:                 100,
		MaxStreams:               50,
		MaxStreamsPerClient:      4,
		TickerKeep:               200,
		AgentRate:                20,
		AgentBurst:               100,
		JoinPerMinute:            10,
		JoinGlobalPerMinute:      60,
		MaxPacks:                 packs.MaxPacks,
		MaxViews:                 20,
		WebhookFailuresPerMinute: 10,
	}
}

// withDefaults fills zero (or negative) fields from DefaultLimits; a
// negative MaxViews stays (views off).
func (l Limits) withDefaults() Limits {
	d := DefaultLimits()
	pick := func(v, def int) int {
		if v <= 0 {
			return def
		}
		return v
	}
	l.MaxRepos = pick(l.MaxRepos, d.MaxRepos)
	l.MaxStreams = pick(l.MaxStreams, d.MaxStreams)
	l.MaxStreamsPerClient = pick(l.MaxStreamsPerClient, d.MaxStreamsPerClient)
	l.TickerKeep = pick(l.TickerKeep, d.TickerKeep)
	if l.AgentRate <= 0 {
		l.AgentRate = d.AgentRate
	}
	l.AgentBurst = pick(l.AgentBurst, d.AgentBurst)
	l.JoinPerMinute = pick(l.JoinPerMinute, d.JoinPerMinute)
	l.JoinGlobalPerMinute = pick(l.JoinGlobalPerMinute, d.JoinGlobalPerMinute)
	l.MaxPacks = pick(l.MaxPacks, d.MaxPacks)
	l.WebhookFailuresPerMinute = pick(l.WebhookFailuresPerMinute, d.WebhookFailuresPerMinute)
	if l.MaxViews < 0 {
		l.MaxViews = -1 // off
	} else if l.MaxViews == 0 {
		l.MaxViews = d.MaxViews
	}
	return l
}
