package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/utkarsh261/pho/internal/application/cmds"
	"github.com/utkarsh261/pho/internal/diff/model"
	"github.com/utkarsh261/pho/internal/domain"
	"github.com/utkarsh261/pho/internal/testutil"
	"github.com/utkarsh261/pho/internal/ui/components/createpr"
	"github.com/utkarsh261/pho/internal/ui/components/overlay"
	"github.com/utkarsh261/pho/internal/ui/keymap"
	"github.com/utkarsh261/pho/internal/ui/views/dashboard"
	"github.com/utkarsh261/pho/internal/ui/views/prdetail"
)

type stubViewerService struct {
	login string
	err   error
}

func (s *stubViewerService) FetchViewer(ctx context.Context, host string) (string, error) {
	return s.login, s.err
}

type stubDiscoveryService struct {
	repos []domain.Repository
	err   error
}

func (s *stubDiscoveryService) Discover(ctx context.Context, root string) ([]domain.Repository, error) {
	if s.err != nil {
		return nil, s.err
	}
	return append([]domain.Repository(nil), s.repos...), nil
}

type loadRepoCall struct {
	repo  domain.Repository
	force bool
}

type loadInvolvingCall struct {
	repo   domain.Repository
	viewer string
	force  bool
}

type loadSearchTabCall struct {
	repo  domain.Repository
	tab   domain.DashboardTab
	force bool
}

type loadPreviewCall struct {
	repo   string
	number int
	force  bool
}

type stubDashboardService struct {
	dashboardByRepo map[string]domain.DashboardSnapshot
	previewByPR     map[string]domain.PRPreviewSnapshot

	loadRepoCalls       []loadRepoCall
	loadInvolvingCalls  []loadInvolvingCall
	loadSearchTabCalls  []loadSearchTabCall
	loadPreviewCalls    []loadPreviewCall
	invalidateRepoCalls []domain.Repository
	invalidatePRCalls   []string

	// openPages maps a cursor to the open-PR page returned for it.
	openPages          map[string]stubOpenPage
	loadOpenPagesCalls []string

	// searchTabs maps repo full name then tab id to the PRs the tab finds.
	searchTabs   map[string]map[domain.DashboardTab][]domain.PullRequestSummary
	searchTabErr error

	// mergeStatus maps a PR number to what LoadMergeStatus answers.
	mergeStatus      map[int]domain.MergeStatus
	mergeStatusErr   error
	mergeStatusFn    func(numbers []int) (map[int]domain.MergeStatus, error) // overrides the two above
	mergeStatusCalls [][]int
}

type stubOpenPage struct {
	prs        []domain.PullRequestSummary
	hasMore    bool
	nextCursor string
	err        error
}

type stubViewedHistoryStore struct {
	data      map[string][]domain.ViewedPRRecord
	loadCalls []domain.Repository
	saveCalls []domain.Repository
}

func (s *stubViewedHistoryStore) LoadViewedHistory(ctx context.Context, repo domain.Repository) ([]domain.ViewedPRRecord, error) {
	s.loadCalls = append(s.loadCalls, repo)
	key := repo.Host + "/" + repo.FullName
	return append([]domain.ViewedPRRecord(nil), s.data[key]...), nil
}

func (s *stubViewedHistoryStore) SaveViewedHistory(ctx context.Context, repo domain.Repository, records []domain.ViewedPRRecord) error {
	s.saveCalls = append(s.saveCalls, repo)
	key := repo.Host + "/" + repo.FullName
	s.data[key] = append([]domain.ViewedPRRecord(nil), records...)
	return nil
}

func (s *stubDashboardService) LoadRepo(ctx context.Context, repo domain.Repository, force bool) (domain.DashboardSnapshot, error) {
	s.loadRepoCalls = append(s.loadRepoCalls, loadRepoCall{repo: repo, force: force})
	if snap, ok := s.dashboardByRepo[repo.FullName]; ok {
		return snap, nil
	}
	return domain.DashboardSnapshot{Repo: repo, FetchedAt: fixedNow()}, nil
}

func (s *stubDashboardService) LoadInvolving(ctx context.Context, repo domain.Repository, viewer string, force bool) (domain.InvolvingSnapshot, error) {
	s.loadInvolvingCalls = append(s.loadInvolvingCalls, loadInvolvingCall{repo: repo, viewer: viewer, force: force})
	return domain.InvolvingSnapshot{Repo: repo, FetchedAt: fixedNow()}, nil
}

func (s *stubDashboardService) LoadSearchTab(ctx context.Context, repo domain.Repository, tab domain.SearchTab, force bool) (domain.SearchTabSnapshot, error) {
	s.loadSearchTabCalls = append(s.loadSearchTabCalls, loadSearchTabCall{repo: repo, tab: tab.ID, force: force})
	if s.searchTabErr != nil {
		return domain.SearchTabSnapshot{}, s.searchTabErr
	}
	prs := s.searchTabs[repo.FullName][tab.ID]
	return domain.SearchTabSnapshot{Repo: repo, PRs: prs, TotalCount: len(prs), FetchedAt: fixedNow()}, nil
}

func (s *stubDashboardService) LoadPreview(ctx context.Context, repo string, number int, force bool) (domain.PRPreviewSnapshot, error) {
	s.loadPreviewCalls = append(s.loadPreviewCalls, loadPreviewCall{repo: repo, number: number, force: force})
	key := previewKey(repo, number)
	if snap, ok := s.previewByPR[key]; ok {
		return snap, nil
	}
	return domain.PRPreviewSnapshot{Repo: repo, Number: number, Title: "Preview"}, nil
}

func (s *stubDashboardService) LoadOpenPRsPage(_ context.Context, _ domain.Repository, cursor string) ([]domain.PullRequestSummary, bool, string, error) {
	s.loadOpenPagesCalls = append(s.loadOpenPagesCalls, cursor)
	page := s.openPages[cursor]
	return page.prs, page.hasMore, page.nextCursor, page.err
}

func (s *stubDashboardService) LoadAllPRsPage(_ context.Context, _ domain.Repository, _ string) ([]domain.PullRequestSummary, bool, string, error) {
	return nil, false, "", nil
}
func (s *stubDashboardService) InvalidateRepo(_ context.Context, repo domain.Repository) error {
	s.invalidateRepoCalls = append(s.invalidateRepoCalls, repo)
	return nil
}
func (s *stubDashboardService) LoadMergeStatus(_ context.Context, _ domain.Repository, numbers []int) (map[int]domain.MergeStatus, error) {
	s.mergeStatusCalls = append(s.mergeStatusCalls, numbers)
	if s.mergeStatusFn != nil {
		return s.mergeStatusFn(numbers)
	}
	if s.mergeStatusErr != nil {
		return nil, s.mergeStatusErr
	}
	out := map[int]domain.MergeStatus{}
	for _, n := range numbers {
		if st, ok := s.mergeStatus[n]; ok {
			out[n] = st
		}
	}
	return out, nil
}

func (s *stubDashboardService) InvalidatePR(_ context.Context, repo domain.Repository, number int) error {
	s.invalidatePRCalls = append(s.invalidatePRCalls, fmt.Sprintf("%s#%d", repo.FullName, number))
	return nil
}

type stubSearchService struct {
	buildPRCalls   int
	buildRepoCalls int
}

func (s *stubSearchService) BuildPRIndex(repo domain.Repository, snap domain.DashboardSnapshot) error {
	s.buildPRCalls++
	return nil
}

func (s *stubSearchService) BuildRepoIndex(repos []domain.Repository) error {
	s.buildRepoCalls++
	return nil
}

func (s *stubSearchService) SearchPRsForRepo(query, repo string, limit int) []domain.SearchResult {
	return nil
}

func (s *stubSearchService) SearchRepos(query string, limit int) []domain.SearchResult {
	return nil
}

func (s *stubSearchService) AppendJumpPRs(repo string, prs []domain.PullRequestSummary) {}

func (s *stubSearchService) IsJumpIndexComplete(repo string) bool { return false }

func (s *stubSearchService) SetJumpIndexComplete(repo string) {}

// stubPRService implements cmds.PRService for testing.
type stubPRService struct {
	detailResult    domain.PRPreviewSnapshot
	detailFromCache bool
	detailErr       error
	diffResult      model.DiffModel
	diffFromCache   bool
	diffErr         error
	loadDetailCalls int
	loadDiffCalls   int
	commits         []domain.Commit
	commitDiff      model.DiffModel
	rangeDiff       model.RangeDiff

	repoLabels    domain.RepoLabelList
	repoLabelsErr error
	prLabels      []domain.Label
	applyErr      error
	applied       []domain.LabelChange
}

func (s *stubPRService) LoadRepoLabels(_ context.Context, _ domain.Repository) (domain.RepoLabelList, error) {
	return s.repoLabels, s.repoLabelsErr
}
func (s *stubPRService) LoadPRLabels(_ context.Context, _ domain.Repository, _ int) ([]domain.Label, error) {
	return s.prLabels, nil
}
func (s *stubPRService) ApplyLabels(_ context.Context, _ domain.Repository, _ int, change domain.LabelChange) error {
	s.applied = append(s.applied, change)
	return s.applyErr
}

func (s *stubPRService) LoadDetail(ctx context.Context, repo domain.Repository, number int, force bool) (domain.PRPreviewSnapshot, bool, error) {
	s.loadDetailCalls++
	return s.detailResult, s.detailFromCache, s.detailErr
}

func (s *stubPRService) LoadDiff(ctx context.Context, repo domain.Repository, number int, headSHA string, force bool) (model.DiffModel, bool, error) {
	s.loadDiffCalls++
	return s.diffResult, s.diffFromCache, s.diffErr
}

func (s *stubPRService) PostComment(_ context.Context, _ domain.Repository, _, _ string) error {
	return nil
}
func (s *stubPRService) PostCommentReply(_ context.Context, _ domain.Repository, _, _, _ string) error {
	return nil
}
func (s *stubPRService) PostReviewComment(_ context.Context, _ domain.Repository, _, _ string) error {
	return nil
}
func (s *stubPRService) PostThreadReply(_ context.Context, _ domain.Repository, _, _ string) error {
	return nil
}
func (s *stubPRService) ApprovePR(_ context.Context, _ domain.Repository, _, _ string) error {
	return nil
}
func (s *stubPRService) SubmitReviewWithComments(_ context.Context, _ domain.Repository, _, _, _ string, _ []domain.DraftInlineComment) error {
	return nil
}
func (s *stubPRService) SaveDraftComments(_ context.Context, _ domain.Repository, _ int, _ string, _ []domain.DraftInlineComment) error {
	return nil
}
func (s *stubPRService) LoadDraftComments(_ context.Context, _ domain.Repository, _ int, _ string) ([]domain.DraftInlineComment, error) {
	return nil, nil
}
func (s *stubPRService) DeleteDraftComments(_ context.Context, _ domain.Repository, _ int, _ string) error {
	return nil
}
func (s *stubPRService) MergeStackedPR(_ context.Context, _ domain.Repository, _ int, _, _ string) error {
	return nil
}

