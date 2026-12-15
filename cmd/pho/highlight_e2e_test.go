package main

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/utkarsh261/pho/internal/domain"
	"github.com/utkarsh261/pho/internal/testutil/fakegh"
)

// flaggedPRs makes every PR the viewer's, recent and unremarkable, then
// gives one PR each built-in condition plus a label. Branches name the rows.
func flaggedPRs(prs []domain.PullRequestSummary) {
	now := time.Now()
	for i := range prs {
		p := &prs[i]
		p.Author, p.IsDraft, p.Labels, p.LabelCount = "octocat", false, nil, 0
		p.UpdatedAt = now.Add(-time.Duration(i+1) * time.Minute)
		p.Additions, p.Deletions = 10, 2
		p.CIStatus, p.ReviewDecision, p.Mergeable = domain.CIStatusPending, domain.ReviewDecisionReviewRequired, ""
		switch i {
		case 0:
			p.Title, p.HeadRefName, p.Mergeable = "conflict change", "feature/row-a", "CONFLICTING"
		case 1:
			p.Title, p.HeadRefName = "ready change", "feature/row-b"
			p.CIStatus, p.ReviewDecision, p.Mergeable = domain.CIStatusSuccess, domain.ReviewDecisionApproved, "MERGEABLE"
		case 2:
			p.Title, p.HeadRefName, p.Additions, p.Deletions = "big change", "feature/row-c", 1700, 200
		case 3:
			p.Title, p.HeadRefName = "docs change", "feature/row-d"
			p.Labels, p.LabelCount = []domain.Label{{Name: "needs-docs", Color: "ededed"}}, 1
		case 4:
			p.Title, p.HeadRefName = "idle change", "feature/row-e"
			p.UpdatedAt = now.Add(-10*24*time.Hour - time.Hour)
		}
	}
}

func (e *customEnv) rowBadges(from int, branch string, want, notWant []string) {
	e.t.Helper()
	line := e.lastLineWith(from, branch)
	if line == "" {
		e.t.Fatalf("no row for %s", branch)
	}
	for _, w := range want {
		if !strings.Contains(line, w) {
			e.t.Errorf("%s row %q: missing %q", branch, line, w)
		}
	}
	for _, w := range notWant {
		if strings.Contains(line, w) {
			e.t.Errorf("%s row %q: unexpected %q", branch, line, w)
		}
	}
}

var builtinBadges = []string{"conflict", "ready", "idle", "lines"}

func except(all []string, keep ...string) []string {
	var out []string
	for _, b := range all {
		if !strings.Contains(strings.Join(keep, " "), b) {
			out = append(out, b)
		}
	}
	return out
}

func TestE2EHighlightDefaults(t *testing.T) {
	e := startCustom(t, customSetup{editPRs: flaggedPRs})
	e.waitText(0, "idle 10d")
	e.waitText(0, "ready")
	rows := map[string][]string{
		"feature/row-a": {"conflict"},
		"feature/row-b": {"ready"},
		"feature/row-c": {"1.9k lines"},
		"feature/row-e": {"idle 10d"},
		"feature/row-d": nil,
	}
	for branch, want := range rows {
		e.rowBadges(0, branch, want, except(builtinBadges, want...))
	}
	// The newest PR is selected, so the preview explains its badge.
	e.waitText(0, "⚑ conflict: merge conflict")

	// All shows only the size rule.
	e.p.Send(tea.KeyMsg{Type: tea.KeyTab})
	from := e.mark()
	e.press("l", "l", "l")
	e.waitText(from, "1.9k lines")
	quiesce(e.srv, 200*time.Millisecond, 10*time.Second)
	e.rowBadges(from, "feature/row-c", []string{"1.9k lines"}, nil)
	for _, branch := range []string{"feature/row-a", "feature/row-b", "feature/row-e"} {
		e.rowBadges(from, branch, nil, builtinBadges)
	}
}

func TestE2EHighlightConfig(t *testing.T) {
	e := startCustom(t, customSetup{editPRs: flaggedPRs, toml: `
[[dashboard.highlights]]
name = "stale"
days = 20

[[dashboard.highlights]]
name = "ready"
enabled = false

[[dashboard.highlights]]
name = "docs"
badge = "docs?"
label = "needs-docs"
tabs = ["my_prs"]
`})
	e.waitText(0, "docs?")
	e.rowBadges(0, "feature/row-e", nil, []string{"idle"})
	e.rowBadges(0, "feature/row-b", nil, []string{"ready"})
	e.rowBadges(0, "feature/row-d", []string{"docs?"}, nil)
	e.rowBadges(0, "feature/row-a", []string{"conflict"}, nil)
	e.rowBadges(0, "feature/row-c", []string{"1.9k lines"}, nil)
}

