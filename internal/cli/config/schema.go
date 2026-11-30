package config

import "encoding/json"

// JSONSchema returns a Draft 2020-12 JSON Schema describing config.toml.
func JSONSchema() ([]byte, error) {
	colorProps := map[string]any{}
	for _, k := range ValidSkinColorKeys {
		colorProps[k] = map[string]any{
			"type":    "string",
			"pattern": "^#[0-9a-fA-F]{6}$",
		}
	}

	keyProps := map[string]any{}
	for _, a := range AllActions {
		keyProps[string(a.Action)] = map[string]any{
			"type":        "array",
			"description": a.Description,
			"items":       map[string]any{"type": "string"},
		}
	}

	displayEnum := []string{"yes_no", "username", "trigram"}

	schema := map[string]any{
		"$schema":              "https://json-schema.org/draft/2020-12/schema",
		"title":                "runwall-cli configuration",
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"github": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"host":                    map[string]any{"type": "string", "default": "github.com"},
					"auth":                    map[string]any{"type": "string", "enum": []string{"auto", "gh"}, "default": "auto"},
					"accounts":                map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"token_command":           map[string]any{"type": "string"},
					"token":                   map[string]any{"type": "string"},
					"timeout_secs":            map[string]any{"type": "integer", "minimum": 1, "maximum": 300, "default": 20},
					"max_concurrent_requests": map[string]any{"type": "integer", "minimum": 1, "maximum": 16, "default": 4},
					"max_results":             maxResultsSchema(),
				},
			},
			"refresh": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"interval_secs":        map[string]any{"type": "integer", "minimum": MinRefreshSecs, "default": 120},
					"jitter_secs":          map[string]any{"type": "integer", "minimum": 0, "default": 15},
					"refresh_on_focus":     map[string]any{"type": "boolean", "default": true},
					"pause_when_unfocused": map[string]any{"type": "boolean", "default": false},
				},
			},
			"ui": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"ascii":              map[string]any{"type": "boolean", "default": false},
					"show_drafts":        map[string]any{"type": "boolean", "default": false},
					"dim_drafts":         map[string]any{"type": "string", "enum": []string{"all", "mine", "theirs", "none"}, "default": "all"},
					"relative_times":     map[string]any{"type": "boolean", "default": true},
					"assigned_display":   map[string]any{"type": "string", "enum": displayEnum, "default": "yes_no"},
					"approver_display":   map[string]any{"type": "string", "enum": displayEnum, "default": "username"},
					"reviewer_display":   map[string]any{"type": "string", "enum": displayEnum, "default": "username"},
					"merged_by_display":  map[string]any{"type": "string", "enum": displayEnum, "default": "username"},
					"mouse":              map[string]any{"type": "boolean", "default": false},
					"set_terminal_title": map[string]any{"type": "boolean", "default": true},
					"wide":               map[string]any{"type": "boolean", "default": false},
					"columns":            map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"run_columns":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
			},
			"skin": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"name":   map[string]any{"type": "string", "enum": ValidSkins, "default": "catppuccin-mocha"},
					"colors": map[string]any{"type": "object", "additionalProperties": false, "properties": colorProps},
				},
			},
			"sort": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"column":      map[string]any{"type": "string", "enum": AvailablePRColumns, "default": "updated"},
					"order":       map[string]any{"type": "string", "enum": []string{"asc", "desc"}, "default": "desc"},
					"drafts_last": map[string]any{"type": "boolean", "default": true},
				},
			},
			"notifications": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"enabled":             map[string]any{"type": "boolean", "default": true},
					"backend":             map[string]any{"type": "string", "enum": []string{"auto", "osc9", "osc777", "command", "none"}, "default": "auto"},
					"command":             map[string]any{"type": "string"},
					"bell":                map[string]any{"type": "boolean", "default": true},
					"on_new_pr":           map[string]any{"type": "boolean", "default": true},
					"on_approval":         map[string]any{"type": "boolean", "default": true},
					"on_new_comment":      map[string]any{"type": "boolean", "default": true},
					"on_ci_change":        map[string]any{"type": "boolean", "default": false},
					"on_merged_or_closed": map[string]any{"type": "boolean", "default": false},
					"on_run_failure":      map[string]any{"type": "boolean", "default": true},
					"only_when_unfocused": map[string]any{"type": "boolean", "default": true},
				},
			},
			"browser": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"command": map[string]any{"type": "string"},
				},
			},
			"keys": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties":           keyProps,
			},
			"filter": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"required":             []string{"name"},
					"properties": map[string]any{
						"name":    map[string]any{"type": "string", "minLength": 1},
						"kind":    map[string]any{"type": "string", "enum": []string{"prs", "runs"}, "default": "prs"},
						"owners":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"columns": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"sort": map[string]any{
							"type":                 "object",
							"additionalProperties": false,
							"properties": map[string]any{
								"column": map[string]any{"type": "string"},
								"order":  map[string]any{"type": "string", "enum": []string{"asc", "desc"}},
							},
						},
						"notify":      map[string]any{"type": "boolean"},
						"max_results": maxResultsSchema(),
						// PR filter fields
						"scope": map[string]any{
							"oneOf": []any{
								map[string]any{"type": "string"},
								map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
							},
						},
						"path":               map[string]any{"type": "string"},
						"state":              map[string]any{"type": "string", "enum": []string{"open", "opened", "merged", "closed", "all"}, "default": "open"},
						"show_drafts":        map[string]any{"type": "boolean"},
						"labels":             map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"author":             map[string]any{"type": "string"},
						"assignee":           map[string]any{"type": "string"},
						"reviewer":           map[string]any{"type": "string"},
						"has_reviewer":       map[string]any{"type": "boolean"},
						"base_branch":        map[string]any{"type": "string"},
						"milestone":          map[string]any{"type": "string"},
						"updated_after_days": map[string]any{"type": "integer", "minimum": 1},
						"ready_only":         map[string]any{"type": "boolean"},
						"kritika_pass":       map[string]any{"type": "boolean"},
						"query":              map[string]any{"type": "string"},
						// Runs filter fields
						"repos":               map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
						"org":                 map[string]any{"type": "string"},
						"branch":              map[string]any{"type": "string"},
						"event":               map[string]any{"type": "string"},
						"run_status":          map[string]any{"type": "string", "enum": []string{"", "active", "queued", "in_progress", "failure", "success", "cancelled", "stuck"}},
						"workflow":            map[string]any{"type": "string"},
						"actor":               map[string]any{"type": "string"},
						"default_branch_only": map[string]any{"type": "boolean"},
						"include_bots":        map[string]any{"type": "boolean"},
						"limit":               map[string]any{"type": "integer", "minimum": 1, "maximum": 200, "default": 40},
					},
				},
			},
		},
	}

	b, err := json.MarshalIndent(schema, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func maxResultsSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"open":   map[string]any{"type": "integer", "minimum": 1, "maximum": 500, "default": 100},
			"closed": map[string]any{"type": "integer", "minimum": 1, "maximum": 500, "default": 40},
		},
	}
}
