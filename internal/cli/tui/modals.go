package tui

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/nklmilojevic/runwall/internal/cli/config"
	"github.com/nklmilojevic/runwall/internal/cli/theme"
	"github.com/nklmilojevic/runwall/internal/pulls"
)

func (m *Model) closeModal() {
	if m.modal == modalSkins && m.prevSkinName != "" {
		m.pal = theme.Resolve(m.prevSkinName, m.cfg.Skin.Colors)
		m.skinName = m.pal.Name
		m.prevSkinName = ""
	}
	m.modal = modalNone
	m.modalLoading = false
	m.modalErr = ""
	m.modalScroll = 0
	m.modalCursor = 0
}

func (m *Model) handleModalKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch m.modal {
	case modalMergeConfirm:
		return m.handleMergeConfirmKey(key)
	case modalRunConfirm:
		return m.handleRunConfirmKey(key)
	case modalSort:
		return m.handleSortMenuKey(key)
	case modalFilters:
		return m.handleFilterMenuKey(key)
	case modalSkins:
		return m.handleSkinMenuKey(key)
	case modalActivity:
		return m.handleActivityMenuKey(key)
	case modalPRDetail:
		return m.handlePRDetailKey(key)
	case modalRunDetail:
		return m.handleRunDetailKey(key)
	case modalJobLog:
		return m.handleJobLogKey(key)
	}

	// Scrollable read-only modals (Help, Discussions, Logs, MergeResults).
	switch key {
	case "esc", "q":
		m.closeModal()
	case "j", "down":
		m.modalScroll++
	case "k", "up":
		m.modalScroll = max(0, m.modalScroll-1)
	case "ctrl+d", "pgdown":
		m.modalScroll += max(1, m.modalBodyHeight()/2)
	case "ctrl+u", "pgup":
		m.modalScroll = max(0, m.modalScroll-max(1, m.modalBodyHeight()/2))
	case "g", "home":
		m.modalScroll = 0
	case "G", "end":
		m.modalScroll = 100000
	case "d":
		if m.modal == modalDiscussions && m.prDetail != nil {
			m.modal = modalPRDetail
			m.modalScroll = 0
		}
	case "o":
		if m.modal == modalDiscussions && m.prDetail != nil {
			return m, m.openURLCmd(m.prDetail.URL)
		}
	}
	return m, nil
}

func (m *Model) handlePRDetailKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc", "q":
		m.closeModal()
	case "j", "down":
		if m.prDetail != nil && len(m.prDetail.Checks) > 0 && m.modalCursor < len(m.prDetail.Checks)-1 {
			m.modalCursor++
		} else {
			m.modalScroll++
		}
	case "k", "up":
		if m.modalScroll > 0 && m.modalCursor == 0 {
			m.modalScroll--
		} else if m.modalCursor > 0 {
			m.modalCursor--
		} else {
			m.modalScroll = max(0, m.modalScroll-1)
		}
	case "ctrl+d", "pgdown":
		m.modalScroll += max(1, m.modalBodyHeight()/2)
	case "ctrl+u", "pgup":
		m.modalScroll = max(0, m.modalScroll-max(1, m.modalBodyHeight()/2))
	case "g", "home":
		m.modalScroll = 0
		m.modalCursor = 0
	case "G", "end":
		m.modalScroll = 100000
	case "C":
		if m.prDetail != nil {
			m.modal = modalDiscussions
			m.modalScroll = 0
		}
	case "o", "enter":
		if m.prDetail != nil {
			if m.modalCursor >= 0 && m.modalCursor < len(m.prDetail.Checks) && m.prDetail.Checks[m.modalCursor].URL != "" {
				return m, m.openURLCmd(m.prDetail.Checks[m.modalCursor].URL)
			}
			return m, m.openURLCmd(m.prDetail.URL)
		}
	case "l":
		if m.prDetail != nil {
			if m.modalCursor >= 0 && m.modalCursor < len(m.prDetail.Checks) && m.prDetail.Checks[m.modalCursor].RunID != 0 {
				ch := m.prDetail.Checks[m.modalCursor]
				return m, m.openLatestFailedJobLog(m.prDetail.Owner, m.prDetail.RepoName, ch.RunID, m.prDetail.Key()+" · "+ch.Name, ch.URL)
			}
			return m, m.openPRFailedJobLog(m.prDetail.PR)
		}
	case "m":
		if m.prDetail != nil {
			m.closeModal()
			return m, m.openMergeModal(false)
		}
	case "M":
		if m.prDetail != nil {
			m.closeModal()
			return m, m.openMergeModal(true)
		}
	}
	return m, nil
}

