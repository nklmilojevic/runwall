package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultConfigValid(t *testing.T) {
	cfg := Default()
	if err := cfg.Finalize(); err != nil {
		t.Fatalf("default config failed finalize: %v", err)
	}
	if len(cfg.Filters) != 4 {
		t.Fatalf("expected 4 default filters, got %d", len(cfg.Filters))
	}
	if cfg.Filters[3].Kind != FilterKindRuns {
		t.Fatalf("expected 4th default tab to be runs, got %q", cfg.Filters[3].Kind)
	}
}

func TestDefaultTemplateParsesCleanly(t *testing.T) {
	cfg := Default()
	if err := Parse([]byte(DefaultTemplate), &cfg); err != nil {
		t.Fatalf("default template failed to parse: %v", err)
	}
}

func TestStrictUnknownKeyRejected(t *testing.T) {
	cfg := Default()
	err := Parse([]byte("[github]\ntypo_key = true\n"), &cfg)
	if err == nil || !strings.Contains(err.Error(), "unknown config key") {
		t.Fatalf("expected unknown key error, got %v", err)
	}
}

func TestRefreshFloorRejected(t *testing.T) {
	cfg := Default()
	err := Parse([]byte("[refresh]\ninterval_secs = 10\n"), &cfg)
	if err == nil || !strings.Contains(err.Error(), "at least 30") {
		t.Fatalf("expected refresh floor error, got %v", err)
	}
}

func TestFilterValidation(t *testing.T) {
	tests := []struct {
		name    string
		toml    string
		wantErr string
	}{
		{
			name: "combined user scopes with exclusion",
			toml: `
[[filter]]
name = "Participation"
scope = ["review_requested", "assigned", "!authored"]
`,
		},
		{
			name: "org scope with exclusion and kritika",
			toml: `
[[filter]]
name = "Ready"
scope = ["org", "!authored"]
path = "acme"
ready_only = true
kritika_pass = true
labels = ["backend", "!wip"]
`,
		},
		{
			name: "runs filter",
			toml: `
[[filter]]
name = "CI Failures"
kind = "runs"
repos = ["acme/api"]
run_status = "failure"
default_branch_only = true
`,
		},
		{
			name: "reject org combined with assigned",
			toml: `
[[filter]]
name = "Bad"
scope = ["org", "assigned"]
path = "acme"
`,
			wantErr: "cannot be combined",
		},
		{
			name: "reject repo scope with bad path",
			toml: `
[[filter]]
name = "Bad"
scope = "repo"
path = "not-owner-slash-repo"
`,
			wantErr: "owner/repo",
		},
		{
			name: "reject reviewer and has_reviewer together",
			toml: `
[[filter]]
name = "Bad"
scope = "org"
path = "acme"
reviewer = "ada"
has_reviewer = false
`,
			wantErr: "mutually exclusive",
		},
		{
			name: "reject runs keys on pr tab",
			toml: `
[[filter]]
name = "Bad"
scope = "assigned"
run_status = "failure"
`,
			wantErr: "runs-only keys",
		},
		{
			name: "reject pr keys on runs tab",
			toml: `
[[filter]]
name = "Bad"
kind = "runs"
scope = "assigned"
`,
			wantErr: "PR-only keys",
		},
		{
			name: "reject on_merged_or_closed without closed filter",
			toml: `
[notifications]
on_merged_or_closed = true

[[filter]]
name = "Open Only"
scope = "assigned"
`,
			wantErr: "on_merged_or_closed",
		},
		{
			name: "allow on_merged_or_closed with state all",
			toml: `
[notifications]
on_merged_or_closed = true

[[filter]]
name = "Mine"
scope = "authored"
state = "all"
`,
		},
		{
			name: "reject non-wide column marked wide",
			toml: `
[ui]
columns = ["approved:wide", "author", "repo", "title", "ci"]
`,
			wantErr: "cannot be marked :wide",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			err := Parse([]byte(tc.toml), &cfg)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
		})
	}
}

func TestKeyMapNormalizationAndConflicts(t *testing.T) {
	cases := map[string]string{
		"ctrl-r":    "ctrl+r",
		"CTRL+R":    "ctrl+r",
		"shift-S":   "S",
		"S":         "S",
		"pagedown":  "pgdown",
		"shift-tab": "shift+tab",
		"space":     "space",
		"?":         "?",
		"-":         "-",
	}
	for in, want := range cases {
		got, err := NormalizeKeySpec(in)
		if err != nil {
			t.Fatalf("NormalizeKeySpec(%q): %v", in, err)
		}
		if got != want {
			t.Errorf("NormalizeKeySpec(%q) = %q, want %q", in, got, want)
		}
	}

	// Rebinding quit to a key already used by down should fail.
	if _, err := BuildKeyMap(map[string][]string{"quit": {"j"}}); err == nil {
		t.Fatal("expected conflict error when binding quit to j")
	}

	// Unbinding an action with [] works.
	km, err := BuildKeyMap(map[string][]string{"down": {}})
	if err != nil {
		t.Fatalf("unbind failed: %v", err)
	}
	if _, ok := km.Lookup("j"); ok {
		t.Fatal("expected j to be unbound")
	}
}

func TestLoadWarnsOnWorldReadableTokenFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("[github]\ntoken = \"ghp_secret\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path, true)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Warnings) == 0 {
		t.Fatal("expected permission warning for 0644 config containing literal token")
	}
}

func TestJSONSchemaValid(t *testing.T) {
	b, err := JSONSchema()
	if err != nil {
		t.Fatalf("JSONSchema: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(b, &parsed); err != nil {
		t.Fatalf("invalid JSON schema: %v", err)
	}
	if parsed["title"] == "" {
		t.Fatal("expected schema title")
	}
}
