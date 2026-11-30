// Package config loads, validates, and documents runwall-cli's TOML configuration.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// Minimum refresh interval enforced to be polite to the GitHub API.
const MinRefreshSecs = 30

// Paths holds XDG-compliant locations for config, cache, and state files.
type Paths struct {
	ConfigPath string
	CacheDir   string
	StateDir   string
}

// ResolvePaths computes default config, cache, and state paths using XDG variables.
func ResolvePaths(explicitConfig string, getenv func(string) string) (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, fmt.Errorf("resolve home dir: %w", err)
	}
	configHome := getenv("XDG_CONFIG_HOME")
	if configHome == "" {
		configHome = filepath.Join(home, ".config")
	}
	cacheHome := getenv("XDG_CACHE_HOME")
	if cacheHome == "" {
		cacheHome = filepath.Join(home, ".cache")
	}
	stateHome := getenv("XDG_STATE_HOME")
	if stateHome == "" {
		stateHome = filepath.Join(home, ".local", "state")
	}

	cfgPath := explicitConfig
	if cfgPath == "" {
		cfgPath = getenv("RUNWALL_CONFIG")
	}
	if cfgPath == "" {
		cfgPath = filepath.Join(configHome, "runwall", "config.toml")
	}
	return Paths{
		ConfigPath: expandHome(cfgPath, home),
		CacheDir:   filepath.Join(cacheHome, "runwall"),
		StateDir:   filepath.Join(stateHome, "runwall"),
	}, nil
}

func expandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}

// Config is the validated root configuration of runwall-cli.
type Config struct {
	GitHub        GitHubConfig        `toml:"github"`
	Refresh       RefreshConfig       `toml:"refresh"`
	UI            UIConfig            `toml:"ui"`
	Skin          SkinConfig          `toml:"skin"`
	Sort          SortConfig          `toml:"sort"`
	Notifications NotificationsConfig `toml:"notifications"`
	Browser       BrowserConfig       `toml:"browser"`
	Keys          map[string][]string `toml:"keys"`
	Filters       []FilterConfig      `toml:"filter"`

	// Runtime-computed fields (not serialized).
	KeyMap   *KeyMap  `toml:"-"`
	FilePath string   `toml:"-"`
	Warnings []string `toml:"-"`
}

type GitHubConfig struct {
	Host                  string           `toml:"host"`
	Auth                  string           `toml:"auth"` // "auto" or "gh"
	Accounts              []string         `toml:"accounts"`
	TokenCommand          string           `toml:"token_command"`
	Token                 string           `toml:"token"`
	TimeoutSecs           int              `toml:"timeout_secs"`
	MaxConcurrentRequests int              `toml:"max_concurrent_requests"`
	MaxResults            MaxResultsConfig `toml:"max_results"`
}

type MaxResultsConfig struct {
	Open   *int `toml:"open"`
	Closed *int `toml:"closed"`
}

func (m MaxResultsConfig) OpenOr(fallback int) int {
	if m.Open != nil {
		return *m.Open
	}
	return fallback
}

func (m MaxResultsConfig) ClosedOr(fallback int) int {
	if m.Closed != nil {
		return *m.Closed
	}
	return fallback
}

type RefreshConfig struct {
	IntervalSecs       int  `toml:"interval_secs"`
	JitterSecs         int  `toml:"jitter_secs"`
	RefreshOnFocus     bool `toml:"refresh_on_focus"`
	PauseWhenUnfocused bool `toml:"pause_when_unfocused"`
}

type UIConfig struct {
	ASCII            bool     `toml:"ascii"`
	ShowDrafts       bool     `toml:"show_drafts"`
	DimDrafts        string   `toml:"dim_drafts"` // all, mine, theirs, none
	RelativeTimes    bool     `toml:"relative_times"`
	AssignedDisplay  string   `toml:"assigned_display"`  // yes_no, username, trigram
	ApproverDisplay  string   `toml:"approver_display"`  // yes_no, username, trigram
	ReviewerDisplay  string   `toml:"reviewer_display"`  // yes_no, username, trigram
	MergedByDisplay  string   `toml:"merged_by_display"` // yes_no, username, trigram
	Mouse            bool     `toml:"mouse"`
	SetTerminalTitle bool     `toml:"set_terminal_title"`
	Columns          []string `toml:"columns"`
	RunColumns       []string `toml:"run_columns"`
	Wide             bool     `toml:"wide"`
}

