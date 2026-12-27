package domain

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/mrchatam/Trace/internal/store"
)

// Contradiction sweep (#48/#43): deterministic, no LLM.
//
// The same-layer overlap warnings (conflict_warnings.go) say "these
// two govern the same paths and nothing records how they relate".
// The sweep goes one step further and reads the rule texts for
// opposition signals: antonym pairs (unified/separate, allow/forbid,
// require/optional, ...), negation flips (must X vs must not X), and
// obligation-vs-permission clashes, gated on shared subject terms so
// unrelated rules that merely share a scope do not flag. It runs
// across all layers (a layer-2 rule can contradict the layer-0
// skeleton) and also checks active discoveries/assumptions against
// governing decision rules (#43: reality contradicting a rule).
//
// Advisory only, never auto-changes anything: findings are ranked
// with their evidence so a human/agent can relate, supersede,
// retire, or propose. Pairs already related
// (refines/depends_on/constrains/conflicts_with/supersedes) or in an
// ancestor-descendant refinement are suppressed unless the polarity
// signal is strong — a recorded relation should not silence a
// blatant textual contradiction.
//
// Limits, honestly: this is lexical. It cannot judge paraphrased
// contradictions with no shared terms, sarcasm, or numeric clashes
// (30s vs 60s timeout). False positives are possible when antonyms
// describe different subjects that share a term; the evidence fields
// exist so the reader can dismiss quickly. Absence of findings is
// not proof of consistency.

// SweepFinding is one ranked contradiction candidate.
type SweepFinding struct {
	Kind          string   `json:"kind"` // decision_decision | discovery_decision | assumption_decision
	ARef          string   `json:"a_ref"`
	ATitle        string   `json:"a_title"`
	BRef          string   `json:"b_ref"`
	BTitle        string   `json:"b_title"`
	Score         int      `json:"score"`
	Severity      string   `json:"severity"` // high | medium | low
	SharedTerms   []string `json:"shared_terms"`
	PolarityCues  []string `json:"polarity_cues"`
	ScopeOverlaps []string `json:"scope_overlaps,omitempty"`
	Summary       string   `json:"summary"`
	Remedy        string   `json:"remedy"`
}

// SweepReport is the full sweep result.
type SweepReport struct {
	Findings []SweepFinding `json:"findings"`
	Count    int            `json:"count"`
	Scanned  map[string]int `json:"scanned"`
	Note     string         `json:"note"`
}

var sweepWordRe = regexp.MustCompile(`[a-z][a-z0-9_-]*`)

var sweepStopwords = map[string]bool{
	"the": true, "and": true, "for": true, "with": true, "that": true,
	"this": true, "from": true, "into": true, "when": true, "then": true,
	"than": true, "are": true, "was": true, "were": true, "will": true,
	"would": true, "should": true, "can": true, "could": true, "may": true,
	"must": true, "shall": true, "always": true, "never": true, "only": true,
	"not": true, "all": true, "any": true, "each": true, "every": true,
	"per": true, "via": true, "use": true, "using": true, "used": true,
	"one": true, "two": true, "new": true, "same": true, "other": true,
	"before": true, "after": true, "over": true, "under": true, "between": true,
	"have": true, "has": true, "had": true, "its": true, "their": true,
	"them": true, "they": true, "you": true, "your": true, "our": true,
	"decision": true, "decisions": true, "rule": true, "rules": true,
	"project": true, "code": true, "trace": true, "verb": true, "file": true, "files": true,
}

// sweepSynonyms normalizes near-synonyms so shared-term detection
// sees the same subject across phrasings.
var sweepSynonyms = map[string]string{
	"authentication": "auth", "authorize": "auth", "authorization": "auth",
	"login": "auth", "signin": "auth", "signup": "auth",
	"unify": "unified", "unifies": "unified", "unifying": "unified",
	"separated": "separate", "separating": "separate",
	"required": "require", "requires": "require", "requiring": "require",
	"mandatory": "require", "allowed": "allow", "allows": "allow",
	"forbidden": "forbid", "prohibited": "forbid", "prohibit": "forbid",
	"banned": "forbid", "ban": "forbid",
	"enabled": "enable", "disabled": "disable",
	"included": "include", "excluded": "exclude",
	"centralized": "centralize", "centralised": "centralize",
	"distributed": "distribute", "merged": "merge", "split": "split",
	"shared": "share", "isolated": "isolate",
	"synchronous": "sync", "asynchronous": "async",
	"multiple": "multiple", "single": "single",
}

