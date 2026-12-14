// Package domain defines the data model for pho.
// Types in this package are shared across the application, cache, and UI
// layers. No GitHub transport details belong here.
package domain

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
)

// Enums

type PRState string

const (
	PRStateOpen   PRState = "OPEN"
	PRStateClosed PRState = "CLOSED"
	PRStateMerged PRState = "MERGED"
)

type ReviewDecision string

const (
	ReviewDecisionApproved         ReviewDecision = "APPROVED"
	ReviewDecisionChangesRequested ReviewDecision = "CHANGES_REQUESTED"
	ReviewDecisionReviewRequired   ReviewDecision = "REVIEW_REQUIRED"
	ReviewDecisionNone             ReviewDecision = ""
)

type CIStatus string

const (
	CIStatusPending CIStatus = "PENDING"
	CIStatusSuccess CIStatus = "SUCCESS"
	CIStatusFailure CIStatus = "FAILURE"
	CIStatusError   CIStatus = "ERROR"
	CIStatusNone    CIStatus = ""
)

type DashboardTab string

const (
	TabMyPRs       DashboardTab = "my_prs"
	TabNeedsReview DashboardTab = "needs_review"
	TabInvolving   DashboardTab = "involving"
	TabAll         DashboardTab = "all"
	TabRecent      DashboardTab = "recent"
)

// BuiltinTabs lists the built-in dashboard tabs in display order.
var BuiltinTabs = []DashboardTab{TabMyPRs, TabNeedsReview, TabInvolving, TabAll, TabRecent}

// MaxSearchTabs caps the user-defined tabs: each is a GitHub search.
const MaxSearchTabs = 5

const customTabPrefix = "custom:"

// SearchTab is a user-defined dashboard tab backed by a GitHub search.
type SearchTab struct {
	ID    DashboardTab
	Name  string
	Short string // label when the header is narrow; empty means derive from Name
	Query string // the user's qualifiers; repo scope is added when searching
}

func CustomTabID(name string) DashboardTab {
	return DashboardTab(customTabPrefix + strings.ToLower(strings.TrimSpace(name)))
}

func (t DashboardTab) IsCustom() bool {
	return strings.HasPrefix(string(t), customTabPrefix)
}

type Freshness string

const (
	FreshnessFresh      Freshness = "fresh"
	FreshnessStale      Freshness = "stale"
	FreshnessRefreshing Freshness = "refreshing"
	FreshnessErrorStale Freshness = "error-stale"
)

type SearchMode string

const (
	SearchModePRs   SearchMode = "prs"
	SearchModeRepos SearchMode = "repos"
)

type ActivityKind string

const (
	ActivityKindCommit          ActivityKind = "commit"
	ActivityKindComment         ActivityKind = "comment"
	ActivityKindReview          ActivityKind = "review"
	ActivityKindReviewRequested ActivityKind = "review_requested"
	ActivityKindMerged          ActivityKind = "merged"
	ActivityKindClosed          ActivityKind = "closed"
	ActivityKindReopened        ActivityKind = "reopened"
	ActivityKindLabeled         ActivityKind = "labeled"
)

// Core domain entities

type Repository struct {
	ID             string
	Host           string
	Owner          string
	Name           string
	FullName       string // owner/name
	LocalPath      string
	RemoteURL      string
	LastScannedAt  time.Time
	LastActivityAt *time.Time
	Pinned         bool
	Excluded       bool
}

type ActivitySnippet struct {
	Kind      ActivityKind
	Author    string
	Body      string
	OccuredAt time.Time
}