type SkinConfig struct {
	Name   string            `toml:"name"`
	Colors map[string]string `toml:"colors"`
}

type SortConfig struct {
	Column     string `toml:"column"`
	Order      string `toml:"order"` // asc, desc
	DraftsLast bool   `toml:"drafts_last"`
}

type SortOverride struct {
	Column string `toml:"column"`
	Order  string `toml:"order"`
}

type NotificationsConfig struct {
	Enabled           bool   `toml:"enabled"`
	Backend           string `toml:"backend"` // auto, osc9, osc777, command, none
	Command           string `toml:"command"`
	Bell              bool   `toml:"bell"`
	OnNewPR           bool   `toml:"on_new_pr"`
	OnApproval        bool   `toml:"on_approval"`
	OnNewComment      bool   `toml:"on_new_comment"`
	OnCIChange        bool   `toml:"on_ci_change"`
	OnMergedOrClosed  bool   `toml:"on_merged_or_closed"`
	OnRunFailure      bool   `toml:"on_run_failure"`
	OnlyWhenUnfocused bool   `toml:"only_when_unfocused"`
}

type BrowserConfig struct {
	Command string `toml:"command"`
}

// FilterKind distinguishes PR review tabs from GitHub Actions runs tabs.
type FilterKind string

const (
	FilterKindPRs  FilterKind = "prs"
	FilterKindRuns FilterKind = "runs"
)

type FilterConfig struct {
	Name       string            `toml:"name"`
	Kind       FilterKind        `toml:"kind"`
	Owners     []string          `toml:"owners"`
	Columns    []string          `toml:"columns"`
	Sort       *SortOverride     `toml:"sort"`
	Notify     *bool             `toml:"notify"`
	MaxResults *MaxResultsConfig `toml:"max_results"`

	// PR filter fields (kind = "prs").
	ScopeRaw         any      `toml:"scope"`
	Scopes           []string `toml:"-"`
	ExcludeScopes    []string `toml:"-"`
	Path             string   `toml:"path"`
	State            string   `toml:"state"` // open, merged, closed, all
	ShowDrafts       *bool    `toml:"show_drafts"`
	Labels           []string `toml:"labels"`
	Author           string   `toml:"author"`
	Assignee         string   `toml:"assignee"`
	Reviewer         string   `toml:"reviewer"`
	HasReviewer      *bool    `toml:"has_reviewer"`
	BaseBranch       string   `toml:"base_branch"`
	Milestone        string   `toml:"milestone"`
	UpdatedAfterDays int      `toml:"updated_after_days"`
	ReadyOnly        bool     `toml:"ready_only"`
	KritikaPass      bool     `toml:"kritika_pass"`
	Query            string   `toml:"query"`

	// Runs filter fields (kind = "runs").
	Repos             []string `toml:"repos"`
	Org               string   `toml:"org"`
	Branch            string   `toml:"branch"`
	Event             string   `toml:"event"`
	RunStatus         string   `toml:"run_status"` // "", active, queued, in_progress, failure, success, cancelled, stuck
	Workflow          string   `toml:"workflow"`
	Actor             string   `toml:"actor"`
	DefaultBranchOnly bool     `toml:"default_branch_only"`
	IncludeBots       *bool    `toml:"include_bots"`
	Limit             int      `toml:"limit"`
}

// ColumnSpec represents a column name and whether it only appears in wide mode.
type ColumnSpec struct {
	Name string
	Wide bool
}

// ParseColumnSpec splits "branch:wide" into ColumnSpec{Name: "branch", Wide: true}.
func ParseColumnSpec(raw string) (ColumnSpec, error) {
	name, suffix, hasSuffix := strings.Cut(raw, ":")
	if hasSuffix {
		if suffix != "wide" {
			return ColumnSpec{}, fmt.Errorf("unknown column modifier %q in %q (only :wide is supported)", suffix, raw)
		}
		return ColumnSpec{Name: name, Wide: true}, nil
	}
	return ColumnSpec{Name: raw, Wide: false}, nil
}

// DefaultPRColumns is the default column order for pull request tabs.
var DefaultPRColumns = []string{
	"approved",
	"author",
	"repo",
	"id:wide",
	"title",
	"ci",
	"kritika",
	"state",
	"assigned:wide",
	"approver:wide",
	"reviewer:wide",
	"age",
	"updated",
	"diff:wide",
	"branch:wide",
}

