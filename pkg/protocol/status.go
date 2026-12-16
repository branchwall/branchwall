package protocol

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Service status in the State: how the server's own parts are doing
// (Health) and notices from the people who run it (Notice). Both are left
// out of the JSON when there is nothing to say, and a TV that does not know
// them ignores them; a missing health section means healthy.

// Health status values, worst last.
const (
	HealthOK       = "ok"
	HealthDegraded = "degraded"
	HealthDown     = "down"
)

// Health is the State's "health" section.
type Health struct {
	// Status is the worst of the components' statuses.
	Status     string            `json:"status"`
	Components []HealthComponent `json:"components"`
}

// HealthComponent is one part of the service, e.g. the GitHub sync.
type HealthComponent struct {
	// ID is a stable key: "github", "webhooks".
	ID string `json:"id"`
	// Name is what people call it: "GitHub sync".
	Name   string `json:"name"`
	Status string `json:"status"` // HealthOK, HealthDegraded or HealthDown
	// Since is when the component entered Status; left out when unknown
	// (and usually for "ok").
	Since *time.Time `json:"since,omitempty"`
	// Message is a short, fixed phrase that is safe to show on a wall
	// screen ("GitHub sync failing"). Never a raw error, a URL or a secret.
	Message string `json:"message,omitempty"`
}

// HealthRank orders statuses: ok 0, degraded 1, down 2; unknown values
// count as ok.
func HealthRank(status string) int {
	switch status {
	case HealthDegraded:
		return 1
	case HealthDown:
		return 2
	}
	return 0
}

// MaxHealthMessage is the longest HealthComponent.Message, in characters.
const MaxHealthMessage = 80

// Notice severities.
const (
	NoticeInfo    = "info"
	NoticeWarning = "warning"
	NoticeOutage  = "outage"
)

// Notice is a message from whoever runs the server, shown on every TV of
// the workspace: "Maintenance at 5pm", "GitHub is having an outage".
type Notice struct {
	// ID is 1 to 64 of A-Z, a-z, 0-9, ".", "_", ":" and "-".
	ID       string `json:"id"`
	Severity string `json:"severity"` // NoticeInfo, NoticeWarning or NoticeOutage
	// Text is 1 to MaxNoticeText characters on one line.
	Text string `json:"text"`
	// Link is optional: an http(s) URL or an absolute path. The TV does not
	// follow it; the settings page shows it.
	Link string `json:"link,omitempty"`
	// Start is when the notice begins showing; a notice that starts in the
	// future is held back until then.
	Start time.Time `json:"start"`
	// Expires is when it stops showing; nil means until removed.
	Expires *time.Time `json:"expires,omitempty"`
}

// MaxNoticeText and MaxNoticeLink limit Notice.Text and Notice.Link.
const (
	MaxNoticeText = 140
	MaxNoticeLink = 300
)

var reNoticeID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)

// NoticeRank orders severities: info 0, warning 1, outage 2.
func NoticeRank(severity string) int {
	switch severity {
	case NoticeWarning:
		return 1
	case NoticeOutage:
		return 2
	}
	return 0
}

// Active reports whether the notice shows at now.
func (n Notice) Active(now time.Time) bool {
	return !now.Before(n.Start) && (n.Expires == nil || now.Before(*n.Expires))
}

// Validate checks a notice. Text is trimmed of surrounding space first by
// NormalizeNotice; Validate does not change n.
func (n Notice) Validate() error {
	if !reNoticeID.MatchString(n.ID) {
		return errors.New("notice id must be 1 to 64 of A-Z, a-z, 0-9, '.', '_', ':' and '-'")
	}
	switch n.Severity {
	case NoticeInfo, NoticeWarning, NoticeOutage:
	default:
		return fmt.Errorf(`notice severity must be %q, %q or %q`, NoticeInfo, NoticeWarning, NoticeOutage)
	}
	if n.Text == "" || utf8.RuneCountInString(n.Text) > MaxNoticeText {
		return fmt.Errorf("notice text must be 1 to %d characters", MaxNoticeText)
	}
	for _, r := range n.Text {
		if !unicode.IsPrint(r) {
			return errors.New("notice text must be one line of printable characters")
		}
	}
	if n.Link != "" {
		if len(n.Link) > MaxNoticeLink {
			return fmt.Errorf("notice link must be at most %d bytes", MaxNoticeLink)
		}
		if !validNoticeLink(n.Link) {
			return errors.New("notice link must be an http(s) URL or an absolute path")
		}
	}
	if n.Start.IsZero() {
		return errors.New("notice start is required")
	}
	if n.Expires != nil && !n.Expires.After(n.Start) {
		return errors.New("notice expires must be after its start")
	}
	return nil
}

// validNoticeLink reports whether link is an http(s) URL with a host, or a
// path on the server's own host ("/status"). Backslashes, spaces and
// control characters are refused: browsers read /\evil.example as
// //evil.example, another host. User info (https://a.example@b.example)
// is refused too.
func validNoticeLink(link string) bool {
	for _, r := range link {
		if r <= ' ' || r == 0x7f || r == '\\' {
			return false
		}
	}
	u, err := url.Parse(link)
	if err != nil || u.User != nil {
		return false
	}
	if u.Scheme == "https" || u.Scheme == "http" {
		return u.Host != ""
	}
	if u.Scheme != "" || u.Host != "" || !strings.HasPrefix(link, "/") || strings.HasPrefix(link, "//") {
		return false
	}
	// A path must stay on the page's own host however it is resolved.
	base := &url.URL{Scheme: "https", Host: "same.invalid", Path: "/"}
	return base.ResolveReference(u).Host == base.Host
}

// NormalizeNotice trims the text and link, and puts the times in UTC.
func NormalizeNotice(n Notice) Notice {
	n.Text = strings.TrimSpace(n.Text)
	n.Link = strings.TrimSpace(n.Link)
	n.Start = n.Start.UTC()
	if n.Expires != nil {
		e := n.Expires.UTC()
		n.Expires = &e
	}
	return n
}
