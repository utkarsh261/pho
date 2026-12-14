package github

import (
	"context"

	"github.com/utkarsh261/pho/internal/domain"
)

// GitHubClient is the transport interface for all GitHub API operations.
// Implementations live in internal/github/graphql. Mocks live in internal/testutil/mocks.
type GitHubClient interface {
	FetchViewer(ctx context.Context, host string) (string, error)
	FetchDashboardPRs(ctx context.Context, repo domain.Repository) ([]domain.PullRequestSummary, int, bool, string, error)
	// FetchOpenPRsPage fetches the open-PR page after cursor, in dashboard order.
	// Returns summaries, hasNextPage, endCursor, error.
	FetchOpenPRsPage(ctx context.Context, repo domain.Repository, cursor string) ([]domain.PullRequestSummary, bool, string, error)
	FetchInvolvingPRs(ctx context.Context, repo domain.Repository, viewer string) ([]domain.PullRequestSummary, int, bool, error)
	// FetchSearchPRs runs a repo-scoped PR search for a custom tab.
	FetchSearchPRs(ctx context.Context, repo domain.Repository, query string) ([]domain.PullRequestSummary, int, bool, error)
	FetchPreview(ctx context.Context, repo domain.Repository, number int) (domain.PRPreviewSnapshot, error)
	FetchCommits(ctx context.Context, repo domain.Repository, number int) ([]domain.Commit, error)
	PostComment(ctx context.Context, host, pullRequestID, body string) error
	PostCommentReply(ctx context.Context, host, pullRequestID, commentID, body string) error
	PostReviewComment(ctx context.Context, host, pullRequestID, body string) error
	PostThreadReply(ctx context.Context, host, threadID, body string) error
	ApprovePullRequest(ctx context.Context, host, pullRequestID, body string) error
	SubmitReviewWithComments(ctx context.Context, host, pullRequestID, body, event string, comments []domain.DraftInlineComment) error
	// FetchAllPRs fetches a page of all PRs (any state) for the jump index.
	// Returns summaries, hasNextPage, endCursor, error.
	FetchAllPRs(ctx context.Context, repo domain.Repository, cursor string) ([]domain.PullRequestSummary, bool, string, error)
	// MergePullRequest merges a PR using the specified method.
	MergePullRequest(ctx context.Context, host, pullRequestID, expectedHeadOid, mergeMethod string) error
	// CheckMergeable fetches fresh mergeability state for a PR.
	CheckMergeable(ctx context.Context, repo domain.Repository, number int) (domain.MergeableState, error)
	// FetchMergeStatus fetches whether GitHub would merge each PR now.
	FetchMergeStatus(ctx context.Context, repo domain.Repository, numbers []int) (map[int]domain.MergeStatus, error)
	// ClosePullRequest closes a PR.
	ClosePullRequest(ctx context.Context, host, pullRequestID string) error
	// UpdatePullRequest updates the title and/or body of a PR.
	UpdatePullRequest(ctx context.Context, host, pullRequestID, title, body string) error
	// ReopenPullRequest reopens a closed PR.
	ReopenPullRequest(ctx context.Context, host, pullRequestID string) error
	// ResolveReviewThread resolves a review thread.
	ResolveReviewThread(ctx context.Context, host, threadID string) error
	// UnresolveReviewThread unresolves a review thread.
	UnresolveReviewThread(ctx context.Context, host, threadID string) error
}
