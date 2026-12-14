package dashboard

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/utkarsh261/pho/internal/application/stack"
	"github.com/utkarsh261/pho/internal/domain"
	"github.com/utkarsh261/pho/internal/highlight"
	"github.com/utkarsh261/pho/internal/ui/theme"
)

var flagNow = time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)

// flagged returns a PR matching n of the built-in rules on My PRs:
// conflict, then stale, then large.
func flagged(number, n int) domain.PullRequestSummary {
	pr := makePR(number, "Refactor the session store", "feature/a-rather-long-branch-name")
	pr.UpdatedAt = flagNow.Add(-time.Hour)
	if n >= 1 {
		pr.Mergeable = "CONFLICTING"
	}
	if n >= 2 {
		pr.UpdatedAt = flagNow.Add(-9 * 24 * time.Hour)
	}
	if n >= 3 {
		pr.Additions = 1200
	}
	return pr
}

func flagPanel(th *theme.Theme, width int, prs ...domain.PullRequestSummary) *PRListPanelModel {
	m := NewPRListPanelModel()
	if th != nil {
		m.SetTheme(th)
	}
	m.now = func() time.Time { return flagNow }
	m.SetHighlights(highlight.Defaults())
	m.SetTabSnapshot(domain.TabMyPRs, prs, len(prs), false)
	m.SetActiveTab(domain.TabMyPRs)
	m.SetRect(width, 30)
	return m
}

func TestRowBadges(t *testing.T) {
	t.Parallel()
	want := map[int][]string{
		0: nil,
		1: {"conflict"},
		2: {"conflict", "idle 9d"},
		3: {"conflict", "idle 9d", "+1"},
	}
	for _, th := range []*theme.Theme{theme.Default(), nil} {
		for _, width := range []int{30, 50, 80, 160} {
			for n := 0; n <= 3; n++ {
				for _, selected := range []bool{false, true} {
					name := fmt.Sprintf("themed=%v/width=%d/hits=%d/selected=%v", th != nil, width, n, selected)
					t.Run(name, func(t *testing.T) {
						m := flagPanel(th, width, flagged(7, n), makePR(8, "Other", "b"))
						if selected {
							m.Cursor = 0
						} else {
							m.Cursor = 1
						}
						row := m.renderRow(m.currentPRs()[0], 0)
						line2 := ansi.Strip(row.line2)
						// Unflagged rows keep their old layout, which renderBlock clips.
						if got := lipgloss.Width(row.line2); n > 0 && got > width {
							t.Fatalf("line 2 is %d wide in %d: %q", got, width, line2)
						}
						badges := want[n]
						if th == nil {
							for i, b := range badges {
								badges[i] = "[" + strings.Trim(b, "[]") + "]"
							}
						}
						joined := strings.Join(badges, "  ")
						if n > 0 && !strings.HasSuffix(strings.TrimRight(line2, " "), joined) {
							t.Fatalf("line 2 %q doesn't end with %q", line2, joined)
						}
						if n == 0 && strings.Contains(line2, "conflict") {
							t.Fatalf("unexpected badge: %q", line2)
						}
						// Badges win the space: the branch is cut first.
						if n > 0 && width >= 80 && !strings.Contains(line2, "feature/") {
							t.Fatalf("branch dropped with room to spare: %q", line2)
						}
					})
				}
			}
		}
	}
}

func TestRowBadgesFollowTab(t *testing.T) {
	t.Parallel()
	pr := flagged(7, 3)
	m := flagPanel(theme.Default(), 120, pr)
	m.SetTabSnapshot(domain.TabAll, []domain.PullRequestSummary{pr}, 1, false)
	m.SetActiveTab(domain.TabAll)
	line2 := ansi.Strip(m.renderRow(pr, 0).line2)
	if !strings.HasSuffix(strings.TrimRight(line2, " "), "1.2k lines") || strings.Contains(line2, "conflict") {
		t.Fatalf("All tab should show only the size badge: %q", line2)
	}
}

func TestRowWithoutRulesUnchanged(t *testing.T) {
	t.Parallel()
	pr := flagged(7, 3)
	with := flagPanel(theme.Default(), 80, pr)
	with.SetHighlights(nil)
	bare := NewPRListPanelModel()
	bare.SetTheme(theme.Default())
	bare.now = with.now
	bare.SetTabSnapshot(domain.TabMyPRs, []domain.PullRequestSummary{pr}, 1, false)
	bare.SetRect(80, 30)
	if a, b := with.View(), bare.View(); a != b {
		t.Fatalf("no rules should render as before:\n%s\nvs\n%s", a, b)
	}
}

func TestStackedRowBadges(t *testing.T) {
	t.Parallel()
	prs := stackedPRs()
	for i := range prs {
		prs[i].UpdatedAt = flagNow.Add(-time.Hour)
	}
	prs[0].Mergeable = "CONFLICTING" // top of the stack, rail continues below
	prs[2].Additions = 1700          // bottom, with the "onto main" note
	for _, width := range []int{40, 70, 120} {
		m := flagPanel(theme.Default(), width, prs...)
		m.SetStacks(stack.Build(prs))
		for i, want := range map[int]string{0: "conflict", 2: "1.7k lines"} {
			row := m.renderRow(m.currentPRs()[i], i)
			line2 := ansi.Strip(row.line2)
			if lipgloss.Width(row.line2) > width {
				t.Fatalf("width %d row %d: line 2 overflows: %q", width, i, line2)
			}
			if !strings.HasSuffix(strings.TrimRight(line2, " "), want) {
				t.Fatalf("width %d row %d: %q doesn't end with %q", width, i, line2, want)
			}
			if !strings.ContainsAny(line2, "│╰") {
				t.Fatalf("width %d row %d: rail lost: %q", width, i, line2)
			}
		}
	}
}

func TestPreviewExplainsHighlights(t *testing.T) {
	t.Parallel()
	for _, th := range []*theme.Theme{theme.Default(), nil} {
		p := NewPreviewPanelModel()
		if th != nil {
			p.SetTheme(th)
		}
		p.now = func() time.Time { return flagNow }
		p.SetHighlights(highlight.Defaults())
		p.SetRect(70, 60)

		pr := flagged(7, 3)
		p.Update(SelectPRMsg{Tab: domain.TabMyPRs, Repo: pr.Repo, Number: pr.Number, Summary: pr})
		view := ansi.Strip(p.View())
		for _, want := range []string{"conflict: merge conflict", "stale: no activity for 9d (≥ 5d)", "large: 1200 lines changed (≥ 1000)"} {
			if !strings.Contains(view, want) {
				t.Errorf("themed=%v: preview missing %q:\n%s", th != nil, want, view)
			}
		}

		p.Update(SelectPRMsg{Tab: domain.TabAll, Repo: pr.Repo, Number: pr.Number, Summary: pr})
		if view := ansi.Strip(p.View()); strings.Contains(view, "merge conflict") || !strings.Contains(view, "1200 lines changed") {
			t.Errorf("themed=%v: All tab should explain only the size rule:\n%s", th != nil, view)
		}

		calm := makePR(8, "Calm", "c")
		calm.UpdatedAt = flagNow
		p.Update(SelectPRMsg{Tab: domain.TabMyPRs, Repo: calm.Repo, Number: calm.Number, Summary: calm})
		if view := ansi.Strip(p.View()); strings.Contains(view, "⚑") || strings.Contains(view, "! ") {
			t.Errorf("themed=%v: no reasons expected:\n%s", th != nil, view)
		}
	}
}
