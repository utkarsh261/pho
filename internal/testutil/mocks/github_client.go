package mocks

import (
	"context"

	"github.com/utkarsh261/pho/internal/domain"
	githubclient "github.com/utkarsh261/pho/internal/github"
)

// Ensure MockGitHubClient implements github.GitHubClient at compile time.
var _ githubclient.GitHubClient = (*MockGitHubClient)(nil)

// MockGitHubClient implements github.GitHubClient for tests.
// Each function field must be set before calling the method.
// Calling an unset function panics with a descriptive message.
type MockGitHubClient struct {
	FetchViewerFn              func(ctx context.Context, host string) (string, error)
	FetchDashboardPRsFn        func(ctx context.Context, repo domain.Repository) ([]domain.PullRequestSummary, int, bool, string, error)
	FetchInvolvingPRsFn        func(ctx context.Context, repo domain.Repository, viewer string) ([]domain.PullRequestSummary, int, bool, error)
	FetchSearchPRsFn           func(ctx context.Context, repo domain.Repository, query string) ([]domain.PullRequestSummary, int, bool, error)
	FetchPreviewFn             func(ctx context.Context, repo domain.Repository, number int) (domain.PRPreviewSnapshot, error)
	FetchCommitsFn             func(ctx context.Context, repo domain.Repository, number int) ([]domain.Commit, error)
	PostCommentFn              func(ctx context.Context, host, pullRequestID, body string) error
	PostCommentReplyFn         func(ctx context.Context, host, pullRequestID, commentID, body string) error
	PostReviewCommentFn        func(ctx context.Context, host, pullRequestID, body string) error
	PostThreadReplyFn          func(ctx context.Context, host, threadID, body string) error
	ApprovePullRequestFn       func(ctx context.Context, host, pullRequestID, body string) error
	SubmitReviewWithCommentsFn func(ctx context.Context, host, pullRequestID, body, event string, comments []domain.DraftInlineComment) error
	FetchOpenPRsPageFn         func(ctx context.Context, repo domain.Repository, cursor string) ([]domain.PullRequestSummary, bool, string, error)
	FetchAllPRsFn              func(ctx context.Context, repo domain.Repository, cursor string) ([]domain.PullRequestSummary, bool, string, error)
	MergePullRequestFn         func(ctx context.Context, host, pullRequestID, expectedHeadOid, mergeMethod string) error
	CheckMergeableFn           func(ctx context.Context, repo domain.Repository, number int) (domain.MergeableState, error)
	FetchMergeStatusFn         func(ctx context.Context, repo domain.Repository, numbers []int) (map[int]domain.MergeStatus, error)
	ClosePullRequestFn         func(ctx context.Context, host, pullRequestID string) error
	ReopenPullRequestFn        func(ctx context.Context, host, pullRequestID string) error
	UpdatePullRequestFn        func(ctx context.Context, host, pullRequestID, title, body string) error
	ResolveReviewThreadFn      func(ctx context.Context, host, threadID string) error
	UnresolveReviewThreadFn    func(ctx context.Context, host, threadID string) error

	// Call counters — incremented on each call.
	FetchDashboardPRsCalls        int
	FetchSearchPRsCalls           int
	FetchPreviewCalls             int
	FetchCommitsCalls             int
	PostCommentCalls              int
	ApprovePullRequestCalls       int
	SubmitReviewWithCommentsCalls int
	MergePullRequestCalls         int
	CheckMergeableCalls           int
	FetchMergeStatusCalls         int
	ClosePullRequestCalls         int
	ReopenPullRequestCalls        int
	ResolveReviewThreadCalls      int
	UnresolveReviewThreadCalls    int
}

func (m *MockGitHubClient) FetchViewer(ctx context.Context, host string) (string, error) {
	if m.FetchViewerFn == nil {
		panic("MockGitHubClient.FetchViewer called but FetchViewerFn is nil")
	}
	return m.FetchViewerFn(ctx, host)
}

