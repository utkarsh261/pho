package highlight_test

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/utkarsh261/pho/internal/domain"
	"github.com/utkarsh261/pho/internal/highlight"
	tu "github.com/utkarsh261/pho/internal/testutil"
)

var now = time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

func days(n float64) time.Time { return now.Add(-time.Duration(n * 24 * float64(time.Hour))) }

func names(hits []highlight.Hit) []string {
	var out []string
	for _, h := range hits {
		out = append(out, h.Name)
	}
	return out
}

func badges(hits []highlight.Hit) []string {
	var out []string
	for _, h := range hits {
		out = append(out, h.Badge)
	}
	return out
}

func fresh(opts ...func(*domain.PullRequestSummary)) domain.PullRequestSummary {
	base := []func(*domain.PullRequestSummary){tu.WithUpdatedAt(days(0.1)), tu.WithCIStatus(domain.CIStatusPending)}
	return tu.PR(1, append(base, opts...)...)
}

func TestDefaults(t *testing.T) {
	ready := []func(*domain.PullRequestSummary){
		tu.WithReviewDecision(domain.ReviewDecisionApproved), tu.WithCIStatus(domain.CIStatusSuccess), tu.WithMergeable("MERGEABLE"),
		tu.WithMergeStatus("CLEAN", false),
	}
	with := func(extra ...func(*domain.PullRequestSummary)) []func(*domain.PullRequestSummary) {
		return append(append([]func(*domain.PullRequestSummary){}, ready...), extra...)
	}
	cases := []struct {
		name string
		tab  domain.DashboardTab
		pr   domain.PullRequestSummary
		want []string
	}{
		{"nothing", domain.TabMyPRs, fresh(), nil},
		{"conflict", domain.TabMyPRs, fresh(tu.WithMergeable("CONFLICTING")), []string{"conflict"}},
		{"mergeable unknown", domain.TabMyPRs, fresh(tu.WithMergeable("UNKNOWN")), nil},
		{"mergeable unfetched", domain.TabMyPRs, fresh(ready[:2]...), nil},
		{"ready needs merge status", domain.TabMyPRs, fresh(ready[:3]...), nil},
		{"ready with hooks", domain.TabMyPRs, fresh(with(tu.WithMergeStatus("HAS_HOOKS", false))...), []string{"ready"}},
		{"not ready: blocked", domain.TabMyPRs, fresh(with(tu.WithMergeStatus("BLOCKED", false))...), nil},
		{"not ready: behind", domain.TabMyPRs, fresh(with(tu.WithMergeStatus("BEHIND", false))...), nil},
		{"not ready: unstable", domain.TabMyPRs, fresh(with(tu.WithMergeStatus("UNSTABLE", false))...), nil},
		{"not ready: merge state unknown", domain.TabMyPRs, fresh(with(tu.WithMergeStatus("UNKNOWN", false))...), nil},
		{
			"not ready: merge status is for an older head", domain.TabMyPRs,
			fresh(with(tu.WithHeadOID("aaa"), tu.WithMergeStatus("CLEAN", false), tu.WithHeadOID("bbb"))...),
			nil,
		},
		{
			"not ready: checks not started", domain.TabMyPRs,
			fresh(with(tu.WithCIStatus(domain.CIStatusNone), tu.WithMergeStatus("CLEAN", true))...),
			nil,
		},
		{"ready", domain.TabMyPRs, fresh(ready...), []string{"ready"}},
		{"ready without checks", domain.TabMyPRs, fresh(with(tu.WithCIStatus(domain.CIStatusNone))...), []string{"ready"}},
		{"not ready: checks failing", domain.TabMyPRs, fresh(with(tu.WithCIStatus(domain.CIStatusFailure))...), nil},
		{"not ready: checks running", domain.TabMyPRs, fresh(with(tu.WithCIStatus(domain.CIStatusPending))...), nil},
		{"not ready: draft", domain.TabMyPRs, fresh(with(tu.WithDraft(true))...), nil},
		{"not ready: review required", domain.TabMyPRs, fresh(with(tu.WithReviewDecision(domain.ReviewDecisionReviewRequired))...), nil},
		{
			"ready without required reviews", domain.TabMyPRs,
			fresh(with(tu.WithReviewDecision(domain.ReviewDecisionNone), tu.WithLatestReview("bob", "APPROVED", now))...),
			[]string{"ready"},
		},
		{
			"not ready: a reviewer still wants changes", domain.TabMyPRs,
			fresh(with(tu.WithReviewDecision(domain.ReviewDecisionNone),
				tu.WithLatestReview("bob", "APPROVED", now), tu.WithLatestReview("carol", "CHANGES_REQUESTED", now))...),
			nil,
		},
		{"not ready: no decision, no reviews", domain.TabMyPRs, fresh(with(tu.WithReviewDecision(domain.ReviewDecisionNone))...), nil},
		{"idle 4.9 days", domain.TabMyPRs, fresh(tu.WithUpdatedAt(days(4.9))), nil},
		{"idle 5 days", domain.TabMyPRs, fresh(tu.WithUpdatedAt(days(5))), []string{"stale"}},
		{"updated in the future", domain.TabMyPRs, fresh(tu.WithUpdatedAt(now.Add(time.Hour))), nil},
		{"no update time", domain.TabMyPRs, fresh(tu.WithUpdatedAt(time.Time{})), nil},
		{"999 lines", domain.TabMyPRs, fresh(tu.WithSize(900, 99)), nil},
		{"1000 lines", domain.TabMyPRs, fresh(tu.WithSize(900, 100)), []string{"large"}},
		{"stale only on my PRs", domain.TabAll, fresh(tu.WithUpdatedAt(days(9))), nil},
		{"large on every tab", domain.CustomTabID("Team"), fresh(tu.WithSize(1900, 0)), []string{"large"}},
		{"merged PRs never match", domain.TabMyPRs, fresh(tu.WithState(domain.PRStateMerged), tu.WithSize(1900, 0)), nil},
		{"closed PRs never match", domain.TabMyPRs, fresh(tu.WithState(domain.PRStateClosed), tu.WithMergeable("CONFLICTING")), nil},
		{
			"priority order", domain.TabMyPRs,
			fresh(tu.WithSize(1900, 0), tu.WithUpdatedAt(days(30)), tu.WithMergeable("CONFLICTING")),
			[]string{"conflict", "stale", "large"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := names(highlight.Match(highlight.Defaults(), c.tab, c.pr, now))
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
		})
	}
}

