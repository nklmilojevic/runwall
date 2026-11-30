package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/nklmilojevic/runwall/internal/cli/config"
	"github.com/nklmilojevic/runwall/internal/cli/ghclient"
	"github.com/nklmilojevic/runwall/internal/cli/state"
)

func newTestModel(t *testing.T) *Model {
	t.Helper()
	cfg := config.Default()
	if err := cfg.Finalize(); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	prov := ghclient.NewDemoProvider(now)
	viewer, _ := prov.Viewer(t.Context())
	m := New(Options{
		Config:   cfg,
		Demo:     true,
		Provider: prov,
		Viewer:   viewer,
		Log:      state.NewLogBuffer("", state.LevelInfo),
	})
	m.now = func() time.Time { return now }
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	// Load all tabs synchronously via their demo fetch commands.
	for i := range m.tabs {
		cmd := m.startFetch(i)
		if cmd != nil {
			m.Update(cmd())
		}
	}
	return m
}

func pressRune(r rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: r, Text: string(r)}
}

func pressCode(code rune) tea.KeyPressMsg {
	return tea.KeyPressMsg{Code: code}
}

func TestTUINavigationSearchAndRender(t *testing.T) {
	m := newTestModel(t)

	v := m.View()
	if !strings.Contains(v.Content, "All PRs") || !strings.Contains(v.Content, "Cache DNS lookups") {
		t.Fatalf("expected All PRs tab content in render, got:\n%s", v.Content)
	}

	// Ready-only (Shift-P) and Kritika 5/5 (Shift-K) toggles filter visible PRs cleanly.
	allCount := m.currentRowCount()
	m.Update(pressRune('P'))
	readyCount := m.currentRowCount()
	if readyCount == 0 || readyCount >= allCount {
		t.Fatalf("expected ready-only filter to narrow rows (all=%d ready=%d)", allCount, readyCount)
	}
	m.Update(pressRune('K'))
	kritikaCount := m.currentRowCount()
	if kritikaCount == 0 || kritikaCount > readyCount {
		t.Fatalf("expected kritika filter to narrow or match ready rows (ready=%d kritika=%d)", readyCount, kritikaCount)
	}
	m.Update(pressRune('K'))
	m.Update(pressRune('P'))

	// Switch to tab 4 (Runs) using numeric shortcut '4'.
	m.Update(pressRune('4'))
	if m.activeTab != 3 {
		t.Fatalf("expected activeTab=3, got %d", m.activeTab)
	}
	v = m.View()
	if !strings.Contains(v.Content, "Build & Test") || !strings.Contains(v.Content, "Kubeconform") {
		t.Fatalf("expected Runs tab content, got:\n%s", v.Content)
	}

	// Search filters rows inline and Esc clears.
	m.Update(pressRune('/'))
	for _, r := range "alpine" {
		m.Update(pressRune(r))
	}
	m.Update(pressCode(tea.KeyEnter))
	if got := m.currentRowCount(); got != 1 {
		t.Fatalf("expected 1 matching run for 'alpine', got %d", got)
	}
	m.Update(pressCode(tea.KeyEsc))
	if m.searchQuery != "" || m.currentRowCount() < 2 {
		t.Fatalf("expected search cleared, query=%q count=%d", m.searchQuery, m.currentRowCount())
	}
}

func TestTUIMergeFlowAndModals(t *testing.T) {
	m := newTestModel(t)

	// Select ready PRs with Shift-V and open merge modal with m.
	m.Update(pressRune('V'))
	if len(m.curTab().Selected) == 0 {
		t.Fatal("expected ready PRs to be selected")
	}
	m.Update(pressRune('m'))
	if m.modal != modalMergeConfirm {
		t.Fatalf("expected modalMergeConfirm, got %v", m.modal)
	}
	if !strings.Contains(m.View().Content, "Confirm Merge") {
		t.Fatal("expected merge confirmation modal in view")
	}

	// Cycle merge method and confirm.
	m.Update(pressRune('2'))
	_, cmd := m.Update(pressCode(tea.KeyEnter))
	if cmd == nil {
		t.Fatal("expected async merge command")
	}
	m.Update(cmd())
	if m.modal != modalMergeResults {
		t.Fatalf("expected modalMergeResults, got %v", m.modal)
	}
	m.Update(pressCode(tea.KeyEsc))
	if m.modal != modalNone {
		t.Fatalf("expected modal closed, got %v", m.modal)
	}
}

func TestTUIJobLogJumpsToFirstError(t *testing.T) {
	m := newTestModel(t)
	m.Update(pressRune('4')) // Runs tab

	_, cmd := m.Update(pressRune('l'))
	if cmd == nil || m.modal != modalJobLog {
		t.Fatalf("expected job log load cmd and modalJobLog, got modal=%v", m.modal)
	}
	m.Update(cmd())
	if m.jobLogView.FirstError < 0 {
		t.Fatal("expected demo job log to have a marked FirstError")
	}
	if !strings.Contains(m.View().Content, "Process completed with exit code 1.") {
		t.Fatal("expected job log error line to be visible in viewport")
	}
}

func TestTUISkinPreviewAndRevert(t *testing.T) {
	m := newTestModel(t)
	orig := m.skinName
	m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
	if m.modal != modalSkins {
		t.Fatalf("expected modalSkins, got %v", m.modal)
	}
	m.Update(pressRune('j'))
	if m.skinName == orig {
		t.Fatal("expected live skin preview to change skinName")
	}
	m.Update(pressCode(tea.KeyEsc))
	if m.skinName != orig {
		t.Fatalf("expected Esc to revert skin to %q, got %q", orig, m.skinName)
	}
}
