// Package config handles loading and resolving configuration for pho.
// It reads a TOML file (defaulting to the XDG config path) and applies
// hardcoded defaults for any fields that are zero-valued or absent.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/utkarsh261/pho/internal/customcmd"
	"github.com/utkarsh261/pho/internal/domain"
	"github.com/utkarsh261/pho/internal/highlight"
)

// duration is a time.Duration that can be decoded from a TOML string like "5m".
type duration struct {
	time.Duration
}

func (d *duration) UnmarshalText(text []byte) error {
	v, err := time.ParseDuration(string(text))
	if err != nil {
		return fmt.Errorf("config: invalid duration %q: %w", string(text), err)
	}
	d.Duration = v
	return nil
}

// rawConfig mirrors Config but uses the custom duration type for TTL fields
// so that BurntSushi/toml can decode string values like "5m".
type rawConfig struct {
	Discovery struct {
		MaxRepos    int      `toml:"max_repos"`
		ExcludeDirs []string `toml:"exclude_dirs"`
	} `toml:"discovery"`
	Repos struct {
		Pin     []string `toml:"pin"`
		Exclude []string `toml:"exclude"`
	} `toml:"repos"`
	Hosts struct {
		Aliases map[string]string `toml:"aliases"`
	} `toml:"hosts"`
	Dashboard struct {
		DefaultTab  string   `toml:"default_tab"`
		RecentHours int      `toml:"recent_hours"`
		MaxPRs      int      `toml:"max_prs"`
		GroupStacks *bool    `toml:"group_stacks"`
		Tabs        []rawTab `toml:"tabs"`

		HighlightDefaults *bool          `toml:"highlight_defaults"`
		Highlights        []rawHighlight `toml:"highlights"`
	} `toml:"dashboard"`
	Cache struct {
		Dir            string   `toml:"dir"`
		MaxMemoryMB    int      `toml:"max_memory_mb"`
		DashboardTTL   duration `toml:"dashboard_ttl"`
		DiscoveryTTL   duration `toml:"discovery_ttl"`
		SearchIndexTTL duration `toml:"search_index_ttl"`
	} `toml:"cache"`
	Logging struct {
		File  string `toml:"file"`
		Level string `toml:"level"`
	} `toml:"logging"`
	Palette struct {
		MaxPRs int `toml:"max_prs"`
	} `toml:"palette"`
	Diff struct {
		CollapseLines     int `toml:"collapse_lines"`
		CollapseLineWidth int `toml:"collapse_line_width"`
		MaxLines          int `toml:"max_lines"`
		MaxLineWidth      int `toml:"max_line_width"`
		RowBudget         int `toml:"row_budget"`
	} `toml:"diff"`
	UI struct {
		Theme      string `toml:"theme"`
		Background string `toml:"background"`
	} `toml:"ui"`
	Updates struct {
		WhatsNew *bool `toml:"whats_new"`
		Check    *bool `toml:"check"`
	} `toml:"updates"`
	Keybindings []struct {
		Key     string `toml:"key"`
		Name    string `toml:"name"`
		Command string `toml:"command"`
	} `toml:"keybindings"`
}

type Config struct {
	Discovery struct {
		MaxRepos    int
		ExcludeDirs []string
	}
	Repos struct {
		Pin     []string
		Exclude []string
	}
	Hosts struct {
		// Aliases maps a remote's host (e.g. an SSH config alias) to the
		// GitHub host pho should talk to; keys and values are lowercase.
		Aliases map[string]string
	}
	Dashboard struct {
		DefaultTab  string
		RecentHours int
		MaxPRs      int  // cap on open PRs the All tab loads
		GroupStacks bool // list stacked PRs together, top of the stack first
		Tabs        []domain.SearchTab
		Highlights  []highlight.Rule // built-ins merged with the user's, in priority order
	}
	Cache struct {
		Dir            string
		MaxMemoryMB    int
		DashboardTTL   time.Duration
		DiscoveryTTL   time.Duration
		SearchIndexTTL time.Duration
	}
	Logging struct {
		File  string
		Level string
	}
	Palette struct {
		MaxPRs int
	}
	// Diff limits for collapsing large files; zero means pho's default.
	Diff struct {
		CollapseLines     int // files with more changed lines start collapsed
		CollapseLineWidth int // files with a longer line start collapsed
		MaxLines          int // files with more changed lines only open on GitHub
		MaxLineWidth      int // files with a longer line only open on GitHub
		RowBudget         int // collapse the largest files beyond this many rows
	}
	UI struct {
		Theme string // theme name, e.g. "pho-default"; empty means the default
		// Background is "theme" to paint the theme's background or
		// "terminal" to keep the terminal's own (for transparency).
		Background string
	}
	Updates struct {
		WhatsNew bool
		Check    bool
	}
	Keybindings []customcmd.Binding
	Paths       Paths
}