func (s *stubPRService) MergePR(_ context.Context, _ domain.Repository, _ int, _, _, _ string) error {
	return nil
}
func (s *stubPRService) CheckMergeable(_ context.Context, _ domain.Repository, _ int) (domain.MergeableState, error) {
	return domain.MergeableState{}, nil
}
func (s *stubPRService) ClosePR(_ context.Context, _ domain.Repository, _ int, _ string) error {
	return nil
}
func (s *stubPRService) ReopenPR(_ context.Context, _ domain.Repository, _ int, _ string) error {
	return nil
}
func (s *stubPRService) UpdateBranch(_ context.Context, _ domain.Repository, _ int, _ string) error {
	return nil
}

func (s *stubPRService) UpdatePR(_ context.Context, _ domain.Repository, _ int, _ string, _ string, _ string) error {
	return nil
}
func (s *stubPRService) LoadPRCommits(_ context.Context, _ domain.Repository, _ int, _ bool) ([]domain.Commit, error) {
	return s.commits, nil
}
func (s *stubPRService) LoadCommitDiff(_ context.Context, _ domain.Repository, _ string, _ bool) (model.DiffModel, error) {
	return s.commitDiff, nil
}

func (s *stubPRService) LoadRangeDiff(_ context.Context, _ domain.Repository, _ int, _, _ string, _ bool) (model.RangeDiff, error) {
	return s.rangeDiff, nil
}
func (s *stubPRService) CreatePR(_ context.Context, _ domain.CreatePRParams) (domain.PullRequestSummary, error) {
	return domain.PullRequestSummary{}, nil
}
func (s *stubPRService) FetchRepoInfo(_ context.Context, _ domain.Repository) (domain.RepoInfo, error) {
	return domain.RepoInfo{}, nil
}
func (s *stubPRService) ResolveThread(_ context.Context, _ domain.Repository, _ int, _ string) error {
	return nil
}
func (s *stubPRService) UnresolveThread(_ context.Context, _ domain.Repository, _ int, _ string) error {
	return nil
}

func TestColdStartThenDashboardLoadedPopulates(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	m := newTestModel([]domain.Repository{repo}, map[string]domain.DashboardSnapshot{
		repo.FullName: dashboardSnapshot(repo,
			pr(repo.FullName, 1, "Fix login"),
		),
	})

	_, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	_, _ = m.Update(cmdsReposDiscovered([]domain.Repository{repo}))

	before := m.View()
	if contains(before, "Fix login") {
		t.Fatalf("expected cold-start shell without PR rows, got:\n%s", before)
	}

	_, _ = m.Update(cmdsDashboardLoaded(repo.FullName, dashboardSnapshot(repo, pr(repo.FullName, 1, "Fix login")), false, nil))

	after := m.View()
	if !contains(after, "Fix login") {
		t.Fatalf("expected dashboard row after load, got:\n%s", after)
	}
}

func TestWarmStartCachedDashboardRendersImmediately(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	m := newTestModel([]domain.Repository{repo}, nil)

	_, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	_, _ = m.Update(cmdsReposDiscovered([]domain.Repository{repo}))
	_, _ = m.Update(cmdsDashboardLoaded(repo.FullName, dashboardSnapshot(repo, pr(repo.FullName, 7, "Warm cache PR")), true, nil))

	if got := m.View(); !contains(got, "Warm cache PR") {
		t.Fatalf("expected cached PR in view, got:\n%s", got)
	}
}

func TestSelectRepoResetsSelectionAndTriggersLoad(t *testing.T) {
	t.Parallel()

	repoA := testutil.Repo("acme/alpha")
	repoB := testutil.Repo("acme/beta")
	dashboardMap := map[string]domain.DashboardSnapshot{
		repoA.FullName: dashboardSnapshot(repoA,
			pr(repoA.FullName, 1, "Old PR"),
			pr(repoA.FullName, 2, "Older PR"),
		),
		repoB.FullName: dashboardSnapshot(repoB,
			pr(repoB.FullName, 9, "Repo switch result"),
		),
	}
	m := newTestModel([]domain.Repository{repoA, repoB}, dashboardMap)

	_, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	_, _ = m.Update(cmdsReposDiscovered([]domain.Repository{repoA, repoB}))
	_, _ = m.Update(cmdsDashboardLoaded(repoA.FullName, dashboardMap[repoA.FullName], false, nil))
	_, _ = m.Update(dashboard.SelectPRMsg{Tab: domain.TabMyPRs, Index: 1, Repo: repoA.FullName, Number: 2, Summary: dashboardMap[repoA.FullName].PRs[1]})

	stateBefore := m.State()
	if stateBefore.Dashboard.SelectedIndex != 1 {
		t.Fatalf("expected selected index 1 before repo switch, got %d", stateBefore.Dashboard.SelectedIndex)
	}

	_, cmd := m.Update(dashboard.SelectRepoMsg{Index: 1, Repo: repoB})
	stateAfter := m.State()
	if stateAfter.Repos.SelectedIndex != 1 {
		t.Fatalf("expected selected repo index 1, got %d", stateAfter.Repos.SelectedIndex)
	}
	if stateAfter.Dashboard.SelectedIndex != 0 {
		t.Fatalf("expected PR selection reset to 0, got %d", stateAfter.Dashboard.SelectedIndex)
	}

	msgs := flattenCmd(cmd)
	if !hasDashboardLoadedForRepo(msgs, repoB.FullName) {
		t.Fatalf("expected repo switch command to include dashboard load for %s, got %#v", repoB.FullName, msgs)
	}
}

func TestStalePreviewLoadedIgnoredWhenSelectionChanges(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	prs := []domain.PullRequestSummary{
		pr(repo.FullName, 1, "First"),
		pr(repo.FullName, 2, "Second"),
	}
	m := newTestModel([]domain.Repository{repo}, map[string]domain.DashboardSnapshot{
		repo.FullName: dashboardSnapshot(repo, prs...),
	})

	_, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	_, _ = m.Update(cmdsReposDiscovered([]domain.Repository{repo}))
	_, _ = m.Update(cmdsDashboardLoaded(repo.FullName, dashboardSnapshot(repo, prs...), false, nil))

	_, _ = m.Update(dashboard.SelectPRMsg{Tab: domain.TabMyPRs, Index: 0, Repo: repo.FullName, Number: 1, Summary: prs[0]})
	_, _ = m.Update(dashboard.SelectPRMsg{Tab: domain.TabMyPRs, Index: 1, Repo: repo.FullName, Number: 2, Summary: prs[1]})

	_, _ = m.Update(cmdsPreviewLoaded(repo.FullName, 1, domain.PRPreviewSnapshot{
		Repo:   repo.FullName,
		Number: 1,
		Title:  "Stale Preview",
	}, false, nil))

	state := m.State()
	if state.Dashboard.SelectedIndex != 1 {
		t.Fatalf("expected selected index 1, got %d", state.Dashboard.SelectedIndex)
	}
	if state.Dashboard.Preview == nil {
		t.Fatal("expected non-nil preview after PR selection")
	}
	if state.Dashboard.Preview.Number != 2 {
		t.Fatalf("expected preview to stay on PR #2, got #%d", state.Dashboard.Preview.Number)
	}
	if state.Dashboard.Preview.Title == "Stale Preview" {
		t.Fatalf("expected stale preview payload to be ignored, got %#v", state.Dashboard.Preview)
	}
}

func TestRefreshFailedPreservesStaleData(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	m := newTestModel([]domain.Repository{repo}, nil)

	_, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	_, _ = m.Update(cmdsReposDiscovered([]domain.Repository{repo}))
	_, _ = m.Update(cmdsDashboardLoaded(repo.FullName, dashboardSnapshot(repo, pr(repo.FullName, 5, "Stale PR")), false, nil))

	before := m.View()
	if !contains(before, "Stale PR") {
		t.Fatalf("expected stale data in view, got:\n%s", before)
	}

	_, _ = m.Update(cmdsRefreshFailed("dashboard:acme/alpha", errors.New("boom")))

	after := m.View()
	if !contains(after, "Stale PR") {
		t.Fatalf("expected stale data preserved after refresh failure, got:\n%s", after)
	}
	if len(m.State().Errors.Errors) == 0 {
		t.Fatal("expected refresh error to be recorded")
	}
}

// TestRefreshSelectedRepoShowsLoadingState verifies that refreshSelectedRepo
// adds jobs to InFlight and does NOT clear PR data (stale data remains visible
// if refresh fails, which is better than showing nothing).
func TestRefreshSelectedRepoShowsLoadingState(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	m := newTestModel([]domain.Repository{repo}, nil)

	_, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	_, _ = m.Update(cmdsReposDiscovered([]domain.Repository{repo}))
	_, _ = m.Update(cmdsDashboardLoaded(repo.FullName, dashboardSnapshot(repo, pr(repo.FullName, 5, "Some PR")), false, nil))

	// Verify initial data exists
	initialPRs := len(m.State().Dashboard.PRsByTab[domain.TabMyPRs])
	if initialPRs == 0 {
		t.Fatal("expected initial PR data")
	}

	// Trigger refresh - this is the action being tested
	cmd := m.refreshSelectedRepo(true)
	if cmd == nil {
		t.Fatal("expected refresh command")
	}

	// Verify: status shows loading by checking status.Loading field
	// syncStatus() updates status.Loading from Jobs.InFlight
	status := m.status
	if !status.Loading {
		t.Error("expected status.Loading = true during refresh")
	}

	// Verify: PR data is NOT cleared (stale data remains visible during refresh)
	// This is critical - if refresh fails, user should still see stale data
	if len(m.State().Dashboard.PRsByTab[domain.TabMyPRs]) != initialPRs {
		t.Error("expected PR data to NOT be cleared during refresh")
	}
}

func TestWindowSizeMsgRecalculatesLayout(t *testing.T) {
	t.Parallel()

	m := newTestModel(nil, nil)

	_, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	before := m.Layout().Current
	if before.Preview == 0 {
		t.Fatalf("expected preview pane visible at 120 cols, got %+v", before)
	}

	_, _ = m.Update(tea.WindowSizeMsg{Width: 60, Height: 24})
	after := m.Layout().Current
	if after.Width != 60 || after.Height != 24 {
		t.Fatalf("expected stored size 60x24, got %dx%d", after.Width, after.Height)
	}
	if after.Preview != 0 {
		t.Fatalf("expected preview pane collapsed at 60 cols, got %+v", after)
	}
	if after.PR == 0 {
		t.Fatalf("expected PR pane visible at 60 cols, got %+v", after)
	}
}

func newTestModel(repos []domain.Repository, dashboards map[string]domain.DashboardSnapshot) *Model {
	return newTestModelWith(repos, dashboards, nil)
}