func TestBadgeText(t *testing.T) {
	pr := fresh(tu.WithUpdatedAt(days(6.5)), tu.WithSize(1812, 0))
	got := badges(highlight.Match(highlight.Defaults(), domain.TabMyPRs, pr, now))
	if want := []string{"idle 6d", "1.8k lines"}; !reflect.DeepEqual(got, want) {
		t.Errorf("badges = %v, want %v", got, want)
	}
	for n, want := range map[int]string{999: "999 lines", 1000: "1k lines", 1250: "1.2k lines", 9999: "10k lines", 14200: "14k lines"} {
		got := badges(highlight.Match([]highlight.Rule{{Name: "size", Badge: "{lines} lines", Lines: 1}}, domain.TabAll, fresh(tu.WithSize(n, 0)), now))
		if len(got) != 1 || got[0] != want {
			t.Errorf("%d lines: badge %v, want %q", n, got, want)
		}
	}
}

func TestReasons(t *testing.T) {
	pr := fresh(tu.WithUpdatedAt(days(6)), tu.WithSize(1500, 12), tu.WithMergeable("CONFLICTING"))
	got := map[string]string{}
	for _, h := range highlight.Match(highlight.Defaults(), domain.TabMyPRs, pr, now) {
		got[h.Name] = h.Reason
	}
	want := map[string]string{
		"conflict": "merge conflict",
		"stale":    "no activity for 6d (≥ 5d)",
		"large":    "1512 lines changed (≥ 1000)",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("reasons = %v, want %v", got, want)
	}
}

func TestCustomConditions(t *testing.T) {
	yes, no := true, false
	approved := domain.ReviewDecisionApproved
	cases := []struct {
		name string
		rule highlight.Rule
		pr   domain.PullRequestSummary
		want bool
	}{
		{"label matches any case", highlight.Rule{Label: "Needs-Docs"}, fresh(tu.WithLabels("bug", "needs-docs")), true},
		{"label missing", highlight.Rule{Label: "needs-docs"}, fresh(tu.WithLabels("bug")), false},
		{"ci failure", highlight.Rule{CI: []domain.CIStatus{domain.CIStatusFailure}}, fresh(tu.WithCIStatus(domain.CIStatusFailure)), true},
		{"ci failure covers error", highlight.Rule{CI: []domain.CIStatus{domain.CIStatusFailure}}, fresh(tu.WithCIStatus(domain.CIStatusError)), true},
		{"ci failure vs pending", highlight.Rule{CI: []domain.CIStatus{domain.CIStatusFailure}}, fresh(), false},
		{"draft", highlight.Rule{Draft: &yes}, fresh(tu.WithDraft(true)), true},
		{"not draft", highlight.Rule{Draft: &no}, fresh(tu.WithDraft(true)), false},
		{"review", highlight.Rule{Review: &approved}, fresh(tu.WithReviewDecision(approved)), true},
		{"all conditions must hold", highlight.Rule{Label: "bug", Lines: 100}, fresh(tu.WithLabels("bug"), tu.WithSize(10, 0)), false},
		{"all conditions hold", highlight.Rule{Label: "bug", Lines: 100}, fresh(tu.WithLabels("bug"), tu.WithSize(100, 0)), true},
		{"tab scope", highlight.Rule{Label: "bug", Tabs: []domain.DashboardTab{domain.CustomTabID("Team")}}, fresh(tu.WithLabels("bug")), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.rule.Name, c.rule.Badge = "x", "x"
			got := len(highlight.Match([]highlight.Rule{c.rule}, domain.TabMyPRs, c.pr, now)) == 1
			if got != c.want {
				t.Errorf("matched = %v, want %v", got, c.want)
			}
		})
	}
}