type Paths struct {
	ConfigFile string
	CacheDir   string
	LogFile    string
	StateFile  string
}

func xdgDir(envVar, homeRelDefault string) string {
	if v := os.Getenv(envVar); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return homeRelDefault
	}
	return filepath.Join(home, homeRelDefault)
}

func expandTilde(path string) string {
	if !strings.HasPrefix(path, "~") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, path[1:])
}

// ResolvePaths derives the canonical filesystem paths for the given
// (possibly empty) config file path.
func ResolvePaths(configPath string) Paths {
	if configPath == "" {
		cfgDir := xdgDir("XDG_CONFIG_HOME", ".config")
		configPath = filepath.Join(cfgDir, "pho", "config.toml")
	}
	cacheDir := filepath.Join(xdgDir("XDG_CACHE_HOME", ".cache"), "pho")
	stateDir := filepath.Join(xdgDir("XDG_STATE_HOME", ".local/state"), "pho")
	return Paths{
		ConfigFile: configPath,
		CacheDir:   cacheDir,
		LogFile:    filepath.Join(stateDir, "debug.log"),
		StateFile:  filepath.Join(stateDir, "state.json"),
	}
}

func defaults() Config {
	var cfg Config
	cfg.Discovery.MaxRepos = 50
	cfg.Discovery.ExcludeDirs = []string{}
	cfg.Dashboard.DefaultTab = "my_prs"
	cfg.Dashboard.RecentHours = 24
	cfg.Dashboard.MaxPRs = 300
	cfg.Dashboard.GroupStacks = true
	cfg.Dashboard.Highlights = highlight.Defaults()
	cfg.Cache.MaxMemoryMB = 16
	cfg.Cache.DashboardTTL = 2 * time.Minute
	cfg.Cache.DiscoveryTTL = 1 * time.Hour
	cfg.Cache.SearchIndexTTL = 2 * time.Minute
	cfg.Logging.Level = "info"
	cfg.Palette.MaxPRs = 300
	cfg.UI.Background = "theme"
	cfg.Updates.WhatsNew = true
	cfg.Updates.Check = true
	return cfg
}

// applyDefaults fills zero-value fields in cfg with values from def.
func applyDefaults(cfg *Config, def Config) {
	if cfg.Discovery.MaxRepos == 0 {
		cfg.Discovery.MaxRepos = def.Discovery.MaxRepos
	}
	if cfg.Discovery.ExcludeDirs == nil {
		cfg.Discovery.ExcludeDirs = def.Discovery.ExcludeDirs
	}
	if cfg.Dashboard.DefaultTab == "" {
		cfg.Dashboard.DefaultTab = def.Dashboard.DefaultTab
	}
	if cfg.Dashboard.RecentHours == 0 {
		cfg.Dashboard.RecentHours = def.Dashboard.RecentHours
	}
	if cfg.Dashboard.MaxPRs == 0 {
		cfg.Dashboard.MaxPRs = def.Dashboard.MaxPRs
	}
	if cfg.Cache.MaxMemoryMB == 0 {
		cfg.Cache.MaxMemoryMB = def.Cache.MaxMemoryMB
	}
	if cfg.Cache.DashboardTTL == 0 {
		cfg.Cache.DashboardTTL = def.Cache.DashboardTTL
	}
	if cfg.Cache.DiscoveryTTL == 0 {
		cfg.Cache.DiscoveryTTL = def.Cache.DiscoveryTTL
	}
	if cfg.Cache.SearchIndexTTL == 0 {
		cfg.Cache.SearchIndexTTL = def.Cache.SearchIndexTTL
	}
	if cfg.Logging.Level == "" {
		cfg.Logging.Level = def.Logging.Level
	}
	if cfg.Palette.MaxPRs == 0 {
		cfg.Palette.MaxPRs = def.Palette.MaxPRs
	}
	if cfg.UI.Background == "" {
		cfg.UI.Background = def.UI.Background
	}
}