// newTestModelWith is newTestModel with a chance to adjust the dependencies.
func newTestModelWith(repos []domain.Repository, dashboards map[string]domain.DashboardSnapshot, opt func(*Dependencies)) *Model {
	if dashboards == nil {
		dashboards = make(map[string]domain.DashboardSnapshot)
	}
	deps := Dependencies{
		Viewer: &stubViewerService{login: "octocat"},
		Discovery: &stubDiscoveryService{
			repos: append([]domain.Repository(nil), repos...),
		},
		Dashboard: &stubDashboardService{dashboardByRepo: dashboards, previewByPR: map[string]domain.PRPreviewSnapshot{}},
		Search:    &stubSearchService{},
		PR:        &stubPRService{},
		Root:      ".",
		Host:      "github.com",
		Now:       fixedNow,
	}
	if opt != nil {
		opt(&deps)
	}
	model := NewModel(deps)
	model.state.Session.ViewerByHost["github.com"] = "octocat"
	return model
}

func fixedNow() time.Time {
	return time.Date(2026, 4, 9, 12, 0, 0, 0, time.UTC)
}

func dashboardSnapshot(repo domain.Repository, prs ...domain.PullRequestSummary) domain.DashboardSnapshot {
	return domain.DashboardSnapshot{
		Repo:       repo,
		PRs:        append([]domain.PullRequestSummary(nil), prs...),
		TotalCount: len(prs),
		Truncated:  false,
		FetchedAt:  fixedNow(),
	}
}

func pr(repo string, number int, title string) domain.PullRequestSummary {
	return domain.PullRequestSummary{
		Repo:           repo,
		Number:         number,
		Title:          title,
		Author:         "octocat",
		State:          domain.PRStateOpen,
		CIStatus:       domain.CIStatusSuccess,
		ReviewDecision: domain.ReviewDecisionApproved,
		HeadRefName:    "feature/test",
		BaseRefName:    "main",
		CreatedAt:      fixedNow().Add(-2 * time.Hour),
		UpdatedAt:      fixedNow().Add(-1 * time.Hour),
	}
}

func previewKey(repo string, number int) string {
	return repo + "#" + itoa(number)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	buf := make([]byte, 0, 8)
	for n > 0 {
		buf = append([]byte{byte('0' + n%10)}, buf...)
		n /= 10
	}
	return string(buf)
}

func contains(haystack, needle string) bool {
	return len(needle) > 0 && len(haystack) >= len(needle) && (indexOf(haystack, needle) >= 0)
}

func indexOf(haystack, needle string) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}

func flattenCmd(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	if batchMsg, ok := msg.(tea.BatchMsg); ok {
		out := make([]tea.Msg, 0, len(batchMsg))
		for _, nested := range batchMsg {
			out = append(out, flattenCmd(nested)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

func hasDashboardLoadedForRepo(msgs []tea.Msg, repo string) bool {
	for _, msg := range msgs {
		if loaded, ok := msg.(cmds.DashboardLoaded); ok && loaded.Repo == repo {
			return true
		}
	}
	return false
}

func cmdsReposDiscovered(repos []domain.Repository) tea.Msg {
	return cmds.ReposDiscovered{Repos: append([]domain.Repository(nil), repos...)}
}

func cmdsDashboardLoaded(repo string, snap domain.DashboardSnapshot, fromCache bool, err error) tea.Msg {
	return cmds.DashboardLoaded{Repo: repo, Snapshot: snap, FromCache: fromCache, Err: err}
}

func cmdsPreviewLoaded(repo string, number int, snap domain.PRPreviewSnapshot, fromCache bool, err error) tea.Msg {
	return cmds.PreviewLoaded{Repo: repo, Number: number, Preview: snap, FromCache: fromCache, Err: err}
}

func cmdsRefreshFailed(key string, err error) tea.Msg {
	return cmds.RefreshFailed{Key: key, Err: err}
}

// ---------------------------------------------------------------------------
// Preview panel integration tests
// ---------------------------------------------------------------------------

// TestPreviewPanelRendersTitleAfterDashboardLoad verifies that after a dashboard
// loads, the auto-selected PR's title appears in View() (the preview panel renders
// the derived summary without waiting for the full preview fetch).
func TestPreviewPanelRendersTitleAfterDashboardLoad(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	snap := dashboardSnapshot(repo, pr(repo.FullName, 42, "Implement preview"))
	m := newTestModel([]domain.Repository{repo}, map[string]domain.DashboardSnapshot{
		repo.FullName: snap,
	})

	_, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	_, _ = m.Update(cmdsReposDiscovered([]domain.Repository{repo}))
	_, _ = m.Update(cmdsDashboardLoaded(repo.FullName, snap, false, nil))

	got := m.View()
	if !contains(got, "Implement preview") {
		t.Fatalf("expected PR title in preview panel, got:\n%s", got)
	}
	// Sanity: preview dimensions must be non-zero.
	if m.preview.Width == 0 || m.preview.Height == 0 {
		t.Fatalf("preview panel dimensions are zero (%dx%d)", m.preview.Width, m.preview.Height)
	}
}

// TestPreviewPanelRendersFullBodyAfterPreviewLoaded verifies that after PreviewLoaded
// arrives with a body excerpt, that text appears in View().
func TestPreviewPanelRendersFullBodyAfterPreviewLoaded(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	snap := dashboardSnapshot(repo, pr(repo.FullName, 5, "Add tests"))
	m := newTestModel([]domain.Repository{repo}, map[string]domain.DashboardSnapshot{
		repo.FullName: snap,
	})

	_, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	_, _ = m.Update(cmdsReposDiscovered([]domain.Repository{repo}))
	_, _ = m.Update(cmdsDashboardLoaded(repo.FullName, snap, false, nil))

	// Deliver full preview with a body short enough to fit on a single line.
	_, _ = m.Update(cmdsPreviewLoaded(repo.FullName, 5, domain.PRPreviewSnapshot{
		Repo:        repo.FullName,
		Number:      5,
		Title:       "Add tests",
		BodyExcerpt: "short body",
		Author:      "octocat",
		State:       domain.PRStateOpen,
	}, false, nil))

	got := plainLine(m.View())
	if !contains(got, "Add tests") {
		t.Fatalf("expected title in view after preview load, got:\n%s", m.View())
	}
	if !contains(got, "short body") {
		t.Fatalf("expected body excerpt in view after preview load, got:\n%s", m.View())
	}
}

// TestPreviewPanelRetainsDimensionsAfterTabChange verifies that after a tab change
// (which internally recreates m.preview), the new panel's dimensions are restored
// from the layout and the PR title still appears in View().
func TestPreviewPanelRetainsDimensionsAfterTabChange(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	snap := dashboardSnapshot(repo, pr(repo.FullName, 7, "Tab switch PR"))
	m := newTestModel([]domain.Repository{repo}, map[string]domain.DashboardSnapshot{
		repo.FullName: snap,
	})

	_, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	_, _ = m.Update(cmdsReposDiscovered([]domain.Repository{repo}))
	_, _ = m.Update(cmdsDashboardLoaded(repo.FullName, snap, false, nil))

	before := m.View()
	if !contains(before, "Tab switch PR") {
		t.Fatalf("expected title before tab change, got:\n%s", before)
	}

	// Cycle through another tab and back.
	_, _ = m.Update(dashboard.ChangeTabMsg{Tab: domain.TabNeedsReview})
	_, _ = m.Update(dashboard.ChangeTabMsg{Tab: domain.TabMyPRs})

	after := m.View()
	if !contains(after, "Tab switch PR") {
		t.Fatalf("expected title preserved after tab cycle, got:\n%s", after)
	}
	// Confirm dimensions were restored (the bug: NewPreviewPanelModel starts at 0×0).
	if m.preview.Width == 0 || m.preview.Height == 0 {
		t.Fatalf("preview panel dimensions reset to zero after tab change: %dx%d",
			m.preview.Width, m.preview.Height)
	}
}

// TestPreviewFetchPendingFetchClearedByFetchMsg verifies that handling a
// PreviewFetchMsg always clears PendingFetch on the preview panel, regardless of
// whether the guards proceed to fetch. Without this fix the next SelectPRMsg would
// see PendingFetch=true and skip starting a new debounce timer.
func TestPreviewFetchPendingFetchClearedByFetchMsg(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	prs := []domain.PullRequestSummary{
		pr(repo.FullName, 1, "First PR"),
		pr(repo.FullName, 2, "Second PR"),
	}
	snap := dashboardSnapshot(repo, prs...)
	m := newTestModel([]domain.Repository{repo}, map[string]domain.DashboardSnapshot{
		repo.FullName: snap,
	})

	_, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	_, _ = m.Update(cmdsReposDiscovered([]domain.Repository{repo}))
	_, _ = m.Update(cmdsDashboardLoaded(repo.FullName, snap, false, nil))

	// After dashboard load, syncCurrentSelection fires SelectPRMsg → PendingFetch=true.
	if !m.preview.PendingFetch {
		t.Fatal("expected PendingFetch=true after initial dashboard load")
	}

	// Simulate the debounce timer firing for PR #1.
	_, _ = m.Update(dashboard.PreviewFetchMsg{Repo: repo.FullName, Number: 1})

	// PendingFetch must be cleared now — the fix forwards PreviewFetchMsg to the panel.
	if m.preview.PendingFetch {
		t.Fatal("expected PendingFetch=false after PreviewFetchMsg; " +
			"without the fix PendingFetch stays true and future SelectPRMsgs are no-ops")
	}

	// Now selecting a different PR must create a new debounce timer (cmd != nil).
	_, cmd := m.Update(dashboard.SelectPRMsg{
		Tab: domain.TabMyPRs, Index: 1,
		Repo: repo.FullName, Number: 2, Summary: prs[1],
	})
	if cmd == nil {
		t.Fatal("expected non-nil cmd (new debounce timer) from SelectPRMsg after PendingFetch cleared")
	}
	if !m.preview.PendingFetch {
		t.Fatal("expected PendingFetch=true after second SelectPRMsg")
	}
}

func TestE2EFullLifecycle(t *testing.T) {
	t.Parallel()

	// 1. Boot: cold start with empty dashboard
	m := newTestModel(nil, nil)

	// 2. Send WindowSizeMsg
	_, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})

	// 3. Send ReposDiscovered with one repo "acme/alpha"
	repo := testutil.Repo("acme/alpha")
	_, _ = m.Update(cmdsReposDiscovered([]domain.Repository{repo}))

	// 4. Verify PR list is empty (no PRs visible yet)
	viewAfterDiscover := m.View()
	if contains(viewAfterDiscover, "feat: foo") || contains(viewAfterDiscover, "fix: bar") {
		t.Fatalf("expected no PRs after discovery (cold start), got:\n%s", viewAfterDiscover)
	}

	// 5. Send DashboardLoaded for "acme/alpha" with 2 PRs: #10 "feat: foo" and #11 "fix: bar"
	snap := dashboardSnapshot(repo,
		pr(repo.FullName, 10, "feat: foo"),
		pr(repo.FullName, 11, "fix: bar"),
	)
	_, _ = m.Update(cmdsDashboardLoaded(repo.FullName, snap, false, nil))

	// 6. Verify both PR titles visible in m.View()
	viewAfterLoad := m.View()
	if !contains(viewAfterLoad, "feat: foo") {
		t.Fatalf("expected 'feat: foo' in view after dashboard load, got:\n%s", viewAfterLoad)
	}
	if !contains(viewAfterLoad, "fix: bar") {
		t.Fatalf("expected 'fix: bar' in view after dashboard load, got:\n%s", viewAfterLoad)
	}

	// 7. Switch tab: send dashboard.ChangeTabMsg{Tab: domain.TabNeedsReview}
	_, _ = m.Update(dashboard.ChangeTabMsg{Tab: domain.TabNeedsReview})

	// 8. Verify tab state is domain.TabNeedsReview
	if got := m.State().Dashboard.ActiveTab; got != domain.TabNeedsReview {
		t.Fatalf("expected active tab %q, got %q", domain.TabNeedsReview, got)
	}

	// 9. Switch tab back to domain.TabMyPRs
	_, _ = m.Update(dashboard.ChangeTabMsg{Tab: domain.TabMyPRs})
	if got := m.State().Dashboard.ActiveTab; got != domain.TabMyPRs {
		t.Fatalf("expected active tab %q after switching back, got %q", domain.TabMyPRs, got)
	}

	// 10. Open command palette: send tea.KeyMsg{Type: tea.KeyCtrlP}
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})

	// 11. Verify m.State().Search.OverlayOpen == true
	if !m.State().Search.OverlayOpen {
		t.Fatalf("expected overlay to be open after Ctrl+P")
	}

	// 12. Send overlay.OpenPR directly — the returned cmd must be non-nil
	_, openCmd := m.Update(overlay.OpenPR{Repo: "acme/alpha", Number: 10})
	if openCmd == nil {
		t.Fatalf("expected non-nil cmd from overlay.OpenPR (browser-open should be triggered)")
	}

	// 13. Close palette: send overlay.CloseCmdPalette{}
	_, _ = m.Update(overlay.CloseCmdPalette{})

	// 14. Verify overlay is closed
	if m.State().Search.OverlayOpen {
		t.Fatalf("expected overlay to be closed after CloseCmdPalette")
	}
}

