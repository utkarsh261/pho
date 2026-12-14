package cmds_test

import (
	"context"
	"errors"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/utkarsh261/pho/internal/application/cmds"
	diffmodel "github.com/utkarsh261/pho/internal/diff/model"
	"github.com/utkarsh261/pho/internal/domain"
)

func TestResolveViewerCmd(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		svc := &viewerService{fn: func(ctx context.Context, host string) (string, error) {
			if host != "github.com" {
				t.Fatalf("host = %q, want github.com", host)
			}
			return "octocat", nil
		}}

		msg := run(t, cmds.ResolveViewerCmd(svc, "github.com"))
		got, ok := msg.(cmds.ViewerResolved)
		if !ok {
			t.Fatalf("message type = %T, want cmds.ViewerResolved", msg)
		}
		if got.Login != "octocat" || got.Err != nil || got.Host != "github.com" {
			t.Fatalf("message = %#v, want login=octocat host=github.com and no error", got)
		}
	})

	t.Run("failure", func(t *testing.T) {
		wantErr := errors.New("boom")
		svc := &viewerService{fn: func(ctx context.Context, host string) (string, error) {
			return "", wantErr
		}}

		msg := run(t, cmds.ResolveViewerCmd(svc, "github.com"))
		got := msg.(cmds.ViewerResolved)
		if !errors.Is(got.Err, wantErr) || got.Login != "" {
			t.Fatalf("message = %#v, want error and empty login", got)
		}
	})
}

func TestDiscoverReposCmd(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		repoA := repo("org/a")
		repoB := repo("org/b")
		svc := &discoveryService{fn: func(ctx context.Context, root string) ([]domain.Repository, error) {
			if root != "/tmp/workspace" {
				t.Fatalf("root = %q, want /tmp/workspace", root)
			}
			return []domain.Repository{repoA, repoB}, nil
		}}

		msg := run(t, cmds.DiscoverReposCmd(svc, "/tmp/workspace"))
		got := msg.(cmds.ReposDiscovered)
		if got.Err != nil {
			t.Fatalf("message = %#v, want no error", got)
		}
		if len(got.Repos) != 2 || got.Repos[0].FullName != repoA.FullName || got.Repos[1].FullName != repoB.FullName {
			t.Fatalf("message = %#v, want repos returned intact", got)
		}
	})

	t.Run("failure", func(t *testing.T) {
		wantErr := errors.New("disk failed")
		svc := &discoveryService{fn: func(ctx context.Context, root string) ([]domain.Repository, error) {
			return nil, wantErr
		}}

		msg := run(t, cmds.DiscoverReposCmd(svc, "/tmp/workspace"))
		got := msg.(cmds.ReposDiscovered)
		if !errors.Is(got.Err, wantErr) || got.Repos != nil {
			t.Fatalf("message = %#v, want error and nil repos", got)
		}
	})
}

func TestLoadDashboardCmd(t *testing.T) {
	repo := repo("org/a")
	snap := domain.DashboardSnapshot{Repo: repo, FetchedAt: time.Unix(100, 0)}

	t.Run("success", func(t *testing.T) {
		svc := &dashboardService{loadRepoFn: func(ctx context.Context, gotRepo domain.Repository, force bool) (domain.DashboardSnapshot, error) {
			if gotRepo.FullName != repo.FullName || !force {
				t.Fatalf("load args = %#v, force=%v", gotRepo, force)
			}
			return snap, nil
		}}

		msg := run(t, cmds.LoadDashboardCmd(svc, repo, true))
		got := msg.(cmds.DashboardLoaded)
		if got.Repo != repo.FullName || got.Err != nil || got.Snapshot.Repo.FullName != repo.FullName {
			t.Fatalf("message = %#v, want dashboard snapshot", got)
		}
	})

	t.Run("failure", func(t *testing.T) {
		wantErr := errors.New("network")
		svc := &dashboardService{loadRepoFn: func(ctx context.Context, gotRepo domain.Repository, force bool) (domain.DashboardSnapshot, error) {
			return domain.DashboardSnapshot{}, wantErr
		}}

		msg := run(t, cmds.LoadDashboardCmd(svc, repo, false))
		got := msg.(cmds.DashboardLoaded)
		if !errors.Is(got.Err, wantErr) || got.Repo != repo.FullName {
			t.Fatalf("message = %#v, want error and repo identity", got)
		}
	})
}

