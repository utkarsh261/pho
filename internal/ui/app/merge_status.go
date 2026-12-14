package app

import (
	"context"
	"errors"
	"net"
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/utkarsh261/pho/internal/application/cmds"
	"github.com/utkarsh261/pho/internal/domain"
	"github.com/utkarsh261/pho/internal/highlight"
)

const (
	// mergeStatusBatch caps one request: GitHub works out each PR's merge
	// state on demand, taking ~0.25s a PR, and gives up at 10s. Batches go
	// one at a time.
	mergeStatusBatch = 10
	// mergeStatusTTL matches the dashboard cache: a PR's merge state changes
	// when its base moves, which doesn't touch the PR itself.
	mergeStatusTTL = 2 * time.Minute
	// GitHub answers UNKNOWN while it computes merge state; ask again soon.
	mergeStatusRetryDelay = 3 * time.Second
	mergeStatusRetries    = 3
)

type mergeStatusRetry struct{}

// mergeAsk is what a PR's merge status was last asked for.
type mergeAsk struct {
	head   string    // the head the list showed
	listAt time.Time // the list's FetchedAt
}

// markMergeStatusStale notes that tab lists changed, so the next Update
// looks for PRs whose merge status a rule needs.
func (m *Model) markMergeStatusStale() {
	m.mergeStale = true
}

// requestMergeStatus fetches merge status for the PRs that meet every other
// condition of a rule needing it, unless a fresh answer is already held.
func (m *Model) requestMergeStatus() tea.Cmd {
	if !m.mergeStale {
		return nil
	}
	m.mergeStale = false
	if !highlight.UsesMergeStatus(m.highlights) || m.deps.Dashboard == nil {
		return nil
	}
	repo, ok := m.selectedRepo()
	if !ok || len(m.mergeInFlight) > 0 {
		return nil // the batch in flight asks for the next when it lands
	}
	now := m.now()
	var numbers []int
	heads := map[int]string{}
	var newest time.Time // an answer is newer than every list held when it's asked
	for _, tab := range m.prList.TabOrder() {
		newest = laterOf(newest, m.tabFetchedAt(tab))
	}
scan:
	for _, tab := range m.prList.TabOrder() {
		for _, pr := range m.state.Dashboard.PRsByTab[tab] {
			key := domain.MergeStatusKey(pr.Repo, pr.Number)
			if pr.Repo != repo.FullName || m.mergeInFlight[key] || slices.Contains(numbers, pr.Number) ||
				m.mergeStatusFresh(key, pr, m.tabFetchedAt(tab), now) || !highlight.NeedsMergeStatus(m.highlights, tab, pr, now) {
				continue
			}
			if m.mergeAlone[key] {
				// It failed a request of its own: keep it out of others'.
				if len(numbers) > 0 {
					continue
				}
				numbers, heads[pr.Number] = []int{pr.Number}, pr.HeadRefOID
				break scan
			}
			if len(numbers) == mergeStatusBatch {
				break scan
			}
			numbers = append(numbers, pr.Number)
			heads[pr.Number] = pr.HeadRefOID
		}
	}
	if len(numbers) == 0 {
		return nil
	}
	for _, n := range numbers {
		key := domain.MergeStatusKey(repo.FullName, n)
		m.mergeInFlight[key] = true
		m.mergeAsked[key] = mergeAsk{head: heads[n], listAt: newest}
	}
	m.logDebug("load merge status", "repo", repo.FullName, "prs", numbers)
	return cmds.LoadMergeStatusCmd(m.deps.Dashboard, repo, numbers)
}

// tabFetchedAt is when the list a tab shows was fetched.
func (m *Model) tabFetchedAt(tab domain.DashboardTab) time.Time {
	switch {
	case tab.IsCustom():
		return m.searchResults[tab].FetchedAt
	case tab == domain.TabInvolving:
		inv, _ := m.selectedInvolving()
		return inv.FetchedAt
	}
	return m.currentDashboard.FetchedAt
}

func (m *Model) mergeStatusFresh(key string, pr domain.PullRequestSummary, listAt, now time.Time) bool {
	st, ok := m.mergeStatus[key]
	asked := m.mergeAsked[key]
	switch {
	case !ok:
		return false
	case pr.HeadRefOID != asked.head:
		// Pushed to since it was asked. An answer for a newer head than the
		// list shows isn't asked again: the list is behind, not the answer.
		return false
	case st.State == "UNKNOWN" && m.mergeRetries[key] < mergeStatusRetries:
		return now.Sub(st.FetchedAt) < m.mergeRetryDelay
	case listAt.After(asked.listAt):
		return false // the list was refetched since it was asked
	}
	return now.Sub(st.FetchedAt) < mergeStatusTTL
}

