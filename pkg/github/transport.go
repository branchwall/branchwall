package github

import (
	"net/http"
	"sync"
	"time"
)

// Idle connections the shared transport keeps. GitHub is one host, so the
// per-host figure is the one that matters: http.DefaultTransport keeps 2,
// so with many sources in one process most calls would open a new TLS
// connection.
const (
	sharedIdleConns   = 64
	sharedIdleTimeout = 90 * time.Second
)

var sharedClient = sync.OnceValue(func() *http.Client {
	return &http.Client{Transport: NewTransport(sharedIdleConns), Timeout: requestTimeout}
})

// SharedHTTPClient is the client a Source uses when Config.HTTPClient is
// nil. There is one per process, shared by every such Source: an
// http.Client and its transport are safe for concurrent use, and sharing
// them lets every source reuse the same pool of connections to the API.
func SharedHTTPClient() *http.Client { return sharedClient() }

// NewTransport returns a transport for talking to the GitHub API from many
// sources at once: a clone of http.DefaultTransport (proxy from the
// environment, HTTP/2 when the server offers it) that keeps up to
// idlePerHost idle connections to each host instead of 2. Share one among
// all sources, in an http.Client with a Timeout (Source also limits each
// request to 15 s).
func NewTransport(idlePerHost int) *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConnsPerHost = idlePerHost
	tr.MaxIdleConns = max(tr.MaxIdleConns, 2*idlePerHost)
	tr.IdleConnTimeout = sharedIdleTimeout
	return tr
}
