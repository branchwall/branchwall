package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/branchwall/branchwall/pkg/protocol"
)

// Privacy controls: how each person is named on the TV, who is kept off it,
// and which repos and branch names it never shows. The server applies them
// in buildState, so what a mode hides never reaches a TV (state, stream or
// ticker). The settings page (admin API) still shows real names.
// docs/privacy.md describes them for people; docs/protocol.md for the API.

// Display modes for a person on the TV.
const (
	ModeName      = "name"      // the person's name (the default)
	ModeInitials  = "initials"  // "Ada Lovelace" -> "AL"
	ModeAlias     = "alias"     // PersonPrivacy.Alias; anonymous when there is none
	ModeAnonymous = "anonymous" // the worker only, no name tag, a shared neutral colour
)

// Modes lists the display modes, in the order the settings page shows them.
var Modes = []string{ModeName, ModeInitials, ModeAlias, ModeAnonymous}

// Limits on the privacy settings.
const (
	MaxHiddenRepos    = 200
	MaxBranchPatterns = 50
	maxPatternLen     = 200
)

// anonColor is the helmet colour every anonymous worker shares, so colour
// does not tell people apart.
const anonColor = "#9aa3b8"

// anonName is what TVs that do not know Person.Anon show for an anonymous
// worker; ticker lines say "A worker's session …".
const anonName = "a worker"

// PersonPrivacy is one person's privacy setting.
type PersonPrivacy struct {
	// Mode is how the TV names the person: one of Modes, or "" for the
	// workspace default.
	Mode string `json:"mode,omitempty"`
	// Alias is the pseudonym for ModeAlias, in protocol.NormalizeName's
	// form. Kept when the mode changes, so switching back restores it.
	Alias string `json:"alias,omitempty"`
	// Hidden keeps the person off the TV altogether: no sessions, no
	// ticker lines, not in State.People. Their agent's events are still
	// accepted.
	Hidden bool `json:"hidden,omitempty"`
}

// Privacy is a workspace's privacy settings. The zero value changes nothing.
type Privacy struct {
	// DefaultMode is the mode of everyone whose own Mode is "": one of
	// Modes, or "" for ModeName.
	DefaultMode string `json:"default_mode,omitempty"`
	// HiddenRepos are repo ids (as in RepoConfig.ID) the TV never shows:
	// no lane, no sessions in them, no ticker lines, and no odd jobs in a
	// folder of the same name. They stay on the agents' repo list so
	// agents report them as repos, not folders.
	HiddenRepos []string `json:"hidden_repos"`
	// HiddenBranches are patterns of branch names the TV shows only as
	// "private branch <code>": '*' matches any run of characters
	// (including '/'), '?' one character, case ignored. A trunk is never
	// hidden.
	HiddenBranches []string `json:"hidden_branches"`
	// People holds each person's setting, by person id. People not in it
	// use the defaults.
	People map[string]PersonPrivacy `json:"people"`
	// CollectOff is the team policy: optional event fields
	// (protocol.OptionalFields) no agent may send. Agents learn it with
	// the repo list (RepoList.CollectOff) and leave the fields out; the
	// server also clears them from every event it receives, for agents too
	// old to know the policy. It can only turn fields off: a person's own
	// `branchwall-agent privacy` choice is never overridden the other way.
	CollectOff []string `json:"collect_off"`
}

// PrivacyStore is an optional Store extension that keeps the privacy
// settings. Without it the admin API's privacy routes answer 404 and
// everyone is shown by name, as before. The server finds it with StoreAs.
type PrivacyStore interface {
	// Privacy returns the saved settings, or the zero Privacy when none
	// were saved.
	Privacy(ctx context.Context) (Privacy, error)
	// SetPrivacy replaces the settings.
	SetPrivacy(ctx context.Context, p Privacy) error
}

func (s *Server) privacyStore() PrivacyStore {
	ps, _ := StoreAs[PrivacyStore](s.store)
	return ps
}