// DefaultRunColumns is the default column order for Actions runs tabs.
var DefaultRunColumns = []string{
	"status",
	"repo",
	"workflow",
	"branch",
	"title",
	"actor",
	"event:wide",
	"duration",
	"updated",
}

// AvailablePRColumns lists every valid column identifier for PR tabs.
var AvailablePRColumns = []string{
	"approved", "author", "repo", "id", "title", "ci", "kritika", "state",
	"assigned", "approver", "reviewer", "merged_by", "status", "age", "updated", "diff", "branch",
}

// NonWidePRColumns cannot carry the :wide modifier.
var NonWidePRColumns = []string{"approved", "author", "repo", "title", "ci"}

// AvailableRunColumns lists every valid column identifier for Runs tabs.
var AvailableRunColumns = []string{
	"status", "repo", "workflow", "id", "branch", "title", "actor", "event", "duration", "age", "updated",
}

// NonWideRunColumns cannot carry the :wide modifier.
var NonWideRunColumns = []string{"status", "repo", "workflow", "title"}

// ValidSkins lists built-in theme names (plus short aliases).
var ValidSkins = []string{
	"auto",
	"catppuccin-mocha", "mocha",
	"catppuccin-macchiato", "macchiato",
	"catppuccin-frappe", "frappe",
	"tokyo-night",
	"dracula",
	"gruvbox-dark", "gruvbox",
	"nord",
	"rose-pine",
	"one-dark",
	"solarized-dark", "solarized",
	"flexoki-dark", "flexoki",
	"monokai",
}

// ValidSkinColorKeys lists the 25 Catppuccin-style swatch names accepted in [skin.colors].
var ValidSkinColorKeys = []string{
	"rosewater", "flamingo", "pink", "mauve", "red", "maroon", "peach",
	"yellow", "green", "teal", "sky", "sapphire", "blue", "lavender",
	"text", "subtext1", "subtext0", "overlay1", "overlay0",
	"surface2", "surface1", "surface0", "base", "mantle", "crust",
}

var hexColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Default returns a fully populated default Config.
func Default() Config {
	openCap, closedCap := 100, 40
	return Config{
		GitHub: GitHubConfig{
			Host:                  "github.com",
			Auth:                  "auto",
			TimeoutSecs:           20,
			MaxConcurrentRequests: 4,
			MaxResults:            MaxResultsConfig{Open: &openCap, Closed: &closedCap},
		},
		Refresh: RefreshConfig{
			IntervalSecs:   120,
			JitterSecs:     15,
			RefreshOnFocus: true,
		},
		UI: UIConfig{
			DimDrafts:        "all",
			RelativeTimes:    true,
			AssignedDisplay:  "yes_no",
			ApproverDisplay:  "username",
			ReviewerDisplay:  "username",
			MergedByDisplay:  "username",
			SetTerminalTitle: true,
			Columns:          slices.Clone(DefaultPRColumns),
			RunColumns:       slices.Clone(DefaultRunColumns),
		},
		Skin: SkinConfig{
			Name: "catppuccin-mocha",
		},
		Sort: SortConfig{
			Column:     "updated",
			Order:      "desc",
			DraftsLast: true,
		},
		Notifications: NotificationsConfig{
			Enabled:           true,
			Backend:           "auto",
			Bell:              true,
			OnNewPR:           true,
			OnApproval:        true,
			OnNewComment:      true,
			OnRunFailure:      true,
			OnlyWhenUnfocused: true,
		},
	}
}

// DefaultFilters returns the built-in tabs used when no [[filter]] blocks are configured.
func DefaultFilters() []FilterConfig {
	return []FilterConfig{
		{Name: "All PRs", Kind: FilterKindPRs, ScopeRaw: "writable", State: "open"},
		{Name: "Waiting", Kind: FilterKindPRs, ScopeRaw: []string{"review_requested", "assigned", "!authored"}, State: "open"},
		{Name: "Authored", Kind: FilterKindPRs, ScopeRaw: "authored", State: "open"},
		{Name: "Runs", Kind: FilterKindRuns, Limit: 40},
	}
}

