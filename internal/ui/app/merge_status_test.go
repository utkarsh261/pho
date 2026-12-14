package app

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/utkarsh261/pho/internal/application/cmds"
	"github.com/utkarsh261/pho/internal/domain"
	"github.com/utkarsh261/pho/internal/highlight"
	"github.com/utkarsh261/pho/internal/testutil"
)

// readyish is approved, green and mergeable: ready once GitHub says CLEAN.
func readyish(repo string, number int) domain.PullRequestSummary {
	p := pr(repo, number, fmt.Sprintf("PR %d", number))
	p.Mergeable = "MERGEABLE"
	p.HeadRefOID = fmt.Sprintf("head%d", number)
	return p
}

type mergeEnv struct {
	m    *Model
	dash *stubDashboardService
	repo domain.Repository
	now  *time.Time
}

func newMergeEnv(t *testing.T, rules []highlight.Rule, statuses map[int]domain.MergeStatus, prs ...domain.PullRequestSummary) *mergeEnv {
	t.Helper()
	repo := testutil.Repo("acme/alpha")
	now := fixedNow()
	e := &mergeEnv{repo: repo, now: &now}
	snap := dashboardSnapshot(repo, prs...)
	e.m = newTestModelWith([]domain.Repository{repo}, map[string]domain.DashboardSnapshot{repo.FullName: snap}, func(d *Dependencies) {
		d.Highlights = rules
		d.Now = func() time.Time { return *e.now }
	})
	e.dash = e.m.deps.Dashboard.(*stubDashboardService)
	e.m.mergeRetryDelay = time.Millisecond
	e.dash.mergeStatus = statuses
	e.send(tea.WindowSizeMsg{Width: 160, Height: 40})
	e.send(cmdsReposDiscovered([]domain.Repository{repo}))
	e.send(cmdsDashboardLoaded(repo.FullName, snap, false, nil))
	return e
}

// send runs msg and every command it leads to, except timers.
func (e *mergeEnv) send(msg tea.Msg) {
	_, cmd := e.m.Update(msg)
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		for _, out := range flattenCmd(c) {
			switch out.(type) {
			case mergeStatusRetry:
				continue // tests send it themselves
			}
			if _, next := e.m.Update(out); next != nil {
				queue = append(queue, next)
			}
		}
	}
}

func (e *mergeEnv) row(number int) string {
	lines := strings.Split(ansi.Strip(e.m.prList.View()), "\n")
	for i, l := range lines {
		if strings.Contains(l, fmt.Sprintf("#%d ", number)) && i+1 < len(lines) {
			return lines[i+1]
		}
	}
	return ""
}

func TestMergeStatusFetchedOnlyForCandidates(t *testing.T) {
	failing := readyish("acme/alpha", 2)
	failing.CIStatus = domain.CIStatusFailure
	unreviewed := readyish("acme/alpha", 3)
	unreviewed.ReviewDecision = domain.ReviewDecisionReviewRequired
	conflicting := readyish("acme/alpha", 4)
	conflicting.Mergeable = "CONFLICTING"
	e := newMergeEnv(t, highlight.Defaults(), map[int]domain.MergeStatus{1: {State: "CLEAN", HeadOID: "head1"}},
		readyish("acme/alpha", 1), failing, unreviewed, conflicting)

	if want := [][]int{{1}}; !reflect.DeepEqual(e.dash.mergeStatusCalls, want) {
		t.Fatalf("fetched %v, want %v", e.dash.mergeStatusCalls, want)
	}
	if row := e.row(1); !strings.Contains(row, "ready") {
		t.Errorf("#1 not ready: %q", row)
	}
	for _, n := range []int{2, 3, 4} {
		if row := e.row(n); strings.Contains(row, "ready") {
			t.Errorf("#%d ready: %q", n, row)
		}
	}
}