func (m *MockGitHubClient) FetchDashboardPRs(ctx context.Context, repo domain.Repository) ([]domain.PullRequestSummary, int, bool, string, error) {
	if m.FetchDashboardPRsFn == nil {
		panic("MockGitHubClient.FetchDashboardPRs called but FetchDashboardPRsFn is nil")
	}
	m.FetchDashboardPRsCalls++
	return m.FetchDashboardPRsFn(ctx, repo)
}

func (m *MockGitHubClient) FetchInvolvingPRs(ctx context.Context, repo domain.Repository, viewer string) ([]domain.PullRequestSummary, int, bool, error) {
	if m.FetchInvolvingPRsFn == nil {
		panic("MockGitHubClient.FetchInvolvingPRs called but FetchInvolvingPRsFn is nil")
	}
	return m.FetchInvolvingPRsFn(ctx, repo, viewer)
}

func (m *MockGitHubClient) FetchSearchPRs(ctx context.Context, repo domain.Repository, query string) ([]domain.PullRequestSummary, int, bool, error) {
	if m.FetchSearchPRsFn == nil {
		panic("MockGitHubClient.FetchSearchPRs called but FetchSearchPRsFn is nil")
	}
	m.FetchSearchPRsCalls++
	return m.FetchSearchPRsFn(ctx, repo, query)
}

func (m *MockGitHubClient) FetchPreview(ctx context.Context, repo domain.Repository, number int) (domain.PRPreviewSnapshot, error) {
	if m.FetchPreviewFn == nil {
		panic("MockGitHubClient.FetchPreview called but FetchPreviewFn is nil")
	}
	m.FetchPreviewCalls++
	return m.FetchPreviewFn(ctx, repo, number)
}

func (m *MockGitHubClient) FetchCommits(ctx context.Context, repo domain.Repository, number int) ([]domain.Commit, error) {
	if m.FetchCommitsFn == nil {
		panic("MockGitHubClient.FetchCommits called but FetchCommitsFn is nil")
	}
	m.FetchCommitsCalls++
	return m.FetchCommitsFn(ctx, repo, number)
}

func (m *MockGitHubClient) PostComment(ctx context.Context, host, pullRequestID, body string) error {
	if m.PostCommentFn == nil {
		panic("MockGitHubClient.PostComment called but PostCommentFn is nil")
	}
	m.PostCommentCalls++
	return m.PostCommentFn(ctx, host, pullRequestID, body)
}

func (m *MockGitHubClient) PostCommentReply(ctx context.Context, host, pullRequestID, commentID, body string) error {
	if m.PostCommentReplyFn == nil {
		panic("MockGitHubClient.PostCommentReply called but PostCommentReplyFn is nil")
	}
	return m.PostCommentReplyFn(ctx, host, pullRequestID, commentID, body)
}

func (m *MockGitHubClient) PostReviewComment(ctx context.Context, host, pullRequestID, body string) error {
	if m.PostReviewCommentFn == nil {
		panic("MockGitHubClient.PostReviewComment called but PostReviewCommentFn is nil")
	}
	return m.PostReviewCommentFn(ctx, host, pullRequestID, body)
}

func (m *MockGitHubClient) PostThreadReply(ctx context.Context, host, threadID, body string) error {
	if m.PostThreadReplyFn == nil {
		panic("MockGitHubClient.PostThreadReply called but PostThreadReplyFn is nil")
	}
	return m.PostThreadReplyFn(ctx, host, threadID, body)
}

func (m *MockGitHubClient) ApprovePullRequest(ctx context.Context, host, pullRequestID, body string) error {
	if m.ApprovePullRequestFn == nil {
		panic("MockGitHubClient.ApprovePullRequest called but ApprovePullRequestFn is nil")
	}
	m.ApprovePullRequestCalls++
	return m.ApprovePullRequestFn(ctx, host, pullRequestID, body)
}

func (m *MockGitHubClient) SubmitReviewWithComments(ctx context.Context, host, pullRequestID, body, event string, comments []domain.DraftInlineComment) error {
	if m.SubmitReviewWithCommentsFn == nil {
		panic("MockGitHubClient.SubmitReviewWithComments called but SubmitReviewWithCommentsFn is nil")
	}
	m.SubmitReviewWithCommentsCalls++
	return m.SubmitReviewWithCommentsFn(ctx, host, pullRequestID, body, event, comments)
}