func TestLoadInvolvingCmd(t *testing.T) {
	repo := repo("org/a")
	snap := domain.InvolvingSnapshot{Repo: repo, FetchedAt: time.Unix(100, 0)}

	t.Run("success", func(t *testing.T) {
		svc := &dashboardService{loadInvolvingFn: func(ctx context.Context, gotRepo domain.Repository, viewer string, force bool) (domain.InvolvingSnapshot, error) {
			if gotRepo.FullName != repo.FullName || viewer != "octocat" || !force {
				t.Fatalf("load args = %#v viewer=%q force=%v", gotRepo, viewer, force)
			}
			return snap, nil
		}}

		msg := run(t, cmds.LoadInvolvingCmd(svc, repo, "octocat", true))
		got := msg.(cmds.InvolvingLoaded)
		if got.Repo != repo.FullName || got.Err != nil || got.Snapshot.Repo.FullName != repo.FullName {
			t.Fatalf("message = %#v, want involving snapshot", got)
		}
	})

	t.Run("failure", func(t *testing.T) {
		wantErr := errors.New("boom")
		svc := &dashboardService{loadInvolvingFn: func(ctx context.Context, gotRepo domain.Repository, viewer string, force bool) (domain.InvolvingSnapshot, error) {
			return domain.InvolvingSnapshot{}, wantErr
		}}

		msg := run(t, cmds.LoadInvolvingCmd(svc, repo, "octocat", false))
		got := msg.(cmds.InvolvingLoaded)
		if !errors.Is(got.Err, wantErr) || got.Repo != repo.FullName {
			t.Fatalf("message = %#v, want error and repo identity", got)
		}
	})
}

func TestLoadSearchTabCmd(t *testing.T) {
	repo := repo("org/a")
	tab := domain.SearchTab{ID: domain.CustomTabID("Team"), Name: "Team", Query: "author:alice"}
	wantErr := errors.New("boom")
	svc := &dashboardService{loadSearchTabFn: func(ctx context.Context, gotRepo domain.Repository, gotTab domain.SearchTab, force bool) (domain.SearchTabSnapshot, error) {
		if gotRepo.FullName != repo.FullName || gotTab.ID != tab.ID || !force {
			t.Fatalf("load args = %#v tab=%#v force=%v", gotRepo, gotTab, force)
		}
		return domain.SearchTabSnapshot{Repo: repo}, wantErr
	}}

	got := run(t, cmds.LoadSearchTabCmd(svc, repo, tab, true)).(cmds.SearchTabLoaded)
	if got.Repo != repo.FullName || got.Tab != tab.ID || !errors.Is(got.Err, wantErr) || got.Snapshot.Repo.FullName != repo.FullName {
		t.Fatalf("message = %#v", got)
	}
}