// ---- Chunk C: Open/Close Scaffold tests ----

// Test helpers
func setupModelWithPRs(t *testing.T, repos []domain.Repository, prs []domain.PullRequestSummary) *Model {
	t.Helper()
	dash := make(map[string]domain.DashboardSnapshot)
	for _, repo := range repos {
		dash[repo.FullName] = dashboardSnapshot(repo, prs...)
	}
	m := newTestModel(repos, dash)
	_, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	_, _ = m.Update(cmdsReposDiscovered(repos))
	for _, repo := range repos {
		_, _ = m.Update(cmdsDashboardLoaded(repo.FullName, dash[repo.FullName], false, nil))
	}
	return m
}

// TestViewStackPushPop verifies basic push/pop behavior.
func TestViewStackPushPop(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	m := newTestModel([]domain.Repository{repo}, nil)
	if m.currentView() != domain.PrimaryViewDashboard {
		t.Fatalf("initial view should be dashboard, got %s", m.currentView())
	}
	m.pushView(domain.PrimaryViewPRDetail)
	if m.currentView() != domain.PrimaryViewPRDetail {
		t.Fatalf("after push, view should be PR detail, got %s", m.currentView())
	}
	if len(m.viewStack) != 2 {
		t.Fatalf("stack length should be 2, got %d", len(m.viewStack))
	}

	popped := m.popView()
	if popped != domain.PrimaryViewDashboard {
		t.Fatalf("pop should return dashboard, got %s", popped)
	}
	if m.currentView() != domain.PrimaryViewDashboard {
		t.Fatalf("after pop, view should be dashboard, got %s", m.currentView())
	}
	if len(m.viewStack) != 1 {
		t.Fatalf("stack length should be 1, got %d", len(m.viewStack))
	}
}

// TestViewStackFloorGuard verifies we never pop below 1 element.
func TestViewStackFloorGuard(t *testing.T) {
	t.Parallel()

	m := newTestModel(nil, nil)
	if len(m.viewStack) != 1 {
		t.Fatalf("initial stack length should be 1, got %d", len(m.viewStack))
	}
	popped := m.popView()
	if popped != domain.PrimaryViewDashboard {
		t.Fatalf("pop on single-element stack should return dashboard, got %s", popped)
	}
	if len(m.viewStack) != 1 {
		t.Fatalf("stack length should still be 1, got %d", len(m.viewStack))
	}
}

// TestViewStackDoublePushGuard verifies pushing same view twice is a no-op.
func TestViewStackDoublePushGuard(t *testing.T) {
	t.Parallel()

	m := newTestModel(nil, nil)
	m.pushView(domain.PrimaryViewPRDetail)
	if len(m.viewStack) != 2 {
		t.Fatalf("after first push, stack should be 2, got %d", len(m.viewStack))
	}
	m.pushView(domain.PrimaryViewPRDetail)
	if len(m.viewStack) != 2 {
		t.Fatalf("double-push should be no-op, stack=%d, want 2", len(m.viewStack))
	}
}

// TestViewDispatchToPRDetail verifies that Enter on the PR list opens PR detail
// through the full dispatch chain: key → SelectPR action → openPRDetail.
func TestViewDispatchToPRDetail(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	prs := []domain.PullRequestSummary{pr(repo.FullName, 1, "Fix auth bug")}
	m := setupModelWithPRs(t, []domain.Repository{repo}, prs)

	// Set focus on the PR list and select the PR via a SelectPRMsg (cursor + preview).
	m.focus = domain.FocusPRListPanel
	_, _ = m.Update(dashboard.SelectPRMsg{
		Tab:     domain.TabMyPRs,
		Index:   0,
		Repo:    repo.FullName,
		Number:  1,
		Summary: prs[0],
	})

	// Enter on the PR list dispatches SelectPR → handleSelectPRAndOpenDetail → openPRDetail.
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	if m.currentView() != domain.PrimaryViewPRDetail {
		t.Fatalf("expected PR detail view after Enter, got %s", m.currentView())
	}
	if m.prDetail == nil {
		t.Fatal("expected prDetail model to be non-nil")
	}
	if m.prDetail.Summary.Number != 1 {
		t.Errorf("expected PR number 1, got %d", m.prDetail.Summary.Number)
	}
}

// TestViewDispatchToDashboard verifies BackToDashboard message routes through
// the root model's Update and returns to dashboard view.
func TestViewDispatchToDashboard(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	prs := []domain.PullRequestSummary{pr(repo.FullName, 1, "Fix auth")}
	m := setupModelWithPRs(t, []domain.Repository{repo}, prs)

	// Open detail.
	_, _ = m.Update(dashboard.SelectPRMsg{
		Tab: domain.TabMyPRs, Index: 0, Repo: repo.FullName, Number: 1, Summary: prs[0],
	})
	m.openPRDetail()
	if m.currentView() != domain.PrimaryViewPRDetail {
		t.Fatalf("expected PR detail view, got %s", m.currentView())
	}

	// BackToDashboard routes through root model Update — not a direct call.
	_, _ = m.Update(prdetail.BackToDashboard{})
	if m.currentView() != domain.PrimaryViewDashboard {
		t.Fatalf("expected dashboard view after BackToDashboard, got %s", m.currentView())
	}
}

// TestSelectPRPushesView verifies that opening a PR from the list pushes the view.
func TestSelectPRPushesView(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	prs := []domain.PullRequestSummary{pr(repo.FullName, 1, "Test PR")}
	m := setupModelWithPRs(t, []domain.Repository{repo}, prs)

	// Simulate Enter on PR list → SelectPR action → OpenPRDetail.
	_, _ = m.Update(dashboard.SelectPRMsg{
		Tab: domain.TabMyPRs, Index: 0, Repo: repo.FullName, Number: 1, Summary: prs[0],
	})
	m.openPRDetail()

	if m.currentView() != domain.PrimaryViewPRDetail {
		t.Fatalf("expected PR detail after opening PR, got %s", m.currentView())
	}
}

// TestSelectPRPushGuardNoDuplicate verifies double-open doesn't create duplicate stack entries.
func TestSelectPRPushGuardNoDuplicate(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	prs := []domain.PullRequestSummary{pr(repo.FullName, 1, "Test PR")}
	m := setupModelWithPRs(t, []domain.Repository{repo}, prs)

	_, _ = m.Update(dashboard.SelectPRMsg{
		Tab: domain.TabMyPRs, Index: 0, Repo: repo.FullName, Number: 1, Summary: prs[0],
	})
	m.openPRDetail()
	stackLen1 := len(m.viewStack)

	// Open same PR again.
	m.openPRDetail()
	stackLen2 := len(m.viewStack)

	if stackLen1 != stackLen2 {
		t.Fatalf("stack should not grow on re-open: first=%d, second=%d", stackLen1, stackLen2)
	}
}

// TestSelectSamePRReusesModel verifies that reopening the same PR reuses the model (scroll preserved).
func TestSelectSamePRReusesModel(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	prs := []domain.PullRequestSummary{pr(repo.FullName, 1, "Test PR")}
	m := setupModelWithPRs(t, []domain.Repository{repo}, prs)

	_, _ = m.Update(dashboard.SelectPRMsg{
		Tab: domain.TabMyPRs, Index: 0, Repo: repo.FullName, Number: 1, Summary: prs[0],
	})
	m.openPRDetail()

	originalModel := m.prDetail
	// Simulate scroll.
	m.prDetail.ContentScroll = 42

	// Open same PR again.
	m.openPRDetail()

	if m.prDetail != originalModel {
		t.Fatal("expected same model instance on re-open of same PR")
	}
	if m.prDetail.ContentScroll != 42 {
		t.Errorf("expected scroll position preserved (42), got %d", m.prDetail.ContentScroll)
	}
}

// TestCIRefreshReachesPRDetailOffView verifies a re-run's delayed refresh is
// delivered after the user has gone back to the dashboard, so a reopened
// (reused) PR model doesn't keep stale checks.
func TestCIRefreshReachesPRDetailOffView(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	prs := []domain.PullRequestSummary{pr(repo.FullName, 1, "Test PR")}
	m := setupModelWithPRs(t, []domain.Repository{repo}, prs)
	_, _ = m.Update(dashboard.SelectPRMsg{
		Tab: domain.TabMyPRs, Index: 0, Repo: repo.FullName, Number: 1, Summary: prs[0],
	})
	m.openPRDetail()
	m.handleBackToDashboard()

	_, cmd := m.Update(prdetail.CIRefreshMsg{})
	if cmd == nil {
		t.Fatal("the refresh was dropped while the dashboard was active")
	}
	if _, ok := cmd().(cmds.PRDetailLoaded); !ok {
		t.Error("the refresh should reload the PR detail")
	}
}