// ValidMode reports whether m is a display mode or "" (the default).
func ValidMode(m string) bool {
	return m == "" || m == ModeName || m == ModeInitials || m == ModeAlias || m == ModeAnonymous
}

// NormalizePrivacy checks p as the admin API does and returns it in
// canonical form: repo ids lower case and sorted, patterns trimmed,
// aliases normalised, empty entries dropped, nil slices and map made empty.
func NormalizePrivacy(p Privacy) (Privacy, error) {
	out := Privacy{DefaultMode: p.DefaultMode, HiddenRepos: []string{}, HiddenBranches: []string{}, People: map[string]PersonPrivacy{}, CollectOff: []string{}}
	for _, f := range p.CollectOff {
		if !protocol.ValidOptionalField(f) {
			return Privacy{}, fmt.Errorf("collect_off: unknown field %q (fields: %s)", f, strings.Join(protocol.OptionalFields, ", "))
		}
	}
	for _, f := range protocol.OptionalFields { // canonical order, no repeats
		for _, x := range p.CollectOff {
			if x == f {
				out.CollectOff = append(out.CollectOff, f)
				break
			}
		}
	}
	if out.DefaultMode == ModeName {
		out.DefaultMode = ""
	}
	if !ValidMode(out.DefaultMode) {
		return Privacy{}, fmt.Errorf("default_mode must be one of %q", Modes)
	}
	if len(p.HiddenRepos) > MaxHiddenRepos {
		return Privacy{}, fmt.Errorf("at most %d hidden repos", MaxHiddenRepos)
	}
	seen := map[string]bool{}
	for _, r := range p.HiddenRepos {
		r = strings.ToLower(strings.TrimSpace(r))
		if !protocol.ValidRepoID(r) {
			return Privacy{}, fmt.Errorf("hidden repo %q must look like github.com/<owner>/<name>", r)
		}
		if !seen[r] {
			seen[r] = true
			out.HiddenRepos = append(out.HiddenRepos, r)
		}
	}
	sort.Strings(out.HiddenRepos)
	if len(p.HiddenBranches) > MaxBranchPatterns {
		return Privacy{}, fmt.Errorf("at most %d branch patterns", MaxBranchPatterns)
	}
	seen = map[string]bool{}
	for _, pat := range p.HiddenBranches {
		pat = strings.TrimSpace(pat)
		if pat == "" {
			continue
		}
		if len(pat) > maxPatternLen || !utf8.ValidString(pat) || strings.ContainsAny(pat, " \\") || hasControl(pat) {
			return Privacy{}, fmt.Errorf("branch pattern %q: at most %d characters, no spaces or backslashes", pat, maxPatternLen)
		}
		if !seen[pat] {
			seen[pat] = true
			out.HiddenBranches = append(out.HiddenBranches, pat)
		}
	}
	for id, pp := range p.People {
		if !ValidPersonID(id) {
			return Privacy{}, fmt.Errorf("person id %q must be 1 to 32 of a-z, 0-9 and -", id)
		}
		if pp.Mode == "" && pp.Alias == "" && !pp.Hidden {
			continue
		}
		if !ValidMode(pp.Mode) {
			return Privacy{}, fmt.Errorf("person %s: mode must be one of %q or empty", id, Modes)
		}
		if strings.TrimSpace(pp.Alias) != "" {
			a, err := protocol.NormalizeName(pp.Alias)
			if err != nil {
				return Privacy{}, fmt.Errorf("person %s: alias: %v", id, err)
			}
			pp.Alias = a
		} else {
			pp.Alias = ""
		}
		out.People[id] = pp
	}
	return out, nil
}

// globRe turns a branch pattern into an anchored, case-insensitive regexp.
func globRe(pat string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString(`(?is)^`)
	for _, r := range pat {
		switch r {
		case '*':
			b.WriteString(`.*`)
		case '?':
			b.WriteString(`.`)
		default:
			b.WriteString(regexp.QuoteMeta(string(r)))
		}
	}
	b.WriteString(`$`)
	return regexp.Compile(b.String())
}