func (m *MockGitHubClient) FetchOpenPRsPage(ctx context.Context, repo domain.Repository, cursor string) ([]domain.PullRequestSummary, bool, string, error) {
	if m.FetchOpenPRsPageFn == nil {
		return nil, false, "", nil
	}
	return m.FetchOpenPRsPageFn(ctx, repo, cursor)
}

func (m *MockGitHubClient) FetchAllPRs(ctx context.Context, repo domain.Repository, cursor string) ([]domain.PullRequestSummary, bool, string, error) {
	if m.FetchAllPRsFn == nil {
		return nil, false, "", nil
	}
	return m.FetchAllPRsFn(ctx, repo, cursor)
}

func (m *MockGitHubClient) MergePullRequest(ctx context.Context, host, pullRequestID, expectedHeadOid, mergeMethod string) error {
	if m.MergePullRequestFn == nil {
		panic("MockGitHubClient.MergePullRequest called but MergePullRequestFn is nil")
	}
	m.MergePullRequestCalls++
	return m.MergePullRequestFn(ctx, host, pullRequestID, expectedHeadOid, mergeMethod)
}

func (m *MockGitHubClient) CheckMergeable(ctx context.Context, repo domain.Repository, number int) (domain.MergeableState, error) {
	if m.CheckMergeableFn == nil {
		panic("MockGitHubClient.CheckMergeable called but CheckMergeableFn is nil")
	}
	m.CheckMergeableCalls++
	return m.CheckMergeableFn(ctx, repo, number)
}

func (m *MockGitHubClient) FetchMergeStatus(ctx context.Context, repo domain.Repository, numbers []int) (map[int]domain.MergeStatus, error) {
	if m.FetchMergeStatusFn == nil {
		panic("MockGitHubClient.FetchMergeStatus called but FetchMergeStatusFn is nil")
	}
	m.FetchMergeStatusCalls++
	return m.FetchMergeStatusFn(ctx, repo, numbers)
}

func (m *MockGitHubClient) ClosePullRequest(ctx context.Context, host, pullRequestID string) error {
	if m.ClosePullRequestFn == nil {
		panic("MockGitHubClient.ClosePullRequest called but ClosePullRequestFn is nil")
	}
	m.ClosePullRequestCalls++
	return m.ClosePullRequestFn(ctx, host, pullRequestID)
}

func (m *MockGitHubClient) ReopenPullRequest(ctx context.Context, host, pullRequestID string) error {
	if m.ReopenPullRequestFn == nil {
		panic("MockGitHubClient.ReopenPullRequest called but ReopenPullRequestFn is nil")
	}
	m.ReopenPullRequestCalls++
	return m.ReopenPullRequestFn(ctx, host, pullRequestID)
}

func (m *MockGitHubClient) UpdatePullRequest(ctx context.Context, host, pullRequestID, title, body string) error {
	if m.UpdatePullRequestFn == nil {
		panic("MockGitHubClient.UpdatePullRequest called but UpdatePullRequestFn is nil")
	}
	return m.UpdatePullRequestFn(ctx, host, pullRequestID, title, body)
}

func (m *MockGitHubClient) ResolveReviewThread(ctx context.Context, host, threadID string) error {
	if m.ResolveReviewThreadFn == nil {
		panic("MockGitHubClient.ResolveReviewThread called but ResolveReviewThreadFn is nil")
	}
	m.ResolveReviewThreadCalls++
	return m.ResolveReviewThreadFn(ctx, host, threadID)
}

func (m *MockGitHubClient) UnresolveReviewThread(ctx context.Context, host, threadID string) error {
	if m.UnresolveReviewThreadFn == nil {
		panic("MockGitHubClient.UnresolveReviewThread called but UnresolveReviewThreadFn is nil")
	}
	m.UnresolveReviewThreadCalls++
	return m.UnresolveReviewThreadFn(ctx, host, threadID)
}