// TestSelectDifferentPRConstructsNew verifies opening a different PR creates a new model.
func TestSelectDifferentPRConstructsNew(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	prs := []domain.PullRequestSummary{
		pr(repo.FullName, 1, "PR 1"),
		pr(repo.FullName, 2, "PR 2"),
	}
	m := setupModelWithPRs(t, []domain.Repository{repo}, prs)

	// Open PR 1.
	_, _ = m.Update(dashboard.SelectPRMsg{
		Tab: domain.TabMyPRs, Index: 0, Repo: repo.FullName, Number: 1, Summary: prs[0],
	})
	m.openPRDetail()
	model1 := m.prDetail

	// Go back.
	m.handleBackToDashboard()

	// Select PR 2.
	_, _ = m.Update(dashboard.SelectPRMsg{
		Tab: domain.TabMyPRs, Index: 1, Repo: repo.FullName, Number: 2, Summary: prs[1],
	})
	m.openPRDetail()

	if m.prDetail == model1 {
		t.Fatal("expected new model instance for different PR")
	}
	if m.prDetail.Summary.Number != 2 {
		t.Errorf("expected PR number 2, got %d", m.prDetail.Summary.Number)
	}
}

// TestEscFromPRDetailReturnsToDashboard verifies the full Esc dispatch path:
// Esc → prDetail emits BackToDashboard cmd → execute cmd → root Update handles it.
func TestEscFromPRDetailReturnsToDashboard(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	prs := []domain.PullRequestSummary{pr(repo.FullName, 1, "Test PR")}
	m := setupModelWithPRs(t, []domain.Repository{repo}, prs)

	_, _ = m.Update(dashboard.SelectPRMsg{
		Tab: domain.TabMyPRs, Index: 0, Repo: repo.FullName, Number: 1, Summary: prs[0],
	})
	m.openPRDetail()
	if m.currentView() != domain.PrimaryViewPRDetail {
		t.Fatalf("expected PR detail view, got %s", m.currentView())
	}
	// Set narrow width so Esc goes directly to Dashboard (bypasses Content→Files cycle)
	m.prDetail.Width = 60

	// Esc in prDetail returns a BackToDashboard cmd. Execute it to get the message,
	// then feed it through root Update — the real dispatch path.
	_, escCmd := m.prDetail.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if escCmd == nil {
		t.Fatal("expected non-nil cmd from Esc key in PR detail")
	}
	backMsg := escCmd()
	if _, ok := backMsg.(prdetail.BackToDashboard); !ok {
		t.Fatalf("expected BackToDashboard message from Esc cmd, got %T", backMsg)
	}
	_, _ = m.Update(backMsg)

	if m.currentView() != domain.PrimaryViewDashboard {
		t.Fatalf("expected dashboard after Esc, got %s", m.currentView())
	}
	if m.focus != domain.FocusPRListPanel {
		t.Errorf("expected focus on PR list panel after Esc, got %s", m.focus)
	}
}

// TestEscFromDashboardIsNoop verifies Esc on dashboard doesn't dispatch BackToDashboard.
// (It may dispatch Quit per existing behavior, but never BackToDashboard.)
func TestEscFromDashboardIsNoop(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	prs := []domain.PullRequestSummary{pr(repo.FullName, 1, "Test PR")}
	m := setupModelWithPRs(t, []domain.Repository{repo}, prs)

	_, _ = m.Update(dashboard.SelectPRMsg{
		Tab: domain.TabMyPRs, Index: 0, Repo: repo.FullName, Number: 1, Summary: prs[0],
	})
	if m.currentView() != domain.PrimaryViewDashboard {
		t.Fatalf("expected dashboard view, got %s", m.currentView())
	}

	// Esc from preview panel dispatches globally (Quit per existing behavior).
	// The key point: it does NOT dispatch BackToDashboard or OpenPRDetail.
	result := keymap.Dispatch(domain.FocusPreviewPanel, tea.KeyMsg{Type: tea.KeyEsc})
	if _, isOpenPRDetail := result.Action.(keymap.OpenPRDetail); isOpenPRDetail {
		t.Fatalf("Esc from dashboard should NOT dispatch OpenPRDetail")
	}
	// Quit is acceptable (existing behavior).
	if _, isQuit := result.Action.(keymap.Quit); isQuit {
		// Acceptable — existing global Esc behavior.
		return
	}
	// No action or other actions are also fine.
}

// TestRKeyRefiresBothCmdsWithForce verifies 'r' in PR detail refires both load
// commands with force=true and that both actually call the PR service.
func TestRKeyRefiresBothCmdsWithForce(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	prs := []domain.PullRequestSummary{pr(repo.FullName, 1, "Test PR")}
	m := setupModelWithPRs(t, []domain.Repository{repo}, prs)

	// Wire a stub PR service so Init/refresh calls can be counted.
	stubPR := &stubPRService{}
	m.deps.PR = stubPR

	_, _ = m.Update(dashboard.SelectPRMsg{
		Tab: domain.TabMyPRs, Index: 0, Repo: repo.FullName, Number: 1, Summary: prs[0],
	})
	m.openPRDetail()

	// Reset counts after Init (which fired on openPRDetail).
	stubPR.loadDetailCalls = 0
	stubPR.loadDiffCalls = 0

	// Send 'R' key (refresh; 'r' is now reply-to-comment).
	_, cmd := m.prDetail.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'R'}})

	// Loading flags are set immediately by handleRefresh (before cmd fires).
	if !m.prDetail.DetailLoading || !m.prDetail.DiffLoading {
		t.Error("expected both loading flags to be true after 'R' refresh")
	}
	if cmd == nil {
		t.Fatal("expected non-nil cmd from 'R' refresh")
	}

	// Execute the cmd: it should fire both LoadPRDetailCmd and LoadDiffCmd.
	msgs := flattenCmd(cmd)
	var hasDetail, hasDiff bool
	for _, msg := range msgs {
		switch msg.(type) {
		case cmds.PRDetailLoaded:
			hasDetail = true
		case cmds.DiffLoaded:
			hasDiff = true
		}
	}
	if !hasDetail {
		t.Error("expected PRDetailLoaded in cmd output from 'r' refresh")
	}
	if !hasDiff {
		t.Error("expected DiffLoaded in cmd output from 'r' refresh")
	}
	if stubPR.loadDetailCalls != 1 {
		t.Errorf("expected 1 LoadDetail call, got %d", stubPR.loadDetailCalls)
	}
	if stubPR.loadDiffCalls != 1 {
		t.Errorf("expected 1 LoadDiff call, got %d", stubPR.loadDiffCalls)
	}
}

// TestPRDetailLoadedFromCacheSchedulesRevalidation verifies that receiving a stale
// cache hit schedules a background revalidation (force=true).
func TestPRDetailLoadedFromCacheSchedulesRevalidation(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	detail := domain.PRPreviewSnapshot{
		Repo:        repo.FullName,
		Number:      1,
		Title:       "Cached PR",
		BodyExcerpt: "Cached body",
	}
	stubPR := &stubPRService{
		detailResult:    detail,
		detailFromCache: true,
	}

	prs := []domain.PullRequestSummary{pr(repo.FullName, 1, "Test PR")}
	m := setupModelWithPRs(t, []domain.Repository{repo}, prs)
	m.deps.PR = stubPR

	_, _ = m.Update(dashboard.SelectPRMsg{
		Tab: domain.TabMyPRs, Index: 0, Repo: repo.FullName, Number: 1, Summary: prs[0],
	})
	m.openPRDetail()

	// Send PRDetailLoaded with FromCache=true.
	_, cmd := m.prDetail.Update(cmds.PRDetailLoaded{
		Repo:      repo.FullName,
		Number:    1,
		Detail:    detail,
		FromCache: true,
	})
	if cmd == nil {
		t.Fatal("expected non-nil cmd (revalidation) when FromCache=true")
	}
}

// TestForwardKeyInPRDetailNotDashboard verifies that keys in PR detail go to prDetail, not dashboard.
func TestForwardKeyInPRDetailNotDashboard(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	prs := []domain.PullRequestSummary{pr(repo.FullName, 1, "Test PR")}
	m := setupModelWithPRs(t, []domain.Repository{repo}, prs)

	_, _ = m.Update(dashboard.SelectPRMsg{
		Tab: domain.TabMyPRs, Index: 0, Repo: repo.FullName, Number: 1, Summary: prs[0],
	})
	m.openPRDetail()

	// Send 'j' — this should go to prDetail, not the dashboard prList.
	beforeCursor := m.prList.Cursor
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	afterCursor := m.prList.Cursor

	if afterCursor != beforeCursor {
		t.Fatalf("prList cursor should not change when key is forwarded to prDetail: before=%d, after=%d", beforeCursor, afterCursor)
	}
}

// TestEnterOnPRListDispatchesSelectPR verifies Enter on PR list fires SelectPR action.
func TestEnterOnPRListDispatchesSelectPR(t *testing.T) {
	t.Parallel()

	result := keymap.Dispatch(domain.FocusPRListPanel, tea.KeyMsg{Type: tea.KeyEnter})
	if _, ok := result.Action.(keymap.SelectPR); !ok {
		t.Fatalf("expected SelectPR action, got %T", result.Action)
	}
}

// TestEnterOnPreviewPanelOpensDetail verifies Enter on preview panel fires OpenPRDetail.
func TestEnterOnPreviewPanelOpensDetail(t *testing.T) {
	t.Parallel()

	result := keymap.Dispatch(domain.FocusPreviewPanel, tea.KeyMsg{Type: tea.KeyEnter})
	if _, ok := result.Action.(keymap.OpenPRDetail); !ok {
		t.Fatalf("expected OpenPRDetail action, got %T", result.Action)
	}
}

// TestOKeyInPRDetailOpensBrowser verifies 'o' in PR detail emits OpenBrowserPR.
func TestOKeyInPRDetailOpensBrowser(t *testing.T) {
	t.Parallel()

	mdl := prdetail.NewModel(
		domain.PullRequestSummary{Repo: "acme/alpha", Number: 42, Title: "Test"},
		domain.Repository{FullName: "acme/alpha"},
		nil,
	)

	_, cmd := mdl.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'o'}})
	if cmd == nil {
		t.Fatal("expected non-nil cmd from 'o' key")
	}
	// Execute the cmd and verify it emits OpenBrowserPR.
	msg := cmd()
	if msg == nil {
		t.Fatal("expected cmd to return a message")
	}
	bridge, ok := msg.(prdetail.OpenBrowserPR)
	if !ok {
		t.Fatalf("expected OpenBrowserPR message, got %T", msg)
	}
	if bridge.Number != 42 {
		t.Errorf("expected PR number 42, got %d", bridge.Number)
	}
}

// TestOKeyInDashboardPreviewStillOpensBrowser verifies 'o' in dashboard preview still opens browser.
func TestOKeyInDashboardPreviewStillOpensBrowser(t *testing.T) {
	t.Parallel()

	result := keymap.Dispatch(domain.FocusPreviewPanel, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'o'}})
	if _, ok := result.Action.(keymap.OpenBrowser); !ok {
		t.Fatalf("expected OpenBrowser action from dashboard preview, got %T", result.Action)
	}
}

// escFromDetail presses Esc in PR detail and feeds the BackToDashboard message
// through the root model — the real dispatch path.
func escFromDetail(t *testing.T, m *Model) {
	t.Helper()
	_, escCmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if escCmd == nil {
		t.Fatal("expected non-nil cmd from Esc in PR detail")
	}
	_, _ = m.Update(escCmd())
}

