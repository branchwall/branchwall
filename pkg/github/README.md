# pkg/github

The GitHub source. It follows a list of repos through a read-only GitHub App and keeps one `protocol.RepoGit` for each: the trunk's recent commits, `develop`, open branches with ahead/behind counts, open PRs, merges from the last 7 days with how they were merged, tags, the latest release and CI. It uses the REST API (plus one GraphQL query for ahead/behind counts) and, optionally, webhooks, with the standard library only. It calls only the endpoints listed in [Every call it makes](#every-call-it-makes), and refuses any other request before it is sent.

```go
src, err := github.New(github.Config{AppID: id, PrivateKeyPEM: pem, WebhookSecret: secret}) // or Token: pat
src.SetRepos([]string{"github.com/acme/widgets"})
mux.Handle("POST /github/webhook", src.WebhookHandler())
go src.Run(ctx)
g, ok := src.Snapshot("github.com/acme/widgets") // ok is false until the first sync
src.Subscribe(func(id string, ev *protocol.TickerEvent) { ... })
src.Status() // "ok" or "error: <repo>: …", for the settings page
```

## Creating the GitHub App

On GitHub, go to the organisation's **Settings → Developer settings → GitHub Apps → New GitHub App**.

1. **Name**: anything, for example `branchwall-acme`. **Homepage URL**: the server's address.
2. **Webhook**: tick *Active*. Set **Webhook URL** to `https://<server>/github/webhook` and **Webhook secret** to a long random string, for example from `openssl rand -hex 32`. The server must be reachable from GitHub for webhooks (see [deploy/README.md](../../deploy/README.md#github-webhooks)). Without webhooks it still works, but only updates when it polls (every 2 minutes). You can also untick *Active* and add webhooks later.
3. **Repository permissions**, all read-only:

   | Permission | Access |
   |---|---|
   | Metadata | Read-only (always on) |
   | Contents | Read-only |
   | Pull requests | Read-only |
   | Checks | Read-only |
   | Commit statuses | Read-only |

   Leave everything else at *No access*. No organisation or account permissions are needed.
4. **Subscribe to events**: *Push*, *Create*, *Delete*, *Pull request*, *Pull request review*, *Milestone*, *Label*, *Check suite*, *Check run*, *Status*, *Release*, and *Workflow run* if you use GitHub Actions (it needs the *Actions: Read-only* permission; *Check suite* already covers Actions, so it is optional). Installation events (`installation`, `installation_repositories`) are sent to every App without subscribing.
5. **Where can this app be installed**: *Only on this account*.
6. Create the App. Note the **App ID**, then under **Private keys** click **Generate a private key** and save the `.pem` file. Both PKCS#1 (`BEGIN RSA PRIVATE KEY`, what GitHub gives you) and PKCS#8 (`BEGIN PRIVATE KEY`) are accepted.
7. **Install App**: install it on the organisation and pick the repos to show (or all repos).

Start the server with `--github-app-id`, `--github-key` (path to the `.pem`) and the environment variable `BRANCHWALL_GITHUB_WEBHOOK_SECRET` (environment only, so it does not show in `ps`). Repos on the server's list that the App is not installed on are logged and skipped. The source looks again at the next poll, or straight away when an installation webhook arrives.

## Installation scoping (REQUIRED for multi-tenant embedders)

GitHub answers `GET /repos/{o}/{r}/installation` for **any** installation of the App. An embedder that serves many customers from one App must therefore scope each source to its customer's installations, or a workspace could sync another customer's private repo:

```go
github.New(github.Config{AppID: id, PrivateKeyPEM: pem, Installations: func() []int64 { return ids }})
src.SetInstallations([]int64{4242}) // or a settable list; safe for concurrent use, takes effect at once
```

A repo on any other installation is treated as "not installed" (health: "GitHub App not installed on a repo"), its picture is dropped, and no token is ever requested for that installation. An empty list allows nothing. A self-hosted server with its own App ("Only on this account") does not need it. See [docs/embedding.md](../../docs/embedding.md#installation-scoping-required-for-multi-tenant-embedders).

## Every call it makes

This is the complete list. The HTTP client checks every request against it (`allowlist.go`) before fetching a token or sending anything, and refuses any other method, path, host or GraphQL document with an error; `TestAllowlistIsExactly` pins the list and `TestForbiddenCallsRefused` checks that `/contents`, `/git/trees`, `/git/blobs`, `/tarball`, `/zipball`, `/compare`, a single `/commits/{sha}` and the rest never leave the process. Every call is a read except minting an installation token.

| Call | What it is for | What the answer holds that is kept |
|---|---|---|
| `POST /app/installations/{id}/access_tokens` | an installation token, valid an hour (App mode only) | the token, in memory, until 5 minutes before it expires |
| `GET /repos/{o}/{r}/installation` | which App installation covers the repo (App mode only; signed with the App's JWT) | the installation id |
| `GET /repos/{o}/{r}` | the default branch, which is the trunk unless an admin set one | the branch name |
| `GET /repos/{o}/{r}/branches` | branch names and their head commits | names and SHAs |
| `GET /repos/{o}/{r}/pulls` | open PRs (`state=open`) and PRs merged in the last 7 days (`state=closed`) | number, state, draft flag, head and base branch with their SHAs and repo name, open, update and merge times, merge commit SHA, label names and colours, the milestone's number, title and due date, requested reviewers' logins and team slugs (never the title or description) |
| `GET /repos/{o}/{r}/pulls/{n}/commits` | a merged PR's commits, to tell a squash from a rebase ([below](#merge-method-heuristic)) | per commit: SHA, parents, dates, first line of the message, a hash of the message, author and committer names and emails (in memory only) |
| `GET /repos/{o}/{r}/pulls/{n}/reviews` | an open PR's reviews, for its review state; only the 30 most recently updated open PRs, up to 3 pages | per review: the reviewer's login, state and time (never the review's text); logins are used in memory only and never reach the TV |
| `GET /repos/{o}/{r}/pulls/{n}` | whether an open PR has merge conflicts; the same 30 PRs | `mergeable_state` only |
| `GET /repos/{o}/{r}/commits` | the trunk's recent history (`?sha=<trunk>`), and one commit's date and parents (`?sha=<sha>&per_page=1`, the head of a branch or a merge commit) | as above |
| `GET /repos/{o}/{r}/commits/{sha}/check-runs` | CI on the trunk, `develop` and branch heads | each run's name, status and conclusion, combined into one CI state |
| `GET /repos/{o}/{r}/commits/{sha}/status` | CI from commit statuses | each status's context and state, combined likewise |
| `GET /repos/{o}/{r}/tags` | tag names and the commits they point at | names and SHAs |
| `GET /repos/{o}/{r}/releases` | the newest release | tag name, publish time and draft flag |
| `POST /graphql (compareQuery only)` | how far a branch is ahead of and behind its base, and where it forked: `Ref.compare` with `aheadBy`, `behindBy`, and the ids (and parents' ids and dates) of the commits it is ahead by | the two counts and the fork commit's SHA and date |

GitHub's `Link: rel="next"` pages may name the repo by id (`/repositories/{id}/…`); the same endpoints are allowed in that form, and only on the configured API host. With GitHub Enterprise Server (`APIBase` `https://<host>/api/v3`) GraphQL is `https://<host>/api/graphql`.

What it never calls: file contents (`/contents`, `/readme`), trees, blobs and other git objects (`/git/*`), archives (`/tarball`, `/zipball`), REST compare (`/compare/…`, whose answer carries the diff of every changed file, which the source threw away), the single-commit endpoint (`/commits/{sha}`, which lists changed files with their patches), PR files, issues, Actions logs, users, organisations and memberships, and anything that writes. An embedder's own calls (for example signing users in with GitHub and reading `/user`) are its own: they do not go through this package and are not on this list.

No call on the list returns file contents, file lists or patches. Some answers carry other text the source does not decode or keep: the repo's description (`GET /repos/{o}/{r}`), PR titles and descriptions (`/pulls`), release notes (`/releases`), and a check run's output title and summary (`/check-runs`). The decoder skips them; only the fields in the table are kept.

Commit messages arrive with the commit list endpoints above; that is the only text from inside a repo the source receives. They are read in memory to work out merges ([below](#merge-method-heuristic)): the commit memo keeps a message's first line and a SHA-256 of the whole message, never the rest, and nothing from them is logged or sent to the TV except the branch name a merge commit's first line names.

## How it works

- **Auth.** The source signs an RS256 App JWT (iat 60 s in the past, exp 9 minutes ahead), looks up the installation for each repo (`GET /repos/{o}/{r}/installation`), checks it against the allow-list when one is set (`Config.Installations`, `SetInstallations`), and mints installation tokens, cached until 5 minutes before they expire. On a 401 it drops the token or JWT and retries once.
- **REST client.** GETs send `If-None-Match` with the last ETag. GitHub does not count a 304 against the rate limit. The ETag cache keeps the ETag, the `Link` header and the decoded answer (only the fields the source uses), never the body, so a 304 costs no decoding. It is bounded per repo (128 URLs, least recently used first) and a repo's entries go when the repo is dropped. Answers that never change (a commit, a compare of two SHAs, a merged PR's commits) skip the ETag cache: the memo below holds them. GraphQL is a `POST` with no ETag; its compares are memoised the same way. GraphQL has its own rate limit (points per hour); a `RATE_LIMITED` answer, like a REST one, blocks that installation until the reset time. `X-RateLimit-Remaining: 0` with `X-RateLimit-Reset`, or a `Retry-After` on a 403 or 429 (secondary limit), blocks requests for that installation until the given time. Blocked requests fail at once instead of waiting, and the block is logged once. Pagination follows `Link: rel="next"` with a page cap per endpoint. Each request has a 15 s timeout, and at most 4 requests run at once.
- **Memo.** Things that never change are cached in memory by SHA: commits, compares of two SHAs, and a merged PR's commits. A resync with nothing new is all 304s plus memo hits.
- **Webhooks.** `ParseWebhook` answers 404 without a secret, then wants `POST`, `Content-Type: application/json`, at most 5 MiB and a valid `X-Hub-Signature-256` (HMAC-SHA256, compared in constant time; 401 otherwise). `ParseEvent` maps the event to a kind: `push`, `create`, `delete`, `release`, `pull_request_review`, `milestone`, `label` and `pull_request` (except assignees, locks, auto-merge and merge queue) resync the repo; `check_run`, `check_suite`, `status` and `workflow_run` recompute CI for their head SHA; `installation`, `installation_repositories` and `github_app_authorization` drop cached installation lookups and resync everything; `ping` and anything else are answered 202 and do nothing. The payload is never applied: it only says what to fetch again. Repos not on the list are ignored. See [Push payloads](#push-payloads) for what is read from a push.
- **Polling.** `Run` resyncs every repo about every `PollEvery` (2 min) until a signed delivery arrives, then every `ResyncEvery` (10 min) as a safety net for missed deliveries. If no delivery arrives for an hour (GitHub lost its route to the server, or a quiet hour), it goes back to `PollEvery`. The timing is randomised so that sources started together (one per workspace, all restarted with their process) do not poll in step: the first sync waits up to `PollEvery`/10, the first resync comes 0.5 to 1.5 intervals after the start, and every interval after that is ±15 %. Unchanged resyncs are all 304s, which do not count against the rate limit. A resync first revalidates the URLs of the repo's last rebuild, up to 4 at once; when every one is a 304 the repo is not rebuilt at all (no decoding, no comparison, no notification). On the first new answer it rebuilds, reusing the answers it already revalidated, so no URL is asked twice. A repo is rebuilt at least every 10 minutes anyway, and when its trunk override changes, because stale branches, the 7-day merged window and the 24-hour release depend on the clock. A rebuilt picture is compared with the old one field by field, not with `reflect.DeepEqual`.
- **Queue.** A webhook is checked, answered 202 and turned into queued work by `Deliver`, with no API calls in the handler. Work for one repo is merged: a burst of pushes becomes one resync, 2 s after the first. Check and status events only recompute CI for that one SHA (2 calls), and only if it is the head of the trunk, `develop` or a tracked branch; more than 32 SHAs queued for one repo become a resync. Two repos sync at once, never the same repo twice at the same time.
- **Ticker.** Every condition worth a line has a stable key, such as `fail:<branch>:<sha>`, `merge:<branch>:<sha>`, `tag:<name>`, `release:<tag>` or `start:<trunk sha>`. A line is sent the first time its key appears. The first sync of a repo only records keys, so starting up or resyncing does not repeat old news. Merges more than an hour old when first seen are not announced. The lines are:
  - `<branch> merged into <repo> <base>` (kind `ok`)
  - `CI failed on <repo> <branch>` (kind `fail`), for the trunk, `develop` and open branches
  - `CI started on <repo> <trunk>` (kind `ci`)
  - `<repo> tagged <tag>` (kind `tag`)
  - `<repo> released <tag>` (kind `tag`)

  The source does not know nicknames, so `<repo>` is the repo name. The server may rewrite it.

## Push payloads

GitHub sends a `push` delivery with the full list of pushed commits: their messages, authors and the names of the files each one added, removed or changed. A webhook cannot ask for less. Here is what happens to it:

- The body is read into memory (up to 5 MiB) because the signature covers all of it, checked, and decoded into a struct with only `action`, `sha`, `repository.full_name`, `installation.id` and the `head_sha` of check events. Commit messages, authors and file lists are skipped by the decoder, never copied into anything that outlives the request, never logged, and never answered back. `Event` has no field that could hold them (`TestPushPayloadNotKept`).
- The delivery only queues a resync of the repo, which then reads through the calls above.

Could the source do without `push`? `create` and `delete` fire when a branch or tag appears or goes, but not when commits are pushed to a branch that exists. Without `push`, new commits on a branch (its ahead count, its CI, a fast-forward merge to the trunk) would show only at the next safety-net resync (`ResyncEvery`, 10 minutes by default; `check_suite` and `status` events name only commits the source already knows, so they do not help). With it they show within seconds. The payload is handled as above either way, so the source keeps `push` in the recommended subscriptions; an App that leaves it out still works, just slower, and an admin who wants GitHub never to send commit messages to the server can untick it (and lower `ResyncEvery`, for example to `2m`, at the cost of more 304 requests).

## What a sync computes

| Field | Source |
|---|---|
| `Trunk` | `default_branch` of `GET /repos/{o}/{r}` |
| `Commits` | `GET /commits?sha=<trunk>`, walked along first parents (commits that came in through a merge commit are left out), up to 60, oldest first. `At` is the committer date. |
| `Branches` (open) | `GET /branches`. The trunk and `develop` are left out. A branch whose head commit is over 30 days old is skipped unless it has an open PR. |
| `Base` | the open PR's base if that is the trunk or `develop`. Otherwise `develop` if the branch's merge base with `develop` is a different and newer commit than its merge base with the trunk, else the trunk. |
| `Ahead`, `Behind`, `ForkSHA` | GraphQL `repository.ref(qualifiedName: "refs/heads/<base>").compare(headRef: <headSHA>)`: `aheadBy`, `behindBy`, and the fork point. That is the base when the branch is not behind, the head when it is not ahead, and otherwise the newest parent of the commits the branch is ahead by that is not itself one of them (every common ancestor is reached through one of those parents, so the newest is the merge base). It reads up to 300 of those commits; for a branch further ahead the fork point is the newest among them. No diff, file list or message is asked for. |
| `PR` | `GET /pulls?state=open`, branches in this repo only. PRs from forks are ignored. Labels, milestone, draft, opened and updated come with it. |
| `PR.Review`, `PR.WaitingSince` | `GET /pulls/{n}/reviews` (up to 3 pages): each reviewer's latest approval or change request, minus reviewers asked again; with the open PR's requested reviewers and teams. Only for the 30 most recently updated open PRs. |
| `PR.Conflict` | `GET /pulls/{n}`, `mergeable_state` `dirty`. Same 30 PRs. |
| `Milestones` | the open PRs' milestones (from the list above, no extra call), up to 10, soonest due first |
| `Tag.Release`, `Tag.Prerelease` | the same `GET /releases?per_page=10`: a published, non-draft release for the tag |
| `Branches` (merged) | `GET /pulls?state=closed&sort=updated`, merged in the last 7 days, when the branch was deleted or has not moved since. `Ahead` is the PR's commit count and `ForkSHA` the first PR commit's parent. |
| `Commit.Merge`, `Commit.Branch` | the merged PR's trunk commit(s): the merge or squash commit, or every rebased copy |
| `Develop` | `aheadBy` of the compare of `develop` with the trunk, plus CI on develop's head |
| `Tags` | `GET /tags`, which already reports annotated tags' target commits, kept when the commit is in `Commits`. `At` is that commit's date. |
| `Release` | `GET /releases?per_page=10`, the newest published, non-draft release from the last 24 h |
| CI | `GET /commits/{sha}/check-runs` and `GET /commits/{sha}/status`, combined: any failure, cancelled, timed_out, action_required or error gives `fail`. Otherwise anything queued, in progress or pending gives `pending`. Otherwise any success gives `pass`. Otherwise `""`. |

## API call budget

Per repo per resync, with B = active branches (not stale, not trunk or `develop`) and M = merged PRs not seen before:

| Calls | When |
|---|---|
| 7 | always: repo, trunk commits, branches, open PRs, closed PRs, tags, releases |
| 2 | trunk CI (check runs and status) |
| 2 + 1 | `develop` CI, plus 1 compare when trunk or `develop` moved |
| 2 × B | branch CI |
| 1–2 per branch | compare (GraphQL), only when the branch head or its base moved (2 for a branch with no PR when `develop` exists); a branch more than 100 commits ahead and also behind takes one more per 100 commits, up to 3 |
| 1 per branch | head commit (`/commits?sha=<sha>&per_page=1`), only for a new head SHA |
| 1–2 per M | PR commits, plus the base history if the merge is outside the 60-commit window. Once per PR. |
| 2 per open PR | reviews and the PR itself (review state, merge conflict), for at most 30 open PRs |

When nothing has changed, everything is a 304 or a memo hit, which costs **0** against the rate limit. The test fixture repo (5 branches, 3 merged PRs, an open PR, `develop`) takes 29 calls on the first sync and 17 calls, all 304, on a resync. A busy repo with 10 active branches costs about 31 calls per resync, of which only the changed ones count: at most about 60 if everything moved. With webhooks (6 resyncs an hour), that is 0 to about 360 counted calls an hour per repo, against 5,000 an hour per installation or token. Polling without webhooks (30 resyncs an hour) costs the same when nothing moved, but a repo that changes all day can approach the limit with many repos; raise `PollEvery` (`BRANCHWALL_GITHUB_POLL`) if `Status` reports rate limiting. Webhooks add 2 calls per CI event and one resync (mostly 304s) per burst of pushes or PR changes.

## Merge-method heuristic

GitHub does not record how a PR was merged, so `inferMergeMethod` (in `merge.go`, table-tested in `merge_test.go`) works it out from the PR's `merge_commit_sha` (M), the base's first-parent history ending at M, and the PR's commits (`GET /pulls/{n}/commits`):

1. **M has 2 or more parents:** merge commit.
2. **M is the PR's own last commit:** the base was fast-forwarded, so the PR's commits are on it one by one. This counts as a rebase.
3. **The PR has N > 1 commits:** if the N newest base commits ending at M are single-parent and match the PR's commits in order (same message, same author name, email and author date), it is a **rebase**, and all N trunk commits are marked. Otherwise it is a **squash**.
4. **The PR has 1 commit.** Squash and rebase both leave one single-parent commit, so this case is ambiguous. It is a **rebase** only if M's message equals the PR commit's message exactly (ignoring trailing newlines), the committer is GitHub (login `web-flow` or `noreply@github.com`), and the author is preserved (name, email and author date). GitHub's squash appends ` (#n)` to the title and stamps a new author date, so a squash fails the test even if someone edits the message back. Anything else is a **squash**.

Known limits: a rebase where GitHub dropped an empty commit, or where a commit message was changed, reads as a squash. A one-commit squash whose message and author date somehow match the original reads as a rebase.

## Tests

```
go test -race ./pkg/github/...
```

`fake_test.go` is an `httptest` GitHub that serves the hand-written fixtures in `testdata/widgets/` (shapes from GitHub's REST docs), checks the App JWT against the public key and the installation token, and answers `If-None-Match` with 304. `testdata/hooks/` holds webhook payloads.