func (m *Model) handleRunDetailKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc", "q":
		m.closeModal()
	case "j", "down":
		if m.runDetail != nil && m.modalCursor < len(m.runDetail.Jobs)-1 {
			m.modalCursor++
		} else {
			m.modalScroll++
		}
	case "k", "up":
		if m.modalCursor > 0 {
			m.modalCursor--
		} else {
			m.modalScroll = max(0, m.modalScroll-1)
		}
	case "ctrl+d", "pgdown":
		m.modalScroll += max(1, m.modalBodyHeight()/2)
	case "ctrl+u", "pgup":
		m.modalScroll = max(0, m.modalScroll-max(1, m.modalBodyHeight()/2))
	case "l", "enter":
		if m.runDetail != nil && m.modalCursor >= 0 && m.modalCursor < len(m.runDetail.Jobs) {
			j := m.runDetail.Jobs[m.modalCursor]
			title := fmt.Sprintf("%s · %s #%d · %s", m.runDetail.Repo, m.runDetail.WorkflowName, m.runDetail.RunNumber, j.Name)
			return m, m.loadJobLog(m.runDetail.Owner, m.runDetail.RepoName, j.ID, title, cmp.Or(j.HTMLURL, m.runDetail.HTMLURL))
		}
	case "e":
		if m.runDetail != nil && m.modalCursor >= 0 && m.modalCursor < len(m.runDetail.Jobs) {
			j := m.runDetail.Jobs[m.modalCursor]
			m.openRunActionConfirm(runActionRerunJob, m.runDetail.Owner, m.runDetail.RepoName, m.runDetail.ID, j.ID,
				fmt.Sprintf("Re-run job %q on %s #%d", j.Name, m.runDetail.WorkflowName, m.runDetail.RunNumber))
		}
	case "o":
		if m.runDetail != nil {
			if m.modalCursor >= 0 && m.modalCursor < len(m.runDetail.Jobs) && m.runDetail.Jobs[m.modalCursor].HTMLURL != "" {
				return m, m.openURLCmd(m.runDetail.Jobs[m.modalCursor].HTMLURL)
			}
			return m, m.openURLCmd(m.runDetail.HTMLURL)
		}
	}
	return m, nil
}

func (m *Model) handleJobLogKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc", "q":
		m.closeModal()
	case "j", "down":
		m.modalScroll++
	case "k", "up":
		m.modalScroll = max(0, m.modalScroll-1)
	case "ctrl+d", "pgdown":
		m.modalScroll += max(1, m.modalBodyHeight()/2)
	case "ctrl+u", "pgup":
		m.modalScroll = max(0, m.modalScroll-max(1, m.modalBodyHeight()/2))
	case "g", "home":
		m.modalScroll = 0
	case "G", "end":
		m.modalScroll = max(0, len(m.jobLogView.Lines)-m.modalBodyHeight())
	case "n":
		if len(m.jobLogErrLines) > 0 {
			m.jobLogErrIdx = (m.jobLogErrIdx + 1) % len(m.jobLogErrLines)
			m.modalScroll = max(0, m.jobLogErrLines[m.jobLogErrIdx]-3)
		}
	case "N":
		if len(m.jobLogErrLines) > 0 {
			m.jobLogErrIdx = (m.jobLogErrIdx - 1 + len(m.jobLogErrLines)) % len(m.jobLogErrLines)
			m.modalScroll = max(0, m.jobLogErrLines[m.jobLogErrIdx]-3)
		}
	case "o":
		if m.jobLogURL != "" {
			return m, m.openURLCmd(m.jobLogURL)
		}
	}
	return m, nil
}

func (m *Model) handleSortMenuKey(key string) (tea.Model, tea.Cmd) {
	cols := m.sortableColumns()
	switch key {
	case "esc", "q":
		m.closeModal()
	case "j", "down":
		if len(cols) > 0 {
			m.modalCursor = (m.modalCursor + 1) % len(cols)
		}
	case "k", "up":
		if len(cols) > 0 {
			m.modalCursor = (m.modalCursor - 1 + len(cols)) % len(cols)
		}
	case "enter":
		if t := m.curTab(); t != nil && m.modalCursor >= 0 && m.modalCursor < len(cols) {
			chosen := cols[m.modalCursor]
			if t.SortCol == chosen {
				if t.SortOrder == "desc" {
					t.SortOrder = "asc"
				} else {
					t.SortOrder = "desc"
				}
			} else {
				t.SortCol = chosen
			}
			m.clampScroll()
		}
		m.closeModal()
	}
	return m, nil
}

func (m *Model) handleFilterMenuKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc", "q":
		m.closeModal()
	case "j", "down":
		if len(m.tabs) > 0 {
			m.modalCursor = (m.modalCursor + 1) % len(m.tabs)
		}
	case "k", "up":
		if len(m.tabs) > 0 {
			m.modalCursor = (m.modalCursor - 1 + len(m.tabs)) % len(m.tabs)
		}
	case "enter":
		idx := m.modalCursor
		m.closeModal()
		m.switchTab(idx)
		if !m.tabs[idx].LoadedOnce && !m.tabs[idx].Loading {
			return m, m.startFetch(idx)
		}
	}
	return m, nil
}

func (m *Model) handleSkinMenuKey(key string) (tea.Model, tea.Cmd) {
	names := theme.Names()
	switch key {
	case "esc", "q":
		m.closeModal()
	case "j", "down":
		m.modalCursor = (m.modalCursor + 1) % len(names)
		m.pal = theme.Resolve(names[m.modalCursor], m.cfg.Skin.Colors)
		m.skinName = m.pal.Name
	case "k", "up":
		m.modalCursor = (m.modalCursor - 1 + len(names)) % len(names)
		m.pal = theme.Resolve(names[m.modalCursor], m.cfg.Skin.Colors)
		m.skinName = m.pal.Name
	case "enter":
		m.prevSkinName = ""
		chosen := m.skinName
		m.modal = modalNone
		return m, m.setToast("Skin: "+chosen, false)
	}
	return m, nil
}