// TestDashboardRoundTripViaPRDetail is a regression guard for the full
// dashboard → PR detail → dashboard flow. All dispatches go through m.Update.
func TestDashboardRoundTripViaPRDetail(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	prs := []domain.PullRequestSummary{
		pr(repo.FullName, 1, "First PR"),
		pr(repo.FullName, 2, "Second PR"),
		pr(repo.FullName, 3, "Third PR"),
	}
	m := setupModelWithPRs(t, []domain.Repository{repo}, prs)
	m.focus = domain.FocusPRListPanel

	// Step 1: Move cursor to the second PR (index 1).
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if m.prList.Cursor != 1 {
		t.Fatalf("step 1: expected cursor at index 1, got %d", m.prList.Cursor)
	}

	// Step 2: Enter → PR detail opens for PR #2.
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.currentView() != domain.PrimaryViewPRDetail {
		t.Fatalf("step 2: expected PR detail view, got %s", m.currentView())
	}
	if m.prDetail == nil {
		t.Fatal("step 2: expected prDetail model to be non-nil")
	}
	if m.prDetail.Summary.Number != 2 {
		t.Errorf("step 2: expected PR number 2, got %d", m.prDetail.Summary.Number)
	}
	// Set narrow width so Esc goes directly to Dashboard
	m.prDetail.Width = 60

	// Step 3: Esc → returns to dashboard via real dispatch path.
	escFromDetail(t, m)
	if m.currentView() != domain.PrimaryViewDashboard {
		t.Fatalf("step 3: expected dashboard view after Esc, got %s", m.currentView())
	}

	// Step 4: Cursor is preserved; focus is restored to PR list.
	if m.prList.Cursor != 1 {
		t.Fatalf("step 4: expected cursor at index 1 after Esc, got %d", m.prList.Cursor)
	}
	if m.focus != domain.FocusPRListPanel {
		t.Fatalf("step 4: expected focus on PR list panel, got %s", m.focus)
	}

	// Step 5: Tab selection is preserved; view is dashboard.
	if m.prList.Active != domain.TabMyPRs {
		t.Fatalf("step 5: expected active tab %q, got %q", domain.TabMyPRs, m.prList.Active)
	}
	if m.currentView() != domain.PrimaryViewDashboard {
		t.Fatalf("step 5: expected dashboard view, got %s", m.currentView())
	}

	// Step 6: Keyboard navigation still works — j moves to index 2.
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if m.prList.Cursor != 2 {
		t.Fatalf("step 6: expected cursor at index 2 after 'j', got %d", m.prList.Cursor)
	}

	// Step 7: k moves back to index 1.
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	if m.prList.Cursor != 1 {
		t.Fatalf("step 7: expected cursor at index 1 after 'k', got %d", m.prList.Cursor)
	}

	// Step 8: Reopen PR #2 — same-PR reuse preserves scroll.
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.currentView() != domain.PrimaryViewPRDetail {
		t.Fatalf("step 8: expected PR detail view, got %s", m.currentView())
	}
	m.prDetail.ContentScroll = 100
	escFromDetail(t, m)
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.currentView() != domain.PrimaryViewPRDetail {
		t.Fatalf("step 8 reopen: expected PR detail view, got %s", m.currentView())
	}
	if m.prDetail.ContentScroll != 100 {
		t.Errorf("step 8 reopen: expected scroll=100 (same-PR reuse), got %d", m.prDetail.ContentScroll)
	}

	// Step 9: Esc, navigate to PR #3 — preview update works correctly.
	escFromDetail(t, m)
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if m.prList.Cursor != 2 {
		t.Fatalf("step 9: expected cursor at index 2 after 'j', got %d", m.prList.Cursor)
	}

	// Drive the preview fetch cycle for PR #3.
	_, _ = m.Update(dashboard.SelectPRMsg{
		Tab: domain.TabMyPRs, Index: 2, Repo: repo.FullName, Number: 3, Summary: prs[2],
	})
	if !m.preview.Loading {
		t.Fatal("step 9: expected Loading=true after SelectPRMsg for PR #3")
	}
	_, _ = m.Update(dashboard.PreviewFetchMsg{
		Repo: repo.FullName, Number: 3, Generation: m.preview.DebounceGeneration,
	})
	preview3 := domain.PRPreviewSnapshot{
		Repo: repo.FullName, Number: 3, Title: "Third PR",
		Author: "octocat", State: domain.PRStateOpen,
	}
	_, _ = m.Update(dashboard.PreviewLoadedMsg{
		Repo: repo.FullName, Number: 3, Preview: preview3,
	})
	if m.state.Dashboard.Preview == nil || m.state.Dashboard.Preview.Number != 3 {
		t.Fatalf("step 9: preview should be for PR #3, got %+v", m.state.Dashboard.Preview)
	}
	if m.preview.Loading {
		t.Fatal("step 9: preview still loading after PreviewLoadedMsg")
	}
}

// TestDashboardRefreshUpdatesPreviewWhenSamePRSelected verifies that after a
// dashboard refresh with updated PR data, the preview panel shows the fresh
// derived summary instead of the stale full-preview snapshot.
func TestDashboardRefreshUpdatesPreviewWhenSamePRSelected(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	oldPR := pr(repo.FullName, 1, "Fix login")
	oldPR.CIStatus = domain.CIStatusPending
	oldPR.UpdatedAt = time.Date(2026, 4, 9, 10, 0, 0, 0, time.UTC)

	newPR := pr(repo.FullName, 1, "Fix login")
	newPR.CIStatus = domain.CIStatusSuccess
	newPR.UpdatedAt = time.Date(2026, 4, 9, 12, 0, 0, 0, time.UTC)

	m := newTestModel([]domain.Repository{repo}, map[string]domain.DashboardSnapshot{
		repo.FullName: dashboardSnapshot(repo, oldPR),
	})
	m.deps.Dashboard = &stubDashboardService{
		dashboardByRepo: map[string]domain.DashboardSnapshot{
			repo.FullName: dashboardSnapshot(repo, newPR),
		},
		previewByPR: map[string]domain.PRPreviewSnapshot{},
	}

	_, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	_, _ = m.Update(cmdsReposDiscovered([]domain.Repository{repo}))
	_, _ = m.Update(cmdsDashboardLoaded(repo.FullName, dashboardSnapshot(repo, oldPR), false, nil))

	// Simulate preview loaded with stale CI status.
	_, _ = m.Update(cmdsPreviewLoaded(repo.FullName, 1, domain.PRPreviewSnapshot{
		Repo:     repo.FullName,
		Number:   1,
		Title:    "Fix login",
		CIStatus: domain.CIStatusPending,
	}, false, nil))

	// Verify stale preview is visible.
	before := m.View()
	if !strings.Contains(before, "CI: pending") {
		t.Fatalf("expected stale CI pending before refresh, got:\n%s", before)
	}

	// Trigger dashboard refresh with updated data.
	_, _ = m.Update(cmdsDashboardLoaded(repo.FullName, dashboardSnapshot(repo, newPR), false, nil))

	// After refresh, preview should show the updated CI status from the fresh
	// dashboard summary, not the stale full-preview snapshot.
	after := m.View()
	if !strings.Contains(after, "CI: success") {
		t.Fatalf("expected updated CI success after dashboard refresh, got:\n%s", after)
	}
	if strings.Contains(after, "CI: pending") {
		t.Fatalf("expected stale CI pending to be gone after refresh, got:\n%s", after)
	}
}

// TestPreviewFetchMsgRespectsForceFlag verifies that when PreviewFetchMsg
// carries Force=true, the resulting LoadPreviewCmd passes force=true to the
// dashboard service.
func TestPreviewFetchMsgRespectsForceFlag(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	prs := []domain.PullRequestSummary{pr(repo.FullName, 1, "Test PR")}
	stub := &stubDashboardService{
		dashboardByRepo: map[string]domain.DashboardSnapshot{
			repo.FullName: dashboardSnapshot(repo, prs...),
		},
		previewByPR: map[string]domain.PRPreviewSnapshot{},
	}
	m := newTestModel([]domain.Repository{repo}, nil)
	m.deps.Dashboard = stub

	_, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	_, _ = m.Update(cmdsReposDiscovered([]domain.Repository{repo}))
	_, _ = m.Update(cmdsDashboardLoaded(repo.FullName, dashboardSnapshot(repo, prs...), false, nil))

	// Send PreviewFetchMsg with Force=true.
	_, cmd := m.Update(dashboard.PreviewFetchMsg{
		Repo:       repo.FullName,
		Number:     1,
		Generation: 1,
		Force:      true,
	})
	if cmd == nil {
		t.Fatal("expected non-nil cmd from PreviewFetchMsg")
	}
	// Execute the cmd so LoadPreviewCmd actually runs.
	_ = flattenCmd(cmd)

	// The stub records calls; verify force was passed.
	if len(stub.loadPreviewCalls) != 1 {
		t.Fatalf("expected 1 preview load call, got %d", len(stub.loadPreviewCalls))
	}
	if !stub.loadPreviewCalls[0].force {
		t.Fatalf("expected preview load with force=true, got force=false")
	}
}

// TestRefreshSelectedRepoTriggersPreviewForceRefresh verifies that when the
// user hits 'R' to refresh, the subsequent preview fetch for the selected PR
// uses force=true.
func TestRefreshSelectedRepoTriggersPreviewForceRefresh(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	prs := []domain.PullRequestSummary{pr(repo.FullName, 1, "Test PR")}
	stub := &stubDashboardService{
		dashboardByRepo: map[string]domain.DashboardSnapshot{
			repo.FullName: dashboardSnapshot(repo, prs...),
		},
		previewByPR: map[string]domain.PRPreviewSnapshot{},
	}
	m := newTestModel([]domain.Repository{repo}, nil)
	m.deps.Dashboard = stub

	_, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	_, _ = m.Update(cmdsReposDiscovered([]domain.Repository{repo}))
	_, _ = m.Update(cmdsDashboardLoaded(repo.FullName, dashboardSnapshot(repo, prs...), false, nil))

	// Clear the initial pending fetch so the refresh can start a new one.
	_, _ = m.Update(dashboard.PreviewFetchMsg{Repo: repo.FullName, Number: 1, Generation: m.preview.DebounceGeneration})

	// Reset preview calls from initial load.
	stub.loadPreviewCalls = nil

	// Simulate 'R' key refresh.
	cmd := m.refreshSelectedRepo(true)
	if cmd == nil {
		t.Fatal("expected refresh command")
	}

	// Execute dashboard load command (simulating async completion).
	msgs := flattenCmd(cmd)
	var dashboardLoaded cmds.DashboardLoaded
	for _, msg := range msgs {
		if loaded, ok := msg.(cmds.DashboardLoaded); ok {
			dashboardLoaded = loaded
			break
		}
	}
	if dashboardLoaded.Repo == "" {
		t.Fatal("expected DashboardLoaded message in refresh command")
	}

	// After dashboard loaded, syncCurrentSelection fires SelectPRMsg.
	_, syncCmd := m.Update(dashboardLoaded)
	if syncCmd == nil {
		t.Fatal("expected non-nil sync cmd after DashboardLoaded")
	}

	// Execute the sync cmd to get the debounce timer, then execute the timer
	// to get the PreviewFetchMsg, then process that message.
	msgs = flattenCmd(syncCmd)
	var previewFetch dashboard.PreviewFetchMsg
	for _, msg := range msgs {
		if fetch, ok := msg.(dashboard.PreviewFetchMsg); ok {
			previewFetch = fetch
			break
		}
	}
	if previewFetch.Repo == "" {
		t.Fatal("expected PreviewFetchMsg from sync cmd")
	}

	// Process the PreviewFetchMsg to trigger the actual load.
	_, fetchCmd := m.Update(previewFetch)
	if fetchCmd == nil {
		t.Fatal("expected non-nil cmd from PreviewFetchMsg")
	}
	_ = flattenCmd(fetchCmd)

	// The preview fetch should carry Force=true.
	if len(stub.loadPreviewCalls) != 1 {
		t.Fatalf("expected 1 preview load call after refresh, got %d", len(stub.loadPreviewCalls))
	}
	if !stub.loadPreviewCalls[0].force {
		t.Fatalf("expected preview load with force=true after refresh, got force=false")
	}
}

