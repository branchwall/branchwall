package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// DefaultUpdateFeed is where a self-hosted server looks for a newer
// release of itself (--update-feed): the GitHub releases API's latest
// release. When the check fails (no internet access, or a private fork's
// feed answering 404) that is logged at debug level only and the settings
// page shows nothing.
const DefaultUpdateFeed = "https://api.github.com/repos/branchwall/branchwall/releases/latest"

// ServerRelease is a newer server release, for the settings page.
type ServerRelease struct {
	Version string `json:"version"`
	URL     string `json:"url,omitempty"` // the release page; "" when the feed gave none
}

// updateFeed checks the feed now and then. It never installs anything.
type updateFeed struct {
	url     string
	version string // this server's
	log     *slog.Logger
	client  *http.Client

	mu     sync.Mutex
	newer  *ServerRelease
	lastAt time.Time
}

func (f *updateFeed) loop(ctx context.Context, first, every time.Duration) {
	if _, ok := protocol.ParseVersion(f.version); !ok {
		f.log.Debug("update check off: this server's version is not a release", "version", f.version)
		return
	}
	t := time.NewTimer(first)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		f.check(ctx)
		t.Reset(every)
	}
}

// check reads the feed: JSON with "tag_name" and "html_url", as GitHub's
// releases API serves it. Drafts and pre-releases are ignored.
func (f *updateFeed) check(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	rel, err := f.fetch(ctx)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastAt = time.Now()
	if err != nil {
		// No internet access, or a private repo's 404: not worth more than
		// debug. What was known stays: one failed check is no news.
		f.log.Debug("server update check failed", "feed", f.url, "err", err)
		return
	}
	if c, ok := protocol.CompareVersions(rel.Version, f.version); ok && c > 0 {
		if f.newer == nil || f.newer.Version != rel.Version {
			f.log.Info("a newer Branchwall server release is available", "version", rel.Version, "running", f.version)
		}
		f.newer = &rel
	} else {
		f.newer = nil
	}
}

func (f *updateFeed) fetch(ctx context.Context) (ServerRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.url, nil)
	if err != nil {
		return ServerRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "branchwall-server/"+f.version)
	resp, err := f.client.Do(req)
	if err != nil {
		return ServerRelease{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return ServerRelease{}, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var body struct {
		Tag        string `json:"tag_name"`
		URL        string `json:"html_url"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return ServerRelease{}, err
	}
	if body.Draft || body.Prerelease || protocol.IsPrerelease(body.Tag) {
		return ServerRelease{}, fmt.Errorf("latest release %q is a draft or pre-release", body.Tag)
	}
	if _, ok := protocol.ParseVersion(body.Tag); !ok || !protocol.ValidAgentVersion(body.Tag) {
		return ServerRelease{}, fmt.Errorf("feed gave no version (tag_name %q)", body.Tag)
	}
	rel := ServerRelease{Version: body.Tag}
	if u, err := url.Parse(body.URL); err == nil && u.Scheme == "https" && u.Host != "" && u.User == nil {
		rel.URL = u.String()
	}
	return rel, nil
}

// available returns the newer release, or nil.
func (f *updateFeed) available() *ServerRelease {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.newer == nil {
		return nil
	}
	r := *f.newer
	return &r
}