func (m *Model) handleActivityMenuKey(key string) (tea.Model, tea.Cmd) {
	entries := m.activity.Entries
	switch key {
	case "esc", "q":
		m.closeModal()
	case "j", "down":
		if len(entries) > 0 && m.modalCursor < len(entries)-1 {
			m.modalCursor++
		}
	case "k", "up":
		if m.modalCursor > 0 {
			m.modalCursor--
		}
	case "enter":
		if m.modalCursor >= 0 && m.modalCursor < len(entries) {
			ev := entries[m.modalCursor]
			m.closeModal()
			m.jumpToActivity(ev)
		}
	case "o":
		if m.modalCursor >= 0 && m.modalCursor < len(entries) && entries[m.modalCursor].URL != "" {
			return m, m.openURLCmd(entries[m.modalCursor].URL)
		}
	}
	return m, nil
}

func (m *Model) handleMergeConfirmKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc", "q", "n":
		m.closeModal()
	case "left", "h":
		m.mergeMethodIdx = (m.mergeMethodIdx - 1 + len(m.mergeMethods)) % len(m.mergeMethods)
	case "right", "l", "tab":
		m.mergeMethodIdx = (m.mergeMethodIdx + 1) % len(m.mergeMethods)
	case "1", "2", "3", "4":
		idx := int(key[0] - '1')
		if idx < len(m.mergeMethods) {
			m.mergeMethodIdx = idx
		}
	case "enter", "y":
		targets := m.mergeTargets
		auto := m.mergeAuto
		method := m.mergeMethods[m.mergeMethodIdx]
		if method == "default" {
			method = ""
		}
		m.closeModal()
		m.busyAction = fmt.Sprintf("merging %d PR(s)...", len(targets))
		if auto {
			m.busyAction = fmt.Sprintf("enabling auto-merge on %d PR(s)...", len(targets))
		}
		prov := m.provider
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			results := prov.MergePRs(ctx, targets, method, auto)
			return mergeDoneMsg{auto: auto, results: results}
		}
	}
	return m, nil
}

func (m *Model) handleRunConfirmKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc", "q", "n":
		m.closeModal()
	case "enter", "y":
		kind := m.runAction
		owner, repo := m.runActionOwner, m.runActionRepo
		runID, jobID := m.runActionRunID, m.runActionJobID
		label := m.runActionLabel
		m.closeModal()
		m.busyAction = label + "..."
		prov := m.provider
		return m, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			var err error
			switch kind {
			case runActionRerunFailed:
				err = prov.RerunFailedJobs(ctx, owner, repo, runID)
			case runActionRerunAll:
				err = prov.RerunAllJobs(ctx, owner, repo, runID)
			case runActionRerunJob:
				err = prov.RerunJob(ctx, owner, repo, jobID)
			case runActionCancel:
				err = prov.CancelRun(ctx, owner, repo, runID)
			}
			return runActionDoneMsg{label: label, err: err}
		}
	}
	return m, nil
}

// Modal rendering.

func (m *Model) renderModal() string {
	switch m.modal {
	case modalHelp:
		return m.renderHelpModal()
	case modalPRDetail:
		return m.renderPRDetailModal()
	case modalDiscussions:
		return m.renderDiscussionsModal()
	case modalRunDetail:
		return m.renderRunDetailModal()
	case modalJobLog:
		return m.renderJobLogModal()
	case modalSort:
		return m.renderListModal("Sort by column", m.sortableColumns(), m.modalCursor, "enter select · esc close", func(col string) string {
			t := m.curTab()
			if t != nil && t.SortCol == col {
				return fmt.Sprintf("%s  (%s)", col, t.SortOrder)
			}
			return col
		})
	case modalFilters:
		names := make([]string, len(m.tabs))
		for i, t := range m.tabs {
			names[i] = fmt.Sprintf("%d: %s (%s)", i+1, t.Filter.Name, t.Filter.Kind)
		}
		return m.renderListModal("Switch tab", names, m.modalCursor, "enter switch · esc close", func(s string) string { return s })
	case modalSkins:
		return m.renderListModal("Select skin (live preview)", theme.Names(), m.modalCursor, "j/k preview · enter apply · esc revert", func(s string) string { return s })
	case modalActivity:
		return m.renderActivityModal()
	case modalLogs:
		return m.renderLogsModal()
	case modalMergeConfirm:
		return m.renderMergeConfirmModal()
	case modalMergeResults:
		return m.renderMergeResultsModal()
	case modalRunConfirm:
		return m.renderRunConfirmModal()
	default:
		return ""
	}
}