func laterOf(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func (m *Model) handleMergeStatusLoaded(msg cmds.MergeStatusLoaded) tea.Cmd {
	failed := msg.Err != nil && len(msg.Statuses) == 0
	key := ""
	if len(msg.Numbers) > 0 {
		key = domain.MergeStatusKey(msg.Repo, msg.Numbers[0])
	}
	g := m.mergeSplits[key]
	if g == nil || !slices.Equal(g.halves[g.half(msg.Numbers)], msg.Numbers) {
		if failed && len(msg.Numbers) > 1 && !transportError(msg.Err) {
			// One PR GitHub can't answer for, or is slow to work out, fails
			// the query for every PR in it.
			return m.splitMergeBatch(msg)
		}
		return m.applyMergeStatus(msg, false)
	}
	delete(m.mergeSplits, key)
	i := g.half(msg.Numbers)
	o := 1 - i
	switch {
	case !failed:
		g.state[i] = splitAnswered
		cmd := m.applyMergeStatus(msg, false)
		if g.state[o] == splitFailed {
			// The fault is in the other half.
			g.state[o] = splitDone
			cmd = tea.Batch(cmd, m.isolateMergeFault(g.failed[o]))
		}
		return cmd
	case g.state[o] == splitAnswered && !transportError(msg.Err):
		g.state[i] = splitDone
		return m.isolateMergeFault(msg)
	case g.state[o] == splitPending && !transportError(msg.Err):
		g.state[i], g.failed[i] = splitFailed, msg
		return nil // its PRs stay in flight until the other half lands
	}
	// Both halves failed: likely nothing to do with any one PR, as with a
	// rate limit. Give up on the batch rather than split further.
	g.state[i] = splitDone
	cmd := m.applyMergeStatus(msg, false)
	if g.state[o] == splitFailed {
		g.state[o] = splitDone
		cmd = tea.Batch(cmd, m.applyMergeStatus(g.failed[o], false))
	}
	return cmd
}

// mergeSplit is a failed batch asked again in halves. Halving goes on only
// while one half gets answers, which says the fault is in the other.
type mergeSplit struct {
	halves [2][]int
	state  [2]int
	failed [2]cmds.MergeStatusLoaded // a failed half waiting on the other
}

const (
	splitPending = iota
	splitAnswered
	splitFailed
	splitDone
)

func (g *mergeSplit) half(numbers []int) int {
	if len(numbers) > 0 && len(g.halves[1]) > 0 && numbers[0] == g.halves[1][0] {
		return 1
	}
	return 0
}

func (m *Model) splitMergeBatch(msg cmds.MergeStatusLoaded) tea.Cmd {
	repo, ok := m.selectedRepo()
	if !ok || repo.FullName != msg.Repo {
		return m.applyMergeStatus(msg, false)
	}
	half := len(msg.Numbers) / 2
	g := &mergeSplit{halves: [2][]int{msg.Numbers[:half:half], msg.Numbers[half:]}}
	for _, h := range g.halves {
		m.mergeSplits[domain.MergeStatusKey(msg.Repo, h[0])] = g
	}
	m.logDebug("load merge status split", "repo", msg.Repo, "prs", msg.Numbers, "err", msg.Err)
	// Their in-flight marks stay until the halves land.
	return tea.Batch(cmds.LoadMergeStatusCmd(m.deps.Dashboard, repo, g.halves[0]), cmds.LoadMergeStatusCmd(m.deps.Dashboard, repo, g.halves[1]))
}

// isolateMergeFault narrows a failed batch known to hold the fault down to
// the PR, which is then asked about on its own from now on.
func (m *Model) isolateMergeFault(msg cmds.MergeStatusLoaded) tea.Cmd {
	if len(msg.Numbers) > 1 {
		return m.splitMergeBatch(msg)
	}
	return m.applyMergeStatus(msg, true)
}

// applyMergeStatus stores answers; alone marks unanswered PRs to be asked
// about on their own.
func (m *Model) applyMergeStatus(msg cmds.MergeStatusLoaded, alone bool) tea.Cmd {
	now := m.now()
	retry := false
	for _, n := range msg.Numbers {
		key := domain.MergeStatusKey(msg.Repo, n)
		delete(m.mergeInFlight, key)
		st, ok := msg.Statuses[n]
		switch {
		case ok:
			delete(m.mergeAlone, key)
		case alone:
			m.mergeAlone[key] = true
		}
		if !ok {
			// Hold off until the TTL rather than asking again on every list
			// update; no state means no badge that depends on it.
			st = domain.MergeStatus{}
		}
		st.FetchedAt = now
		if st.State == "UNKNOWN" {
			m.mergeRetries[key]++
			retry = retry || m.mergeRetries[key] < mergeStatusRetries
		} else {
			delete(m.mergeRetries, key)
		}
		m.mergeStatus[key] = st
	}
	// Look again: for the next batch, or for lists that changed meanwhile.
	m.markMergeStatusStale()
	if msg.Err != nil {
		m.logWarn("load merge status failed", "answered", len(msg.Statuses), "repo", msg.Repo, "prs", msg.Numbers, "err", msg.Err)
	}
	if retry {
		return tea.Tick(m.mergeRetryDelay, func(time.Time) tea.Msg { return mergeStatusRetry{} })
	}
	return nil
}

// transportError is a failure to reach GitHub at all, which smaller
// requests wouldn't fix.
func transportError(err error) bool {
	var ne net.Error
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne)
}