type PullRequestSummary struct {
	ID                string
	Repo              string
	Number            int
	Title             string
	Author            string
	State             PRState
	IsDraft           bool
	ReviewDecision    ReviewDecision
	CIStatus          CIStatus
	UpdatedAt         time.Time
	CreatedAt         time.Time
	HeadRefName       string
	HeadRefOID        string
	BaseRefName       string
	IsCrossRepository bool
	CommentCount      int
	ReviewThreadCount int
	UnresolvedCount   int
	Additions         int
	Deletions         int
	FileCount         int
	LatestActivity    *ActivitySnippet
	Labels            []Label
	LabelCount        int    // total labels on the PR; Labels may hold only the first page
	Mergeable         string `json:",omitempty"` // MERGEABLE, CONFLICTING or UNKNOWN; empty when not fetched
	// MergeStatus is fetched separately, only for PRs a highlight rule needs
	// it for; never cached with the summary.
	MergeStatus *MergeStatus `json:"-"`

	// Fields used for tab classification.
	RequestedReviewers []string // logins of directly requested reviewer users
	AssigneeLogins     []string
	LatestReviews      []ReviewSummary // one per reviewer, latest opinionated only

	// NativeStack is the PR's GitHub stack, nil when it isn't in one or the
	// host doesn't support stacks.
	NativeStack *NativeStack `json:",omitempty"`
}

// NativeStack is a GitHub stack as the API reports it for one of its PRs.
type NativeStack struct {
	Number   int
	Trunk    string // the branch the bottom layer targets
	Position int    // this PR's layer; 1 is closest to the trunk
	Layers   []NativeStackLayer
}

// Stack is a chain of PRs where each one's base branch is the head branch
// of the PR below it. Members run top-first, so the trunk is below the last.
type Stack struct {
	Repo    string
	Trunk   string // the branch the bottom PR targets, e.g. "main"
	Native  bool   // a GitHub stack, rather than one inferred from branches
	Members []StackMember
}

// StackMember is one PR in a Stack.
type StackMember struct {
	Number   int
	Title    string
	State    PRState
	IsDraft  bool
	Parent   int   // the PR this one is based on; 0 for the bottom PR
	Indent   int   // fork depth, for drawing side branches
	Layer    int   // 1 for the bottom PR, 2 for the one on it, and so on
	Children []int // PRs based on this one, newest first
	// Summary is the loaded PR, nil for layers on unloaded pages or merged.
	Summary *PullRequestSummary
}

// Height is the number of layers in the stack's tallest branch.
func (s *Stack) Height() int {
	h := 0
	for _, m := range s.Members {
		h = max(h, m.Layer)
	}
	return h
}

// Member returns the member with this PR number.
func (s *Stack) Member(number int) (StackMember, bool) {
	for _, m := range s.Members {
		if m.Number == number {
			return m, true
		}
	}
	return StackMember{}, false
}

// IndexOf is a member's position in Members, or -1.
func (s *Stack) IndexOf(number int) int {
	for i, m := range s.Members {
		if m.Number == number {
			return i
		}
	}
	return -1
}

// StackIndex finds the stack a PR belongs to.
type StackIndex map[string]*Stack

// StackKey is a PR's key in a StackIndex.
func StackKey(repo string, number int) string {
	return strings.ToLower(repo) + "#" + strconv.Itoa(number)
}

// Lookup returns the stack holding this PR, or nil.
func (idx StackIndex) Lookup(repo string, number int) *Stack {
	if idx == nil {
		return nil
	}
	return idx[StackKey(repo, number)]
}

// NativeStackLayer is one PR of a native stack, ordered by Position.
type NativeStackLayer struct {
	Position int
	Number   int
	Title    string
	State    PRState
	IsDraft  bool
}

type ReviewSummary struct {
	AuthorLogin string
	State       string
	SubmittedAt time.Time
	CommitSHA   string
}

type PRListRow struct {
	Number            int
	Title             string
	Branch            string
	State             PRState
	CIStatus          CIStatus
	NeedsViewerReview bool
	UpdatedAt         time.Time
}

type PreviewInlineComment struct {
	Login string
	Body  string
	Path  string
	Line  int // 0 if unknown
}

// PreviewThreadComment is a single comment within a review thread.
type PreviewThreadComment struct {
	ID        string
	Login     string
	Body      string
	CreatedAt time.Time
}