func (m *Model) boxModal(title, footer string, bodyLines []string, maxW, maxH int) string {
	w := min(maxW, max(36, m.width-6))
	h := min(maxH, max(8, m.height-4))
	innerW := w - 4
	innerH := max(3, h-4)

	if len(bodyLines) > innerH {
		maxScroll := len(bodyLines) - innerH
		if m.modalScroll > maxScroll {
			m.modalScroll = maxScroll
		}
		if m.modalScroll < 0 {
			m.modalScroll = 0
		}
		bodyLines = bodyLines[m.modalScroll:min(len(bodyLines), m.modalScroll+innerH)]
	} else {
		m.modalScroll = 0
	}

	mantle := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Mantle))
	titleLine := mantle.Foreground(lipgloss.Color(m.pal.Blue)).Bold(true).Render(truncatePlain(title, innerW))
	sep := mantle.Foreground(lipgloss.Color(m.pal.Surface1)).Render(strings.Repeat(m.glyph("─", "-"), innerW))
	footerLine := mantle.Foreground(lipgloss.Color(m.pal.Overlay1)).Render(truncatePlain(footer, innerW))

	content := make([]string, 0, innerH+3)
	content = append(content, titleLine, sep)
	for _, l := range bodyLines {
		content = append(content, truncateStyled(l, innerW))
	}
	for len(content) < innerH+2 {
		content = append(content, "")
	}
	content = append(content, footerLine)

	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(m.pal.Blue)).
		Background(lipgloss.Color(m.pal.Mantle)).
		Foreground(lipgloss.Color(m.pal.Text)).
		Padding(0, 1).
		Width(w).
		Render(strings.Join(content, "\n"))
}

func (m *Model) renderListModal(title string, items []string, cursor int, footer string, label func(string) string) string {
	mantle := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Mantle))
	sel := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Surface1)).Foreground(lipgloss.Color(m.pal.Blue)).Bold(true)
	lines := make([]string, 0, len(items))
	for i, it := range items {
		txt := "  " + label(it)
		if i == cursor {
			lines = append(lines, sel.Render(m.glyph("▸ ", "> ")+label(it)+" "))
		} else {
			lines = append(lines, mantle.Foreground(lipgloss.Color(m.pal.Text)).Render(txt))
		}
	}
	return m.boxModal(title, footer, lines, 54, len(items)+6)
}

func (m *Model) renderHelpModal() string {
	mantle := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Mantle))
	var lines []string
	curGroup := ""
	for _, info := range config.AllActions {
		if info.Group != curGroup {
			if curGroup != "" {
				lines = append(lines, "")
			}
			curGroup = info.Group
			lines = append(lines, mantle.Foreground(lipgloss.Color(m.pal.Mauve)).Bold(true).Render(curGroup))
		}
		specs := strings.Join(m.cfg.KeyMap.Specs(info.Action), ", ")
		if specs == "" {
			specs = "(unbound)"
		}
		lines = append(lines,
			mantle.Foreground(lipgloss.Color(m.pal.Yellow)).Render(fitCell(specs, 20, false))+
				mantle.Foreground(lipgloss.Color(m.pal.Text)).Render(info.Description))
	}
	lines = append(lines,
		"",
		mantle.Foreground(lipgloss.Color(m.pal.Mauve)).Bold(true).Render("Shortcuts & Legend"),
		mantle.Foreground(lipgloss.Color(m.pal.Yellow)).Render(fitCell("1..9", 20, false))+mantle.Render("Jump directly to tab 1..9"),
		mantle.Foreground(lipgloss.Color(m.pal.Green)).Render(fitCell(m.glyph("✓", "v"), 20, false))+mantle.Render("Approved / checks passed / success"),
		mantle.Foreground(lipgloss.Color(m.pal.Red)).Render(fitCell(m.glyph("✕ / !", "x / !"), 20, false))+mantle.Render("Checks failing / changes requested / run failed"),
		mantle.Foreground(lipgloss.Color(m.pal.Yellow)).Render(fitCell(m.glyph("» / 💬", "> / [n]"), 20, false))+mantle.Render("In progress / unresolved review threads"),
		mantle.Foreground(lipgloss.Color(m.pal.Peach)).Render(fitCell(m.glyph("⚠", "!"), 20, false))+mantle.Render("Stuck queued run (>5m) / newly arrived PR"),
	)
	return m.boxModal("Key bindings & Legend", "j/k scroll · esc close", lines, 74, m.height-4)
}