func TestLoadPreviewCmd(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		svc := &dashboardService{loadPreviewFn: func(ctx context.Context, repo string, number int, force bool) (domain.PRPreviewSnapshot, error) {
			if repo != "org/a" || number != 99 {
				t.Fatalf("load args = %q #%d", repo, number)
			}
			return domain.PRPreviewSnapshot{Repo: repo, Number: number}, nil
		}}

		msg := run(t, cmds.LoadPreviewCmd(svc, "org/a", 99, "", false))
		got := msg.(cmds.PreviewLoaded)
		if got.Repo != "org/a" || got.Number != 99 || got.Err != nil {
			t.Fatalf("message = %#v, want preview snapshot", got)
		}
	})

	t.Run("with host", func(t *testing.T) {
		svc := &dashboardService{loadPreviewFn: func(ctx context.Context, repo string, number int, force bool) (domain.PRPreviewSnapshot, error) {
			// Should receive "host/org/a" format
			if repo != "github.com/org/a" || number != 42 {
				t.Fatalf("load args = %q #%d, want github.com/org/a #42", repo, number)
			}
			return domain.PRPreviewSnapshot{Repo: repo, Number: number}, nil
		}}

		msg := run(t, cmds.LoadPreviewCmd(svc, "org/a", 42, "github.com", false))
		got := msg.(cmds.PreviewLoaded)
		// Message should contain clean repo "org/a", not "github.com/org/a"
		if got.Repo != "org/a" || got.Number != 42 || got.Err != nil {
			t.Fatalf("message = %#v, want org/a #42", got)
		}
	})

	t.Run("failure", func(t *testing.T) {
		wantErr := errors.New("not found")
		svc := &dashboardService{loadPreviewFn: func(ctx context.Context, repo string, number int, force bool) (domain.PRPreviewSnapshot, error) {
			return domain.PRPreviewSnapshot{}, wantErr
		}}

		msg := run(t, cmds.LoadPreviewCmd(svc, "org/a", 99, "", false))
		got := msg.(cmds.PreviewLoaded)
		if !errors.Is(got.Err, wantErr) || got.Repo != "org/a" || got.Number != 99 {
			t.Fatalf("message = %#v, want error and repo identity", got)
		}
	})

	t.Run("force true", func(t *testing.T) {
		var gotForce bool
		svc := &dashboardService{loadPreviewFn: func(ctx context.Context, repo string, number int, force bool) (domain.PRPreviewSnapshot, error) {
			gotForce = force
			return domain.PRPreviewSnapshot{Repo: repo, Number: number}, nil
		}}

		_ = run(t, cmds.LoadPreviewCmd(svc, "org/a", 99, "", true))
		if !gotForce {
			t.Fatal("expected force=true to be passed to LoadPreview")
		}
	})
}

func TestRebuildPRIndexCmd(t *testing.T) {
	repo := repo("org/a")
	snap := domain.DashboardSnapshot{Repo: repo, FetchedAt: time.Unix(100, 0)}

	t.Run("success", func(t *testing.T) {
		svc := &searchService{buildPRIndexFn: func(gotRepo domain.Repository, gotSnap domain.DashboardSnapshot) error {
			if gotRepo.FullName != repo.FullName || gotSnap.Repo.FullName != repo.FullName {
				t.Fatalf("build args = %#v snap=%#v", gotRepo, gotSnap)
			}
			return nil
		}}

		msg := run(t, cmds.RebuildPRIndexCmd(svc, repo, snap))
		got := msg.(cmds.SearchIndexRebuilt)
		if got.Repo != repo.FullName || got.Err != nil {
			t.Fatalf("message = %#v, want rebuilt repo identity", got)
		}
	})

	t.Run("failure", func(t *testing.T) {
		wantErr := errors.New("boom")
		svc := &searchService{buildPRIndexFn: func(gotRepo domain.Repository, gotSnap domain.DashboardSnapshot) error {
			return wantErr
		}}

		msg := run(t, cmds.RebuildPRIndexCmd(svc, repo, snap))
		got := msg.(cmds.SearchIndexRebuilt)
		if !errors.Is(got.Err, wantErr) || got.Repo != repo.FullName {
			t.Fatalf("message = %#v, want error and repo identity", got)
		}
	})
}

func TestRebuildRepoIndexCmd(t *testing.T) {
	repos := []domain.Repository{repo("org/a"), repo("org/b")}

	t.Run("success", func(t *testing.T) {
		svc := &searchService{buildRepoIndexFn: func(gotRepos []domain.Repository) error {
			if len(gotRepos) != len(repos) || gotRepos[0].FullName != repos[0].FullName || gotRepos[1].FullName != repos[1].FullName {
				t.Fatalf("build repos = %#v", gotRepos)
			}
			return nil
		}}

		msg := run(t, cmds.RebuildRepoIndexCmd(svc, repos))
		got := msg.(cmds.SearchIndexRebuilt)
		if got.Err != nil || got.Repo != "" {
			t.Fatalf("message = %#v, want success with empty repo identity", got)
		}
	})

	t.Run("failure", func(t *testing.T) {
		wantErr := errors.New("boom")
		svc := &searchService{buildRepoIndexFn: func(gotRepos []domain.Repository) error {
			return wantErr
		}}

		msg := run(t, cmds.RebuildRepoIndexCmd(svc, repos))
		got := msg.(cmds.SearchIndexRebuilt)
		if !errors.Is(got.Err, wantErr) {
			t.Fatalf("message = %#v, want error", got)
		}
	})
}