// MatchBranchPattern reports whether branch matches a HiddenBranches pattern.
func MatchBranchPattern(pattern, branch string) bool {
	re, err := globRe(pattern)
	return err == nil && re.MatchString(branch)
}

// Initials returns the initials of name: the first letter or digit of up to
// three of its words, upper case. "" when it has none.
func Initials(name string) string {
	var out []rune
	for _, w := range strings.FieldsFunc(name, func(r rune) bool { return r == ' ' || r == '-' || r == '_' || r == '.' || r == '\'' }) {
		r, _ := utf8.DecodeRuneInString(w)
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			out = append(out, unicode.ToUpper(r))
		}
		if len(out) == 3 {
			break
		}
	}
	return string(out)
}

// privacyView is the privacy settings ready for buildState, in the snapshot.
type privacyView struct {
	defaultMode string
	people      map[string]PersonPrivacy
	hiddenRepos map[string]bool // repo id
	hiddenNames map[string]bool // lower-case last path element of a hidden repo id
	branchRes   []*regexp.Regexp
	collectOff  map[string]bool // the team policy (Privacy.CollectOff)
	collectList []string        // the same, in protocol.OptionalFields order
}

func newPrivacyView(p Privacy) *privacyView {
	pv := &privacyView{defaultMode: p.DefaultMode, people: p.People, hiddenRepos: map[string]bool{}, hiddenNames: map[string]bool{}, collectOff: map[string]bool{}}
	for _, f := range p.CollectOff {
		if protocol.ValidOptionalField(f) {
			pv.collectOff[f] = true
			pv.collectList = append(pv.collectList, f)
		}
	}
	if pv.people == nil {
		pv.people = map[string]PersonPrivacy{}
	}
	for _, r := range p.HiddenRepos {
		pv.hiddenRepos[r] = true
		pv.hiddenNames[strings.ToLower(repoName(r))] = true
	}
	for _, pat := range p.HiddenBranches {
		if re, err := globRe(pat); err == nil {
			pv.branchRes = append(pv.branchRes, re)
		}
	}
	return pv
}

// mode returns the effective mode of a person: their own, else the
// default, else ModeName; ModeAlias without an alias is ModeAnonymous.
func (pv *privacyView) mode(person string) string {
	pp := pv.people[person]
	m := pp.Mode
	if m == "" {
		m = pv.defaultMode
	}
	if m == "" {
		m = ModeName
	}
	if m == ModeAlias && pp.Alias == "" {
		m = ModeAnonymous
	}
	return m
}

func (pv *privacyView) hidden(person string) bool { return pv.people[person].Hidden }

func (pv *privacyView) branchHidden(name string) bool {
	for _, re := range pv.branchRes {
		if re.MatchString(name) {
			return true
		}
	}
	return false
}

// folderHidden reports whether an odd job's folder has a hidden repo's name.
func (pv *privacyView) folderHidden(folder string) bool {
	return folder != "" && pv.hiddenNames[strings.ToLower(folder)]
}

// mentionsHidden reports whether free text (an embedder's health message)
// names a hidden repo, by id, owner/name or name, or contains a word that is
// a hidden branch name. Case is ignored.
func (pv *privacyView) mentionsHidden(text string) bool {
	if text == "" || (len(pv.hiddenRepos) == 0 && len(pv.branchRes) == 0) {
		return false
	}
	lower := strings.ToLower(text)
	for id := range pv.hiddenRepos {
		id = strings.ToLower(id)
		if strings.Contains(lower, id) {
			return true
		}
		if parts := strings.Split(id, "/"); len(parts) >= 2 && strings.Contains(lower, strings.Join(parts[len(parts)-2:], "/")) {
			return true
		}
	}
	// Words: runs of the characters branch and repo names are made of.
	words := strings.FieldsFunc(lower, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._/-", r))
	})
	for _, w := range words {
		w = strings.Trim(w, ".")
		if w == "" {
			continue
		}
		if pv.hiddenNames[w] || pv.branchHidden(w) {
			return true
		}
		for _, part := range strings.Split(w, "/") {
			if pv.hiddenNames[part] {
				return true
			}
		}
	}
	return false
}