// sweepAntonyms: pairs of opposed terms. Either side may appear in
// either text; a pair split across the two texts is a polarity cue.
var sweepAntonyms = [][2]string{
	{"unified", "separate"}, {"single", "multiple"}, {"allow", "forbid"},
	{"require", "optional"}, {"always", "never"}, {"enable", "disable"},
	{"include", "exclude"}, {"centralize", "distribute"},
	{"merge", "split"}, {"share", "isolate"}, {"sync", "async"},
	{"public", "private"}, {"open", "closed"}, {"global", "local"},
	{"accept", "reject"}, {"approve", "deny"}, {"permit", "forbid"},
	{"automatic", "manual"}, {"explicit", "implicit"},
	{"stateless", "stateful"}, {"monolith", "microservice"},
	{"server", "client"}, {"push", "pull"}, {"read", "write"},
	{"create", "delete"}, {"add", "remove"}, {"start", "stop"},
	{"before", "after"}, {"first", "last"}, {"all", "none"},
	{"every", "none"}, {"keep", "discard"}, {"retain", "delete"},
	{"persist", "ephemeral"}, {"permanent", "temporary"},
	{"strict", "lenient"}, {"tight", "loose"}, {"fast", "slow"},
	{"cache", "uncached"}, {"online", "offline"}, {"active", "inactive"},
}

// Strong antonyms carry more weight: they describe structural
// opposition, not incidental direction words (read/write, push/pull
// co-occur in compatible rules constantly).
var sweepStrongAntonyms = map[string]bool{
	"unified/separate": true, "single/multiple": true,
	"allow/forbid": true, "require/optional": true,
	"always/never": true, "enable/disable": true,
	"include/exclude": true, "centralize/distribute": true,
	"merge/split": true, "share/isolate": true,
	"automatic/manual": true, "stateless/stateful": true,
	"permit/forbid": true, "accept/reject": true,
	"persist/ephemeral": true, "permanent/temporary": true,
	"strict/lenient": true,
}

var (
	sweepNegations   = []string{"never", "not", "no", "dont", "doesnt", "cannot", "cant", "avoid", "without", "forbid", "prohibit", "ban"}
	sweepObligations = []string{"must", "always", "only", "require", "shall", "mandatory", "need", "needs"}
	sweepPermissions = []string{"allow", "may", "optional", "permit", "can"}
	sweepRealityCues = []string{"broken", "fails", "failing", "cannot", "impossible", "blocked", "doesnt", "not", "never", "missing", "unavailable", "deprecated", "removed"}
)

var sweepProtected = func() map[string]bool {
	m := map[string]bool{}
	for _, p := range sweepAntonyms {
		m[p[0]] = true
		m[p[1]] = true
	}
	for k, v := range sweepSynonyms {
		m[k] = true
		m[v] = true
	}
	return m
}()

func sweepTokens(text string) map[string]bool {
	out := map[string]bool{}
	text = strings.ToLower(text)
	text = strings.ReplaceAll(text, "'", "")
	for _, w := range sweepWordRe.FindAllString(text, -1) {
		w = strings.Trim(w, "-_")
		if len(w) < 3 {
			continue
		}
		if syn, ok := sweepSynonyms[w]; ok {
			w = syn
		}
		// Light stemming: plural/verb suffixes. Antonym/synonym
		// vocabulary is protected (unified must not stem to unifi).
		if sweepProtected[w] {
			out[w] = true
			continue
		}
		for _, suf := range []string{"ing", "ed", "es", "s"} {
			if strings.HasSuffix(w, suf) && len(w)-len(suf) >= 4 {
				w = strings.TrimSuffix(w, suf)
				break
			}
		}
		if syn, ok := sweepSynonyms[w]; ok {
			w = syn
		}
		out[w] = true
	}
	return out
}

