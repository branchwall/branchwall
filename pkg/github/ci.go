package github

import "github.com/branchwall/branchwall/pkg/protocol"

// checkRun is one entry of GET /commits/{sha}/check-runs.
type checkRun struct {
	Name       string `json:"name"`
	Status     string `json:"status"`     // queued, in_progress, completed, waiting, requested, pending
	Conclusion string `json:"conclusion"` // success, failure, neutral, cancelled, skipped, timed_out, action_required, stale, or "" while running
}

// commitStatus is one entry of GET /commits/{sha}/status.
type commitStatus struct {
	Context string `json:"context"`
	State   string `json:"state"` // error, failure, pending, success
}

// combineCI folds check runs and commit statuses into one CI value:
// any failure → fail; else anything still running → pending; else any
// success → pass; else (nothing, or only neutral/skipped) → "".
func combineCI(runs []checkRun, statuses []commitStatus) protocol.CI {
	var pending, pass bool
	for _, r := range runs {
		if r.Status != "completed" {
			pending = true
			continue
		}
		switch r.Conclusion {
		case "failure", "cancelled", "timed_out", "action_required":
			return protocol.CIFail
		case "success":
			pass = true
		}
	}
	for _, s := range statuses {
		switch s.State {
		case "failure", "error":
			return protocol.CIFail
		case "pending":
			pending = true
		case "success":
			pass = true
		}
	}
	switch {
	case pending:
		return protocol.CIPending
	case pass:
		return protocol.CIPass
	}
	return protocol.CINone
}