// Load reads configuration from path (or the XDG default when path is empty),
// applies hardcoded defaults for missing fields, and resolves XDG-derived
// paths for Cache.Dir and Logging.File when not set in the file.
//
// If the file does not exist, Load returns the defaults and a nil error.
// If the file exists but cannot be parsed, Load returns the defaults and a
// non-nil wrapped error.
func Load(path string) (Config, error) {
	paths := ResolvePaths(path)
	resolved := paths.ConfigFile

	def := defaults()
	def.Paths = paths

	data, err := os.ReadFile(resolved)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// No config file — apply XDG-derived paths and return defaults.
			def.Cache.Dir = paths.CacheDir
			def.Logging.File = paths.LogFile
			return def, nil
		}
		// Unexpected read error — treat like a parse error.
		def.Cache.Dir = paths.CacheDir
		def.Logging.File = paths.LogFile
		return def, fmt.Errorf("config: read %s: %w", resolved, err)
	}

	var raw rawConfig
	if _, err := toml.Decode(string(data), &raw); err != nil {
		def.Cache.Dir = paths.CacheDir
		def.Logging.File = paths.LogFile
		return def, fmt.Errorf("config: parse %s: %w", resolved, err)
	}

	// Map raw → Config.
	var cfg Config
	cfg.Paths = paths
	cfg.Discovery.MaxRepos = raw.Discovery.MaxRepos
	cfg.Discovery.ExcludeDirs = raw.Discovery.ExcludeDirs
	cfg.Repos.Pin = raw.Repos.Pin
	cfg.Repos.Exclude = raw.Repos.Exclude
	cfg.Hosts.Aliases = normalizeAliases(raw.Hosts.Aliases)
	cfg.Dashboard.DefaultTab = raw.Dashboard.DefaultTab
	cfg.Dashboard.RecentHours = raw.Dashboard.RecentHours
	cfg.Dashboard.MaxPRs = raw.Dashboard.MaxPRs
	cfg.Dashboard.GroupStacks = raw.Dashboard.GroupStacks == nil || *raw.Dashboard.GroupStacks
	cfg.Cache.Dir = raw.Cache.Dir
	cfg.Cache.MaxMemoryMB = raw.Cache.MaxMemoryMB
	cfg.Cache.DashboardTTL = raw.Cache.DashboardTTL.Duration
	cfg.Cache.DiscoveryTTL = raw.Cache.DiscoveryTTL.Duration
	cfg.Cache.SearchIndexTTL = raw.Cache.SearchIndexTTL.Duration
	cfg.Logging.File = raw.Logging.File
	cfg.Logging.Level = raw.Logging.Level
	cfg.Palette.MaxPRs = raw.Palette.MaxPRs
	cfg.Diff.CollapseLines = raw.Diff.CollapseLines
	cfg.Diff.CollapseLineWidth = raw.Diff.CollapseLineWidth
	cfg.Diff.MaxLines = raw.Diff.MaxLines
	cfg.Diff.MaxLineWidth = raw.Diff.MaxLineWidth
	cfg.Diff.RowBudget = raw.Diff.RowBudget
	cfg.UI.Theme = raw.UI.Theme
	cfg.UI.Background = strings.ToLower(strings.TrimSpace(raw.UI.Background))
	cfg.Updates.WhatsNew = def.Updates.WhatsNew
	if raw.Updates.WhatsNew != nil {
		cfg.Updates.WhatsNew = *raw.Updates.WhatsNew
	}
	cfg.Updates.Check = def.Updates.Check
	if raw.Updates.Check != nil {
		cfg.Updates.Check = *raw.Updates.Check
	}
	if cfg.Dashboard.Tabs, err = parseTabs(raw.Dashboard.Tabs); err != nil {
		def.Cache.Dir = paths.CacheDir
		def.Logging.File = paths.LogFile
		return def, fmt.Errorf("config: %s: %w", resolved, err)
	}
	useDefaults := raw.Dashboard.HighlightDefaults == nil || *raw.Dashboard.HighlightDefaults
	if cfg.Dashboard.Highlights, err = parseHighlights(raw.Dashboard.Highlights, useDefaults, cfg.Dashboard.Tabs); err != nil {
		def.Cache.Dir = paths.CacheDir
		def.Logging.File = paths.LogFile
		return def, fmt.Errorf("config: %s: %w", resolved, err)
	}
	bindings := make([]customcmd.Binding, len(raw.Keybindings))
	for i, b := range raw.Keybindings {
		bindings[i] = customcmd.Binding{Key: b.Key, Name: b.Name, Command: b.Command}
	}
	if cfg.Keybindings, err = customcmd.Parse(bindings); err != nil {
		def.Cache.Dir = paths.CacheDir
		def.Logging.File = paths.LogFile
		return def, fmt.Errorf("config: %s: %w", resolved, err)
	}

	// Fill zero-value fields with defaults.
	applyDefaults(&cfg, def)

	// Derive XDG paths when not set in the file.
	if cfg.Cache.Dir == "" {
		cfg.Cache.Dir = paths.CacheDir
	}
	if cfg.Logging.File == "" {
		cfg.Logging.File = paths.LogFile
	}

	// Expand ~ in path fields.
	cfg.Cache.Dir = expandTilde(cfg.Cache.Dir)
	cfg.Logging.File = expandTilde(cfg.Logging.File)

	return cfg, nil
}

func normalizeAliases(raw map[string]string) map[string]string {
	out := make(map[string]string, len(raw))
	for alias, host := range raw {
		alias = strings.ToLower(strings.TrimSpace(alias))
		host = strings.ToLower(strings.TrimSpace(host))
		if alias == "" || host == "" {
			continue
		}
		out[alias] = host
	}
	return out
}
