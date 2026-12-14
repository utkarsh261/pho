package config

import (
	"fmt"
	"slices"
	"strings"

	"github.com/utkarsh261/pho/internal/domain"
	"github.com/utkarsh261/pho/internal/highlight"
)

type rawHighlight struct {
	Name     string   `toml:"name"`
	Enabled  *bool    `toml:"enabled"`
	Badge    *string  `toml:"badge"`
	Tone     *string  `toml:"tone"`
	Tabs     []string `toml:"tabs"`
	Days     *int     `toml:"days"`
	Lines    *int     `toml:"lines"`
	CI       *string  `toml:"ci"`
	Review   *string  `toml:"review"`
	Conflict *bool    `toml:"conflict"`
	Draft    *bool    `toml:"draft"`
	Label    *string  `toml:"label"`
	Merge    *string  `toml:"merge_state"`
}

var ciValues = map[string][]domain.CIStatus{
	"success": {domain.CIStatusSuccess},
	"failure": {domain.CIStatusFailure},
	"pending": {domain.CIStatusPending},
	"none":    {domain.CIStatusNone},
}

var mergeValues = map[string][]string{
	"clean":    highlight.MergeClean,
	"blocked":  {"BLOCKED"},
	"behind":   {"BEHIND"},
	"unstable": {"UNSTABLE"},
}

var reviewValues = map[string]domain.ReviewDecision{
	"approved":          domain.ReviewDecisionApproved,
	"changes_requested": domain.ReviewDecisionChangesRequested,
	"review_required":   domain.ReviewDecisionReviewRequired,
}

// parseHighlights layers the user's rules over the built-ins: a rule named
// like a built-in changes only the fields it sets; others are appended.
func parseHighlights(raw []rawHighlight, useDefaults bool, tabs []domain.SearchTab) ([]highlight.Rule, error) {
	var rules []highlight.Rule
	if useDefaults {
		rules = highlight.Defaults()
	}
	builtin := map[string]bool{}
	for _, r := range highlight.Defaults() {
		builtin[r.Name] = true
	}
	drop := map[string]bool{}
	seen := map[string]bool{}
	for i, r := range raw {
		name := strings.TrimSpace(r.Name)
		key := strings.ToLower(name)
		if name == "" {
			return nil, fmt.Errorf("[[dashboard.highlights]] #%d: name is required", i+1)
		}
		fail := func(format string, a ...any) error {
			return fmt.Errorf("[[dashboard.highlights]] %q: "+format, append([]any{name}, a...)...)
		}
		if seen[key] {
			return nil, fail("duplicate name")
		}
		seen[key] = true

		idx := slices.IndexFunc(rules, func(x highlight.Rule) bool { return x.Name == key })
		if builtin[key] && idx < 0 {
			return nil, fail("built-in rules are off (highlight_defaults = false); give this rule another name")
		}
		if r.Enabled != nil && !*r.Enabled {
			if idx < 0 {
				return nil, fail("enabled = false only applies to a built-in rule")
			}
			drop[key] = true
			continue
		}

		var rule highlight.Rule
		if idx >= 0 {
			rule = rules[idx]
		} else {
			rule = highlight.Rule{Name: name, Tone: highlight.ToneWarning}
		}
		if err := apply(&rule, r, tabs); err != nil {
			return nil, fail("%v", err)
		}
		if idx >= 0 {
			rules[idx] = rule
			continue
		}
		switch {
		case strings.TrimSpace(rule.Badge) == "":
			return nil, fail("badge is required")
		case !rule.HasCondition():
			return nil, fail("set at least one condition (days, lines, ci, review, conflict, draft, label, merge_state)")
		}
		rules = append(rules, rule)
	}
	return slices.DeleteFunc(rules, func(r highlight.Rule) bool { return drop[r.Name] }), nil
}

func apply(rule *highlight.Rule, r rawHighlight, tabs []domain.SearchTab) error {
	if r.Badge != nil {
		b := strings.TrimSpace(*r.Badge)
		if b == "" {
			return fmt.Errorf("badge can't be empty")
		}
		rule.Badge = b
	}
	if r.Tone != nil {
		t := highlight.Tone(strings.ToLower(strings.TrimSpace(*r.Tone)))
		if !slices.Contains(highlight.Tones, t) {
			return fmt.Errorf("tone %q: use success, warning, error or muted", *r.Tone)
		}
		rule.Tone = t
	}
	if r.Tabs != nil {
		rule.Tabs = nil
		for _, name := range r.Tabs {
			id, ok := ResolveDefaultTab(name, tabs)
			if !ok || strings.TrimSpace(name) == "" {
				return fmt.Errorf("tab %q: use my_prs, needs_review, involving, all, recent or a custom tab's name", name)
			}
			rule.Tabs = append(rule.Tabs, id)
		}
	}
	if r.Days != nil {
		if *r.Days <= 0 {
			return fmt.Errorf("days must be at least 1")
		}
		rule.Days = *r.Days
	}
	if r.Lines != nil {
		if *r.Lines <= 0 {
			return fmt.Errorf("lines must be at least 1")
		}
		rule.Lines = *r.Lines
	}
	if r.CI != nil {
		v, ok := ciValues[strings.ToLower(strings.TrimSpace(*r.CI))]
		if !ok {
			return fmt.Errorf("ci %q: use success, failure, pending or none", *r.CI)
		}
		rule.CI = v
	}
	if r.Review != nil {
		v, ok := reviewValues[strings.ToLower(strings.TrimSpace(*r.Review))]
		if !ok {
			return fmt.Errorf("review %q: use approved, changes_requested or review_required", *r.Review)
		}
		rule.Review = &v
	}
	if r.Conflict != nil {
		rule.Conflict = r.Conflict
	}
	if r.Draft != nil {
		rule.Draft = r.Draft
	}
	if r.Label != nil {
		rule.Label = strings.TrimSpace(*r.Label)
	}
	if r.Merge != nil {
		v, ok := mergeValues[strings.ToLower(strings.TrimSpace(*r.Merge))]
		if !ok {
			return fmt.Errorf("merge_state %q: use clean, blocked, behind or unstable", *r.Merge)
		}
		rule.Merge = v
	}
	return nil
}