// mac keys the opaque ids the state carries in place of person ids and
// hidden branch names with the server's privKey. The key is random per
// process, so those ids cannot be looked up in a table of names; they
// change when the server restarts.
func (s *Server) mac(parts ...string) string {
	m := hmac.New(sha256.New, s.privKey)
	for _, p := range parts {
		m.Write([]byte(p))
		m.Write([]byte{0})
	}
	return hex.EncodeToString(m.Sum(nil))
}

// privateBranch is the stand-in name of a hidden branch: the same for the
// same branch in the same repo while the server runs, so the TV can match
// sessions, merges and bases to it. It has a space, which no git branch
// name has, so it never collides with a real one.
func (s *Server) privateBranch(repo, name string) string {
	return "private branch " + s.mac("branch", repo, name)[:4]
}

// shownPerson is how one person appears on the TV.
type shownPerson struct {
	key    string // State.People key: the id in name mode, else opaque or AnonPerson
	person protocol.Person
	mode   string
	hidden bool
}

// showPerson resolves a person's appearance on the TV.
func (s *Server) showPerson(sn *snapshot, id string) shownPerson {
	pv := sn.privacy
	if pv.hidden(id) {
		return shownPerson{hidden: true}
	}
	p, ok := sn.people[id]
	if !ok {
		p = protocol.Person{Name: id, Color: anonColor}
	}
	mode := pv.mode(id)
	switch mode {
	case ModeInitials:
		if in := Initials(p.Name); in != "" {
			return shownPerson{key: "p" + s.mac("person", id)[:10], person: protocol.Person{Name: in, Color: p.Color}, mode: mode}
		}
	case ModeAlias:
		return shownPerson{key: "p" + s.mac("person", id)[:10], person: protocol.Person{Name: pv.people[id].Alias, Color: p.Color}, mode: mode}
	case ModeName:
		return shownPerson{key: id, person: p, mode: mode}
	}
	return shownPerson{key: protocol.AnonPerson, person: protocol.Person{Name: anonName, Color: anonColor, Anon: true}, mode: ModeAnonymous}
}

// tickerWho is the start of an engine ticker line: "<who>'s session …".
const tickerWho = "'s session "

// gitWords are the words of the GitHub source's ticker lines that are never
// branch names, whatever the patterns say.
var gitWords = map[string]bool{"CI": true, "failed": true, "started": true, "on": true, "merged": true, "into": true, "tagged": true, "released": true}