func TestPostCommentCmd(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		svc := &prService{postCommentFn: func(ctx context.Context, repo domain.Repository, prID, body string) error {
			if prID != "PR_abc123" || body != "hello" {
				t.Fatalf("postComment args prID=%q body=%q", prID, body)
			}
			return nil
		}}

		msg := run(t, cmds.PostCommentCmd(svc, domain.Repository{}, "PR_abc123", "hello"))
		if _, ok := msg.(cmds.CommentPosted); !ok {
			t.Fatalf("message type = %T, want cmds.CommentPosted", msg)
		}
	})

	t.Run("failure", func(t *testing.T) {
		wantErr := errors.New("403 Forbidden")
		svc := &prService{postCommentFn: func(ctx context.Context, repo domain.Repository, prID, body string) error {
			return wantErr
		}}

		msg := run(t, cmds.PostCommentCmd(svc, domain.Repository{}, "PR_abc123", "hello"))
		got, ok := msg.(cmds.CommentFailed)
		if !ok {
			t.Fatalf("message type = %T, want cmds.CommentFailed", msg)
		}
		if !errors.Is(got.Err, wantErr) {
			t.Fatalf("err = %v, want %v", got.Err, wantErr)
		}
	})
}

func TestPostCommentReplyCmd(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		svc := &prService{postCommentReplyFn: func(ctx context.Context, repo domain.Repository, prID, commentID, body string) error {
			if prID != "PR_abc123" || commentID != "c1" || body != "hello" {
				t.Fatalf("postCommentReply args prID=%q commentID=%q body=%q", prID, commentID, body)
			}
			return nil
		}}

		msg := run(t, cmds.PostCommentReplyCmd(svc, domain.Repository{}, "PR_abc123", "c1", "hello"))
		if _, ok := msg.(cmds.CommentPosted); !ok {
			t.Fatalf("message type = %T, want cmds.CommentPosted", msg)
		}
	})

	t.Run("failure", func(t *testing.T) {
		wantErr := errors.New("403 Forbidden")
		svc := &prService{postCommentReplyFn: func(ctx context.Context, repo domain.Repository, prID, commentID, body string) error {
			return wantErr
		}}

		msg := run(t, cmds.PostCommentReplyCmd(svc, domain.Repository{}, "PR_abc123", "c1", "hello"))
		got, ok := msg.(cmds.CommentFailed)
		if !ok {
			t.Fatalf("message type = %T, want cmds.CommentFailed", msg)
		}
		if !errors.Is(got.Err, wantErr) {
			t.Fatalf("err = %v, want %v", got.Err, wantErr)
		}
	})
}

func TestPostThreadReplyCmd(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		svc := &prService{postThreadReplyFn: func(ctx context.Context, repo domain.Repository, threadID, body string) error {
			if threadID != "t1" || body != "hello" {
				t.Fatalf("postThreadReply args threadID=%q body=%q", threadID, body)
			}
			return nil
		}}

		msg := run(t, cmds.PostThreadReplyCmd(svc, domain.Repository{}, "t1", "hello"))
		if _, ok := msg.(cmds.CommentPosted); !ok {
			t.Fatalf("message type = %T, want cmds.CommentPosted", msg)
		}
	})

	t.Run("failure", func(t *testing.T) {
		wantErr := errors.New("403 Forbidden")
		svc := &prService{postThreadReplyFn: func(ctx context.Context, repo domain.Repository, threadID, body string) error {
			return wantErr
		}}

		msg := run(t, cmds.PostThreadReplyCmd(svc, domain.Repository{}, "t1", "hello"))
		got, ok := msg.(cmds.CommentFailed)
		if !ok {
			t.Fatalf("message type = %T, want cmds.CommentFailed", msg)
		}
		if !errors.Is(got.Err, wantErr) {
			t.Fatalf("err = %v, want %v", got.Err, wantErr)
		}
	})
}

