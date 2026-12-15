package app

import (
	"errors"
	"fmt"
	"net"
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
	t    *testing.T
	m    *Model
	dash *stubDashboardService
	repo domain.Repository
	now  *time.Time
}

func newMergeEnv(t *testing.T, rules []highlight.Rule, statuses map[int]domain.MergeStatus, prs ...domain.PullRequestSummary) *mergeEnv {
	t.Helper()
	return newMergeEnvFull(t, rules, func(d *stubDashboardService) { d.mergeStatus = statuses }, prs...)
}

func newMergeEnvWith(t *testing.T, stub func(*stubDashboardService), prs ...domain.PullRequestSummary) *mergeEnv {
	t.Helper()
	return newMergeEnvFull(t, highlight.Defaults(), stub, prs...)
}

func newMergeEnvFull(t *testing.T, rules []highlight.Rule, stub func(*stubDashboardService), prs ...domain.PullRequestSummary) *mergeEnv {
	t.Helper()
	repo := testutil.Repo("acme/alpha")
	now := fixedNow()
	e := &mergeEnv{t: t, repo: repo, now: &now}
	snap := dashboardSnapshot(repo, prs...)
	e.m = newTestModelWith([]domain.Repository{repo}, map[string]domain.DashboardSnapshot{repo.FullName: snap}, func(d *Dependencies) {
		d.Highlights = rules
		d.Now = func() time.Time { return *e.now }
	})
	e.dash = e.m.deps.Dashboard.(*stubDashboardService)
	e.m.mergeRetryDelay = time.Millisecond
	stub(e.dash)
	e.send(tea.WindowSizeMsg{Width: 160, Height: 70})
	e.send(cmdsReposDiscovered([]domain.Repository{repo}))
	e.send(cmdsDashboardLoaded(repo.FullName, snap, false, nil))
	return e
}