// Load reads and validates a config file. When explicit is false and the default file does not exist,
// built-in defaults are returned cleanly.
func Load(path string, explicit bool) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && !explicit {
			if err := cfg.Finalize(); err != nil {
				return cfg, err
			}
			return cfg, nil
		}
		return cfg, fmt.Errorf("read config %s: %w", path, err)
	}
	cfg.FilePath = path
	if err := Parse(data, &cfg); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	if cfg.GitHub.Token != "" {
		if info, statErr := os.Stat(path); statErr == nil && info.Mode().Perm()&0o077 != 0 {
			cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("config file %s contains a literal token and is readable by others (mode %04o); run chmod 600 %s", path, info.Mode().Perm(), path))
		}
	}
	return cfg, nil
}

// Parse decodes raw TOML bytes into cfg with strict unknown-field checking, then validates.
func Parse(data []byte, cfg *Config) error {
	dec := toml.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(cfg); err != nil {
		var strict *toml.StrictMissingError
		if errors.As(err, &strict) {
			return fmt.Errorf("unknown config key:\n%s", strict.String())
		}
		return err
	}
	return cfg.Finalize()
}

// Finalize applies defaults for omitted sections, validates all settings, and compiles key bindings.
func (c *Config) Finalize() error {
	if c.GitHub.Host == "" {
		c.GitHub.Host = "github.com"
	}
	c.GitHub.Host = strings.TrimPrefix(strings.TrimPrefix(strings.TrimRight(c.GitHub.Host, "/"), "https://"), "http://")
	if c.GitHub.Auth == "" {
		c.GitHub.Auth = "auto"
	}
	if c.GitHub.Auth != "auto" && c.GitHub.Auth != "gh" {
		return fmt.Errorf("github.auth must be \"auto\" or \"gh\", got %q", c.GitHub.Auth)
	}
	if c.GitHub.TimeoutSecs < 1 || c.GitHub.TimeoutSecs > 300 {
		return fmt.Errorf("github.timeout_secs must be between 1 and 300, got %d", c.GitHub.TimeoutSecs)
	}
	if c.GitHub.MaxConcurrentRequests < 1 || c.GitHub.MaxConcurrentRequests > 16 {
		return fmt.Errorf("github.max_concurrent_requests must be between 1 and 16, got %d", c.GitHub.MaxConcurrentRequests)
	}
	if err := validateMaxResults("github.max_results", c.GitHub.MaxResults); err != nil {
		return err
	}

	if c.Refresh.IntervalSecs < MinRefreshSecs {
		return fmt.Errorf("refresh.interval_secs must be at least %d, got %d", MinRefreshSecs, c.Refresh.IntervalSecs)
	}
	if c.Refresh.JitterSecs < 0 {
		return fmt.Errorf("refresh.jitter_secs cannot be negative, got %d", c.Refresh.JitterSecs)
	}
	if c.Refresh.JitterSecs > c.Refresh.IntervalSecs {
		c.Refresh.JitterSecs = c.Refresh.IntervalSecs
	}

	if !slices.Contains([]string{"all", "mine", "theirs", "none"}, c.UI.DimDrafts) {
		return fmt.Errorf("ui.dim_drafts must be all, mine, theirs or none, got %q", c.UI.DimDrafts)
	}
	for name, val := range map[string]string{
		"ui.assigned_display":  c.UI.AssignedDisplay,
		"ui.approver_display":  c.UI.ApproverDisplay,
		"ui.reviewer_display":  c.UI.ReviewerDisplay,
		"ui.merged_by_display": c.UI.MergedByDisplay,
	} {
		if !slices.Contains([]string{"yes_no", "username", "trigram"}, val) {
			return fmt.Errorf("%s must be yes_no, username or trigram, got %q", name, val)
		}
	}
	if len(c.UI.Columns) == 0 {
		c.UI.Columns = slices.Clone(DefaultPRColumns)
	}
	if err := validateColumns("ui.columns", FilterKindPRs, c.UI.Columns); err != nil {
		return err
	}
	if len(c.UI.RunColumns) == 0 {
		c.UI.RunColumns = slices.Clone(DefaultRunColumns)
	}
	if err := validateColumns("ui.run_columns", FilterKindRuns, c.UI.RunColumns); err != nil {
		return err
	}

	if c.Skin.Name == "" {
		c.Skin.Name = "catppuccin-mocha"
	}
	if !slices.Contains(ValidSkins, strings.ToLower(c.Skin.Name)) {
		return fmt.Errorf("skin.name %q is not a known skin", c.Skin.Name)
	}
	for k, v := range c.Skin.Colors {
		if !slices.Contains(ValidSkinColorKeys, k) {
			return fmt.Errorf("skin.colors.%s: unknown swatch name", k)
		}
		if !hexColorRe.MatchString(v) {
			return fmt.Errorf("skin.colors.%s: expected #rrggbb hex color, got %q", k, v)
		}
	}

	if c.Sort.Order != "asc" && c.Sort.Order != "desc" {
		return fmt.Errorf("sort.order must be asc or desc, got %q", c.Sort.Order)
	}
	if !slices.Contains(AvailablePRColumns, c.Sort.Column) {
		return fmt.Errorf("sort.column %q is not a valid column", c.Sort.Column)
	}

	if !slices.Contains([]string{"auto", "osc9", "osc777", "command", "none"}, c.Notifications.Backend) {
		return fmt.Errorf("notifications.backend must be auto, osc9, osc777, command or none, got %q", c.Notifications.Backend)
	}
	if c.Notifications.Backend == "command" && strings.TrimSpace(c.Notifications.Command) == "" {
		return errors.New("notifications.command is required when notifications.backend = \"command\"")
	}

	km, err := BuildKeyMap(c.Keys)
	if err != nil {
		return err
	}
	c.KeyMap = km

	if len(c.Filters) == 0 {
		c.Filters = DefaultFilters()
	}

	seenNames := make(map[string]bool, len(c.Filters))
	hasClosedPRFilter := false
	for i := range c.Filters {
		f := &c.Filters[i]
		if err := f.finalize(i); err != nil {
			return err
		}
		key := strings.ToLower(f.Name)
		if seenNames[key] {
			return fmt.Errorf("filter[%d]: duplicate filter name %q", i, f.Name)
		}
		seenNames[key] = true
		if f.Kind == FilterKindPRs && (f.State == "all" || f.State == "merged" || f.State == "closed") {
			hasClosedPRFilter = true
		}
	}
	if c.Notifications.OnMergedOrClosed && !hasClosedPRFilter {
		return errors.New("notifications.on_merged_or_closed = true requires at least one PR filter with state = \"all\", \"merged\" or \"closed\"")
	}
	return nil
}

