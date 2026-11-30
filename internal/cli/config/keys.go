package config

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Action identifies a user-triggerable TUI action.
type Action string

const (
	ActionDown            Action = "down"
	ActionUp              Action = "up"
	ActionPageDown        Action = "page_down"
	ActionPageUp          Action = "page_up"
	ActionFullPageDown    Action = "full_page_down"
	ActionFullPageUp      Action = "full_page_up"
	ActionTop             Action = "top"
	ActionBottom          Action = "bottom"
	ActionOpenItem        Action = "open_item"
	ActionOpenCI          Action = "open_ci"
	ActionOpenRepo        Action = "open_repo"
	ActionOpenDiffs       Action = "open_diffs"
	ActionCopyURL         Action = "copy_url"
	ActionCopyBranch      Action = "copy_branch"
	ActionShowDetails     Action = "show_details"
	ActionShowDiscussions Action = "show_discussions"
	ActionShowLogs        Action = "show_logs"
	ActionToggleSelect    Action = "toggle_select"
	ActionSelectReady     Action = "select_ready"
	ActionClearSelect     Action = "clear_select"
	ActionMergePR         Action = "merge_pr"
	ActionAutoMergePR     Action = "auto_merge_pr"
	ActionRerunFailed     Action = "rerun_failed"
	ActionRerunAll        Action = "rerun_all"
	ActionCancelRun       Action = "cancel_run"
	ActionToggleDrafts    Action = "toggle_drafts"
	ActionToggleReady     Action = "toggle_ready"
	ActionToggleKritika   Action = "toggle_kritika"
	ActionToggleWide      Action = "toggle_wide"
	ActionSortMenu        Action = "sort_menu"
	ActionInvertSort      Action = "invert_sort"
	ActionSkinMenu        Action = "skin_menu"
	ActionNextFilter      Action = "next_filter"
	ActionPrevFilter      Action = "prev_filter"
	ActionFilterMenu      Action = "filter_menu"
	ActionSearch          Action = "search"
	ActionClearSearch     Action = "clear_search"
	ActionRefresh         Action = "refresh"
	ActionRefreshVisible  Action = "refresh_visible"
	ActionReloadConfig    Action = "reload_config"
	ActionHelp            Action = "help"
	ActionLogMenu         Action = "log_menu"
	ActionActivityMenu    Action = "activity_menu"
	ActionQuit            Action = "quit"
)

// ActionInfo documents one action and its default key specs.
type ActionInfo struct {
	Action      Action
	Group       string
	Description string
	Defaults    []string
}