func TestDefaultsAreFreshCopies(t *testing.T) {
	a := highlight.Defaults()
	a[0].Tabs[0] = domain.TabAll
	*a[1].Draft = true
	b := highlight.Defaults()
	if b[0].Tabs[0] != domain.TabMyPRs || *b[1].Draft {
		t.Fatal("Defaults shares state between calls")
	}
}

func TestNeedsMergeStatus(t *testing.T) {
	candidate := fresh(tu.WithReviewDecision(domain.ReviewDecisionApproved), tu.WithCIStatus(domain.CIStatusSuccess), tu.WithMergeable("MERGEABLE"))
	cases := []struct {
		name string
		tab  domain.DashboardTab
		pr   domain.PullRequestSummary
		want bool
	}{
		{"meets the rest of ready", domain.TabMyPRs, candidate, true},
		{"already fetched still counts", domain.TabMyPRs, func() domain.PullRequestSummary { p := candidate; tu.WithMergeStatus("CLEAN", false)(&p); return p }(), true},
		{"ready isn't on this tab", domain.TabAll, candidate, false},
		{"fails another condition", domain.TabMyPRs, fresh(tu.WithReviewDecision(domain.ReviewDecisionApproved), tu.WithCIStatus(domain.CIStatusFailure), tu.WithMergeable("MERGEABLE")), false},
		{"conflicting", domain.TabMyPRs, fresh(tu.WithReviewDecision(domain.ReviewDecisionApproved), tu.WithMergeable("CONFLICTING")), false},
		{"mergeability not worked out yet", domain.TabMyPRs, fresh(tu.WithReviewDecision(domain.ReviewDecisionApproved), tu.WithCIStatus(domain.CIStatusSuccess), tu.WithMergeable("UNKNOWN")), true},
		{"closed", domain.TabMyPRs, func() domain.PullRequestSummary { p := candidate; p.State = domain.PRStateClosed; return p }(), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := highlight.NeedsMergeStatus(highlight.Defaults(), c.tab, c.pr, now); got != c.want {
				t.Errorf("NeedsMergeStatus = %v, want %v", got, c.want)
			}
		})
	}
	if !highlight.UsesMergeStatus(highlight.Defaults()) {
		t.Error("the built-ins need merge status")
	}
	if highlight.UsesMergeStatus([]highlight.Rule{{Name: "x", Label: "a"}}) {
		t.Error("a label rule doesn't need merge status")
	}
}

// The list often says UNKNOWN for a PR's mergeability; the merge status
// fetched for the same head settles it.
func TestMergeStatusSettlesMergeable(t *testing.T) {
	base := []func(*domain.PullRequestSummary){tu.WithReviewDecision(domain.ReviewDecisionApproved), tu.WithCIStatus(domain.CIStatusSuccess), tu.WithMergeable("UNKNOWN")}
	at := func(mergeable, state, head string) domain.PullRequestSummary {
		p := fresh(base...)
		p.HeadRefOID = "h"
		p.MergeStatus = &domain.MergeStatus{HeadOID: head, State: state, Mergeable: mergeable}
		return p
	}
	names := func(p domain.PullRequestSummary) []string {
		var out []string
		for _, h := range highlight.Match(highlight.Defaults(), domain.TabMyPRs, p, now) {
			out = append(out, h.Name)
		}
		return out
	}
	if got := names(at("MERGEABLE", "CLEAN", "h")); !slices.Contains(got, "ready") {
		t.Errorf("mergeable per merge status: %v", got)
	}
	if got := names(at("CONFLICTING", "DIRTY", "h")); !slices.Contains(got, "conflict") || slices.Contains(got, "ready") {
		t.Errorf("conflicting per merge status: %v", got)
	}
	if got := names(at("MERGEABLE", "CLEAN", "other")); slices.Contains(got, "ready") {
		t.Errorf("another head's answer used: %v", got)
	}
}

func TestMergeStateRule(t *testing.T) {
	blocked := highlight.Rule{Name: "blocked", Badge: "blocked", Merge: []string{"BLOCKED"}}
	pr := fresh(tu.WithMergeStatus("BLOCKED", false))
	hits := highlight.Match([]highlight.Rule{blocked}, domain.TabAll, pr, now)
	if len(hits) != 1 || hits[0].Reason != "merging is blocked by branch protection" {
		t.Fatalf("hits = %+v", hits)
	}
	if hits := highlight.Match([]highlight.Rule{blocked}, domain.TabAll, fresh(), now); len(hits) != 0 {
		t.Fatalf("matched without merge status: %+v", hits)
	}
}