// sweepTokenSeq returns normalized tokens in order (for adjacency).
func sweepTokenSeq(text string) []string {
	text = strings.ReplaceAll(strings.ToLower(text), "'", "")
	var out []string
	for _, w := range sweepWordRe.FindAllString(text, -1) {
		w = strings.Trim(w, "-_")
		if len(w) < 3 {
			continue
		}
		if syn, ok := sweepSynonyms[w]; ok {
			w = syn
		}
		if !sweepProtected[w] {
			for _, suf := range []string{"ing", "ed", "es", "s"} {
				if strings.HasSuffix(w, suf) && len(w)-len(suf) >= 4 {
					w = strings.TrimSuffix(w, suf)
					break
				}
			}
			if syn, ok := sweepSynonyms[w]; ok {
				w = syn
			}
		}
		out = append(out, w)
	}
	return out
}

// cueNearShared reports a cue word within 3 tokens of a shared term.
func cueNearShared(seq []string, cues []string, shared map[string]bool) (string, bool) {
	cueSet := map[string]bool{}
	for _, c := range cues {
		cueSet[c] = true
	}
	for i, w := range seq {
		if !cueSet[w] {
			continue
		}
		for j := max(0, i-3); j <= min(len(seq)-1, i+3); j++ {
			if shared[seq[j]] {
				return w, true
			}
		}
	}
	return "", false
}

func sweepSubjectTerms(tokens map[string]bool) map[string]bool {
	out := map[string]bool{}
	for w := range tokens {
		if !sweepStopwords[w] {
			out[w] = true
		}
	}
	return out
}

func sweepHasAny(tokens map[string]bool, words []string) (string, bool) {
	for _, w := range words {
		if tokens[w] {
			return w, true
		}
	}
	return "", false
}

// polarityEvidence compares two texts and returns cues + score.
// Shared subject terms gate everything: opposition words about
// different subjects are not a contradiction.
func polarityEvidence(aText, bText string) (shared []string, cues []string, score int, strong bool) {
	aTok, bTok := sweepTokens(aText), sweepTokens(bText)
	aSub, bSub := sweepSubjectTerms(aTok), sweepSubjectTerms(bTok)
	antonymWords := map[string]bool{}
	type hit struct {
		pair   [2]string
		strong bool
	}
	var hits []hit
	for _, p := range sweepAntonyms {
		aHas0, aHas1 := aTok[p[0]], aTok[p[1]]
		bHas0, bHas1 := bTok[p[0]], bTok[p[1]]
		if (aHas0 && bHas1) || (aHas1 && bHas0) {
			// Both sides containing both terms = same text talking
			// about both options, weaker evidence.
			if aHas0 && aHas1 && bHas0 && bHas1 {
				continue
			}
			hits = append(hits, hit{p, sweepStrongAntonyms[p[0]+"/"+p[1]]})
			antonymWords[p[0]] = true
			antonymWords[p[1]] = true
		}
	}
	cueWords := map[string]bool{}
	for _, list := range [][]string{sweepNegations, sweepObligations, sweepPermissions} {
		for _, w := range list {
			cueWords[w] = true
		}
	}
	for w := range aSub {
		if bSub[w] && !antonymWords[w] && !cueWords[w] {
			shared = append(shared, w)
		}
	}
	sort.Strings(shared)
	if len(shared) == 0 {
		return shared, nil, 0, false
	}
	for _, h := range hits {
		cues = append(cues, fmt.Sprintf("antonyms %s vs %s", h.pair[0], h.pair[1]))
		if h.strong {
			score += 40
			strong = true
		} else {
			score += 15
		}
	}
	// Negation flip: one side negates, other obliges, same subject.
	sharedSet := map[string]bool{}
	for _, w := range shared {
		sharedSet[w] = true
	}
	aSeq, bSeq := sweepTokenSeq(aText), sweepTokenSeq(bText)
	aNeg, aNegOk := cueNearShared(aSeq, sweepNegations, sharedSet)
	bNeg, bNegOk := cueNearShared(bSeq, sweepNegations, sharedSet)
	aObl, aOblOk := cueNearShared(aSeq, sweepObligations, sharedSet)
	bObl, bOblOk := cueNearShared(bSeq, sweepObligations, sharedSet)
	if (aNegOk && bOblOk && !bNegOk) || (bNegOk && aOblOk && !aNegOk) {
		neg, obl := aNeg, bObl
		if bNegOk && !aNegOk {
			neg, obl = bNeg, aObl
		}
		cues = append(cues, fmt.Sprintf("negation flip: %q vs obligation %q", neg, obl))
		score += 35
		if len(shared) >= 2 {
			strong = true
		}
	}
	// Obligation vs permission on the same subject.
	aPerm, aPermOk := cueNearShared(aSeq, sweepPermissions, sharedSet)
	bPerm, bPermOk := cueNearShared(bSeq, sweepPermissions, sharedSet)
	if len(hits) == 0 && ((aOblOk && bPermOk && !bOblOk) || (bOblOk && aPermOk && !aOblOk)) {
		obl, perm := aObl, bPerm
		if bOblOk && !aOblOk {
			obl, perm = bObl, aPerm
		}
		cues = append(cues, fmt.Sprintf("obligation %q vs permission %q", obl, perm))
		score += 20
	}
	if score == 0 {
		return shared, nil, 0, false
	}
	// Shared-subject depth: more shared terms, more likely same topic.
	score += min(len(shared), 5) * 4
	if len(shared) >= 2 && score >= 50 {
		strong = true
	}
	return shared, cues, score, strong
}