// AllActions lists every bindable action in display order for the help overlay.
var AllActions = []ActionInfo{
	{ActionDown, "Navigation", "Move down", []string{"j", "down"}},
	{ActionUp, "Navigation", "Move up", []string{"k", "up"}},
	{ActionPageDown, "Navigation", "Half page down", []string{"ctrl-d", "pagedown"}},
	{ActionPageUp, "Navigation", "Half page up", []string{"ctrl-u", "pageup"}},
	{ActionFullPageDown, "Navigation", "Full page down", []string{"ctrl-f"}},
	{ActionFullPageUp, "Navigation", "Full page up", []string{"ctrl-b"}},
	{ActionTop, "Navigation", "First row", []string{"g", "home"}},
	{ActionBottom, "Navigation", "Last row", []string{"shift-G", "end"}},
	{ActionNextFilter, "Tabs", "Next tab", []string{"]", "right", "tab"}},
	{ActionPrevFilter, "Tabs", "Previous tab", []string{"[", "left", "shift-tab"}},
	{ActionFilterMenu, "Tabs", "Tab switcher", []string{"f"}},
	{ActionOpenItem, "Open & Copy", "Open PR or run in browser", []string{"o", "enter"}},
	{ActionOpenCI, "Open & Copy", "Open checks / workflow run", []string{"p"}},
	{ActionOpenRepo, "Open & Copy", "Open repository in browser", []string{"shift-O"}},
	{ActionOpenDiffs, "Open & Copy", "Open PR files / diffs", []string{"shift-D"}},
	{ActionCopyURL, "Open & Copy", "Copy URL", []string{"y"}},
	{ActionCopyBranch, "Open & Copy", "Copy branch name", []string{"shift-Y"}},
	{ActionShowDetails, "Inspect", "Details popup (checks, kritika, jobs)", []string{"d"}},
	{ActionShowDiscussions, "Inspect", "Comments & review threads popup", []string{"shift-C"}},
	{ActionShowLogs, "Inspect", "Job log viewer (jumps to first error)", []string{"l"}},
	{ActionToggleSelect, "Actions", "Select / deselect PR for bulk merge", []string{"space"}},
	{ActionSelectReady, "Actions", "Select all merge-ready PRs", []string{"shift-V"}},
	{ActionClearSelect, "Actions", "Clear PR selection", []string{"ctrl-x"}},
	{ActionMergePR, "Actions", "Merge selected / current PR", []string{"m"}},
	{ActionAutoMergePR, "Actions", "Enable auto-merge on PR(s)", []string{"shift-M"}},
	{ActionRerunFailed, "Actions", "Re-run failed jobs (Runs tab)", []string{"e"}},
	{ActionRerunAll, "Actions", "Re-run all jobs (Runs tab)", []string{"shift-E"}},
	{ActionCancelRun, "Actions", "Cancel active run (Runs tab)", []string{"c"}},
	{ActionSearch, "View", "Filter rows in current tab", []string{"/"}},
	{ActionClearSearch, "View", "Clear filter / close popup", []string{"esc"}},
	{ActionToggleDrafts, "View", "Show or hide drafts", []string{"ctrl-a"}},
	{ActionToggleReady, "View", "Toggle ready-to-merge PRs only", []string{"shift-P"}},
	{ActionToggleKritika, "View", "Toggle Kritika 5/5 on head only", []string{"shift-K"}},
	{ActionToggleWide, "View", "Show or hide wide columns", []string{"w"}},
	{ActionSortMenu, "View", "Choose sort column", []string{"shift-S"}},
	{ActionInvertSort, "View", "Invert sort order", []string{"shift-I"}},
	{ActionSkinMenu, "View", "Switch skin for this session", []string{"ctrl-t"}},
	{ActionRefreshVisible, "Sync", "Refresh current tab", []string{"r"}},
	{ActionRefresh, "Sync", "Refresh all tabs", []string{"ctrl-r"}},
	{ActionReloadConfig, "Sync", "Reload config file", []string{"shift-R"}},
	{ActionActivityMenu, "System", "Recent activity across tabs", []string{"shift-A"}},
	{ActionLogMenu, "System", "Internal log lines", []string{"shift-L"}},
	{ActionHelp, "System", "Key help & glyph legend", []string{"?", "f1"}},
	{ActionQuit, "System", "Quit", []string{"q", "ctrl-c"}},
}

var validActions = func() map[Action]ActionInfo {
	m := make(map[Action]ActionInfo, len(AllActions))
	for _, a := range AllActions {
		m[a.Action] = a
	}
	return m
}()

// KeyMap maps canonical Bubble Tea v2 keystroke strings to actions and tracks display specs.
type KeyMap struct {
	byKey    map[string]Action
	byAction map[Action][]string
}

// Lookup finds the action bound to a Bubble Tea v2 key string (KeyPressMsg.String()).
func (km *KeyMap) Lookup(key string) (Action, bool) {
	if km == nil {
		return "", false
	}
	a, ok := km.byKey[key]
	return a, ok
}

// Specs returns the display key specs bound to an action.
func (km *KeyMap) Specs(a Action) []string {
	if km == nil {
		return nil
	}
	return km.byAction[a]
}

// BuildKeyMap resolves default bindings with user overrides, returning an error on unknown actions,
// invalid key specs, or duplicate claims on the same key.
func BuildKeyMap(overrides map[string][]string) (*KeyMap, error) {
	for raw := range overrides {
		if _, ok := validActions[Action(raw)]; !ok {
			return nil, fmt.Errorf("keys.%s: unknown action", raw)
		}
	}

	km := &KeyMap{
		byKey:    make(map[string]Action),
		byAction: make(map[Action][]string, len(AllActions)),
	}

	for _, info := range AllActions {
		specs := info.Defaults
		if custom, ok := overrides[string(info.Action)]; ok {
			specs = custom
		}
		display := make([]string, 0, len(specs))
		for _, raw := range specs {
			canon, err := NormalizeKeySpec(raw)
			if err != nil {
				return nil, fmt.Errorf("keys.%s: %w", info.Action, err)
			}
			if prev, exists := km.byKey[canon]; exists && prev != info.Action {
				return nil, fmt.Errorf("keys.%s: key %q is already bound to %s", info.Action, raw, prev)
			}
			km.byKey[canon] = info.Action
			if !slices.Contains(display, raw) {
				display = append(display, raw)
			}
		}
		km.byAction[info.Action] = display
	}
	return km, nil
}

