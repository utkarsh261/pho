package graphql

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/utkarsh261/pho/internal/domain"
	githubpkg "github.com/utkarsh261/pho/internal/github"
)

func buildAddCommentMutation() string {
	return `mutation AddComment($subjectId: ID!, $body: String!) {
  addComment(input: {subjectId: $subjectId, body: $body}) {
    subject {
      id
    }
  }
}`
}

func buildAddPullRequestReviewThreadReplyMutation() string {
	return `mutation AddPullRequestReviewThreadReply($threadId: ID!, $body: String!) {
  addPullRequestReviewThreadReply(input: {pullRequestReviewThreadId: $threadId, body: $body}) {
    comment {
      id
    }
  }
}`
}

func buildResolveReviewThreadMutation() string {
	return `mutation ResolveReviewThread($threadId: ID!) {
  resolveReviewThread(input: {threadId: $threadId}) {
    thread {
      id
      isResolved
    }
  }
}`
}

func buildUnresolveReviewThreadMutation() string {
	return `mutation UnresolveReviewThread($threadId: ID!) {
  unresolveReviewThread(input: {threadId: $threadId}) {
    thread {
      id
      isResolved
    }
  }
}`
}

func buildSubmitReviewMutation(event string) string {
	return fmt.Sprintf(`mutation SubmitReview($pullRequestId: ID!, $body: String) {
  addPullRequestReview(input: {pullRequestId: $pullRequestId, event: %s, body: $body}) {
    pullRequestReview {
      id
    }
  }
}`, event)
}

func buildApprovePullRequestMutation() string { return buildSubmitReviewMutation("APPROVE") }
func buildReviewCommentMutation() string      { return buildSubmitReviewMutation("COMMENT") }

func buildMergePullRequestMutation() string {
	return `mutation MergePullRequest($pullRequestId: ID!, $expectedHeadOid: GitObjectID, $mergeMethod: PullRequestMergeMethod) {
  mergePullRequest(input: {pullRequestId: $pullRequestId, expectedHeadOid: $expectedHeadOid, mergeMethod: $mergeMethod}) {
    pullRequest {
      id
      state
    }
  }
}`
}

func buildClosePullRequestMutation() string {
	return `mutation ClosePullRequest($pullRequestId: ID!) {
  closePullRequest(input: {pullRequestId: $pullRequestId}) {
    pullRequest {
      id
      state
    }
  }
}`
}

func buildReopenPullRequestMutation() string {
	return `mutation ReopenPullRequest($pullRequestId: ID!) {
  reopenPullRequest(input: {pullRequestId: $pullRequestId}) {
    pullRequest {
      id
      state
    }
  }
}`
}

func buildUpdatePullRequestMutation() string {
	return `mutation UpdatePullRequest($pullRequestId: ID!, $title: String, $body: String) {
  updatePullRequest(input: {pullRequestId: $pullRequestId, title: $title, body: $body}) {
    pullRequest {
      id
    }
  }
}`
}

// buildMergeStatusQuery asks for several PRs' merge state at once, aliased
// pr<number>. The last two commits tell checks that haven't started from none.
func buildMergeStatusQuery(numbers []int) string {
	var b strings.Builder
	b.WriteString("query MergeStatusQuery($owner: String!, $name: String!) {\n  repository(owner: $owner, name: $name) {\n")
	for _, n := range numbers {
		fmt.Fprintf(&b, "    pr%d: pullRequest(number: %d) { number mergeable mergeStateStatus commits(last: 2) { nodes { commit { oid statusCheckRollup { state } } } } }\n", n, n)
	}
	b.WriteString("  }\n}")
	return b.String()
}

func buildCheckMergeableQuery() string {
	return `query CheckMergeable($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) {
      mergeable
      mergeStateStatus
      headRefOid
    }
  }
}`
}

func buildSubmitReviewWithCommentsMutation() string {
	return `mutation SubmitReviewWithComments($pullRequestId: ID!, $body: String, $event: PullRequestReviewEvent, $threads: [DraftPullRequestReviewThread]) {
  addPullRequestReview(input: {pullRequestId: $pullRequestId, body: $body, event: $event, threads: $threads}) {
    pullRequestReview {
      id
    }
  }
}`
}

