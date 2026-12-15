# Highlights

Dashboard rows get small badges, right-aligned on their second line, when an open PR matches a rule. The preview panel then says why, one line per rule, named as in your config. A row shows two badges at most, then `+N`.

## Built-in rules

These are on unless you turn them off. When a PR matches several, they show in this order:

| Name | Badge | Matches | Tabs |
|------|-------|---------|------|
| `conflict` | `conflict` | GitHub reports a merge conflict | My PRs |
| `ready` | `ready` | Approved, checks passing (or none), not a draft, and GitHub would merge it now | My PRs |
| `stale` | `idle 6d` | No activity for 5 days or more | My PRs |
| `large` | `1.2k lines` | 1000 or more lines added plus deleted | Every tab |

"Activity" is anything that bumps a PR's updated time on GitHub: commits, comments, reviews, label changes. `ready` follows GitHub's merge button: a PR blocked by branch protection, or that must be updated from its base first, isn't ready. Checks the repo requires must pass first; GitHub reports the PR blocked until they do. pho asks GitHub for this separately, only for PRs that meet the rule's other conditions, so the badge can appear a moment after the list.

GitHub works out mergeability in the background, so the list can't always say whether a PR conflicts. `ready` settles it when it asks for the merge state; `conflict` can take a refresh or two to show on a newly pushed PR, or on one nobody has opened lately.

## Tuning them

In pho's config (`~/.config/pho/config.toml`), a rule with a built-in's name changes only the fields you set:

```toml
[[dashboard.highlights]]
name = "stale"
days = 3
tabs = ["my_prs", "needs_review"]

[[dashboard.highlights]]
name = "large"
enabled = false
```

To turn all the built-ins off and keep only your own rules:

```toml
[dashboard]
highlight_defaults = false
```

## Your own rules

A rule with a new name needs a `badge` and at least one condition. It flags a PR when every condition it sets holds. Your rules come after the built-ins.

```toml
[[dashboard.tabs]]
name = "Team"
query = "author:alice author:bob"

[[dashboard.highlights]]
name = "docs"
badge = "docs?"
tone = "muted"
tabs = ["Team"]
label = "needs-docs"

[[dashboard.highlights]]
name = "red"
badge = "CI red"
tone = "error"
tabs = ["my_prs"]
ci = "failure"
review = "approved"
```

| Field | Values |
|-------|--------|
| `name` | Required. A built-in's name changes that rule instead. |
| `badge` | Text on the row. `{idle}` and `{lines}` fill in the PR's idle days and size. |
| `tone` | `success`, `warning` (default), `error` or `muted` |
| `tabs` | Built-in tabs (`my_prs`, `needs_review`, `involving`, `all`, `recent`) or custom tab names. Left out or empty: every tab. |
| `enabled` | `false` turns a built-in off |

Conditions:

| Field | Matches when |
|-------|--------------|
| `days` | No activity for at least this many days |
| `lines` | At least this many lines added plus deleted |
| `ci` | Checks are `success`, `failure`, `pending` or `none` |
| `review` | The review decision is `approved`, `changes_requested` or `review_required`. On repos that don't require reviews, the latest reviews decide: any request for changes, otherwise any approval. |
| `conflict` | `true`: a merge conflict. `false`: known to be mergeable. |
| `draft` | `true`: a draft. `false`: ready for review. |
| `label` | The PR has this label (any case) |
| `merge_state` | GitHub would merge it now (`clean`), or it's `blocked` by branch protection, `behind` its base, or `unstable` (some checks not passing). pho fetches this only for PRs that meet the rule's other conditions. |

Closed and merged PRs never get badges.
