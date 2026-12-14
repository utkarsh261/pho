// Package highlight flags dashboard PRs that match user-tunable conditions.
package highlight

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/utkarsh261/pho/internal/domain"
)

type Tone string

const (
	ToneSuccess Tone = "success"
	ToneWarning Tone = "warning"
	ToneError   Tone = "error"
	ToneMuted   Tone = "muted"
)

var Tones = []Tone{ToneSuccess, ToneWarning, ToneError, ToneMuted}

// Rule flags open PRs that meet every condition it sets. Zero or nil
// conditions are unset.
type Rule struct {
	Name  string
	Badge string // may hold {idle} and {lines}
	Tone  Tone
	Tabs  []domain.DashboardTab // empty: every tab

	Days     int               // idle for at least this many days
	Lines    int               // additions + deletions at least this
	CI       []domain.CIStatus // any of
	Review   *domain.ReviewDecision
	Conflict *bool // true: conflicting; false: known mergeable
	Draft    *bool
	Label    string // case-insensitive
}

func (r Rule) HasCondition() bool {
	return r.Days > 0 || r.Lines > 0 || r.CI != nil || r.Review != nil ||
		r.Conflict != nil || r.Draft != nil || r.Label != ""
}

func ptr[T any](v T) *T { return &v }

// Defaults are the built-in rules, in priority order.
func Defaults() []Rule {
	mine := []domain.DashboardTab{domain.TabMyPRs}
	return []Rule{
		{Name: "conflict", Badge: "conflict", Tone: ToneError, Tabs: mine, Conflict: ptr(true)},
		{
			Name: "ready", Badge: "ready", Tone: ToneSuccess, Tabs: mine,
			Draft: ptr(false), Review: ptr(domain.ReviewDecisionApproved),
			CI: []domain.CIStatus{domain.CIStatusSuccess, domain.CIStatusNone}, Conflict: ptr(false),
		},
		{Name: "stale", Badge: "idle {idle}", Tone: ToneWarning, Tabs: mine, Days: 5},
		{Name: "large", Badge: "{lines} lines", Tone: ToneMuted, Lines: 1000},
	}
}

// Hit is one rule a PR matched.
type Hit struct {
	Name   string
	Badge  string
	Tone   Tone
	Reason string
}

// Match returns the rules pr meets on tab, in rule order.
func Match(rules []Rule, tab domain.DashboardTab, pr domain.PullRequestSummary, now time.Time) []Hit {
	if pr.State != domain.PRStateOpen || len(rules) == 0 {
		return nil
	}
	var hits []Hit
	for _, r := range rules {
		if !onTab(r.Tabs, tab) {
			continue
		}
		reasons, ok := r.check(pr, now)
		if !ok {
			continue
		}
		hits = append(hits, Hit{
			Name:   r.Name,
			Badge:  expand(r.Badge, pr, now),
			Tone:   r.Tone,
			Reason: strings.Join(reasons, ", "),
		})
	}
	return hits
}

func onTab(tabs []domain.DashboardTab, tab domain.DashboardTab) bool {
	return len(tabs) == 0 || slices.Contains(tabs, tab)
}

func (r Rule) check(pr domain.PullRequestSummary, now time.Time) ([]string, bool) {
	var why []string
	if r.Days > 0 {
		d, ok := idleDays(pr, now)
		if !ok || d < r.Days {
			return nil, false
		}
		why = append(why, fmt.Sprintf("no activity for %dd (≥ %dd)", d, r.Days))
	}
	if r.Lines > 0 {
		n := pr.Additions + pr.Deletions
		if n < r.Lines {
			return nil, false
		}
		why = append(why, fmt.Sprintf("%d lines changed (≥ %d)", n, r.Lines))
	}
	if r.CI != nil {
		hit := false
		for _, s := range r.CI {
			hit = hit || pr.CIStatus == s || (s == domain.CIStatusFailure && pr.CIStatus == domain.CIStatusError)
		}
		if !hit {
			return nil, false
		}
		why = append(why, ciReason(pr.CIStatus))
	}
	if r.Review != nil {
		d := reviewDecision(pr)
		if d != *r.Review {
			return nil, false
		}
		why = append(why, strings.ToLower(strings.ReplaceAll(string(d), "_", " ")))
	}
	if r.Conflict != nil {
		want := "MERGEABLE"
		if *r.Conflict {
			want = "CONFLICTING"
		}
		if pr.Mergeable != want {
			return nil, false
		}
		why = append(why, map[bool]string{true: "merge conflict", false: "mergeable"}[*r.Conflict])
	}
	if r.Draft != nil {
		if pr.IsDraft != *r.Draft {
			return nil, false
		}
		if pr.IsDraft {
			why = append(why, "draft")
		}
	}
	if r.Label != "" {
		if !hasLabel(pr.Labels, r.Label) {
			return nil, false
		}
		why = append(why, "labelled "+r.Label)
	}
	return why, true
}

// reviewDecision falls back to the latest reviews when GitHub gives no
// decision, as it does on repos that don't require reviews.
func reviewDecision(pr domain.PullRequestSummary) domain.ReviewDecision {
	if pr.ReviewDecision != domain.ReviewDecisionNone {
		return pr.ReviewDecision
	}
	d := domain.ReviewDecisionNone
	for _, r := range pr.LatestReviews {
		switch domain.ReviewDecision(r.State) {
		case domain.ReviewDecisionChangesRequested:
			return domain.ReviewDecisionChangesRequested
		case domain.ReviewDecisionApproved:
			d = domain.ReviewDecisionApproved
		}
	}
	return d
}

func idleDays(pr domain.PullRequestSummary, now time.Time) (int, bool) {
	if pr.UpdatedAt.IsZero() || now.Before(pr.UpdatedAt) {
		return 0, false
	}
	return int(now.Sub(pr.UpdatedAt) / (24 * time.Hour)), true
}

func ciReason(s domain.CIStatus) string {
	switch s {
	case domain.CIStatusSuccess:
		return "checks passing"
	case domain.CIStatusPending:
		return "checks running"
	case domain.CIStatusFailure, domain.CIStatusError:
		return "checks failing"
	}
	return "no checks"
}

func hasLabel(labels []domain.Label, name string) bool {
	for _, l := range labels {
		if strings.EqualFold(l.Name, name) {
			return true
		}
	}
	return false
}

func expand(badge string, pr domain.PullRequestSummary, now time.Time) string {
	if !strings.Contains(badge, "{") {
		return badge
	}
	idle := ""
	if d, ok := idleDays(pr, now); ok {
		idle = strconv.Itoa(d) + "d"
	}
	return strings.NewReplacer("{idle}", idle, "{lines}", compact(pr.Additions+pr.Deletions)).Replace(badge)
}

// compact keeps line counts short: 812, 1.2k, 14k.
func compact(n int) string {
	switch {
	case n < 1000:
		return strconv.Itoa(n)
	case n < 10000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1000), ".0") + "k"
	}
	return strconv.Itoa(n/1000) + "k"
}