func TestFetchAllPRsPageCmd(t *testing.T) {
	repoArg := repo("org/myrepo")
	entries := []domain.PullRequestSummary{
		{Number: 1, Title: "PR one", State: domain.PRStateOpen},
		{Number: 2, Title: "PR two", State: domain.PRStateMerged},
	}

	t.Run("success with more pages", func(t *testing.T) {
		svc := &dashboardService{
			loadAllPRsPage: func(_ context.Context, r domain.Repository, cursor string) ([]domain.PullRequestSummary, bool, string, error) {
				if r.FullName != repoArg.FullName {
					t.Fatalf("repo = %q, want %q", r.FullName, repoArg.FullName)
				}
				if cursor != "" {
					t.Fatalf("cursor = %q, want empty", cursor)
				}
				return entries, true, "cursor123", nil
			},
		}

		msg := run(t, cmds.FetchAllPRsPageCmd(svc, repoArg, "", 2))
		got, ok := msg.(cmds.AllPRsPageLoaded)
		if !ok {
			t.Fatalf("message type = %T, want AllPRsPageLoaded", msg)
		}
		if got.Err != nil {
			t.Fatalf("unexpected error: %v", got.Err)
		}
		if !got.HasMore || got.NextCursor != "cursor123" {
			t.Fatalf("HasMore=%v NextCursor=%q", got.HasMore, got.NextCursor)
		}
		if got.PagesLeft != 2 {
			t.Fatalf("PagesLeft = %d, want 2", got.PagesLeft)
		}
		if len(got.Entries) != 2 {
			t.Fatalf("len(Entries) = %d, want 2", len(got.Entries))
		}
		if got.Repo != repoArg.FullName {
			t.Fatalf("Repo = %q, want %q", got.Repo, repoArg.FullName)
		}
	})

	t.Run("failure", func(t *testing.T) {
		wantErr := errors.New("graphql timeout")
		svc := &dashboardService{
			loadAllPRsPage: func(_ context.Context, _ domain.Repository, _ string) ([]domain.PullRequestSummary, bool, string, error) {
				return nil, false, "", wantErr
			},
		}

		msg := run(t, cmds.FetchAllPRsPageCmd(svc, repoArg, "", 1))
		got, ok := msg.(cmds.AllPRsPageLoaded)
		if !ok {
			t.Fatalf("message type = %T, want AllPRsPageLoaded", msg)
		}
		if !errors.Is(got.Err, wantErr) {
			t.Fatalf("err = %v, want %v", got.Err, wantErr)
		}
		if got.HasMore || len(got.Entries) != 0 {
			t.Fatalf("unexpected fields on error: %#v", got)
		}
	})
}

func run(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	return cmd()
}

type viewerService struct {
	fn func(context.Context, string) (string, error)
}

func (s *viewerService) FetchViewer(ctx context.Context, host string) (string, error) {
	return s.fn(ctx, host)
}

type discoveryService struct {
	fn func(context.Context, string) ([]domain.Repository, error)
}

func (s *discoveryService) Discover(ctx context.Context, root string) ([]domain.Repository, error) {
	return s.fn(ctx, root)
}

type dashboardService struct {
	loadRepoFn      func(context.Context, domain.Repository, bool) (domain.DashboardSnapshot, error)
	loadInvolvingFn func(context.Context, domain.Repository, string, bool) (domain.InvolvingSnapshot, error)
	loadPreviewFn   func(context.Context, string, int, bool) (domain.PRPreviewSnapshot, error)
	loadSearchTabFn func(context.Context, domain.Repository, domain.SearchTab, bool) (domain.SearchTabSnapshot, error)
	loadAllPRsPage  func(context.Context, domain.Repository, string) ([]domain.PullRequestSummary, bool, string, error)
}