func buildViewerQuery() string {
	return `query ViewerQuery {
  viewer {
    login
  }
}`
}

func buildDashboardQuery(profile githubpkg.GitHubHostProfile) string {
	return fmt.Sprintf(`query DashboardPRsQuery($owner: String!, $name: String!, $after: String) {
  repository(owner: $owner, name: $name) {
    nameWithOwner
    pullRequests(first: 100, after: $after, states: OPEN, orderBy: {field: UPDATED_AT, direction: DESC}) {
      totalCount
      pageInfo {
        hasNextPage
        endCursor
      }
      nodes {
        %s
      }
    }
  }
}`, pullRequestSummarySelection(profile))
}

func buildInvolvingQuery(profile githubpkg.GitHubHostProfile) string {
	return buildSearchPRsQuery("InvolvingPRsQuery", profile)
}

func buildCustomTabQuery(profile githubpkg.GitHubHostProfile) string {
	return buildSearchPRsQuery("CustomTabPRsQuery", profile)
}

func buildSearchPRsQuery(op string, profile githubpkg.GitHubHostProfile) string {
	return fmt.Sprintf(`query %s($query: String!) {
  search(type: ISSUE, query: $query, first: 100) {
    issueCount
    pageInfo {
      hasNextPage
      endCursor
    }
    nodes {
      ... on PullRequest {
        %s
      }
    }
  }
}`, op, pullRequestSummarySelection(profile))
}

func buildPreviewQuery(profile githubpkg.GitHubHostProfile) string {
	return fmt.Sprintf(`query PreviewQuery($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    nameWithOwner
    pullRequest(number: $number) {
      %s
    }
  }
}`, pullRequestPreviewSelection(profile))
}

func buildAllPRsQuery(profile githubpkg.GitHubHostProfile, owner, name, after string) string {
	profile.SupportsPRStack = false // the jump palette never shows stacks
	afterClause := ""
	if after != "" {
		afterClause = fmt.Sprintf(`, after: "%s"`, after)
	}
	return fmt.Sprintf(`query AllPRsQuery {
  repository(owner: "%s", name: "%s") {
    pullRequests(first: 100%s, orderBy: {field: UPDATED_AT, direction: DESC}) {
      pageInfo {
        hasNextPage
        endCursor
      }
      nodes {
        %s
      }
    }
  }
}`, owner, name, afterClause, pullRequestSummarySelection(profile))
}

// stateQualifier spots a query that already picks PR state, so pho doesn't
// add is:open on top.
var stateQualifier = regexp.MustCompile(`(?i)(^|\s)-?(is:(open|closed|merged|unmerged)|state:|merged:|closed:)`)

var sortQualifier = regexp.MustCompile(`(?i)(^|\s)sort:`)

// SearchTabQuery is the search a custom tab runs: the user's qualifiers
// scoped to repo, open PRs unless the query says otherwise.
func SearchTabQuery(repo domain.Repository, query string) string {
	full := repoFullName(repo)
	if full == "" {
		full = repoOwner(repo) + "/" + repoName(repo)
	}
	q := "repo:" + full + " is:pr"
	if !stateQualifier.MatchString(query) {
		q += " is:open"
	}
	q = strings.TrimSpace(q + " " + query)
	// GitHub's default order is roughly newest-created; list by activity
	// like the All tab unless the query sorts itself.
	if !sortQualifier.MatchString(query) {
		q += " sort:updated-desc"
	}
	return q
}

func buildInvolvingSearchQuery(repo domain.Repository, viewer string) string {
	if full := repoFullName(repo); full != "" {
		return strings.TrimSpace(fmt.Sprintf("repo:%s is:pr is:open involves:%s", full, viewer))
	}
	return strings.TrimSpace(fmt.Sprintf("repo:%s/%s is:pr is:open involves:%s", repoOwner(repo), repoName(repo), viewer))
}