func (m *Model) renderPRDetailModal() string {
	mantle := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Mantle))
	if m.modalLoading {
		return m.boxModal("Pull Request Details", "esc close", []string{m.spinner() + " Loading pull request details from GitHub..."}, 76, 12)
	}
	if m.modalErr != "" {
		return m.boxModal("Pull Request Details", "esc close", []string{mantle.Foreground(lipgloss.Color(m.pal.Red)).Render("Error: " + m.modalErr)}, 76, 12)
	}
	if m.prDetail == nil {
		return ""
	}
	d := m.prDetail
	now := m.now()
	var lines []string
	lines = append(lines,
		mantle.Foreground(lipgloss.Color(m.pal.Text)).Bold(true).Render(d.Title),
		mantle.Foreground(lipgloss.Color(m.pal.Subtext0)).Render(fmt.Sprintf("%s#%d  ·  by %s  ·  %s -> %s  ·  +%d -%d (%d files)",
			d.Repo, d.Number, d.Author, d.HeadRef, d.BaseRef, d.Additions, d.Deletions, d.ChangedFiles)),
		mantle.Foreground(lipgloss.Color(m.prStateColor(d.PR))).Bold(true).Render("Status: "+d.StatusLabel())+
			mantle.Foreground(lipgloss.Color(m.pal.Overlay1)).Render(fmt.Sprintf("   opened %s · updated %s",
				formatRelativeTime(d.CreatedAt, now, true), formatRelativeTime(d.UpdatedAt, now, true))),
	)
	if len(d.Labels) > 0 {
		lines = append(lines, mantle.Foreground(lipgloss.Color(m.pal.Sky)).Render("Labels: "+strings.Join(d.Labels, ", ")))
	}
	if len(d.Reviewers) > 0 || len(d.Approvers) > 0 {
		lines = append(lines, mantle.Foreground(lipgloss.Color(m.pal.Subtext1)).Render(
			fmt.Sprintf("Reviewers: %s   Approvers: %s", cmp.Or(strings.Join(d.Reviewers, ", "), "none"), cmp.Or(strings.Join(d.Approvers, ", "), "none"))))
	}

	// Kritika section.
	if d.Kritika != nil {
		lines = append(lines, "")
		kcol := m.pal.Green
		if !d.KritikaCurrent() {
			kcol = m.pal.Overlay1
		} else if d.Kritika.Score <= 3 {
			kcol = m.pal.Red
		} else if d.Kritika.Score == 4 {
			kcol = m.pal.Blue
		}
		note := fmt.Sprintf("Kritika: %d/5", d.Kritika.Score)
		if !d.KritikaCurrent() {
			note += " (older commit)"
		}
		lines = append(lines, mantle.Foreground(lipgloss.Color(kcol)).Bold(true).Render(note))
		for _, f := range d.Findings {
			where := f.Path
			if f.Line > 0 {
				where += fmt.Sprintf(":%d", f.Line)
			}
			tag := ""
			if f.Outdated {
				tag = " [outdated]"
			}
			lines = append(lines, mantle.Foreground(lipgloss.Color(m.pal.Peach)).Render("  "+where+tag))
			for _, wl := range wrapText(f.Text, min(88, m.width-14)) {
				lines = append(lines, mantle.Foreground(lipgloss.Color(m.pal.Subtext1)).Render("    "+wl))
			}
		}
	}

	// Checks section (interactive cursor!).
	lines = append(lines, "", mantle.Foreground(lipgloss.Color(m.pal.Mauve)).Bold(true).Render(fmt.Sprintf("Checks (%d)", len(d.Checks))))
	if len(d.Checks) == 0 {
		lines = append(lines, mantle.Foreground(lipgloss.Color(m.pal.Overlay1)).Render("  No checks reported on head commit."))
	}
	selBG := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Surface1))
	for i, ch := range d.Checks {
		g, col := m.checkGlyph(ch)
		runTag := ""
		if ch.RunID != 0 {
			runTag = " [log]"
		}
		desc := ""
		if ch.Description != "" {
			desc = " — " + ch.Description
		}
		if i == m.modalCursor {
			lines = append(lines,
				selBG.Foreground(lipgloss.Color(col)).Bold(true).Render(m.glyph("▸ ", "> ")+g+" ")+
					selBG.Foreground(lipgloss.Color(m.pal.Text)).Bold(true).Render(ch.Name)+
					selBG.Foreground(lipgloss.Color(m.pal.Teal)).Render(runTag)+
					selBG.Foreground(lipgloss.Color(m.pal.Subtext0)).Render(desc))
		} else {
			lines = append(lines,
				mantle.Foreground(lipgloss.Color(col)).Render("  "+g+" ")+
					mantle.Foreground(lipgloss.Color(m.pal.Text)).Render(ch.Name)+
					mantle.Foreground(lipgloss.Color(m.pal.Overlay1)).Render(runTag+desc))
		}
	}

	// PR body preview.
	if strings.TrimSpace(d.Body) != "" {
		lines = append(lines, "", mantle.Foreground(lipgloss.Color(m.pal.Mauve)).Bold(true).Render("Description"))
		for _, wl := range wrapText(strings.TrimSpace(d.Body), min(88, m.width-12)) {
			lines = append(lines, mantle.Foreground(lipgloss.Color(m.pal.Subtext1)).Render(wl))
		}
	}

	return m.boxModal(
		fmt.Sprintf("PR %s#%d", d.Repo, d.Number),
		"j/k check · l job log · C comments · m merge · M auto-merge · o open · esc close",
		lines, 98, m.height-4,
	)
}

func (m *Model) checkGlyph(ch pulls.Check) (string, string) {
	if ch.Status != "completed" {
		if ch.Status == "in_progress" {
			return m.glyph("»", ">"), m.pal.Yellow
		}
		return m.glyph("◷", "."), m.pal.Sapphire
	}
	switch ch.Conclusion {
	case "success":
		return m.glyph("✓", "v"), m.pal.Green
	case "failure", "timed_out", "action_required":
		return m.glyph("✕", "x"), m.pal.Red
	case "neutral", "skipped":
		return m.glyph("·", "-"), m.pal.Overlay1
	default:
		return m.glyph("•", "*"), m.pal.Subtext0
	}
}

