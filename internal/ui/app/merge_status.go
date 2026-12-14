package app

import (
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
		if at := m.tabFetchedAt(tab); at.After(newest) {
			newest = at
		}
		for _, pr := range m.state.Dashboard.PRsByTab[tab] {
			key := domain.MergeStatusKey(pr.Repo, pr.Number)
			if pr.Repo != repo.FullName || m.mergeInFlight[key] || slices.Contains(numbers, pr.Number) ||
				m.mergeStatusFresh(key, pr, m.tabFetchedAt(tab), now) || !highlight.NeedsMergeStatus(m.highlights, tab, pr, now) {
				continue
			}
			if len(numbers) == mergeStatusBatch {
				break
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

func (m *Model) handleMergeStatusLoaded(msg cmds.MergeStatusLoaded) tea.Cmd {
	now := m.now()
	retry := false
	for _, n := range msg.Numbers {
		key := domain.MergeStatusKey(msg.Repo, n)
		delete(m.mergeInFlight, key)
		st, ok := msg.Statuses[n]
		if msg.Err != nil || !ok {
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
		m.logWarn("load merge status failed", "repo", msg.Repo, "prs", msg.Numbers, "err", msg.Err)
	}
	if retry {
		return tea.Tick(m.mergeRetryDelay, func(time.Time) tea.Msg { return mergeStatusRetry{} })
	}
	return nil
}