var namedKeys = map[string]string{
	"enter":     "enter",
	"return":    "enter",
	"esc":       "esc",
	"escape":    "esc",
	"tab":       "tab",
	"backspace": "backspace",
	"space":     "space",
	"up":        "up",
	"down":      "down",
	"left":      "left",
	"right":     "right",
	"home":      "home",
	"end":       "end",
	"pagedown":  "pgdown",
	"pgdown":    "pgdown",
	"pageup":    "pgup",
	"pgup":      "pgup",
	"insert":    "insert",
	"delete":    "delete",
	"f1":        "f1",
	"f2":        "f2",
	"f3":        "f3",
	"f4":        "f4",
	"f5":        "f5",
	"f6":        "f6",
	"f7":        "f7",
	"f8":        "f8",
	"f9":        "f9",
	"f10":       "f10",
	"f11":       "f11",
	"f12":       "f12",
}

// NormalizeKeySpec parses a key spec like "ctrl-r", "shift-S", "S", "pagedown", "ctrl+c"
// into the canonical Bubble Tea v2 Key.String() form.
func NormalizeKeySpec(spec string) (string, error) {
	if spec == "" {
		return "", fmt.Errorf("empty key spec")
	}
	// Literal single character (including '-' or '+').
	if utf8.RuneCountInString(spec) == 1 {
		r, _ := utf8.DecodeRuneInString(spec)
		if r == ' ' {
			return "space", nil
		}
		if !unicode.IsPrint(r) {
			return "", fmt.Errorf("invalid key %q", spec)
		}
		return string(r), nil
	}

	parts := splitKeySpec(spec)
	if len(parts) == 0 {
		return "", fmt.Errorf("invalid key spec %q", spec)
	}
	keyPart := parts[len(parts)-1]
	modParts := parts[:len(parts)-1]

	var ctrl, alt, shift, super bool
	for _, m := range modParts {
		switch strings.ToLower(m) {
		case "ctrl", "control":
			ctrl = true
		case "alt", "meta":
			alt = true
		case "shift":
			shift = true
		case "super", "cmd":
			super = true
		default:
			return "", fmt.Errorf("unknown modifier %q in key spec %q", m, spec)
		}
	}

	lower := strings.ToLower(keyPart)
	if canon, ok := namedKeys[lower]; ok {
		return formatCanon(ctrl, alt, shift, super, canon), nil
	}

	if utf8.RuneCountInString(keyPart) != 1 {
		return "", fmt.Errorf("unknown key %q in spec %q", keyPart, spec)
	}
	r, _ := utf8.DecodeRuneInString(keyPart)
	if !unicode.IsPrint(r) {
		return "", fmt.Errorf("invalid key %q", spec)
	}

	// Single letter: with shift only (or bare uppercase letter), Bubble Tea v2 reports "G".
	// With ctrl/alt/super, normalize letter case to lowercase unless shift was explicitly specified.
	if unicode.IsLetter(r) {
		if shift && !ctrl && !alt && !super {
			return string(unicode.ToUpper(r)), nil
		}
		if unicode.IsUpper(r) && !ctrl && !alt && !super {
			return string(r), nil
		}
		r = unicode.ToLower(r)
		return formatCanon(ctrl, alt, shift, super, string(r)), nil
	}

	return formatCanon(ctrl, alt, shift, super, string(r)), nil
}

func splitKeySpec(spec string) []string {
	// Support both "-" and "+" as modifier separators while preserving trailing literal "-" or "+".
	var parts []string
	var cur strings.Builder
	for i := 0; i < len(spec); i++ {
		ch := spec[i]
		if (ch == '-' || ch == '+') && cur.Len() > 0 && i < len(spec)-1 {
			parts = append(parts, cur.String())
			cur.Reset()
			continue
		}
		cur.WriteByte(ch)
	}
	if cur.Len() > 0 {
		parts = append(parts, cur.String())
	}
	return parts
}

func formatCanon(ctrl, alt, shift, super bool, key string) string {
	var parts []string
	if ctrl {
		parts = append(parts, "ctrl")
	}
	if alt {
		parts = append(parts, "alt")
	}
	if shift {
		parts = append(parts, "shift")
	}
	if super {
		parts = append(parts, "super")
	}
	parts = append(parts, key)
	return strings.Join(parts, "+")
}
