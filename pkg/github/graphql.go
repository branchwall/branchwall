package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// compareQuery asks for how far a commit is ahead of and behind a branch,
// and for the ids (and parents' ids and dates) of the commits it is ahead
// by, from which compare works out the fork point. Unlike REST's
// GET /compare it returns no diff, patch, file list or commit message.
// It is the only GraphQL document the client may send (allowlist.go).
const compareQuery = `query($owner:String!,$name:String!,$base:String!,$head:String!,$after:String){` +
	`repository(owner:$owner,name:$name){ref(qualifiedName:$base){compare(headRef:$head){` +
	`aheadBy behindBy ` +
	`baseTarget{...on Commit{oid committedDate}} ` +
	`headTarget{...on Commit{oid committedDate}} ` +
	`commits(first:100,after:$after){pageInfo{hasNextPage endCursor} nodes{oid parents(first:8){nodes{oid committedDate}}}}` +
	`}}}}`

// comparePages caps how many pages of 100 commits compare reads to find
// the fork point of a branch far ahead of its base.
const comparePages = 3

type gqlCommitRef struct {
	OID           string    `json:"oid"`
	CommittedDate time.Time `json:"committedDate"`
}

type gqlCompare struct {
	AheadBy    int           `json:"aheadBy"`
	BehindBy   int           `json:"behindBy"`
	BaseTarget *gqlCommitRef `json:"baseTarget"`
	HeadTarget *gqlCommitRef `json:"headTarget"`
	Commits    struct {
		PageInfo struct {
			HasNextPage bool   `json:"hasNextPage"`
			EndCursor   string `json:"endCursor"`
		} `json:"pageInfo"`
		Nodes []struct {
			OID     string `json:"oid"`
			Parents struct {
				Nodes []gqlCommitRef `json:"nodes"`
			} `json:"parents"`
		} `json:"nodes"`
	} `json:"commits"`
}

// graphQL posts one allowed document with its variables and decodes
// "data" into out. GraphQL reports most failures with a 200 and an
// "errors" list; those become errors here.
func (c *client) graphQL(ctx context.Context, inst int64, query string, vars map[string]any, out any) error {
	body, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return err
	}
	resp, err := c.do(ctx, http.MethodPost, c.graphqlURL(), inst, false, body)
	if err != nil {
		return err
	}
	var env struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(resp.body, &env); err != nil {
		return fmt.Errorf("github: POST /graphql: decode: %w", err)
	}
	if len(env.Errors) > 0 {
		e := env.Errors[0]
		if e.Type == "RATE_LIMITED" {
			if until, ok := parseUnix(resp.header.Get("X-RateLimit-Reset")); ok {
				c.block(inst, until)
				return &rateLimitError{until}
			}
		}
		status := http.StatusBadRequest
		if e.Type == "NOT_FOUND" {
			status = http.StatusNotFound
		}
		return &apiError{Status: status, Method: http.MethodPost, Path: "/graphql", Msg: e.Message}
	}
	if len(env.Data) == 0 || string(env.Data) == "null" {
		return errors.New("github: POST /graphql: no data")
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		return fmt.Errorf("github: POST /graphql: decode: %w", err)
	}
	return nil
}

// compareCounts runs compareQuery for head against the branch baseRef
// ("refs/heads/<name>"), reading up to comparePages pages of the commits
// head is ahead by. It returns the counts, the commit baseRef pointed at
// when GitHub answered, and the fork point: the base itself when head is
// not behind, head when it is not ahead, else the newest commit outside
// the ahead set that one of the ahead commits has as a parent. Every
// common ancestor of the two is reachable through one of those parents,
// so the newest of them is the merge base (for a branch more than
// comparePages*100 commits ahead, of the commits read).
func (c *client) compareCounts(ctx context.Context, inst int64, owner, name, baseRef, head string) (ahead, behind int, base, fork gqlCommitRef, err error) {
	inAhead := map[string]bool{}
	var parents []gqlCommitRef
	after := any(nil)
	for page := 0; page < comparePages; page++ {
		var out struct {
			Repository *struct {
				Ref *struct {
					Compare *gqlCompare `json:"compare"`
				} `json:"ref"`
			} `json:"repository"`
		}
		vars := map[string]any{"owner": owner, "name": name, "base": baseRef, "head": head, "after": after}
		if err = c.graphQL(ctx, inst, compareQuery, vars, &out); err != nil {
			return
		}
		if out.Repository == nil || out.Repository.Ref == nil || out.Repository.Ref.Compare == nil {
			err = &apiError{Status: http.StatusNotFound, Method: http.MethodPost, Path: "/graphql", Msg: "compare: ref or commit not found"}
			return
		}
		cmp := out.Repository.Ref.Compare
		if cmp.BaseTarget == nil || cmp.HeadTarget == nil {
			err = &apiError{Status: http.StatusNotFound, Method: http.MethodPost, Path: "/graphql", Msg: "compare: not a commit"}
			return
		}
		if page == 0 {
			ahead, behind, base = cmp.AheadBy, cmp.BehindBy, *cmp.BaseTarget
			switch {
			case behind == 0:
				return ahead, behind, base, base, nil
			case ahead == 0:
				return ahead, behind, base, *cmp.HeadTarget, nil
			}
		}
		for _, n := range cmp.Commits.Nodes {
			inAhead[n.OID] = true
			parents = append(parents, n.Parents.Nodes...)
		}
		if !cmp.Commits.PageInfo.HasNextPage || cmp.Commits.PageInfo.EndCursor == "" {
			break
		}
		after = cmp.Commits.PageInfo.EndCursor
	}
	for _, p := range parents {
		if !inAhead[p.OID] && (fork.OID == "" || p.CommittedDate.After(fork.CommittedDate)) {
			fork = p
		}
	}
	if fork.OID == "" {
		err = errors.New("github: compare: no fork point found")
	}
	return
}