func TestE2EHighlightOwnRulesOnly(t *testing.T) {
	e := startCustom(t, customSetup{editPRs: flaggedPRs, toml: `
[dashboard]
highlight_defaults = false

[[dashboard.tabs]]
name = "Docs"
query = "label:needs-docs"

[[dashboard.highlights]]
name = "docs"
badge = "docs?"
tone = "muted"
label = "needs-docs"
tabs = ["Docs"]
`})
	e.waitText(0, "feature/row-e")
	for _, branch := range []string{"feature/row-a", "feature/row-b", "feature/row-c", "feature/row-e", "feature/row-d"} {
		e.rowBadges(0, branch, nil, append(builtinBadges, "docs?"))
	}

	e.p.Send(tea.KeyMsg{Type: tea.KeyTab})
	from := e.mark()
	e.press("l", "l", "l", "l", "l")
	e.waitText(from, "docs?")
	e.rowBadges(from, "feature/row-d", []string{"docs?"}, nil)
}

// GitHub's merge state decides ready: a blocked or behind PR isn't, though
// it's approved, green and mergeable.
func TestE2EHighlightReadyFollowsMergeState(t *testing.T) {
	for name, status := range map[string]*domain.MergeStatus{
		"blocked":  {State: "BLOCKED"},
		"behind":   {State: "BEHIND"},
		"unstable": {State: "UNSTABLE"},
	} {
		t.Run(name, func(t *testing.T) {
			e := startCustom(t, customSetup{editPRs: func(prs []domain.PullRequestSummary) {
				flaggedPRs(prs)
				prs[1].MergeStatus = status
			}})
			e.waitText(0, "idle 10d")
			quiesce(e.srv, 200*time.Millisecond, 10*time.Second)
			if n := e.srv.Requests()["graphql MergeStatusQuery"]; n != 1 {
				t.Fatalf("merge status queries = %d, want 1: %s", n, e.srv.Summary())
			}
			e.rowBadges(0, "feature/row-b", nil, []string{"ready"})
			e.rowBadges(0, "feature/row-a", []string{"conflict"}, nil)
		})
	}
}

// A head CI never ran on, as with path-filtered workflows, is ready when
// GitHub says it would merge.
func TestE2EHighlightReadyWithoutChecks(t *testing.T) {
	e := startCustom(t, customSetup{editPRs: func(prs []domain.PullRequestSummary) {
		flaggedPRs(prs)
		prs[1].CIStatus = domain.CIStatusNone
	}})
	e.waitText(0, "ready")
	e.rowBadges(0, "feature/row-b", []string{"ready"}, nil)
}

// GitHub works out mergeability lazily, so the list can say UNKNOWN; the
// merge status settles it.
func TestE2EHighlightReadyWhenListMergeableUnknown(t *testing.T) {
	e := startCustom(t, customSetup{editPRs: func(prs []domain.PullRequestSummary) {
		flaggedPRs(prs)
		prs[1].Mergeable = "UNKNOWN"
		prs[1].MergeStatus = &domain.MergeStatus{State: "CLEAN", Mergeable: "MERGEABLE"}
	}})
	e.waitText(0, "ready")
	e.rowBadges(0, "feature/row-b", []string{"ready"}, nil)
}

// A PR GitHub can't answer for doesn't cost the others in its batch their
// badge, whether GitHub fails just its part of the query or all of it.
func TestE2EHighlightReadyDespiteFailingPR(t *testing.T) {
	for name, how := range map[string]fakegh.MergeFailure{"alone": fakegh.MergeFailsAlone, "query": fakegh.MergeFailsQuery} {
		t.Run(name, func(t *testing.T) {
			var poison int
			e := startCustom(t, customSetup{
				editPRs: func(prs []domain.PullRequestSummary) {
					flaggedPRs(prs)
					prs[3].CIStatus, prs[3].ReviewDecision, prs[3].Mergeable = domain.CIStatusSuccess, domain.ReviewDecisionApproved, "MERGEABLE"
					poison = prs[3].Number
				},
				server: func(s *fakegh.Server) { s.FailMergeStatus(poison, how) },
			})
			e.waitText(0, "ready")
			quiesce(e.srv, 200*time.Millisecond, 10*time.Second)
			e.rowBadges(0, "feature/row-b", []string{"ready"}, nil)
			e.rowBadges(0, "feature/row-d", nil, []string{"ready"})
			want := map[fakegh.MergeFailure]int{fakegh.MergeFailsAlone: 1, fakegh.MergeFailsQuery: 3}[how]
			if n := e.srv.Requests()["graphql MergeStatusQuery"]; n != want {
				t.Errorf("merge status queries = %d, want %d", n, want)
			}
		})
	}
}