// privateTicker applies the privacy settings to ticker lines: lines about
// hidden people and hidden repos are dropped, the person's name is replaced
// as their mode says, and hidden branch names become their stand-ins.
// trunks maps a repo id to its trunk (which is never hidden). Person is
// cleared on every line: TVs never get it.
func (s *Server) privateTicker(sn *snapshot, evs []protocol.TickerEvent, trunks map[string]string) []protocol.TickerEvent {
	pv := sn.privacy
	out := make([]protocol.TickerEvent, 0, len(evs))
	// For lines saved before Person was recorded: match "<name>'s session",
	// longest name first.
	var byName []string
	for id := range sn.people {
		byName = append(byName, id)
	}
	sort.Slice(byName, func(i, j int) bool {
		a, b := sn.people[byName[i]].Name, sn.people[byName[j]].Name
		if len(a) != len(b) {
			return len(a) > len(b)
		}
		return byName[i] < byName[j]
	})
	for _, ev := range evs {
		if ev.Repo != "" && pv.hiddenRepos[ev.Repo] {
			continue
		}
		who := strings.Index(ev.Text, tickerWho)
		person := ev.Person
		if person == "" && who > 0 {
			for _, id := range byName {
				if n := sn.people[id].Name; n != "" && strings.HasPrefix(ev.Text, n+tickerWho) {
					person = id
					break
				}
			}
		}
		if person != "" || who > 0 {
			// A line about a session.
			if ev.Repo == "" {
				if i := strings.LastIndex(ev.Text, " in "); i >= 0 && pv.folderHidden(ev.Text[i+4:]) {
					continue
				}
			}
			if person == "" && pv.mode("") != ModeName {
				continue // about someone no longer listed, and names are not shown by default
			}
			if person != "" {
				sp := s.showPerson(sn, person)
				if sp.hidden {
					continue
				}
				if who < 0 {
					continue // not in the form we can rewrite: leave it out rather than show a name
				}
				label := sp.person.Name
				if sp.person.Anon {
					label = "A worker"
				}
				ev.Text = label + ev.Text[who:]
			}
		} else if len(pv.branchRes) > 0 {
			ev.Text = s.privateBranchWords(pv, ev, trunks[ev.Repo])
		}
		ev.Person = ""
		out = append(out, ev)
	}
	return out
}

// privateBranchWords replaces each word of a GitHub ticker line that is a
// hidden branch name (branch names have no spaces) with its stand-in.
func (s *Server) privateBranchWords(pv *privacyView, ev protocol.TickerEvent, trunk string) string {
	if trunk == "" {
		trunk = "main"
	}
	name := repoName(ev.Repo)
	words := strings.Split(ev.Text, " ")
	for i, w := range words {
		if w == "" || gitWords[w] || strings.EqualFold(w, name) || w == trunk {
			continue
		}
		if pv.branchHidden(w) {
			words[i] = s.privateBranch(ev.Repo, w)
		}
	}
	return strings.Join(words, " ")
}

// privateRepo applies hidden branch patterns to one repo's lane, in place:
// branches, their bases, merge commits, develop and the sessions on them.
func (s *Server) privateRepo(pv *privacyView, rv *protocol.RepoView) {
	if len(pv.branchRes) == 0 {
		return
	}
	hide := func(name string) string {
		if name == "" || name == rv.Trunk || !pv.branchHidden(name) {
			return name
		}
		return s.privateBranch(rv.ID, name)
	}
	if rv.Develop != nil {
		d := *rv.Develop
		d.Name = hide(d.Name)
		rv.Develop = &d
	}
	if len(rv.Branches) > 0 {
		bs := make([]protocol.Branch, len(rv.Branches))
		for i, b := range rv.Branches {
			if name := hide(b.Name); name != b.Name {
				b.Name = name
				// On a public repo the PR number, the fork point and the
				// commit it landed as would lead straight to the real
				// name. The TV places the branch without them: at the
				// trunk tip, or by the trunk commit marked with its
				// stand-in name.
				b.ForkSHA = ""
				if b.PR != nil {
					pr := *b.PR
					pr.Number = 0
					// Labels and the milestone could point at the PR too.
					pr.Labels, pr.Milestone = nil, 0
					b.PR = &pr
				}
				if b.Merged != nil {
					m := *b.Merged
					m.SHA = ""
					b.Merged = &m
				}
			}
			b.Base = hide(b.Base)
			bs[i] = b
		}
		rv.Branches = bs
	}
	if len(rv.Commits) > 0 {
		cs := make([]protocol.Commit, len(rv.Commits))
		for i, c := range rv.Commits {
			c.Branch = hide(c.Branch)
			cs[i] = c
		}
		rv.Commits = cs
	}
	for i := range rv.Sessions {
		rv.Sessions[i].Branch = hide(rv.Sessions[i].Branch)
	}
}

// errNoPrivacy is returned by the admin routes when the Store has no
// PrivacyStore.
var errNoPrivacy = errors.New("this server's store does not keep privacy settings")