// send runs msg and every command it leads to, except timers. Messages
// that keep making more fail the test rather than hang it.
func (e *mergeEnv) send(msg tea.Msg) {
	e.t.Helper()
	_, cmd := e.m.Update(msg)
	queue := []tea.Cmd{cmd}
	for steps := 0; len(queue) > 0; steps++ {
		if steps == 500 {
			e.t.Fatalf("still running after %d steps; merge status calls %v", steps, e.dash.mergeStatusCalls[max(0, len(e.dash.mergeStatusCalls)-6):])
		}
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

// No checks on the head, as when a path filter skips CI: GitHub's CLEAN
// decides, the same as its merge button.
func TestMergeStatusNoChecksOnHead(t *testing.T) {
	p := readyish("acme/alpha", 1)
	p.CIStatus = domain.CIStatusNone
	e := newMergeEnv(t, highlight.Defaults(), map[int]domain.MergeStatus{1: {State: "CLEAN", HeadOID: "head1"}}, p)
	if row := e.row(1); !strings.Contains(row, "ready") {
		t.Errorf("not ready: %q", row)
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

	// A push shows up in a list fetched later, which asks again; the old
	// head's answer no longer counts meanwhile.
	pushed := p
	pushed.HeadRefOID = "head1b"
	e.dash.mergeStatus = map[int]domain.MergeStatus{1: {State: "BLOCKED", HeadOID: "head1b"}}
	*e.now = e.now.Add(time.Minute)
	snap = dashboardSnapshot(e.repo, pushed)
	snap.FetchedAt = *e.now
	e.send(cmdsDashboardLoaded(e.repo.FullName, snap, false, nil))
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

// poisoned answers CLEAN for every PR, but fails any request that asks
// about bad, the way a query GitHub times out on does.
func poisoned(bad int, err error) func([]int) (map[int]domain.MergeStatus, error) {
	return func(numbers []int) (map[int]domain.MergeStatus, error) {
		if slices.Contains(numbers, bad) {
			return nil, err
		}
		out := map[int]domain.MergeStatus{}
		for _, n := range numbers {
			out[n] = domain.MergeStatus{State: "CLEAN", HeadOID: fmt.Sprintf("head%d", n)}
		}
		return out, nil
	}
}

func readyRows(e *mergeEnv, n int) (ready []int) {
	for i := 1; i <= n; i++ {
		if strings.Contains(e.row(i), "ready") {
			ready = append(ready, i)
		}
	}
	return ready
}

func TestMergeStatusFailingPRIsIsolated(t *testing.T) {
	var prs []domain.PullRequestSummary
	for n := 1; n <= 12; n++ {
		prs = append(prs, readyish("acme/alpha", n))
	}
	e := newMergeEnvWith(t, func(d *stubDashboardService) {
		d.mergeStatusFn = poisoned(3, errors.New("graphql query failed: timeout"))
	}, prs...)

	var want []int
	for n := 1; n <= 12; n++ {
		if n != 3 {
			want = append(want, n)
		}
	}
	if got := readyRows(e, 12); !reflect.DeepEqual(got, want) {
		t.Fatalf("ready rows = %v, want all but 3; calls %v", got, e.dash.mergeStatusCalls)
	}
	// Halving finds it: well under one request per PR.
	if n := len(e.dash.mergeStatusCalls); n > 9 {
		t.Errorf("%d requests to find one bad PR: %v", n, e.dash.mergeStatusCalls)
	}

	// Next time round it's asked about on its own, and breaks nothing.
	before := len(e.dash.mergeStatusCalls)
	*e.now = e.now.Add(mergeStatusTTL + time.Second)
	e.m.markMergeStatusStale()
	e.send(mergeStatusRetry{})
	later := e.dash.mergeStatusCalls[before:]
	for _, batch := range later {
		if slices.Contains(batch, 3) && len(batch) > 1 {
			t.Errorf("the bad PR shared a batch again: %v", later)
		}
	}
	if len(later) != 3 { // [3], then 10, then 1
		t.Errorf("requests after the TTL = %v", later)
	}
	if got := readyRows(e, 12); !reflect.DeepEqual(got, want) {
		t.Errorf("ready rows after the TTL = %v", got)
	}

	// Once it answers, it rejoins the batches.
	e.dash.mergeStatusFn = poisoned(-1, nil)
	*e.now = e.now.Add(mergeStatusTTL + time.Second)
	e.m.markMergeStatusStale()
	e.send(mergeStatusRetry{})
	*e.now = e.now.Add(mergeStatusTTL + time.Second)
	before = len(e.dash.mergeStatusCalls)
	e.m.markMergeStatusStale()
	e.send(mergeStatusRetry{})
	if got := e.dash.mergeStatusCalls[before:]; len(got) != 2 || len(got[0]) != mergeStatusBatch {
		t.Errorf("batches once it answers = %v", got)
	}
	if got := readyRows(e, 12); len(got) != 12 {
		t.Errorf("ready rows once it answers = %v", got)
	}
}

func TestMergeStatusPartialAnswer(t *testing.T) {
	e := newMergeEnvWith(t, func(d *stubDashboardService) {
		d.mergeStatusFn = func(numbers []int) (map[int]domain.MergeStatus, error) {
			out, _ := poisoned(-1, nil)(numbers)
			delete(out, 2)
			return out, errors.New("graphql query failed: could not resolve #2")
		}
	}, readyish("acme/alpha", 1), readyish("acme/alpha", 2), readyish("acme/alpha", 3))
	if got := readyRows(e, 3); !reflect.DeepEqual(got, []int{1, 3}) {
		t.Errorf("ready rows = %v, want [1 3]", got)
	}
	if n := len(e.dash.mergeStatusCalls); n != 1 {
		t.Errorf("split a batch that mostly answered: %v", e.dash.mergeStatusCalls)
	}
}

func TestMergeStatusNetworkErrorNotSplit(t *testing.T) {
	netErr := &net.OpError{Op: "dial", Err: errors.New("connection refused")}
	e := newMergeEnvWith(t, func(d *stubDashboardService) { d.mergeStatusFn = poisoned(1, netErr) },
		readyish("acme/alpha", 1), readyish("acme/alpha", 2))
	if n := len(e.dash.mergeStatusCalls); n != 1 {
		t.Errorf("split on a network error: %v", e.dash.mergeStatusCalls)
	}
}

// A failure that hits every request, like a rate limit, isn't chased down
// to single PRs: that would only multiply the requests.
func TestMergeStatusFailingEverywhereGivesUp(t *testing.T) {
	var prs []domain.PullRequestSummary
	for n := 1; n <= 12; n++ {
		prs = append(prs, readyish("acme/alpha", n))
	}
	fail := func([]int) (map[int]domain.MergeStatus, error) {
		return nil, errors.New("graphql query failed: API rate limit exceeded")
	}
	e := newMergeEnvWith(t, func(d *stubDashboardService) { d.mergeStatusFn = fail }, prs...)
	// Each batch, then its two halves.
	if n := len(e.dash.mergeStatusCalls); n != 6 {
		t.Fatalf("requests = %v, want 6", e.dash.mergeStatusCalls)
	}
	*e.now = e.now.Add(mergeStatusTTL + time.Second)
	before := len(e.dash.mergeStatusCalls)
	e.m.markMergeStatusStale()
	e.send(mergeStatusRetry{})
	if got := e.dash.mergeStatusCalls[before:]; len(got) == 0 || len(got[0]) != mergeStatusBatch {
		t.Errorf("PRs were singled out after a failure that hit them all: %v", got)
	}
	if got := readyRows(e, 12); len(got) != 0 {
		t.Errorf("ready rows = %v", got)
	}
}

// Recent keeps the PR as it was when viewed, so a rule on every tab sees
// two heads for it. Only a newer list asks again.
func TestMergeStatusTwoHeadsForOnePR(t *testing.T) {
	rules := highlight.Defaults()
	for i := range rules {
		if rules[i].Name == "ready" {
			rules[i].Tabs = nil
		}
	}
	p := readyish("acme/alpha", 1)
	e := newMergeEnv(t, rules, map[int]domain.MergeStatus{1: {State: "CLEAN", HeadOID: "head1"}}, p)
	old := p
	old.HeadRefOID = "oldhead"
	e.m.state.Dashboard.RecentlyViewed = []domain.ViewedPRRecord{{Repo: p.Repo, Number: 1, Summary: old, LastViewedAt: *e.now}}
	e.send(cmdsDashboardLoaded(e.repo.FullName, dashboardSnapshot(e.repo, p), false, nil))
	if n := len(e.dash.mergeStatusCalls); n != 1 {
		t.Fatalf("merge status calls = %v, want 1", e.dash.mergeStatusCalls)
	}
	*e.now = e.now.Add(time.Minute)
	snap := dashboardSnapshot(e.repo, p)
	snap.FetchedAt = *e.now
	e.send(cmdsDashboardLoaded(e.repo.FullName, snap, false, nil))
	if n := len(e.dash.mergeStatusCalls); n != 2 {
		t.Fatalf("merge status calls after a newer list = %v, want 2", e.dash.mergeStatusCalls)
	}
}

// Only a list fetched after the answer can show something it doesn't: a
// slower fetch, or one from the cache, that lands later isn't newer.
func TestMergeStatusListFetchedBeforeAnswer(t *testing.T) {
	p := readyish("acme/alpha", 1)
	e := newMergeEnv(t, highlight.Defaults(), map[int]domain.MergeStatus{1: {State: "CLEAN", HeadOID: "head1"}}, p)
	answeredAt := e.m.mergeStatus["acme/alpha#1"].FetchedAt
	*e.now = e.now.Add(time.Minute)

	snap := dashboardSnapshot(e.repo, p)
	snap.FetchedAt = answeredAt.Add(-time.Second)
	e.send(cmdsDashboardLoaded(e.repo.FullName, snap, true, nil))
	if n := len(e.dash.mergeStatusCalls); n != 1 {
		t.Fatalf("asked again for a list older than the answer: %v", e.dash.mergeStatusCalls)
	}
	snap.FetchedAt = answeredAt.Add(time.Second)
	e.send(cmdsDashboardLoaded(e.repo.FullName, snap, false, nil))
	if n := len(e.dash.mergeStatusCalls); n != 2 {
		t.Fatalf("not asked again for a list newer than the answer: %v", e.dash.mergeStatusCalls)
	}
}

// Every way a copy of a PR and the answer held for it can relate. Asked at
// t0, answered at t0+5s, now t0+30s.
func TestMergeStatusFreshCases(t *testing.T) {
	t0 := fixedNow()
	asked, answered, now := t0, t0.Add(5*time.Second), t0.Add(30*time.Second)
	cases := []struct {
		name   string
		head   string // the copy's head; the answer is for "h1"
		listAt time.Time
		state  string
		fresh  bool
	}{
		{"same head, list from before the question", "h1", t0.Add(-time.Minute), "CLEAN", true},
		{"same head, list fetched while asking", "h1", t0.Add(2 * time.Second), "CLEAN", true},
		{"same head, list fetched after the answer", "h1", t0.Add(10 * time.Second), "CLEAN", false},
		{"older snapshot at another head", "h0", t0.Add(-time.Minute), "CLEAN", true},
		{"push landing while asking", "h2", t0.Add(2 * time.Second), "CLEAN", false},
		{"push after the answer", "h2", t0.Add(10 * time.Second), "CLEAN", false},
		{"failed answer, no head", "h1", t0.Add(2 * time.Second), "", true},
		{"unknown, retry due", "h1", t0.Add(-time.Minute), "UNKNOWN", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := newTestModel(nil, nil)
			key := "acme/alpha#1"
			head := "h1"
			if c.state == "" {
				head = ""
			}
			m.mergeStatus[key] = domain.MergeStatus{HeadOID: head, State: c.state, FetchedAt: answered}
			m.mergeAskedAt[key] = asked
			pr := readyish("acme/alpha", 1)
			pr.HeadRefOID = c.head
			if got := m.mergeStatusFresh(key, pr, c.listAt, now); got != c.fresh {
				t.Errorf("fresh = %v, want %v", got, c.fresh)
			}
		})
	}
	m := newTestModel(nil, nil)
	m.mergeStatus["k"] = domain.MergeStatus{HeadOID: "h1", State: "CLEAN", FetchedAt: answered}
	if m.mergeStatusFresh("k", readyish("acme/alpha", 1), t0, answered.Add(mergeStatusTTL+time.Second)) {
		t.Error("fresh past the TTL")
	}
}

// The author pushes while a question is out: the answer that lands is for
// the old head, so the new head is asked about.
func TestMergeStatusPushWhileAsking(t *testing.T) {
	p := readyish("acme/alpha", 1)
	e := newMergeEnv(t, highlight.Defaults(), map[int]domain.MergeStatus{1: {State: "CLEAN", HeadOID: "head1"}}, p)

	// A refetched list sends a question, held back here.
	*e.now = e.now.Add(time.Minute)
	snap := dashboardSnapshot(e.repo, p)
	snap.FetchedAt = *e.now
	_, held := e.m.Update(cmdsDashboardLoaded(e.repo.FullName, snap, false, nil))
	if held == nil {
		t.Fatal("no question for the newer list")
	}
	// The push shows in the next list before the answer lands.
	*e.now = e.now.Add(2 * time.Second)
	pushed := p
	pushed.HeadRefOID = "head2"
	snap = dashboardSnapshot(e.repo, pushed)
	snap.FetchedAt = *e.now
	e.send(cmdsDashboardLoaded(e.repo.FullName, snap, false, nil))
	answers := flattenCmd(held) // the answer, for head1
	e.dash.mergeStatus = map[int]domain.MergeStatus{1: {State: "CLEAN", HeadOID: "head2"}}
	*e.now = e.now.Add(3 * time.Second)
	for _, msg := range answers {
		e.send(msg)
	}
	if n := len(e.dash.mergeStatusCalls); n != 3 {
		t.Fatalf("calls = %v, want the new head asked about", e.dash.mergeStatusCalls)
	}
	if row := e.row(1); !strings.Contains(row, "ready") {
		t.Errorf("not ready at the new head: %q", row)
	}
}
