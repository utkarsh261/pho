package config_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/utkarsh261/pho/internal/config"
	"github.com/utkarsh261/pho/internal/domain"
	"github.com/utkarsh261/pho/internal/highlight"
)

func ruleNames(rules []highlight.Rule) []string {
	out := []string{}
	for _, r := range rules {
		out = append(out, r.Name)
	}
	return out
}

func rule(t *testing.T, rules []highlight.Rule, name string) highlight.Rule {
	t.Helper()
	for _, r := range rules {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("no rule %q in %v", name, ruleNames(rules))
	return highlight.Rule{}
}

func TestLoad_Highlights(t *testing.T) {
	builtins := ruleNames(highlight.Defaults())

	load := func(t *testing.T, body string) []highlight.Rule {
		t.Helper()
		cfg, err := config.Load(writeConfig(t, body))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		return cfg.Dashboard.Highlights
	}

	t.Run("built-ins on when unset", func(t *testing.T) {
		if got := ruleNames(load(t, "[dashboard]\nmax_prs = 10\n")); !reflect.DeepEqual(got, builtins) {
			t.Fatalf("rules = %v, want %v", got, builtins)
		}
	})

	t.Run("built-ins on without a config file", func(t *testing.T) {
		cfg, err := config.Load(filepath.Join(t.TempDir(), "missing.toml"))
		if err != nil {
			t.Fatal(err)
		}
		if got := ruleNames(cfg.Dashboard.Highlights); !reflect.DeepEqual(got, builtins) {
			t.Fatalf("rules = %v, want %v", got, builtins)
		}
	})

	t.Run("explicit true", func(t *testing.T) {
		if got := ruleNames(load(t, "[dashboard]\nhighlight_defaults = true\n")); !reflect.DeepEqual(got, builtins) {
			t.Fatalf("rules = %v, want %v", got, builtins)
		}
	})

	t.Run("defaults off", func(t *testing.T) {
		if got := load(t, "[dashboard]\nhighlight_defaults = false\n"); len(got) != 0 {
			t.Fatalf("rules = %v, want none", ruleNames(got))
		}
	})

	t.Run("defaults off keeps own rules", func(t *testing.T) {
		got := load(t, `
[dashboard]
highlight_defaults = false

[[dashboard.highlights]]
name = "docs"
badge = "docs?"
label = "needs-docs"
`)
		if names := ruleNames(got); !reflect.DeepEqual(names, []string{"docs"}) {
			t.Fatalf("rules = %v", names)
		}
		if got[0].Tone != highlight.ToneWarning {
			t.Errorf("tone = %q, want warning by default", got[0].Tone)
		}
	})

	t.Run("override changes only the fields set", func(t *testing.T) {
		got := load(t, `
[[dashboard.highlights]]
name = "Stale"
days = 3
tabs = ["all", "Team"]

[[dashboard.tabs]]
name = "Team"
query = "author:a"
`)
		if names := ruleNames(got); !reflect.DeepEqual(names, builtins) {
			t.Fatalf("rules = %v, want built-ins in place", names)
		}
		stale := rule(t, got, "stale")
		want := rule(t, highlight.Defaults(), "stale")
		want.Days = 3
		want.Tabs = []domain.DashboardTab{domain.TabAll, domain.CustomTabID("Team")}
		if !reflect.DeepEqual(stale, want) {
			t.Fatalf("stale = %+v, want %+v", stale, want)
		}
	})

	t.Run("empty tabs means every tab", func(t *testing.T) {
		got := rule(t, load(t, "[[dashboard.highlights]]\nname = \"conflict\"\ntabs = []\n"), "conflict")
		if len(got.Tabs) != 0 {
			t.Fatalf("tabs = %v, want every tab", got.Tabs)
		}
	})

	t.Run("disable a built-in", func(t *testing.T) {
		got := ruleNames(load(t, "[[dashboard.highlights]]\nname = \"large\"\nenabled = false\n"))
		if want := []string{"conflict", "ready", "stale"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("rules = %v, want %v", got, want)
		}
	})

	t.Run("own rules follow built-ins in order", func(t *testing.T) {
		got := load(t, `
[[dashboard.highlights]]
name = "red"
badge = "ci"
tone = "Error"
ci = "failure"

[[dashboard.highlights]]
name = "docs"
badge = "docs?"
tone = "muted"
label = "needs-docs"
review = "changes_requested"
draft = false
conflict = false
lines = 20
days = 2
`)
		if names := ruleNames(got); !reflect.DeepEqual(names, append(append([]string{}, builtins...), "red", "docs")) {
			t.Fatalf("rules = %v", names)
		}
		red := rule(t, got, "red")
		if red.Tone != highlight.ToneError || !reflect.DeepEqual(red.CI, []domain.CIStatus{domain.CIStatusFailure}) {
			t.Errorf("red = %+v", red)
		}
		docs := rule(t, got, "docs")
		if docs.Label != "needs-docs" || *docs.Review != domain.ReviewDecisionChangesRequested || *docs.Draft || *docs.Conflict || docs.Lines != 20 || docs.Days != 2 {
			t.Errorf("docs = %+v", docs)
		}
	})

	t.Run("merge state", func(t *testing.T) {
		got := load(t, `
[[dashboard.highlights]]
name = "blocked"
badge = "blocked"
merge_state = "Blocked"

[[dashboard.highlights]]
name = "clean"
badge = "go"
merge_state = "clean"
`)
		if r := rule(t, got, "blocked"); !reflect.DeepEqual(r.Merge, []string{"BLOCKED"}) {
			t.Errorf("blocked.Merge = %v", r.Merge)
		}
		if r := rule(t, got, "clean"); !reflect.DeepEqual(r.Merge, highlight.MergeClean) {
			t.Errorf("clean.Merge = %v", r.Merge)
		}
		if r := rule(t, got, "ready"); !reflect.DeepEqual(r.Merge, highlight.MergeClean) {
			t.Errorf("built-in ready.Merge = %v", r.Merge)
		}
	})

	h := func(lines ...string) string {
		return "[[dashboard.highlights]]\n" + strings.Join(lines, "\n") + "\n"
	}
	for _, tc := range []struct{ name, body, want string }{
		{"no name", h(`badge = "x"`, `label = "a"`), "#1: name is required"},
		{"no badge", h(`name = "x"`, `label = "a"`), `"x": badge is required`},
		{"blank badge", h(`name = "x"`, `badge = " "`, `label = "a"`), "badge can't be empty"},
		{"no condition", h(`name = "x"`, `badge = "x"`), "at least one condition"},
		{"bad tone", h(`name = "x"`, `badge = "x"`, `tone = "pink"`, `label = "a"`), `tone "pink"`},
		{"unknown tab", h(`name = "x"`, `badge = "x"`, `label = "a"`, `tabs = ["Nope"]`), `tab "Nope"`},
		{"blank tab", h(`name = "x"`, `badge = "x"`, `label = "a"`, `tabs = [""]`), `tab ""`},
		{"zero days", h(`name = "stale"`, `days = 0`), "days must be at least 1"},
		{"negative lines", h(`name = "x"`, `badge = "x"`, `lines = -1`), "lines must be at least 1"},
		{"bad ci", h(`name = "x"`, `badge = "x"`, `ci = "red"`), `ci "red"`},
		{"bad review", h(`name = "x"`, `badge = "x"`, `review = "lgtm"`), `review "lgtm"`},
		{"bad merge state", h(`name = "x"`, `badge = "x"`, `merge_state = "green"`), `merge_state "green"`},
		{"duplicate", h(`name = "x"`, `badge = "x"`, `label = "a"`) + h(`name = "X"`, `badge = "y"`, `label = "b"`), `"X": duplicate name`},
		{"disable unknown", h(`name = "x"`, `enabled = false`), "only applies to a built-in"},
		{"override with defaults off", "[dashboard]\nhighlight_defaults = false\n" + h(`name = "stale"`, `days = 3`), "built-in rules are off"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := config.Load(writeConfig(t, tc.body))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load error = %v, want one containing %q", err, tc.want)
			}
		})
	}

	t.Run("docs examples", func(t *testing.T) {
		text, err := os.ReadFile(filepath.Join("..", "..", "docs", "highlights.md"))
		if err != nil {
			t.Fatal(err)
		}
		blocks := strings.Split(string(text), "```toml\n")[1:]
		if len(blocks) == 0 {
			t.Fatal("no toml examples")
		}
		for i, b := range blocks {
			b, _, _ = strings.Cut(b, "```")
			if _, err := config.Load(writeConfig(t, b)); err != nil {
				t.Errorf("example %d doesn't load: %v", i+1, err)
			}
		}
	})
}