func (s *dashboardService) LoadRepo(ctx context.Context, repo domain.Repository, force bool) (domain.DashboardSnapshot, error) {
	return s.loadRepoFn(ctx, repo, force)
}

func (s *dashboardService) LoadInvolving(ctx context.Context, repo domain.Repository, viewer string, force bool) (domain.InvolvingSnapshot, error) {
	return s.loadInvolvingFn(ctx, repo, viewer, force)
}

func (s *dashboardService) LoadSearchTab(ctx context.Context, repo domain.Repository, tab domain.SearchTab, force bool) (domain.SearchTabSnapshot, error) {
	return s.loadSearchTabFn(ctx, repo, tab, force)
}

func (s *dashboardService) LoadPreview(ctx context.Context, repo string, number int, force bool) (domain.PRPreviewSnapshot, error) {
	return s.loadPreviewFn(ctx, repo, number, force)
}

func (s *dashboardService) LoadOpenPRsPage(ctx context.Context, repo domain.Repository, cursor string) ([]domain.PullRequestSummary, bool, string, error) {
	return nil, false, "", nil
}

func (s *dashboardService) LoadAllPRsPage(ctx context.Context, repo domain.Repository, cursor string) ([]domain.PullRequestSummary, bool, string, error) {
	if s.loadAllPRsPage != nil {
		return s.loadAllPRsPage(ctx, repo, cursor)
	}
	return nil, false, "", nil
}
func (s *dashboardService) InvalidateRepo(_ context.Context, _ domain.Repository) error { return nil }
func (s *dashboardService) InvalidatePR(_ context.Context, _ domain.Repository, _ int) error {
	return nil
}

func (s *dashboardService) LoadMergeStatus(_ context.Context, _ domain.Repository, _ []int) (map[int]domain.MergeStatus, error) {
	return nil, nil
}

type searchService struct {
	buildPRIndexFn   func(domain.Repository, domain.DashboardSnapshot) error
	buildRepoIndexFn func([]domain.Repository) error
}

func (s *searchService) BuildPRIndex(repo domain.Repository, snap domain.DashboardSnapshot) error {
	return s.buildPRIndexFn(repo, snap)
}

func (s *searchService) BuildRepoIndex(repos []domain.Repository) error {
	return s.buildRepoIndexFn(repos)
}

func repo(full string) domain.Repository {
	owner, name, _ := splitRepo(full)
	return domain.Repository{FullName: full, Owner: owner, Name: name, LocalPath: "/tmp/" + name}
}

type prService struct {
	postCommentFn      func(ctx context.Context, repo domain.Repository, prID, body string) error
	postCommentReplyFn func(ctx context.Context, repo domain.Repository, prID, commentID, body string) error
	postThreadReplyFn  func(ctx context.Context, repo domain.Repository, threadID, body string) error
	updateBranchFn     func(ctx context.Context, repo domain.Repository, number int, expectedHeadSHA string) error
}

func (s *prService) LoadDetail(_ context.Context, _ domain.Repository, _ int, _ bool) (domain.PRPreviewSnapshot, bool, error) {
	return domain.PRPreviewSnapshot{}, false, nil
}

func (s *prService) LoadDiff(_ context.Context, _ domain.Repository, _ int, _ string, _ bool) (diffmodel.DiffModel, bool, error) {
	return diffmodel.DiffModel{}, false, nil
}

func (s *prService) PostComment(ctx context.Context, repo domain.Repository, prID, body string) error {
	if s.postCommentFn == nil {
		panic("prService.PostComment called but postCommentFn is nil")
	}
	return s.postCommentFn(ctx, repo, prID, body)
}

func (s *prService) PostCommentReply(ctx context.Context, repo domain.Repository, prID, commentID, body string) error {
	if s.postCommentReplyFn == nil {
		panic("prService.PostCommentReply called but postCommentReplyFn is nil")
	}
	return s.postCommentReplyFn(ctx, repo, prID, commentID, body)
}