func validateMaxResults(prefix string, m MaxResultsConfig) error {
	if m.Open != nil && (*m.Open < 1 || *m.Open > 500) {
		return fmt.Errorf("%s.open must be between 1 and 500, got %d", prefix, *m.Open)
	}
	if m.Closed != nil && (*m.Closed < 1 || *m.Closed > 500) {
		return fmt.Errorf("%s.closed must be between 1 and 500, got %d", prefix, *m.Closed)
	}
	return nil
}

func validateColumns(prefix string, kind FilterKind, cols []string) error {
	if len(cols) == 0 {
		return fmt.Errorf("%s cannot be empty", prefix)
	}
	avail := AvailablePRColumns
	nonWide := NonWidePRColumns
	if kind == FilterKindRuns {
		avail = AvailableRunColumns
		nonWide = NonWideRunColumns
	}
	seen := make(map[string]bool, len(cols))
	for _, raw := range cols {
		spec, err := ParseColumnSpec(raw)
		if err != nil {
			return fmt.Errorf("%s: %w", prefix, err)
		}
		if !slices.Contains(avail, spec.Name) {
			return fmt.Errorf("%s: unknown column %q", prefix, spec.Name)
		}
		if spec.Wide && slices.Contains(nonWide, spec.Name) {
			return fmt.Errorf("%s: column %q cannot be marked :wide", prefix, spec.Name)
		}
		if seen[spec.Name] {
			return fmt.Errorf("%s: duplicate column %q", prefix, spec.Name)
		}
		seen[spec.Name] = true
	}
	return nil
}

var (
	userPRScopes    = []string{"writable", "review_requested", "assigned", "authored", "involved", "mentions"}
	searchPRScopes  = []string{"org", "user", "repo", "search"}
	excludePRScopes = []string{"review_requested", "assigned", "authored"}
)

