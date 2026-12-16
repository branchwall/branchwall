package server

import "strings"

// repoNotifier is implemented by sources that can be told a repo changed
// (pkg/github's *Source does).
type repoNotifier interface{ NotifyRepoChanged(id string) bool }

// NotifyRepoChanged asks the repo source to resync a repo soon, as a
// webhook for it would; repeated calls within a couple of seconds become
// one resync. id is "github.com/<owner>/<name>". It reports false when
// there is no source (or state-file mode), the source cannot be notified,
// or the repo is not on this workspace's list.
//
// It is for embedders that receive one GitHub App's webhooks for many
// workspaces: verify and parse the delivery with github.ParseWebhook,
// then call this on every workspace whose Server follows ev.Repo.
func (s *Server) NotifyRepoChanged(id string) bool {
	if s.source == nil || s.stateFile != nil {
		return false
	}
	n, ok := s.source.(repoNotifier)
	if !ok {
		return false
	}
	return n.NotifyRepoChanged(strings.ToLower(strings.TrimSpace(id)))
}