func sweepSeverity(score int) string {
	switch {
	case score >= 60:
		return "high"
	case score >= 40:
		return "medium"
	default:
		return "low"
	}
}

// ContradictionSweep scans accepted decisions pairwise (all layers)
// plus active discoveries/assumptions against governing rules.
// Advisory; writes nothing.
func (s *Service) ContradictionSweep() (SweepReport, error) {
	all, err := s.store.ListDecisions()
	if err != nil {
		return SweepReport{}, err
	}
	scopes, err := s.store.ListDecisionScopes()
	if err != nil {
		return SweepReport{}, err
	}
	scopesBy := map[string][]string{}
	for _, sc := range scopes {
		scopesBy[sc.DecisionID] = append(scopesBy[sc.DecisionID], sc.Pattern)
	}
	rels, err := s.store.ListDecisionRelations()
	if err != nil {
		return SweepReport{}, err
	}
	related := map[string]bool{}
	for _, r := range rels {
		switch r.Kind {
		case store.RelKindConstrains, store.RelKindRefines, store.RelKindConflictsWith, store.RelKindDependsOn, store.RelKindSupersedes:
			related[r.FromID+"\x00"+r.ToID] = true
			related[r.ToID+"\x00"+r.FromID] = true
		}
	}
	byID := map[string]store.Decision{}
	var accepted []store.Decision
	for _, d := range all {
		byID[d.ID] = d
		if d.Lifecycle == store.LifecycleAccepted {
			accepted = append(accepted, d)
		}
	}
	isAncestor := func(a, b store.Decision) bool {
		seen := map[string]bool{}
		for cur := b; cur.ParentID != "" && !seen[cur.ParentID]; {
			seen[cur.ParentID] = true
			if cur.ParentID == a.ID {
				return true
			}
			parent, ok := byID[cur.ParentID]
			if !ok {
				return false
			}
			cur = parent
		}
		return false
	}
	sort.Slice(accepted, func(i, j int) bool { return shortLabel(accepted[i]) < shortLabel(accepted[j]) })

	var findings []SweepFinding
	for i := 0; i < len(accepted); i++ {
		for j := i + 1; j < len(accepted); j++ {
			a, b := accepted[i], accepted[j]
			shared, cues, score, strong := polarityEvidence(
				a.Title+" "+a.Rule, b.Title+" "+b.Rule)
			if score < 43 {
				continue
			}
			// Scope gate: declared scopes must overlap. A decision
			// with no declared scope is treated as unknown (score
			// penalty, noted), not as governing everything.
			var overlaps []string
			for _, pa := range scopesBy[a.ID] {
				for _, pb := range scopesBy[b.ID] {
					if ScopesOverlap(pa, pb) {
						overlaps = append(overlaps, pa+" ∩ "+pb)
					}
				}
			}
			sort.Strings(overlaps)
			if len(scopesBy[a.ID]) > 0 && len(scopesBy[b.ID]) > 0 && len(overlaps) == 0 {
				continue
			}
			if len(overlaps) == 0 {
				score -= 10
				overlaps = []string{"(no declared scope on one side)"}
				if score < 43 {
					continue
				}
			}
			if (related[a.ID+"\x00"+b.ID] || isAncestor(a, b) || isAncestor(b, a)) && !strong {
				continue
			}
			findings = append(findings, SweepFinding{
				Kind: "decision_decision",
				ARef: shortLabel(a), ATitle: a.Title,
				BRef: shortLabel(b), BTitle: b.Title,
				Score: score, Severity: sweepSeverity(score),
				SharedTerms: shared, PolarityCues: cues, ScopeOverlaps: overlaps,
				Summary: fmt.Sprintf("%s (%s) and %s (%s) may contradict: %s; shared subject: %s",
					shortLabel(a), a.Title, shortLabel(b), b.Title,
					strings.Join(cues, "; "), strings.Join(shared, ", ")),
				Remedy: "read both rules; if they compose, relate refines/depends_on; if one wins, supersede/retire the other (propose when user-authority); narrow applies_to if subjects differ",
			})
		}
	}

	// #43: active discoveries/assumptions vs governing rules.
	discoveries, err := s.store.ListDiscoveries()
	if err != nil {
		return SweepReport{}, err
	}
	assumptions, err := s.store.ListAssumptions()
	if err != nil {
		return SweepReport{}, err
	}
	type reality struct {
		kind, ref, title, text string
	}
	var realities []reality
	for _, d := range discoveries {
		if d.Status == store.StatusActive {
			realities = append(realities, reality{"discovery_decision", "discovery:" + shortIDOr(d.ID), d.Title, d.Title + " " + d.Body})
		}
	}
	for _, a := range assumptions {
		if a.Status == store.StatusActive {
			realities = append(realities, reality{"assumption_decision", "assumption:" + shortIDOr(a.ID), a.Title, a.Title + " " + a.Body})
		}
	}
	for _, r := range realities {
		for _, d := range accepted {
			shared, cues, score, _ := polarityEvidence(r.text, d.Title+" "+d.Rule)
			// Reality cue: discovery reports breakage/impossibility
			// about the rule's subject even without antonyms.
			if score == 0 {
				rTok := sweepTokens(r.text)
				if cue, ok := sweepHasAny(rTok, sweepRealityCues); ok && len(shared) >= 2 {
					cues = []string{fmt.Sprintf("reality cue %q against governing rule", cue)}
					score = 30 + min(len(shared), 5)*4
				}
			}
			if score < 40 || len(shared) == 0 {
				continue
			}
			findings = append(findings, SweepFinding{
				Kind: r.kind,
				ARef: r.ref, ATitle: r.title,
				BRef: shortLabel(d), BTitle: d.Title,
				Score: score, Severity: sweepSeverity(score),
				SharedTerms: shared, PolarityCues: cues,
				Summary: fmt.Sprintf("%s (%s) may contradict governing %s (%s): %s; shared subject: %s",
					r.ref, r.title, shortLabel(d), d.Title,
					strings.Join(cues, "; "), strings.Join(shared, ", ")),
				Remedy: "verify reality; if the rule is wrong, propose/supersede it with this as why; if the finding is stale, update/retire the discovery/assumption",
			})
		}
	}

	for _, d := range accepted {
		if f := ScreenInjection(d.Title + "\n" + d.Rule + "\n" + d.Body); f.Level != "none" {
			findings = append(findings, SweepFinding{
				Kind: "injection", ARef: shortLabel(d), ATitle: d.Title,
				Score: f.Score, Severity: map[string]string{"high": "high", "low": "low"}[f.Level],
				SharedTerms: []string{}, PolarityCues: f.Signals,
				Summary: shortLabel(d) + " carries instruction-like content (" + strings.Join(f.Signals, ", ") + ")",
				Remedy:  "review provenance; retire or supersede if untrusted; user accept overrides quarantine",
			})
		}
	}
	sort.Slice(findings, func(i, j int) bool {
		if findings[i].Score != findings[j].Score {
			return findings[i].Score > findings[j].Score
		}
		if findings[i].ARef != findings[j].ARef {
			return findings[i].ARef < findings[j].ARef
		}
		return findings[i].BRef < findings[j].BRef
	})
	if findings == nil {
		findings = []SweepFinding{}
	}
	return SweepReport{
		Findings: findings,
		Count:    len(findings),
		Scanned: map[string]int{
			"accepted_decisions": len(accepted),
			"discoveries":        len(discoveries),
			"assumptions":        len(assumptions),
		},
		Note: "advisory lexical sweep (deterministic, no LLM); absence of findings is not proof of consistency; nothing was changed",
	}, nil
}

func shortIDOr(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}