func (m *Model) renderDiscussionsModal() string {
	mantle := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Mantle))
	if m.modalLoading {
		return m.boxModal("Comments & Review Threads", "esc close", []string{m.spinner() + " Loading discussions from GitHub..."}, 84, 12)
	}
	if m.modalErr != "" {
		return m.boxModal("Comments & Review Threads", "esc close", []string{mantle.Foreground(lipgloss.Color(m.pal.Red)).Render("Error: " + m.modalErr)}, 84, 12)
	}
	if m.prDetail == nil {
		return ""
	}
	d := m.prDetail
	now := m.now()
	wrapW := min(88, m.width-14)
	var lines []string

	lines = append(lines, mantle.Foreground(lipgloss.Color(m.pal.Mauve)).Bold(true).Render(fmt.Sprintf("Review Threads (%d)", len(d.Threads))))
	if len(d.Threads) == 0 {
		lines = append(lines, mantle.Foreground(lipgloss.Color(m.pal.Overlay1)).Render("  No inline review threads."))
	}
	for _, th := range d.Threads {
		loc := th.Path
		if th.Line > 0 {
			loc += fmt.Sprintf(":%d", th.Line)
		}
		status := "open"
		col := m.pal.Peach
		if th.IsResolved {
			status = "resolved"
			col = m.pal.Green
		} else if th.IsOutdated {
			status = "outdated"
			col = m.pal.Overlay1
		}
		lines = append(lines, "", mantle.Foreground(lipgloss.Color(col)).Bold(true).Render(fmt.Sprintf("%s [%s]", loc, status)))
		for _, cm := range th.Comments {
			lines = append(lines, mantle.Foreground(lipgloss.Color(m.pal.Blue)).Render(
				fmt.Sprintf("  @%s · %s", cm.Author, formatRelativeTime(cm.CreatedAt, now, true))))
			for _, wl := range wrapText(strings.TrimSpace(cm.Body), wrapW) {
				lines = append(lines, mantle.Foreground(lipgloss.Color(m.pal.Text)).Render("    "+wl))
			}
		}
	}

	lines = append(lines, "", mantle.Foreground(lipgloss.Color(m.pal.Mauve)).Bold(true).Render(fmt.Sprintf("Conversation Comments (%d)", len(d.Comments))))
	if len(d.Comments) == 0 {
		lines = append(lines, mantle.Foreground(lipgloss.Color(m.pal.Overlay1)).Render("  No conversation comments."))
	}
	for _, cm := range d.Comments {
		lines = append(lines, "", mantle.Foreground(lipgloss.Color(m.pal.Blue)).Render(
			fmt.Sprintf("@%s · %s", cm.Author, formatRelativeTime(cm.CreatedAt, now, true))))
		for _, wl := range wrapText(strings.TrimSpace(cm.Body), wrapW) {
			lines = append(lines, mantle.Foreground(lipgloss.Color(m.pal.Subtext1)).Render("  "+wl))
		}
	}

	return m.boxModal(
		fmt.Sprintf("Discussions · %s#%d", d.Repo, d.Number),
		"j/k scroll · d details · o open on GitHub · esc close",
		lines, 98, m.height-4,
	)
}

func (m *Model) renderRunDetailModal() string {
	mantle := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Mantle))
	if m.modalLoading {
		return m.boxModal("Workflow Run Details", "esc close", []string{m.spinner() + " Loading jobs, steps, and annotations..."}, 84, 12)
	}
	if m.modalErr != "" {
		return m.boxModal("Workflow Run Details", "esc close", []string{mantle.Foreground(lipgloss.Color(m.pal.Red)).Render("Error: " + m.modalErr)}, 84, 12)
	}
	if m.runDetail == nil {
		return ""
	}
	d := m.runDetail
	g, col := m.runGlyph(d.Status, d.Conclusion, d.Stuck)
	var lines []string
	lines = append(lines,
		mantle.Foreground(lipgloss.Color(col)).Bold(true).Render(g+" "+d.WorkflowName)+
			mantle.Foreground(lipgloss.Color(m.pal.Overlay1)).Render(fmt.Sprintf(" #%d (attempt %d)", d.RunNumber, d.RunAttempt)),
		mantle.Foreground(lipgloss.Color(m.pal.Subtext0)).Render(fmt.Sprintf("%s  ·  branch %s  ·  event %s  ·  by %s  ·  %s",
			d.Repo, d.HeadBranch, d.Event, d.Actor, formatDurationSecs(d.DurationSecs))),
		mantle.Foreground(lipgloss.Color(m.pal.Text)).Render(d.Title),
		"",
		mantle.Foreground(lipgloss.Color(m.pal.Mauve)).Bold(true).Render(fmt.Sprintf("Jobs (%d)", len(d.Jobs))),
	)

	selBG := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Surface1))
	for i, j := range d.Jobs {
		jg, jcol := m.runGlyph(j.Status, j.Conclusion, false)
		dur := ""
		if !j.StartedAt.IsZero() && !j.CompletedAt.IsZero() {
			dur = " (" + formatDurationSecs(int(j.CompletedAt.Sub(j.StartedAt).Seconds())) + ")"
		}
		if i == m.modalCursor {
			lines = append(lines,
				selBG.Foreground(lipgloss.Color(jcol)).Bold(true).Render(m.glyph("▸ ", "> ")+jg+" ")+
					selBG.Foreground(lipgloss.Color(m.pal.Text)).Bold(true).Render(j.Name+dur))
			// Expand steps & annotations for the selected job.
			for _, st := range j.Steps {
				sg, scol := m.runGlyph(st.Status, st.Conclusion, false)
				sdur := ""
				if !st.StartedAt.IsZero() && !st.CompletedAt.IsZero() {
					sdur = " " + formatDurationSecs(int(st.CompletedAt.Sub(st.StartedAt).Seconds()))
				}
				lines = append(lines,
					mantle.Foreground(lipgloss.Color(scol)).Render("    "+sg+" ")+
						mantle.Foreground(lipgloss.Color(m.pal.Subtext1)).Render(st.Name)+
						mantle.Foreground(lipgloss.Color(m.pal.Overlay0)).Render(sdur))
			}
			for _, ann := range j.Annotations {
				acol := m.pal.Yellow
				if ann.Level == "failure" {
					acol = m.pal.Red
				}
				loc := ann.Path
				if ann.Line > 0 {
					loc += fmt.Sprintf(":%d", ann.Line)
				}
				lines = append(lines, mantle.Foreground(lipgloss.Color(acol)).Render(fmt.Sprintf("    [%s] %s %s", ann.Level, loc, ann.Message)))
			}
		} else {
			lines = append(lines,
				mantle.Foreground(lipgloss.Color(jcol)).Render("  "+jg+" ")+
					mantle.Foreground(lipgloss.Color(m.pal.Text)).Render(j.Name)+
					mantle.Foreground(lipgloss.Color(m.pal.Overlay1)).Render(dur))
		}
	}

	return m.boxModal(
		fmt.Sprintf("Run %s · #%d", d.Repo, d.RunNumber),
		"j/k job · enter/l view job log · e re-run job · o open on GitHub · esc close",
		lines, 98, m.height-4,
	)
}