func (f *FilterConfig) finalize(idx int) error {
	prefix := fmt.Sprintf("filter[%d]", idx)
	f.Name = strings.TrimSpace(f.Name)
	if f.Name == "" {
		return fmt.Errorf("%s: name is required", prefix)
	}
	prefix = fmt.Sprintf("filter %q", f.Name)

	if f.Kind == "" {
		f.Kind = FilterKindPRs
	}
	if f.Kind != FilterKindPRs && f.Kind != FilterKindRuns {
		return fmt.Errorf("%s: kind must be \"prs\" or \"runs\", got %q", prefix, f.Kind)
	}

	if len(f.Columns) > 0 {
		if err := validateColumns(prefix+".columns", f.Kind, f.Columns); err != nil {
			return err
		}
	}
	if f.Sort != nil {
		if f.Sort.Order != "" && f.Sort.Order != "asc" && f.Sort.Order != "desc" {
			return fmt.Errorf("%s.sort.order must be asc or desc, got %q", prefix, f.Sort.Order)
		}
		if f.Sort.Column != "" {
			avail := AvailablePRColumns
			if f.Kind == FilterKindRuns {
				avail = AvailableRunColumns
			}
			if !slices.Contains(avail, f.Sort.Column) {
				return fmt.Errorf("%s.sort.column %q is not a valid %s column", prefix, f.Sort.Column, f.Kind)
			}
		}
	}
	if f.MaxResults != nil {
		if err := validateMaxResults(prefix+".max_results", *f.MaxResults); err != nil {
			return err
		}
	}

	if f.Kind == FilterKindRuns {
		return f.finalizeRuns(prefix)
	}
	return f.finalizePRs(prefix)
}

func (f *FilterConfig) finalizePRs(prefix string) error {
	// Reject runs-only keys on PR tabs.
	if len(f.Repos) > 0 || f.Org != "" || f.Branch != "" || f.Event != "" || f.RunStatus != "" || f.Workflow != "" || f.Actor != "" || f.DefaultBranchOnly || f.IncludeBots != nil || f.Limit != 0 {
		return fmt.Errorf("%s: runs-only keys (repos, org, branch, event, run_status, workflow, actor, default_branch_only, include_bots, limit) require kind = \"runs\"", prefix)
	}

	rawScopes, err := parseScopeList(f.ScopeRaw)
	if err != nil {
		return fmt.Errorf("%s.scope: %w", prefix, err)
	}
	if len(rawScopes) == 0 {
		return fmt.Errorf("%s: scope is required for PR filters", prefix)
	}

	var pos, excl []string
	for _, s := range rawScopes {
		s = strings.TrimSpace(s)
		if name, isNeg := strings.CutPrefix(s, "!"); isNeg {
			if !slices.Contains(excludePRScopes, name) {
				return fmt.Errorf("%s.scope: invalid exclusion %q (allowed: !assigned, !review_requested, !authored)", prefix, s)
			}
			if !slices.Contains(excl, name) {
				excl = append(excl, name)
			}
			continue
		}
		if !slices.Contains(userPRScopes, s) && !slices.Contains(searchPRScopes, s) {
			return fmt.Errorf("%s.scope: unknown scope %q", prefix, s)
		}
		if !slices.Contains(pos, s) {
			pos = append(pos, s)
		}
	}
	if len(pos) == 0 {
		return fmt.Errorf("%s.scope: at least one positive scope is required", prefix)
	}
	hasSearch := false
	for _, s := range pos {
		if slices.Contains(searchPRScopes, s) {
			hasSearch = true
		}
	}
	if hasSearch && len(pos) > 1 {
		return fmt.Errorf("%s.scope: org, repo and search scopes cannot be combined with other positive scopes", prefix)
	}
	f.Scopes, f.ExcludeScopes = pos, excl

	needPath := pos[0] == "org" || pos[0] == "user" || pos[0] == "repo"
	if needPath {
		p := strings.TrimSpace(f.Path)
		if p == "" || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
			return fmt.Errorf("%s.path: required for scope %q without leading or trailing slash", prefix, pos[0])
		}
		if pos[0] == "repo" && strings.Count(p, "/") != 1 {
			return fmt.Errorf("%s.path: repo scope expects \"owner/repo\", got %q", prefix, p)
		}
		if (pos[0] == "org" || pos[0] == "user") && strings.Contains(p, "/") {
			return fmt.Errorf("%s.path: %s scope expects an account login without slashes, got %q", prefix, pos[0], p)
		}
		f.Path = p
	} else if f.Path != "" {
		return fmt.Errorf("%s.path: only valid for scope = \"org\", \"user\" or \"repo\"", prefix)
	}

	if f.State == "" || f.State == "opened" {
		f.State = "open"
	}
	if !slices.Contains([]string{"open", "merged", "closed", "all"}, f.State) {
		return fmt.Errorf("%s.state must be open, merged, closed or all, got %q", prefix, f.State)
	}
	if f.Reviewer != "" && f.HasReviewer != nil {
		return fmt.Errorf("%s: reviewer and has_reviewer are mutually exclusive", prefix)
	}
	if f.UpdatedAfterDays < 0 {
		return fmt.Errorf("%s.updated_after_days cannot be negative", prefix)
	}
	return nil
}