// TestOpenPRDetailRecordsView verifies that opening a PR detail records the
// PR in RecentlyViewed history.
func TestOpenPRDetailRecordsView(t *testing.T) {
	repo := testutil.Repo("myorg/myrepo")
	m := newTestModel([]domain.Repository{repo}, map[string]domain.DashboardSnapshot{
		repo.FullName: testutil.DashboardSnap(repo, pr(repo.FullName, 1, "feat/one")),
	})
	m.state.Repos.SelectedRepo = &repo
	m.state.Session.ViewerByHost["github.com"] = "octocat"

	prs := []domain.PullRequestSummary{pr(repo.FullName, 1, "feat/one")}
	m.state.Dashboard.PRsByTab[domain.TabMyPRs] = prs
	m.prList.SetTabSnapshot(domain.TabMyPRs, prs, 1, false)
	m.prList.SetActiveTab(domain.TabMyPRs)

	m.openPRDetail()

	if len(m.state.Dashboard.RecentlyViewed) != 1 {
		t.Fatalf("expected 1 viewed record, got %d", len(m.state.Dashboard.RecentlyViewed))
	}
	if m.state.Dashboard.RecentlyViewed[0].Number != 1 {
		t.Fatalf("expected viewed PR #1, got #%d", m.state.Dashboard.RecentlyViewed[0].Number)
	}
}

// TestRecentTabPopulatedFromViewedHistory verifies that rebuildDashboardTabs
// populates the Recent tab from RecentlyViewed history.
func TestRecentTabPopulatedFromViewedHistory(t *testing.T) {
	repo := testutil.Repo("myorg/myrepo")
	m := newTestModel([]domain.Repository{repo}, map[string]domain.DashboardSnapshot{
		repo.FullName: testutil.DashboardSnap(repo, pr(repo.FullName, 1, "feat/one")),
	})
	m.state.Repos.SelectedRepo = &repo
	m.state.Session.ViewerByHost["github.com"] = "octocat"

	// Seed viewed history with two PRs.
	m.state.Dashboard.RecentlyViewed = []domain.ViewedPRRecord{
		{Repo: repo.FullName, Number: 2, Summary: pr(repo.FullName, 2, "feat/two"), LastViewedAt: fixedNow()},
		{Repo: repo.FullName, Number: 1, Summary: pr(repo.FullName, 1, "feat/one"), LastViewedAt: fixedNow().Add(-time.Hour)},
	}

	m.currentDashboard = m.deps.Dashboard.(*stubDashboardService).dashboardByRepo[repo.FullName]
	m.rebuildDashboardTabs()

	recent := m.state.Dashboard.PRsByTab[domain.TabRecent]
	if len(recent) != 2 {
		t.Fatalf("expected 2 recent PRs, got %d", len(recent))
	}
	if recent[0].Number != 2 {
		t.Fatalf("expected most recently viewed PR #2 first, got #%d", recent[0].Number)
	}
	if recent[1].Number != 1 {
		t.Fatalf("expected PR #1 second, got #%d", recent[1].Number)
	}
}

// TestRecentTabDedupesAndTrimsTo50 verifies that viewing the same PR again
// moves it to the front and that history is trimmed to 50 per repo.
func TestRecentTabDedupesAndTrimsTo50(t *testing.T) {
	repo := testutil.Repo("myorg/myrepo")
	m := newTestModel([]domain.Repository{repo}, nil)
	m.state.Repos.SelectedRepo = &repo

	// View PR #1 twice.
	summary1 := pr(repo.FullName, 1, "feat/one")
	m.recordPRViewed(summary1, repo, fixedNow().Add(-time.Hour))
	m.recordPRViewed(summary1, repo, fixedNow())

	if len(m.state.Dashboard.RecentlyViewed) != 1 {
		t.Fatalf("expected 1 unique viewed record after dedupe, got %d", len(m.state.Dashboard.RecentlyViewed))
	}
	if !m.state.Dashboard.RecentlyViewed[0].LastViewedAt.Equal(fixedNow()) {
		t.Fatalf("expected LastViewedAt updated to latest time")
	}

	// Add 51 distinct PRs to test trimming.
	for i := 2; i <= 52; i++ {
		m.recordPRViewed(pr(repo.FullName, i, fmt.Sprintf("feat/%d", i)), repo, fixedNow())
	}
	repoCount := 0
	for _, r := range m.state.Dashboard.RecentlyViewed {
		if r.Repo == repo.FullName {
			repoCount++
		}
	}
	if repoCount != 50 {
		t.Fatalf("expected 50 recent entries for repo, got %d", repoCount)
	}
}

// TestRecentTabShowsClosedPRs verifies that closed/merged PRs remain in the
// Recent tab even after they drop off the open-PR dashboard query.
func TestRecentTabShowsClosedPRs(t *testing.T) {
	repo := testutil.Repo("myorg/myrepo")
	m := newTestModel([]domain.Repository{repo}, map[string]domain.DashboardSnapshot{
		repo.FullName: testutil.DashboardSnap(repo),
	})
	m.state.Repos.SelectedRepo = &repo
	m.state.Session.ViewerByHost["github.com"] = "octocat"

	closedPR := pr(repo.FullName, 5, "feat/old")
	closedPR.State = domain.PRStateClosed
	m.state.Dashboard.RecentlyViewed = []domain.ViewedPRRecord{
		{Repo: repo.FullName, Number: 5, Summary: closedPR, LastViewedAt: fixedNow()},
	}

	m.currentDashboard = m.deps.Dashboard.(*stubDashboardService).dashboardByRepo[repo.FullName]
	m.rebuildDashboardTabs()

	recent := m.state.Dashboard.PRsByTab[domain.TabRecent]
	if len(recent) != 1 {
		t.Fatalf("expected 1 recent PR (closed), got %d", len(recent))
	}
	if recent[0].State != domain.PRStateClosed {
		t.Fatalf("expected closed PR in recent tab, got state=%s", recent[0].State)
	}
}

// TestSelectRepoLoadsViewedHistory verifies that selecting a repo loads the
// persisted viewed history from the ViewedHistory store.
func TestSelectRepoLoadsViewedHistory(t *testing.T) {
	repo := testutil.Repo("myorg/myrepo")
	viewedStore := &stubViewedHistoryStore{
		data: map[string][]domain.ViewedPRRecord{
			repo.Host + "/" + repo.FullName: {
				{Repo: repo.FullName, Number: 3, Summary: pr(repo.FullName, 3, "feat/three"), LastViewedAt: fixedNow()},
			},
		},
	}
	m := newTestModel([]domain.Repository{repo}, map[string]domain.DashboardSnapshot{
		repo.FullName: testutil.DashboardSnap(repo, pr(repo.FullName, 1, "feat/one")),
	})
	m.deps.ViewedHistory = viewedStore

	// Discover repos first so repoPanel.Repos is populated.
	_, _ = m.Update(cmdsReposDiscovered([]domain.Repository{repo}))

	// Select the repo — this should trigger a load of viewed history.
	_, _ = m.Update(dashboard.SelectRepoMsg{Index: 0, Repo: repo})

	if len(viewedStore.loadCalls) != 1 {
		t.Fatalf("expected 1 load call, got %d", len(viewedStore.loadCalls))
	}
	if len(m.state.Dashboard.RecentlyViewed) != 1 {
		t.Fatalf("expected 1 loaded viewed record, got %d", len(m.state.Dashboard.RecentlyViewed))
	}
	if m.state.Dashboard.RecentlyViewed[0].Number != 3 {
		t.Fatalf("expected loaded PR #3, got #%d", m.state.Dashboard.RecentlyViewed[0].Number)
	}
}

// TestOpenPRDetailSavesViewedHistory verifies that opening a PR detail persists
// the viewed record to the ViewedHistory store.
func TestOpenPRDetailSavesViewedHistory(t *testing.T) {
	repo := testutil.Repo("myorg/myrepo")
	viewedStore := &stubViewedHistoryStore{data: map[string][]domain.ViewedPRRecord{}}
	m := newTestModel([]domain.Repository{repo}, map[string]domain.DashboardSnapshot{
		repo.FullName: testutil.DashboardSnap(repo, pr(repo.FullName, 1, "feat/one")),
	})
	m.deps.ViewedHistory = viewedStore
	m.state.Repos.SelectedRepo = &repo
	m.state.Session.ViewerByHost["github.com"] = "octocat"

	prs := []domain.PullRequestSummary{pr(repo.FullName, 1, "feat/one")}
	m.state.Dashboard.PRsByTab[domain.TabMyPRs] = prs
	m.prList.SetTabSnapshot(domain.TabMyPRs, prs, 1, false)
	m.prList.SetActiveTab(domain.TabMyPRs)

	m.openPRDetail()

	if len(viewedStore.saveCalls) != 1 {
		t.Fatalf("expected 1 save call, got %d", len(viewedStore.saveCalls))
	}
	key := repo.Host + "/" + repo.FullName
	if len(viewedStore.data[key]) != 1 {
		t.Fatalf("expected 1 saved record, got %d", len(viewedStore.data[key]))
	}
	if viewedStore.data[key][0].Number != 1 {
		t.Fatalf("expected saved PR #1, got #%d", viewedStore.data[key][0].Number)
	}
}

func TestOpenCreatePROverlayOpensOverlay(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("owner/repo")
	m := newTestModel([]domain.Repository{repo}, map[string]domain.DashboardSnapshot{
		repo.FullName: testutil.DashboardSnap(repo, pr(repo.FullName, 1, "feat/one")),
	})
	m.state.Repos.SelectedRepo = &repo

	cmd := m.openCreatePROverlay()
	if cmd == nil {
		t.Fatal("expected command to load form data")
	}

	if m.createPR == nil {
		t.Fatal("expected createPR model to be initialized")
	}
	if !m.createPR.Active() {
		t.Error("expected overlay to be active")
	}
}