func (s *prService) PostThreadReply(ctx context.Context, repo domain.Repository, threadID, body string) error {
	if s.postThreadReplyFn == nil {
		panic("prService.PostThreadReply called but postThreadReplyFn is nil")
	}
	return s.postThreadReplyFn(ctx, repo, threadID, body)
}

func (s *prService) PostReviewComment(_ context.Context, _ domain.Repository, _, _ string) error {
	return nil
}
func (s *prService) ApprovePR(_ context.Context, _ domain.Repository, _, _ string) error { return nil }
func (s *prService) SubmitReviewWithComments(_ context.Context, _ domain.Repository, _, _, _ string, _ []domain.DraftInlineComment) error {
	return nil
}
func (s *prService) SaveDraftComments(_ context.Context, _ domain.Repository, _ int, _ string, _ []domain.DraftInlineComment) error {
	return nil
}
func (s *prService) LoadDraftComments(_ context.Context, _ domain.Repository, _ int, _ string) ([]domain.DraftInlineComment, error) {
	return nil, nil
}
func (s *prService) DeleteDraftComments(_ context.Context, _ domain.Repository, _ int, _ string) error {
	return nil
}
func (s *prService) MergeStackedPR(_ context.Context, _ domain.Repository, _ int, _, _ string) error {
	return nil
}

func (s *prService) MergePR(_ context.Context, _ domain.Repository, _ int, _, _, _ string) error {
	return nil
}
func (s *prService) CheckMergeable(_ context.Context, _ domain.Repository, _ int) (domain.MergeableState, error) {
	return domain.MergeableState{}, nil
}
func (s *prService) ClosePR(_ context.Context, _ domain.Repository, _ int, _ string) error {
	return nil
}
func (s *prService) ReopenPR(_ context.Context, _ domain.Repository, _ int, _ string) error {
	return nil
}
func (s *prService) UpdateBranch(ctx context.Context, repo domain.Repository, number int, expectedHeadSHA string) error {
	if s.updateBranchFn == nil {
		panic("prService.UpdateBranch called but updateBranchFn is nil")
	}
	return s.updateBranchFn(ctx, repo, number, expectedHeadSHA)
}

func (s *prService) UpdatePR(_ context.Context, _ domain.Repository, _ int, _ string, _ string, _ string) error {
	return nil
}
func (s *prService) LoadPRCommits(_ context.Context, _ domain.Repository, _ int, _ bool) ([]domain.Commit, error) {
	return nil, nil
}
func (s *prService) LoadCommitDiff(_ context.Context, _ domain.Repository, _ string, _ bool) (diffmodel.DiffModel, error) {
	return diffmodel.DiffModel{}, nil
}

func (s *prService) LoadRangeDiff(_ context.Context, _ domain.Repository, _ int, _, _ string, _ bool) (diffmodel.RangeDiff, error) {
	return diffmodel.RangeDiff{}, nil
}
func (s *prService) CreatePR(_ context.Context, _ domain.CreatePRParams) (domain.PullRequestSummary, error) {
	return domain.PullRequestSummary{}, nil
}
func (s *prService) FetchRepoInfo(_ context.Context, _ domain.Repository) (domain.RepoInfo, error) {
	return domain.RepoInfo{}, nil
}
func (s *prService) ResolveThread(_ context.Context, _ domain.Repository, _ int, _ string) error {
	return nil
}
func (s *prService) UnresolveThread(_ context.Context, _ domain.Repository, _ int, _ string) error {
	return nil
}

func splitRepo(full string) (string, string, bool) {
	for i := 0; i < len(full); i++ {
		if full[i] == '/' {
			return full[:i], full[i+1:], true
		}
	}
	return "", full, false
}