// PreviewReviewThread is a thread of inline review comments on a PR diff.
type PreviewReviewThread struct {
	ID         string
	Path       string
	Line       int
	IsResolved bool
	ResolvedBy string
	Comments   []PreviewThreadComment
}

// DraftInlineComment is a user-created inline comment that has not been
// submitted to GitHub yet. It persists across app restarts via cache.
type DraftInlineComment struct {
	ID          string // UUID (client-generated)
	Path        string
	Line        int    // end line number
	Side        string // "RIGHT" | "LEFT"
	StartLine   int    // start line (0 for single-line)
	StartSide   string // start side (empty for single-line)
	Body        string
	ContextLine string // the raw diff line text for display
	HeadSHA     string // commit SHA this draft is anchored to
	CreatedAt   time.Time
}

type PreviewReviewer struct {
	Login          string
	State          string
	Avatar         string
	Body           string    // review comment body (may be empty for inline-only reviews)
	SubmittedAt    time.Time // zero if not provided
	CommitSHA      string    // head commit the review was submitted against
	InlineComments []PreviewInlineComment
}

type PreviewComment struct {
	ID        string
	Login     string
	Body      string
	CreatedAt time.Time
}

type PreviewCheckRow struct {
	Name    string
	State   string
	Context string
	URL     string
}

type PreviewFileStat struct {
	Path      string
	Additions int
	Deletions int
}

type PRPreviewSnapshot struct {
	ID             string
	Repo           string
	Number         int
	Title          string
	BodyExcerpt    string
	Author         string
	State          PRState
	IsDraft        bool
	CIStatus       CIStatus
	ReviewDecision ReviewDecision
	CreatedAt      time.Time
	UpdatedAt      time.Time
	Reviewers      []PreviewReviewer
	// LatestReviews holds each user's latest submitted review, whatever
	// its state. Reviewers only covers the last few reviews overall.
	LatestReviews  []ReviewSummary
	ReviewThreads  []PreviewReviewThread
	Checks         []PreviewCheckRow
	FileCount      int
	Additions      int
	Deletions      int
	TopFiles       []PreviewFileStat
	LatestActivity *ActivitySnippet
	Labels         []Label
	LabelCount     int // total labels on the PR; Labels may hold only the first page
	Assignees      []string
	Mergeable      string
	MergeState     string
	HeadRefName    string
	HeadRefOID     string
	BaseRefName    string
	Comments       []PreviewComment
}

// MergeStatus is whether GitHub would let a PR merge right now. The list
// queries can't ask for it: GitHub computes it per PR and 100 at once time out.
type MergeStatus struct {
	HeadOID string
	State   string // mergeStateStatus: CLEAN, HAS_HOOKS, BLOCKED, BEHIND, UNSTABLE, DIRTY, DRAFT or UNKNOWN
	// ChecksPending is set when the head commit has no checks yet but the
	// commit before it had some: CI hasn't started, rather than there being none.
	Mergeable     string
	ChecksPending bool
	FetchedAt     time.Time // by pho's clock, when the answer arrived
}

// MergeStatusKey identifies a PR in a map of merge statuses.
func MergeStatusKey(repo string, number int) string {
	return repo + "#" + strconv.Itoa(number)
}

// MergeableState holds fresh mergeability data for a single PR.
type MergeableState struct {
	Mergeable        string
	MergeStateStatus string
	HeadRefOid       string
}

// Snapshot envelopes

type DiscoverySnapshot struct {
	Repos     []Repository
	FetchedAt time.Time
}

type DashboardSnapshot struct {
	Repo       Repository
	PRs        []PullRequestSummary
	TotalCount int
	Truncated  bool
	EndCursor  string
	FetchedAt  time.Time
}

type InvolvingSnapshot struct {
	Repo       Repository
	PRs        []PullRequestSummary
	TotalCount int
	Truncated  bool
	FetchedAt  time.Time
}