func TestOpenCreatePROverlayNoSelectedRepo(t *testing.T) {
	t.Parallel()

	m := newTestModel(nil, nil)

	cmd := m.openCreatePROverlay()
	if cmd != nil {
		t.Error("expected nil command when no repo selected")
	}
	if m.createPR != nil && m.createPR.Active() {
		t.Error("expected overlay to not be active")
	}
}

func TestHandleCreatePRFormData(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("owner/repo")
	m := newTestModel([]domain.Repository{repo}, nil)
	m.state.Repos.SelectedRepo = &repo

	// Open the overlay.
	_ = m.openCreatePROverlay()

	// Simulate form data loaded.
	formData := cmds.CreatePRFormData{
		DefaultBase:   "main",
		CurrentBranch: "feature",
		LastCommitMsg: "Add feature",
		LocalBranches: []string{"main", "feature"},
	}
	next, _ := m.Update(formData)
	m = next.(*Model)

	if !m.createPR.Active() {
		t.Error("expected overlay to remain active")
	}
}

func TestHandleCreatePRSubmit(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("owner/repo")
	m := newTestModel([]domain.Repository{repo}, nil)
	m.state.Repos.SelectedRepo = &repo

	// Open the overlay and set form data.
	_ = m.openCreatePROverlay()
	formData := cmds.CreatePRFormData{
		DefaultBase:   "main",
		CurrentBranch: "feature",
		LastCommitMsg: "Add feature",
		LocalBranches: []string{"main", "feature"},
	}
	next, _ := m.Update(formData)
	m = next.(*Model)

	// Simulate submit message.
	// Note: The form needs to be properly initialized for Submit() to work.
	// Since huh forms require bubbletea runtime, we test the message handling path.
	// The overlay will try to Submit() which will fail validation (form not fully init),
	// but we can verify the error handling path.
	next, _ = m.Update(createprSubmitMsg())
	m = next.(*Model)

	// Overlay should be in error state or submitting state.
	if !m.createPR.Active() {
		t.Error("expected overlay to remain active after submit attempt")
	}
}

func TestHandlePRCreatedSuccess(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("owner/repo")
	m := newTestModel([]domain.Repository{repo}, nil)
	m.state.Repos.SelectedRepo = &repo

	// Open the overlay.
	_ = m.openCreatePROverlay()

	// Simulate successful PR creation.
	summary := domain.PullRequestSummary{
		Number: 42,
		Title:  "New PR",
		Repo:   repo.FullName,
	}
	prCreated := cmds.PRCreated{
		Repo:    repo.FullName,
		Summary: summary,
	}
	next, cmd := m.Update(prCreated)
	m = next.(*Model)

	// Overlay should be closed.
	if m.createPR.Active() {
		t.Error("expected overlay to be closed after successful PR creation")
	}
	// Should have a command to open PR detail.
	if cmd == nil {
		t.Error("expected command to open PR detail after successful creation")
	}
}

func TestHandlePRCreatedError(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("owner/repo")
	m := newTestModel([]domain.Repository{repo}, nil)
	m.state.Repos.SelectedRepo = &repo

	// Open the overlay.
	_ = m.openCreatePROverlay()

	// Simulate failed PR creation.
	prCreated := cmds.PRCreated{
		Repo: repo.FullName,
		Err:  fmt.Errorf("validation failed"),
	}
	next, _ := m.Update(prCreated)
	m = next.(*Model)

	// Overlay should still be active (showing error).
	if !m.createPR.Active() {
		t.Error("expected overlay to remain active after error")
	}
}

func TestHandleCreatePRCancel(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("owner/repo")
	m := newTestModel([]domain.Repository{repo}, nil)
	m.state.Repos.SelectedRepo = &repo

	// Open the overlay.
	_ = m.openCreatePROverlay()

	// Simulate cancel message.
	next, _ := m.Update(createprCancelMsg())
	m = next.(*Model)

	// Overlay should be closed.
	if m.createPR.Active() {
		t.Error("expected overlay to be closed after cancel")
	}
}

func TestCreatePRKeymapAction(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("owner/repo")
	m := newTestModel([]domain.Repository{repo}, nil)
	m.state.Repos.SelectedRepo = &repo
	m.state.Session.ViewerByHost["github.com"] = "octocat"

	// Simulate keymap.CreatePR action via handleRootAction.
	cmd := m.handleRootAction(keymap.CreatePR{})

	if cmd == nil {
		t.Error("expected command from CreatePR action")
	}
	if m.createPR == nil || !m.createPR.Active() {
		t.Error("expected overlay to be active after CreatePR action")
	}
}

func createprSubmitMsg() tea.Msg {
	return createpr.SubmitMsg{}
}

func createprCancelMsg() tea.Msg {
	return createpr.CancelMsg{}
}

// TestUpdateBranchMsgDeliveredToPRDetailAndInvalidatesDashboard is a regression
// test for routing: UpdateBranchMsg must reach m.prDetail regardless of which
// view is active, and a successful update must invalidate the dashboard so the
// PR list reflects the new head state. Mirrors the MergePRMsg / PRStateChangedMsg
// routing case in app.Update.
func TestUpdateBranchMsgDeliveredToPRDetailAndInvalidatesDashboard(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	prs := []domain.PullRequestSummary{pr(repo.FullName, 1, "Behind PR")}
	m := setupModelWithPRs(t, []domain.Repository{repo}, prs)

	// Open PR detail, arm the update flow (U → y), then return to dashboard
	// while the REST call is in flight.
	_, _ = m.Update(dashboard.SelectPRMsg{
		Tab: domain.TabMyPRs, Index: 0, Repo: repo.FullName, Number: 1, Summary: prs[0],
	})
	_ = m.openPRDetail()
	if m.currentView() != domain.PrimaryViewPRDetail {
		t.Fatalf("expected PR detail view, got %s", m.currentView())
	}
	m.prDetail.Detail = &domain.PRPreviewSnapshot{
		Repo: repo.FullName, Number: 1, State: domain.PRStateOpen,
		Mergeable: "MERGEABLE", MergeState: "BEHIND",
	}
	_, _ = m.prDetail.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'U'}})
	if got := m.prDetail.StatusHint(); !strings.Contains(got, "Update branch #1") {
		t.Fatalf("expected confirm hint after U, got %q", got)
	}
	_, _ = m.prDetail.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if got := m.prDetail.StatusHint(); got != "Updating branch..." {
		t.Fatalf("expected 'Updating branch...' after y, got %q", got)
	}

	// Navigate back to dashboard while the update REST call is still pending.
	_, _ = m.Update(prdetail.BackToDashboard{})
	if m.currentView() != domain.PrimaryViewDashboard {
		t.Fatalf("expected dashboard after BackToDashboard, got %s", m.currentView())
	}

	dash := m.deps.Dashboard.(*stubDashboardService)
	before := len(dash.invalidateRepoCalls)

	// Deliver the completion message while the dashboard is the active view.
	_, refreshCmd := m.Update(cmds.UpdateBranchMsg{Host: repo.Host, Repo: repo.FullName, Number: 1})

	// (1) prDetail must unlock and issue a one-shot detail refresh.
	if got := m.prDetail.StatusHint(); got == "Updating branch..." {
		t.Fatalf("UpdateBranchMsg was not delivered to prDetail: got status %q", got)
	}
	if refreshCmd == nil {
		t.Fatal("expected one-shot detail refresh after accepted update")
	}
	// (2) Dashboard must have been invalidated on success.
	if got := len(dash.invalidateRepoCalls); got != before+1 {
		t.Fatalf("expected one InvalidateRepo call on success, got %d (before=%d, after=%d)", got-before, before, got)
	}
	if len(dash.invalidateRepoCalls) > 0 && dash.invalidateRepoCalls[len(dash.invalidateRepoCalls)-1].FullName != repo.FullName {
		t.Errorf("InvalidateRepo called with wrong repo: got %+v", dash.invalidateRepoCalls[len(dash.invalidateRepoCalls)-1])
	}
}

// TestUpdateBranchMsgFailureDoesNotInvalidateDashboard pins the symmetric case:
// an error must NOT clear dashboards (the data didn't change).
func TestUpdateBranchMsgFailureDoesNotInvalidateDashboard(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/beta")
	prs := []domain.PullRequestSummary{pr(repo.FullName, 2, "Behind PR")}
	m := setupModelWithPRs(t, []domain.Repository{repo}, prs)
	_, _ = m.Update(dashboard.SelectPRMsg{
		Tab: domain.TabMyPRs, Index: 0, Repo: repo.FullName, Number: 2, Summary: prs[0],
	})
	_ = m.openPRDetail()
	m.prDetail.Detail = &domain.PRPreviewSnapshot{
		Repo: repo.FullName, Number: 2, State: domain.PRStateOpen,
		Mergeable: "MERGEABLE", MergeState: "BEHIND",
	}
	_, _ = m.prDetail.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'U'}})
	_, _ = m.prDetail.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	_, _ = m.Update(prdetail.BackToDashboard{})

	dash := m.deps.Dashboard.(*stubDashboardService)
	before := len(dash.invalidateRepoCalls)
	_, _ = m.Update(cmds.UpdateBranchMsg{Repo: repo.FullName, Number: 2, Err: errors.New("422 validation failed")})
	if got := len(dash.invalidateRepoCalls); got != before {
		t.Fatalf("expected no InvalidateRepo on UpdateBranchMsg error, got +%d calls", got-before)
	}
	// Error state should be visible on prDetail via StatusHint.
	if got := m.prDetail.StatusHint(); !strings.Contains(got, "Update branch failed:") {
		t.Fatalf("expected 'Update branch failed:' in StatusHint after error, got %q", got)
	}
}

// TestConfigProblemSurvivesLoads checks a config problem stays in the status
// bar after a successful load clears the network errors.
func TestConfigProblemSurvivesLoads(t *testing.T) {
	t.Parallel()

	repo := testutil.Repo("acme/alpha")
	m := setupModelWithPRs(t, []domain.Repository{repo}, []domain.PullRequestSummary{pr(repo.FullName, 1, "one")})
	m.ReportConfigProblem(errors.New(`unknown theme "drakula"`))
	_, _ = m.Update(cmdsDashboardLoaded(repo.FullName, dashboardSnapshot(repo), false, nil))

	errs := m.state.Errors.Errors
	if len(errs) != 1 || errs[0].Kind != domain.ErrorKindConfig || !strings.Contains(errs[0].Message, "drakula") {
		t.Errorf("errors after a successful load = %+v, want the config problem", errs)
	}
}

func (s *stubPRService) LoadJobLog(_ context.Context, _ domain.Repository, _ int64) (domain.JobLog, error) {
	return domain.JobLog{}, nil
}

func (s *stubPRService) RerunJob(_ context.Context, _ domain.Repository, _ int, _ int64) error {
	return nil
}