func (m *Model) renderJobLogModal() string {
	mantle := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Mantle))
	if m.modalLoading {
		return m.boxModal("Job Log · "+m.jobLogTitle, "esc close", []string{m.spinner() + " Downloading job log from GitHub..."}, 98, 12)
	}
	if m.modalErr != "" {
		return m.boxModal("Job Log · "+m.jobLogTitle, "o open on GitHub · esc close", []string{mantle.Foreground(lipgloss.Color(m.pal.Red)).Render(m.modalErr)}, 98, 12)
	}
	lines := make([]string, 0, len(m.jobLogView.Lines))
	for i, l := range m.jobLogView.Lines {
		num := mantle.Foreground(lipgloss.Color(m.pal.Surface2)).Render(fmt.Sprintf("%4d ", i+1))
		var st lipgloss.Style
		prefix := ""
		switch l.Kind {
		case "error":
			st = mantle.Foreground(lipgloss.Color(m.pal.Red)).Bold(true)
			prefix = "ERR "
		case "warning":
			st = mantle.Foreground(lipgloss.Color(m.pal.Yellow))
			prefix = "WRN "
		case "group":
			st = mantle.Foreground(lipgloss.Color(m.pal.Blue)).Bold(true)
			prefix = "== "
		case "command":
			st = mantle.Foreground(lipgloss.Color(m.pal.Teal))
		case "notice":
			st = mantle.Foreground(lipgloss.Color(m.pal.Lavender))
		default:
			st = mantle.Foreground(lipgloss.Color(m.pal.Subtext1))
		}
		lines = append(lines, num+st.Render(prefix+l.Text))
	}
	errSummary := "no errors marked"
	if len(m.jobLogErrLines) > 0 {
		errSummary = fmt.Sprintf("error %d/%d (n/N jump)", m.jobLogErrIdx+1, len(m.jobLogErrLines))
	}
	footer := fmt.Sprintf("%d/%d lines · %s · j/k scroll · g/G top/end · o open · esc close",
		len(m.jobLogView.Lines), m.jobLogView.Total, errSummary)
	return m.boxModal("Job Log · "+m.jobLogTitle, footer, lines, m.width-4, m.height-4)
}

func (m *Model) renderActivityModal() string {
	mantle := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Mantle))
	sel := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Surface1))
	entries := m.activity.Entries
	if len(entries) == 0 {
		return m.boxModal("Activity Feed", "esc close", []string{mantle.Foreground(lipgloss.Color(m.pal.Overlay1)).Render("No activity recorded yet. Changes appear here after refreshes.")}, 84, 12)
	}
	now := m.now()
	lines := make([]string, 0, len(entries))
	for i, ev := range entries {
		when := fitCell(formatRelativeTime(ev.At, now, true), 5, true)
		txt := fmt.Sprintf("%s  [%s]  %s  %s — %s", when, ev.FilterName, ev.ItemKey, ev.Detail, ev.Title)
		if i == m.modalCursor {
			lines = append(lines, sel.Foreground(lipgloss.Color(m.pal.Blue)).Bold(true).Render(m.glyph("▸ ", "> ")+txt))
		} else {
			lines = append(lines, mantle.Foreground(lipgloss.Color(m.pal.Text)).Render("  "+txt))
		}
	}
	return m.boxModal("Recent Activity", "enter jump to item · o open on GitHub · esc close", lines, 98, m.height-4)
}