func TestMergeStatusDecidesReady(t *testing.T) {
	for state, want := range map[string]bool{"CLEAN": true, "HAS_HOOKS": true, "BLOCKED": false, "BEHIND": false, "UNSTABLE": false, "UNKNOWN": false} {
		t.Run(state, func(t *testing.T) {
			e := newMergeEnv(t, highlight.Defaults(), map[int]domain.MergeStatus{1: {State: state, HeadOID: "head1"}}, readyish("acme/alpha", 1))
			if got := strings.Contains(e.row(1), "ready"); got != want {
				t.Errorf("ready = %v, want %v: %q", got, want, e.row(1))
			}
		})
	}
}

func TestMergeStatusChecksNotStarted(t *testing.T) {
	p := readyish("acme/alpha", 1)
	p.CIStatus = domain.CIStatusNone
	e := newMergeEnv(t, highlight.Defaults(), map[int]domain.MergeStatus{1: {State: "CLEAN", HeadOID: "head1", ChecksPending: true}}, p)
	if row := e.row(1); strings.Contains(row, "ready") {
		t.Errorf("ready before checks started: %q", row)
	}
}

func TestMergeStatusFreshness(t *testing.T) {
	p := readyish("acme/alpha", 1)
	e := newMergeEnv(t, highlight.Defaults(), map[int]domain.MergeStatus{1: {State: "CLEAN", HeadOID: "head1"}}, p)
	calls := func() int { return len(e.dash.mergeStatusCalls) }
	if calls() != 1 {
		t.Fatalf("calls = %d", calls())
	}

	// The same list again, say from the cache: the answer still holds.
	e.send(cmdsDashboardLoaded(e.repo.FullName, dashboardSnapshot(e.repo, p), true, nil))
	if calls() != 1 {
		t.Fatalf("refetched for an unchanged list: %d calls", calls())
	}

	// A refetched list may come with a moved base.
	*e.now = e.now.Add(time.Minute)
	snap := dashboardSnapshot(e.repo, p)
	snap.FetchedAt = *e.now
	e.send(cmdsDashboardLoaded(e.repo.FullName, snap, false, nil))
	if calls() != 2 {
		t.Fatalf("not refetched for a newer list: %d calls", calls())
	}

	// A push makes the answer stale until it's asked again.
	pushed := p
	pushed.HeadRefOID = "head1b"
	e.dash.mergeStatus = map[int]domain.MergeStatus{1: {State: "BLOCKED", HeadOID: "head1b"}}
	e.send(cmdsDashboardLoaded(e.repo.FullName, dashboardSnapshot(e.repo, pushed), true, nil))
	if calls() != 3 {
		t.Fatalf("not refetched after a push: %d calls", calls())
	}
	if row := e.row(1); strings.Contains(row, "ready") {
		t.Errorf("still ready after the push: %q", row)
	}

	// Past the TTL it's asked again even for the same list.
	*e.now = e.now.Add(mergeStatusTTL + time.Second)
	e.send(cmdsDashboardLoaded(e.repo.FullName, dashboardSnapshot(e.repo, pushed), true, nil))
	if calls() != 4 {
		t.Fatalf("not refetched past the TTL: %d calls", calls())
	}
}

func TestMergeStatusStaleAnswerHidesBadge(t *testing.T) {
	// GitHub answered for an older head than the list shows.
	e := newMergeEnv(t, highlight.Defaults(), map[int]domain.MergeStatus{1: {State: "CLEAN", HeadOID: "older"}}, readyish("acme/alpha", 1))
	if row := e.row(1); strings.Contains(row, "ready") {
		t.Errorf("ready on another head's answer: %q", row)
	}
	// The list is behind GitHub; asking again would get the same answer.
	e.m.markMergeStatusStale()
	e.send(mergeStatusRetry{})
	if got := len(e.dash.mergeStatusCalls); got != 1 {
		t.Fatalf("asked %d times for a head the list doesn't show yet", got)
	}
}