func (f *FilterConfig) finalizeRuns(prefix string) error {
	if f.ScopeRaw != nil || f.Path != "" || f.State != "" || f.ShowDrafts != nil || len(f.Labels) > 0 ||
		f.Author != "" || f.Assignee != "" || f.Reviewer != "" || f.HasReviewer != nil ||
		f.BaseBranch != "" || f.Milestone != "" || f.UpdatedAfterDays != 0 || f.ReadyOnly || f.KritikaPass || f.Query != "" {
		return fmt.Errorf("%s: PR-only keys are not valid when kind = \"runs\"", prefix)
	}
	for _, r := range f.Repos {
		if strings.Count(r, "/") != 1 || strings.HasPrefix(r, "/") || strings.HasSuffix(r, "/") {
			return fmt.Errorf("%s.repos: invalid repository %q (expected owner/repo)", prefix, r)
		}
	}
	if !slices.Contains([]string{"", "active", "queued", "in_progress", "failure", "success", "cancelled", "stuck"}, f.RunStatus) {
		return fmt.Errorf("%s.run_status %q is invalid", prefix, f.RunStatus)
	}
	if f.Limit == 0 {
		f.Limit = 40
	}
	if f.Limit < 1 || f.Limit > 200 {
		return fmt.Errorf("%s.limit must be between 1 and 200, got %d", prefix, f.Limit)
	}
	return nil
}

func parseScopeList(raw any) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	switch v := raw.(type) {
	case string:
		if strings.TrimSpace(v) == "" {
			return nil, errors.New("cannot be empty")
		}
		return []string{v}, nil
	case []string:
		return v, nil
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("expected string element in scope list, got %T", item)
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("expected string or list of strings, got %T", raw)
	}
}

// EffectiveShowDrafts returns whether drafts should be shown for a filter.
func (c Config) EffectiveShowDrafts(f FilterConfig) bool {
	if f.ShowDrafts != nil {
		return *f.ShowDrafts
	}
	return c.UI.ShowDrafts
}

// EffectiveNotify returns whether notifications are enabled for a filter.
func (c Config) EffectiveNotify(f FilterConfig) bool {
	if f.Notify != nil {
		return *f.Notify
	}
	return c.Notifications.Enabled
}

// EffectiveColumns returns the parsed column list for a filter.
func (c Config) EffectiveColumns(f FilterConfig) []ColumnSpec {
	raw := f.Columns
	if len(raw) == 0 {
		if f.Kind == FilterKindRuns {
			raw = c.UI.RunColumns
		} else {
			raw = c.UI.Columns
		}
	}
	out := make([]ColumnSpec, 0, len(raw))
	for _, s := range raw {
		spec, err := ParseColumnSpec(s)
		if err == nil {
			out = append(out, spec)
		}
	}
	return out
}

// EffectiveSort returns the sort column and order for a filter.
func (c Config) EffectiveSort(f FilterConfig) (column, order string) {
	column, order = c.Sort.Column, c.Sort.Order
	if f.Kind == FilterKindRuns && !slices.Contains(AvailableRunColumns, column) {
		column = "updated"
	}
	if f.Sort != nil {
		if f.Sort.Column != "" {
			column = f.Sort.Column
		}
		if f.Sort.Order != "" {
			order = f.Sort.Order
		}
	}
	return column, order
}