func TestUpdateBranchCmd(t *testing.T) {
	r := repo("org/a")
	r.Host = "github.example.com"

	t.Run("success", func(t *testing.T) {
		var gotRepo domain.Repository
		var gotNumber int
		var gotExpected string
		svc := &prService{updateBranchFn: func(ctx context.Context, repo domain.Repository, number int, expectedHeadSHA string) error {
			gotRepo = repo
			gotNumber = number
			gotExpected = expectedHeadSHA
			return nil
		}}

		msg := run(t, cmds.UpdateBranchCmd(svc, r, 42, ""))
		upd, ok := msg.(cmds.UpdateBranchMsg)
		if !ok {
			t.Fatalf("message type = %T, want cmds.UpdateBranchMsg", msg)
		}
		if upd.Err != nil {
			t.Fatalf("expected nil Err on success, got %v", upd.Err)
		}
		if upd.Repo != r.FullName {
			t.Errorf("expected Repo=%q, got %q", r.FullName, upd.Repo)
		}
		if upd.Host != r.Host {
			t.Errorf("expected Host=%q, got %q", r.Host, upd.Host)
		}
		if upd.Number != 42 {
			t.Errorf("expected Number=42, got %d", upd.Number)
		}
		if gotRepo.FullName != r.FullName {
			t.Errorf("service received repo=%q, want %q", gotRepo.FullName, r.FullName)
		}
		if gotNumber != 42 {
			t.Errorf("service received number=%d, want 42", gotNumber)
		}
		if gotExpected != "" {
			t.Errorf("service received expectedHeadSHA=%q, want empty", gotExpected)
		}
	})

	t.Run("passes expected head SHA", func(t *testing.T) {
		var gotExpected string
		svc := &prService{updateBranchFn: func(_ context.Context, _ domain.Repository, _ int, expectedHeadSHA string) error {
			gotExpected = expectedHeadSHA
			return nil
		}}

		run(t, cmds.UpdateBranchCmd(svc, r, 7, "6dcb09b5b57875f334f61aebed695e2e4193db5e"))
		if gotExpected != "6dcb09b5b57875f334f61aebed695e2e4193db5e" {
			t.Fatalf("expected expected_head_sha forwarded unchanged, got %q", gotExpected)
		}
	})

	t.Run("failure propagates error and identity", func(t *testing.T) {
		wantErr := errors.New("rest: unexpected status 422")
		svc := &prService{updateBranchFn: func(_ context.Context, _ domain.Repository, _ int, _ string) error {
			return wantErr
		}}

		msg := run(t, cmds.UpdateBranchCmd(svc, r, 42, ""))
		upd := msg.(cmds.UpdateBranchMsg)
		if !errors.Is(upd.Err, wantErr) {
			t.Fatalf("expected wrapped error, got %#v", upd.Err)
		}
		if upd.Host != r.Host || upd.Repo != r.FullName || upd.Number != 42 {
			t.Fatalf("expected identity fields preserved on error, got %#v", upd)
		}
	})
}

func (s *prService) LoadRepoLabels(_ context.Context, _ domain.Repository) (domain.RepoLabelList, error) {
	return domain.RepoLabelList{}, nil
}

func (s *prService) LoadPRLabels(_ context.Context, _ domain.Repository, _ int) ([]domain.Label, error) {
	return nil, nil
}

func (s *prService) ApplyLabels(_ context.Context, _ domain.Repository, _ int, _ domain.LabelChange) error {
	return nil
}

func (s *prService) LoadJobLog(_ context.Context, _ domain.Repository, _ int64) (domain.JobLog, error) {
	return domain.JobLog{}, nil
}

func (s *prService) RerunJob(_ context.Context, _ domain.Repository, _ int, _ int64) error {
	return nil
}

// stackedPRService records which merge MergePRCmd chose.
type stackedPRService struct {
	prService
	stacked bool
}

func (s *stackedPRService) MergeStackedPR(_ context.Context, _ domain.Repository, _ int, _, _ string) error {
	s.stacked = true
	return nil
}

func TestMergePRCmdRoutesStackedPRs(t *testing.T) {
	for _, inStack := range []bool{false, true} {
		svc := &stackedPRService{}
		if msg := cmds.MergePRCmd(svc, domain.Repository{}, 1, "id", "sha", "MERGE", inStack)().(cmds.MergePRMsg); msg.Err != nil {
			t.Fatalf("merge: %v", msg.Err)
		}
		if svc.stacked != inStack {
			t.Errorf("inStack=%v: used the stacked merge = %v", inStack, svc.stacked)
		}
	}
}