func TestMergeStatusRetriesUnknown(t *testing.T) {
	e := newMergeEnv(t, highlight.Defaults(), map[int]domain.MergeStatus{1: {State: "UNKNOWN", HeadOID: "head1"}}, readyish("acme/alpha", 1))
	for i := 2; i <= mergeStatusRetries; i++ {
		// A list update before the delay doesn't ask again.
		e.m.markMergeStatusStale()
		e.send(mergeStatusRetry{})
		if got := len(e.dash.mergeStatusCalls); got != i-1 {
			t.Fatalf("asked again before the retry delay: %d calls", got)
		}
		*e.now = e.now.Add(e.m.mergeRetryDelay)
		e.send(mergeStatusRetry{})
		if got := len(e.dash.mergeStatusCalls); got != i {
			t.Fatalf("after retry %d: %d calls", i-1, got)
		}
	}
	// Out of retries: wait for the TTL like any other answer.
	if cmd := e.m.handleMergeStatusLoaded(cmds.MergeStatusLoaded{Repo: "acme/alpha", Numbers: []int{1}, Statuses: map[int]domain.MergeStatus{1: {State: "UNKNOWN"}}}); cmd != nil {
		t.Fatal("retry scheduled past the limit")
	}
	*e.now = e.now.Add(time.Second)
	e.send(mergeStatusRetry{})
	if got := len(e.dash.mergeStatusCalls); got != mergeStatusRetries {
		t.Fatalf("asked again past the limit: %d calls", got)
	}

	// Once GitHub knows, the badge shows.
	e.dash.mergeStatus = map[int]domain.MergeStatus{1: {State: "CLEAN", HeadOID: "head1"}}
	*e.now = e.now.Add(mergeStatusTTL + time.Second)
	e.m.markMergeStatusStale()
	e.send(mergeStatusRetry{})
	if row := e.row(1); !strings.Contains(row, "ready") {
		t.Errorf("not ready once known: %q", row)
	}
}

func TestMergeStatusError(t *testing.T) {
	e := newMergeEnv(t, highlight.Defaults(), nil, readyish("acme/alpha", 1))
	e.dash.mergeStatusErr = errors.New("timeout")
	*e.now = e.now.Add(mergeStatusTTL + time.Second)
	e.m.markMergeStatusStale()
	e.send(mergeStatusRetry{})
	if got := len(e.dash.mergeStatusCalls); got != 2 {
		t.Fatalf("calls = %d", got)
	}
	if row := e.row(1); strings.Contains(row, "ready") {
		t.Errorf("ready after an error: %q", row)
	}
	// An error isn't retried on every list update.
	e.m.markMergeStatusStale()
	e.send(mergeStatusRetry{})
	if got := len(e.dash.mergeStatusCalls); got != 2 {
		t.Fatalf("retried straight after an error: %d calls", got)
	}
}

func TestMergeStatusNotFetchedWithoutARuleNeedingIt(t *testing.T) {
	var rules []highlight.Rule
	for _, r := range highlight.Defaults() {
		if r.Name != "ready" {
			rules = append(rules, r)
		}
	}
	e := newMergeEnv(t, rules, nil, readyish("acme/alpha", 1))
	if len(e.dash.mergeStatusCalls) != 0 {
		t.Fatalf("fetched without a rule needing it: %v", e.dash.mergeStatusCalls)
	}
}

func TestMergeStatusBatchCap(t *testing.T) {
	var prs []domain.PullRequestSummary
	for n := 1; n <= 2*mergeStatusBatch+5; n++ {
		prs = append(prs, readyish("acme/alpha", n))
	}
	e := newMergeEnv(t, highlight.Defaults(), nil, prs...)
	// Batches go one after another until every candidate is asked about.
	var asked []int
	for i, batch := range e.dash.mergeStatusCalls {
		if len(batch) > mergeStatusBatch {
			t.Errorf("batch %d has %d PRs", i, len(batch))
		}
		asked = append(asked, batch...)
	}
	slices.Sort(asked)
	batches := (len(prs) + mergeStatusBatch - 1) / mergeStatusBatch
	if len(e.dash.mergeStatusCalls) != batches || len(slices.Compact(asked)) != len(prs) || len(asked) != len(prs) {
		t.Fatalf("batches = %v, want all %d PRs once, in %d", e.dash.mergeStatusCalls, len(prs), batches)
	}
}