func (m *Model) renderLogsModal() string {
	mantle := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Mantle))
	entries := m.log.Entries()
	if len(entries) == 0 {
		return m.boxModal("Internal Log", "esc close", []string{mantle.Foreground(lipgloss.Color(m.pal.Overlay1)).Render("No log entries yet.")}, 90, 12)
	}
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		col := m.pal.Subtext0
		switch e.Level {
		case 2: // warn
			col = m.pal.Yellow
		case 3: // error
			col = m.pal.Red
		}
		lines = append(lines, mantle.Foreground(lipgloss.Color(col)).Render(
			fmt.Sprintf("%s [%s] %s", e.At.Format("15:04:05"), e.Level.String(), e.Message)))
	}
	return m.boxModal("Internal Log", "j/k scroll · g/G top/end · esc close", lines, 98, m.height-4)
}

func (m *Model) renderMergeConfirmModal() string {
	mantle := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Mantle))
	title := fmt.Sprintf("Confirm Merge (%d PR)", len(m.mergeTargets))
	if m.mergeAuto {
		title = fmt.Sprintf("Confirm Auto-Merge (%d PR)", len(m.mergeTargets))
	}
	var lines []string
	if m.opts.Demo {
		lines = append(lines, mantle.Foreground(lipgloss.Color(m.pal.Peach)).Render("Demo mode: actions are simulated locally (nothing is sent to GitHub)."), "")
	}
	lines = append(lines, mantle.Foreground(lipgloss.Color(m.pal.Subtext0)).Render("Pull requests (same-repo PRs merge sequentially; head SHA verified):"))
	for _, pr := range m.mergeTargets {
		sha := pr.HeadSHA
		if len(sha) > 7 {
			sha = sha[:7]
		}
		lines = append(lines,
			mantle.Foreground(lipgloss.Color(m.pal.Blue)).Render("  "+pr.Key())+
				mantle.Foreground(lipgloss.Color(m.pal.Overlay1)).Render(" @"+sha+" ")+
				mantle.Foreground(lipgloss.Color(m.pal.Text)).Render(truncatePlain(pr.Title, 48)))
	}
	lines = append(lines, "")

	var pills []string
	for i, method := range m.mergeMethods {
		lbl := fmt.Sprintf(" %d:%s ", i+1, method)
		if i == m.mergeMethodIdx {
			pills = append(pills, lipgloss.NewStyle().
				Background(lipgloss.Color(m.pal.Blue)).
				Foreground(lipgloss.Color(m.pal.Crust)).Bold(true).Render(lbl))
		} else {
			pills = append(pills, lipgloss.NewStyle().
				Background(lipgloss.Color(m.pal.Surface0)).
				Foreground(lipgloss.Color(m.pal.Subtext0)).Render(lbl))
		}
	}
	lines = append(lines, mantle.Foreground(lipgloss.Color(m.pal.Subtext0)).Render("Method: ")+strings.Join(pills, mantle.Render(" ")))
	return m.boxModal(title, "←/→ or 1..4 method · enter/y confirm · esc/n cancel", lines, 84, min(m.height-4, len(lines)+8))
}

func (m *Model) renderMergeResultsModal() string {
	mantle := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Mantle))
	okN := 0
	for _, r := range m.mergeResults {
		if r.OK {
			okN++
		}
	}
	verb := "Merge"
	if m.mergeResultAuto {
		verb = "Auto-Merge"
	}
	lines := make([]string, 0, len(m.mergeResults))
	for _, r := range m.mergeResults {
		g, col := m.glyph("✕", "x"), m.pal.Red
		if r.OK {
			g, col = m.glyph("✓", "v"), m.pal.Green
		}
		msg := r.Message
		if msg != "" {
			msg = " — " + msg
		}
		lines = append(lines,
			mantle.Foreground(lipgloss.Color(col)).Bold(true).Render(g+" ")+
				mantle.Foreground(lipgloss.Color(m.pal.Text)).Render(r.Label())+
				mantle.Foreground(lipgloss.Color(m.pal.Subtext0)).Render(msg))
	}
	return m.boxModal(fmt.Sprintf("%s Results (%d/%d succeeded)", verb, okN, len(m.mergeResults)), "esc close", lines, 88, min(m.height-4, len(lines)+8))
}

func (m *Model) renderRunConfirmModal() string {
	mantle := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Mantle))
	lines := []string{
		mantle.Foreground(lipgloss.Color(m.pal.Text)).Bold(true).Render(m.runActionLabel + "?"),
	}
	if m.opts.Demo {
		lines = append(lines, "", mantle.Foreground(lipgloss.Color(m.pal.Peach)).Render("Demo mode: simulated locally."))
	}
	return m.boxModal("Confirm Workflow Action", "enter/y confirm · esc/n cancel", lines, 72, 10)
}

func wrapText(s string, width int) []string {
	if width <= 10 {
		width = 40
	}
	var out []string
	for _, para := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		cur := words[0]
		for _, w := range words[1:] {
			if len(cur)+1+len(w) > width {
				out = append(out, cur)
				cur = w
			} else {
				cur += " " + w
			}
		}
		out = append(out, cur)
	}
	return out
}