type SearchTabSnapshot struct {
	Repo       Repository
	PRs        []PullRequestSummary
	TotalCount int
	Truncated  bool
	FetchedAt  time.Time
}

type ViewedPRRecord struct {
	Repo         string
	Number       int
	Summary      PullRequestSummary
	LastViewedAt time.Time
}

type PreviewSnapshot struct {
	Repo      string
	Number    int
	Preview   PRPreviewSnapshot
	FetchedAt time.Time
}

// Cache

type CacheMeta struct {
	Key          string
	Kind         string
	Version      int
	Host         string
	Repo         string
	PRNumber     *int
	FetchedAt    time.Time
	ExpiresAt    time.Time
	ETag         string
	LastModified string
	SizeBytes    int
	Encoding     string
}

// App state

type SessionState struct {
	ViewerByHost map[string]string
	ActiveHost   string
	Offline      bool
	StartedAt    time.Time
}

type RepoState struct {
	Discovered    []Repository
	SelectedIndex int
	SelectedRepo  *Repository
	CursorIndex   int
	OrderFrozen   bool
	Focused       bool
	LastScanAt    *time.Time
}

type DashboardState struct {
	ActiveTab      DashboardTab
	PRsByTab       map[DashboardTab][]PullRequestSummary
	RecentlyViewed []ViewedPRRecord
	SelectedIndex  int
	Preview        *PRPreviewSnapshot
	PreviewLoading bool
	ListFocused    bool
	LastRefreshAt  map[DashboardTab]time.Time
	FreshnessByTab map[DashboardTab]Freshness
	Truncated      bool
	TotalCount     int
}

type SearchResult struct {
	Kind              SearchResultKind
	ID                string
	Repo              string
	Number            int
	Title             string
	Branch            string
	Author            string
	Score             float64
	State             PRState
	IsDraft           bool
	IsCrossRepository bool
}

type SearchResultKind string

const (
	SearchResultPR   SearchResultKind = "pr"
	SearchResultRepo SearchResultKind = "repo"
)

type SearchState struct {
	OverlayOpen   bool
	Mode          SearchMode
	Query         string
	Results       []SearchResult
	SelectedIndex int
	PartialPRs    bool
}

type JobState struct {
	InFlight map[string]bool
}

type AppError struct {
	Kind    ErrorKind
	Message string
	Repo    string
}

type ErrorKind string

const (
	ErrorKindAuth      ErrorKind = "auth"
	ErrorKindNetwork   ErrorKind = "network"
	ErrorKindRateLimit ErrorKind = "rate_limit"
	ErrorKindParse     ErrorKind = "parse"
	ErrorKindCache     ErrorKind = "cache"
	ErrorKindDiscovery ErrorKind = "discovery"
	ErrorKindConfig    ErrorKind = "config"
)

type ErrorState struct {
	Errors         []AppError
	RateLimitReset *time.Time
}

type ConfigState struct {
	Loaded bool
}

// ViewedHistoryStore persists the per-repo RecentlyViewed PR list across
// application restarts. Implementations live in internal/cache/sqlite.
type ViewedHistoryStore interface {
	LoadViewedHistory(ctx context.Context, repo Repository) ([]ViewedPRRecord, error)
	SaveViewedHistory(ctx context.Context, repo Repository, records []ViewedPRRecord) error
}

type AppState struct {
	Session   SessionState
	Config    ConfigState
	Repos     RepoState
	Dashboard DashboardState
	Search    SearchState
	Jobs      JobState
	Errors    ErrorState
}

// View stack

type PrimaryView string

const (
	PrimaryViewDashboard    PrimaryView = "dashboard"
	PrimaryViewPRDetail     PrimaryView = "pr_detail"
	PrimaryViewCommitDetail PrimaryView = "commit_detail"
)

// CreatePRParams holds the user-supplied data for creating a new pull request.
type CreatePRParams struct {
	Repo  Repository
	Title string
	Body  string
	Head  string // branch name (with fork-owner prefix if needed)
	Base  string
	Draft bool
}