func pullRequestSummarySelection(profile githubpkg.GitHubHostProfile) string {
	var fields []string
	fields = append(fields,
		"id",
		"number",
		"title",
		"state",
		"isDraft",
		"createdAt",
		"updatedAt",
		"headRefName",
		"baseRefName",
		"additions",
		"deletions",
		"changedFiles",
		"comments { totalCount }",
		"reviewThreads { totalCount }",
		labelsSelection,
		"author { __typename login }",
		"assignees(first: 10) { nodes { login } }",
		"reviewRequests(first: 10) { nodes { requestedReviewer { __typename ... on User { login } ... on Team { slug organization { login } } } } }",
		"latestOpinionatedReviews(first: 20) { nodes { state submittedAt author { __typename login } commit { oid } } }",
		"reviewDecision",
		"mergeable",
		"repository { nameWithOwner }",
	)
	if profile.SupportsHeadRefOID {
		fields = append(fields, "headRefOid")
	}
	if profile.SupportsPRStack {
		fields = append(fields, stackSelection)
	}
	fields = append(fields, rollupSelection(profile, false))
	return strings.Join(fields, "\n        ")
}

// stackSelection fetches a PR's native GitHub stack, with every layer's
// number and state so layers on unloaded pages, and merged ones, still show.
const stackSelection = "stackEntry { position } stack { number size baseRefName entries(first: 25) { nodes { position pullRequest { number title state isDraft } } } }"

// labelsSelection fetches a PR's first page of labels plus the full count, so
// the UI's "+N" includes labels beyond the page.
const labelsSelection = "labels(first: 20) { totalCount nodes { name color } }"

func pullRequestPreviewSelection(profile githubpkg.GitHubHostProfile) string {
	var fields []string
	fields = append(fields,
		"id",
		"number",
		"title",
		"body",
		"state",
		"isDraft",
		"createdAt",
		"updatedAt",
		"headRefName",
		"baseRefName",
		"additions",
		"deletions",
		"changedFiles",
		"reviewDecision",
		"mergeable",
		"mergeStateStatus",
		labelsSelection,
		"author { login }",
		"assignees(first: 10) { nodes { login } }",
		"reviews(last: 30) { nodes { author { login avatarUrl } state submittedAt body commit { oid } } }",
		// One latest review per user, so the viewer's last review is found
		// even when more than 30 others (bots) came after it.
		"latestReviews(first: 100) { nodes { author { __typename login } state submittedAt commit { oid } } }",
		"reviewThreads(first: 50) { nodes { id path line originalLine isResolved resolvedBy { login } comments(first: 50) { nodes { id author { login } body createdAt } } } }",
		"comments(first: 20) { nodes { id author { login } body createdAt } }",
		"files(first: 20) { nodes { path additions deletions } }",
		"timelineItems(last: 1, itemTypes: [PULL_REQUEST_COMMIT, ISSUE_COMMENT, PULL_REQUEST_REVIEW, MERGED_EVENT]) { nodes { ... on PullRequestCommit { __typename id commit { oid messageHeadline committedDate author { user { login } name } } } ... on IssueComment { __typename id body createdAt author { login } } ... on PullRequestReview { __typename id state body submittedAt author { login } } ... on MergedEvent { __typename id createdAt actor { login } commit { oid } mergeRefName } } }",
		"repository { nameWithOwner }",
	)
	if profile.SupportsHeadRefOID {
		fields = append(fields, "headRefOid")
	}
	fields = append(fields, rollupSelection(profile, true))
	return strings.Join(fields, "\n      ")
}

func buildCommitsQuery() string {
	return `query CommitsQuery($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $number) {
      commits(last: 100) {
        nodes {
          commit {
            oid
            messageHeadline
            messageBody
            committedDate
            author {
              name
              email
              user {
                login
              }
            }
          }
        }
      }
    }
  }
}`
}

func rollupSelection(profile githubpkg.GitHubHostProfile, detailed bool) string {
	rollupFields := []string{"state"}
	if detailed {
		rollupFields = append(rollupFields, "contexts(first: 20) { nodes { __typename ... on CheckRun { name status conclusion detailsUrl } ... on StatusContext { context state description targetUrl } } }")
	}
	rollup := "statusCheckRollup {\n          " + strings.Join(rollupFields, "\n          ") + "\n        }"
	if profile.SupportsTopLevelRollup {
		return rollup
	}
	return "commits(last: 1) {\n          nodes {\n            commit {\n              " + rollup + "\n            }\n          }\n        }"
}