// EffectiveMaxResults returns open and closed caps for a filter.
func (c Config) EffectiveMaxResults(f FilterConfig) (openCap, closedCap int) {
	openCap = c.GitHub.MaxResults.OpenOr(100)
	closedCap = c.GitHub.MaxResults.ClosedOr(40)
	if f.MaxResults != nil {
		openCap = f.MaxResults.OpenOr(openCap)
		closedCap = f.MaxResults.ClosedOr(closedCap)
	}
	return openCap, closedCap
}

// EffectiveIncludeBots returns whether bot-triggered runs are shown on a Runs filter.
func (c Config) EffectiveIncludeBots(f FilterConfig) bool {
	if f.IncludeBots != nil {
		return *f.IncludeBots
	}
	return true
}

// DefaultTemplate returns a fully commented starter config.toml written by `runwall-cli init-config`.
const DefaultTemplate = `# runwall-cli configuration
# Validate with: runwall-cli check
# Generate JSON Schema with: runwall-cli schema > config.schema.json
#
# Every line below is commented out so defaults apply until you uncomment it.

# [github]
# host = "github.com"
# auth = "auto"                  # "auto" ($RUNWALL_TOKEN, $GH_TOKEN, $GITHUB_TOKEN, token_command, token, gh auth token) or "gh"
# accounts = ["your-login"]      # optional: restrict All PRs, Waiting, Authored, and Runs to these repo owner accounts (like Runwall's ALLOWED_ACCOUNTS)
# token_command = "gh auth token"
# timeout_secs = 20
# max_concurrent_requests = 4
# max_results = { open = 40, closed = 40 }

# [refresh]
# interval_secs = 120            # minimum 30
# jitter_secs = 15
# refresh_on_focus = true
# pause_when_unfocused = false

# [ui]
# ascii = false
# show_drafts = false
# dim_drafts = "all"             # all, mine, theirs, none
# relative_times = true
# assigned_display = "yes_no"    # yes_no, username, trigram
# approver_display = "username"
# reviewer_display = "username"
# merged_by_display = "username"
# mouse = false
# set_terminal_title = true
# wide = false
# columns = ["approved", "author", "repo", "id:wide", "title", "ci", "kritika", "state", "assigned:wide", "approver:wide", "reviewer:wide", "age", "updated", "diff:wide", "branch:wide"]
# run_columns = ["status", "repo", "workflow", "branch", "title", "actor", "event:wide", "duration", "updated"]

# [skin]
# name = "catppuccin-mocha"      # catppuccin-mocha, catppuccin-macchiato, catppuccin-frappe, tokyo-night, dracula, gruvbox-dark, nord, rose-pine, one-dark, solarized-dark, flexoki-dark, monokai
# [skin.colors]
# red = "#f38ba8"

# [sort]
# column = "updated"
# order = "desc"                 # asc, desc
# drafts_last = true

# [notifications]
# enabled = true
# backend = "auto"               # auto, osc9, osc777, command, none
# command = "notify-send {title} {body}"
# bell = true
# on_new_pr = true
# on_approval = true
# on_new_comment = true
# on_ci_change = false
# on_merged_or_closed = false    # requires a PR filter with state = "all", "merged" or "closed"
# on_run_failure = true
# only_when_unfocused = true

# [browser]
# command = ""                   # empty uses open (macOS) / xdg-open (Linux)

# [keys]
# quit = ["q", "ctrl-c"]
# open_item = ["o", "enter"]
# merge_pr = ["m"]

# Each [[filter]] block becomes a tab (1..9 shortcuts).
# Omit all [[filter]] blocks to use the defaults: All PRs, Waiting, Authored, Runs.

# [[filter]]
# name = "All PRs"
# scope = "writable"             # all open PRs in every non-archived repo you can push to (like Runwall's /pulls)

# [[filter]]
# name = "Waiting"
# scope = ["review_requested", "assigned", "!authored"]

# [[filter]]
# name = "Authored"
# scope = "authored"
# state = "all"
# show_drafts = true

# [[filter]]
# name = "Org Ready"
# scope = "org"
# path = "my-org"
# ready_only = true
# kritika_pass = true
# labels = ["!wip"]

# [[filter]]
# name = "Runs"
# kind = "runs"
# # repos = ["owner/repo"]       # omit to auto-discover current git repo + recently pushed repos
# # org = "my-org"
# # run_status = "failure"       # active, queued, in_progress, failure, success, cancelled, stuck
# # default_branch_only = false
# # include_bots = true
# limit = 40
`