// RepoInfo holds metadata about a GitHub repository.
type RepoInfo struct {
	DefaultBranch  string
	Fork           bool
	ParentFullName string // empty if not a fork
}

type OverlayView string

const (
	OverlayViewCmdPalette OverlayView = "cmd_palette"
)

type FocusTarget string

const (
	FocusRepoPanel    FocusTarget = "repo_panel"
	FocusPRListPanel  FocusTarget = "pr_list_panel"
	FocusPreviewPanel FocusTarget = "preview_panel"
	FocusCmdPalette   FocusTarget = "cmd_palette"
)

// PR Detail domain types

// Commit represents a single commit in a pull request.
type Commit struct {
	SHA             string
	MessageHeadline string
	MessageBody     string
	AuthorName      string
	AuthorLogin     string // empty if GitHub user is unknown
	CommittedAt     time.Time
}

// PRChecks represents the CI/checks status for a PR.
type PRChecks struct {
	State    string // SUCCESS, FAILURE, PENDING, ERROR
	Contexts []CheckContext
}

// CheckContext represents a single CI check.
type CheckContext struct {
	Name       string
	State      string // COMPLETED, IN_PROGRESS, QUEUED, WAITING
	Conclusion string // SUCCESS, FAILURE, NEUTRAL, SKIPPED
}

// Label is a GitHub label.
type Label struct {
	Name  string
	Color string
}

// RepoLabel is a label defined in a repository, as offered by the label picker.
type RepoLabel struct {
	Label
	Description string
}

// RepoLabelList is a repository's labels as the picker sees them.
type RepoLabelList struct {
	Labels []RepoLabel
	// Truncated is true when the repo has more labels than were listed.
	Truncated bool
}

// LabelChange is one apply from the label picker: labels to create in the
// repository, then names to add to and remove from the pull request.
type LabelChange struct {
	Create []Label
	Add    []string
	Remove []string
}

// ErrLabelPermission is matched (errors.Is) by label requests GitHub refused
// for lack of permission. The error's own text says what was refused.
var ErrLabelPermission = errors.New("no permission to change labels")

// ErrMergeInProgress means GitHub accepted a merge but hadn't finished it
// by the time pho stopped waiting.
var ErrMergeInProgress = errors.New("GitHub is still merging")

// Empty reports whether the change does nothing.
func (c LabelChange) Empty() bool {
	return len(c.Create) == 0 && len(c.Add) == 0 && len(c.Remove) == 0
}

// User is a minimal GitHub user.
type User struct {
	Login string
}

// Reviewer is a review participant with their review state.
type Reviewer struct {
	Login string
	State string // APPROVED, CHANGES_REQUESTED, COMMENTED, etc.
}

// ReviewRequest represents a pending review request.
type ReviewRequest struct {
	Login  string
	IsTeam bool
}

// PRDetailSection enumerates the three sections in the content viewport.
type PRDetailSection int

const (
	SectionDescription PRDetailSection = iota
	SectionDiff
	SectionComments
)

// FocusPRDetail is the internal focus target for PR detail view.
// It is NOT added to the dashboard focus cycle.
const FocusPRDetail FocusTarget = "pr_detail"

// LastReview returns viewer's most recent submitted review that names a
// commit. Pending reviews don't count: they haven't been submitted yet.
func LastReview(reviewers []PreviewReviewer, viewer string) (PreviewReviewer, bool) {
	var last PreviewReviewer
	if viewer == "" {
		return last, false
	}
	found := false
	for _, r := range reviewers {
		if r.CommitSHA == "" || r.State == "PENDING" || !strings.EqualFold(r.Login, viewer) {
			continue
		}
		// Later entries win ties: reviews arrive in chronological order.
		if !found || !r.SubmittedAt.Before(last.SubmittedAt) {
			last, found = r, true
		}
	}
	return last, found
}
