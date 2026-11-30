package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/mattn/go-runewidth"

	"github.com/nklmilojevic/runwall/internal/cli/config"
	"github.com/nklmilojevic/runwall/internal/cli/ghclient"
)

var (
	unicodeSpinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧"}
	asciiSpinner   = []string{"|", "/", "-", "\\", "|", "/", "-", "\\"}
)

func (m *Model) glyph(uni, asc string) string {
	if m.cfg.UI.ASCII {
		return asc
	}
	return uni
}

func (m *Model) spinner() string {
	if m.cfg.UI.ASCII {
		return asciiSpinner[m.spinnerFrame%len(asciiSpinner)]
	}
	return unicodeSpinner[m.spinnerFrame%len(unicodeSpinner)]
}

func (m *Model) renderMain() string {
	var lines []string
	lines = append(lines, m.renderTabBar())
	lines = append(lines, m.renderSubHeader())
	lines = append(lines, m.renderDivider())
	lines = append(lines, m.renderTable()...)
	lines = append(lines, m.renderDivider())
	lines = append(lines, m.renderStatusBar())

	bg := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Base)).Foreground(lipgloss.Color(m.pal.Text))
	for i := range lines {
		// Guarantee every row is strictly single-line and fits within terminal width so the
		// bottom status bar can never be pushed off-screen.
		if nl := strings.IndexByte(lines[i], '\n'); nl >= 0 {
			lines[i] = lines[i][:nl]
		}
		if lipgloss.Width(lines[i]) > m.width {
			lines[i] = truncateStyled(lines[i], m.width)
		}
		w := lipgloss.Width(lines[i])
		if w < m.width {
			lines[i] += bg.Render(strings.Repeat(" ", m.width-w))
		}
	}
	return strings.Join(lines, "\n")
}

func (m *Model) renderTabBar() string {
	base := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Base))
	sep := base.Foreground(lipgloss.Color(m.pal.Surface2)).Render(" " + m.glyph("│", "|") + " ")

	var parts []string
	for i, t := range m.tabs {
		count := 0
		if t.Filter.Kind == config.FilterKindRuns {
			count = len(visibleRuns(t.Runs, "", t.SortCol, t.SortOrder))
		} else {
			count = len(visiblePRs(t.PRs, t.ShowDrafts, t.ReadyOnly, t.KritikaOnly, m.cfg.Sort.DraftsLast, "", t.SortCol, t.SortOrder))
		}
		prefix := ""
		if i < 9 {
			prefix = strconv.Itoa(i+1) + ":"
		}
		countStr := strconv.Itoa(count)
		if t.Loading {
			countStr = m.spinner()
		}
		if i == m.activeTab {
			pill := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Surface0))
			tab := pill.Foreground(lipgloss.Color(m.pal.Blue)).Bold(true).Render(" "+prefix+t.Filter.Name+" ") +
				pill.Foreground(lipgloss.Color(m.pal.Subtext0)).Render(countStr+" ")
			parts = append(parts, tab)
		} else {
			tab := base.Foreground(lipgloss.Color(m.pal.Subtext0)).Render(" "+prefix+t.Filter.Name+" ") +
				base.Foreground(lipgloss.Color(m.pal.Overlay0)).Render(countStr+" ")
			parts = append(parts, tab)
		}
	}
	left := base.Render(" ") + strings.Join(parts, sep)

	var rightParts []string
	if m.opts.Demo {
		rightParts = append(rightParts, lipgloss.NewStyle().
			Background(lipgloss.Color(m.pal.Surface0)).
			Foreground(lipgloss.Color(m.pal.Peach)).Bold(true).Render(" DEMO "))
	}
	if m.viewer.Login != "" {
		rightParts = append(rightParts, base.Foreground(lipgloss.Color(m.pal.Overlay1)).Render("@"+m.viewer.Login))
	}
	if m.rate.Limit > 0 {
		rateColor := m.pal.Overlay1
		if float64(m.rate.Remaining)/float64(m.rate.Limit) < 0.15 {
			rateColor = m.pal.Red
		} else if float64(m.rate.Remaining)/float64(m.rate.Limit) < 0.35 {
			rateColor = m.pal.Yellow
		}
		rightParts = append(rightParts, base.Foreground(lipgloss.Color(rateColor)).Render(
			fmt.Sprintf("API %d/%d", m.rate.Remaining, m.rate.Limit),
		))
	}
	right := strings.Join(rightParts, base.Render("  ")) + base.Render(" ")

	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return truncateStyled(left, m.width)
	}
	return left + base.Render(strings.Repeat(" ", gap)) + right
}

func (m *Model) renderSubHeader() string {
	base := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Base))
	t := m.curTab()
	if t == nil {
		return ""
	}
	count := m.currentRowCount()
	title := base.Foreground(lipgloss.Color(m.pal.Blue)).Bold(true).Render(" "+t.Filter.Name) +
		base.Foreground(lipgloss.Color(m.pal.Overlay1)).Render(fmt.Sprintf("(%d)", count))

	var badges []string
	if t.Filter.Kind == config.FilterKindRuns {
		badges = append(badges, base.Foreground(lipgloss.Color(m.pal.Teal)).Render("actions"))
	}
	if len(t.Selected) > 0 {
		badges = append(badges, lipgloss.NewStyle().
			Background(lipgloss.Color(m.pal.Surface0)).
			Foreground(lipgloss.Color(m.pal.Green)).Bold(true).
			Render(fmt.Sprintf(" %d selected · [m] merge  [M] auto-merge ", len(t.Selected))))
	}
	if t.ReadyOnly {
		badges = append(badges, lipgloss.NewStyle().
			Background(lipgloss.Color(m.pal.Surface0)).
			Foreground(lipgloss.Color(m.pal.Green)).
			Render(" ready only (P) "))
	}
	if t.KritikaOnly {
		badges = append(badges, lipgloss.NewStyle().
			Background(lipgloss.Color(m.pal.Surface0)).
			Foreground(lipgloss.Color(m.pal.Blue)).
			Render(" kritika 5/5 (K) "))
	}
	if m.searchQuery != "" && !m.searchMode {
		badges = append(badges, lipgloss.NewStyle().
			Background(lipgloss.Color(m.pal.Surface0)).
			Foreground(lipgloss.Color(m.pal.Yellow)).
			Render(" /"+m.searchQuery+" (esc to clear) "))
	}
	if t.Cached {
		badges = append(badges, base.Foreground(lipgloss.Color(m.pal.Yellow)).Render("cached"))
	}
	if t.Loading && !t.Cached {
		badges = append(badges, base.Foreground(lipgloss.Color(m.pal.Sapphire)).Render(m.spinner()+" refreshing"))
	}
	if m.busyAction != "" {
		badges = append(badges, base.Foreground(lipgloss.Color(m.pal.Peach)).Render(m.spinner()+" "+m.busyAction))
	}
	if t.LastErr != "" {
		msg := strings.Join(strings.Fields(t.LastErr), " ")
		badges = append(badges, base.Foreground(lipgloss.Color(m.pal.Red)).Render("error: "+truncatePlain(msg, max(20, m.width/2))))
	} else if t.Warning != "" {
		msg := strings.Join(strings.Fields(t.Warning), " ")
		badges = append(badges, base.Foreground(lipgloss.Color(m.pal.Yellow)).Render("partial: "+truncatePlain(msg, max(20, m.width/3))))
	}

	if len(badges) == 0 {
		return title
	}
	return title + base.Render("  ") + strings.Join(badges, base.Render("  "))
}

func (m *Model) renderDivider() string {
	return lipgloss.NewStyle().
		Background(lipgloss.Color(m.pal.Base)).
		Foreground(lipgloss.Color(m.pal.Surface1)).
		Render(strings.Repeat(m.glyph("─", "-"), m.width))
}

type colLayout struct {
	name  string
	label string
	width int
	right bool
	flex  bool
}

func (m *Model) renderTable() []string {
	t := m.curTab()
	bodyH := m.tableBodyHeight()
	base := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Base))
	if t == nil {
		return make([]string, bodyH+1)
	}
	if t.Filter.Kind == config.FilterKindRuns {
		return m.renderRunsTable(t, bodyH, base)
	}
	return m.renderPRsTable(t, bodyH, base)
}

func (m *Model) activeColumns(t *tabState, showMergedBy bool) []colLayout {
	specs := m.cfg.EffectiveColumns(t.Filter)
	cols := make([]colLayout, 0, len(specs))
	for _, sp := range specs {
		if sp.Wide && !m.wide {
			continue
		}
		if sp.Name == "merged_by" && !showMergedBy {
			continue
		}
		cols = append(cols, columnMeta(t.Filter.Kind, sp.Name))
	}
	return sizeColumns(cols, m.width)
}

func columnMeta(kind config.FilterKind, name string) colLayout {
	if kind == config.FilterKindRuns {
		switch name {
		case "status":
			return colLayout{name: name, label: "ST", width: 2}
		case "repo":
			return colLayout{name: name, label: "REPO", width: 18}
		case "workflow":
			return colLayout{name: name, label: "WORKFLOW", width: 16}
		case "id":
			return colLayout{name: name, label: "#", width: 6, right: true}
		case "branch":
			return colLayout{name: name, label: "BRANCH", width: 18}
		case "title":
			return colLayout{name: name, label: "TITLE", width: 24, flex: true}
		case "actor":
			return colLayout{name: name, label: "ACTOR", width: 12}
		case "event":
			return colLayout{name: name, label: "EVENT", width: 12}
		case "duration":
			return colLayout{name: name, label: "DUR", width: 6, right: true}
		case "age":
			return colLayout{name: name, label: "AGE", width: 5, right: true}
		default: // updated
			return colLayout{name: name, label: "UPDATED", width: 9, right: true}
		}
	}

	switch name {
	case "approved":
		return colLayout{name: name, label: " ", width: 2}
	case "author":
		return colLayout{name: name, label: "AUTHOR", width: 11}
	case "repo":
		return colLayout{name: name, label: "REPO", width: 16}
	case "id":
		return colLayout{name: name, label: "ID", width: 6, right: true}
	case "title":
		return colLayout{name: name, label: "TITLE", width: 24, flex: true}
	case "ci":
		return colLayout{name: name, label: "CI", width: 2}
	case "kritika":
		return colLayout{name: name, label: "KRIT", width: 5}
	case "state":
		return colLayout{name: name, label: "STATE", width: 9}
	case "status":
		return colLayout{name: name, label: "STATUS", width: 7}
	case "assigned":
		return colLayout{name: name, label: "ASG", width: 9}
	case "approver":
		return colLayout{name: name, label: "APR", width: 10}
	case "reviewer":
		return colLayout{name: name, label: "REV", width: 10}
	case "merged_by":
		return colLayout{name: name, label: "MERGED BY", width: 10}
	case "age":
		return colLayout{name: name, label: "AGE", width: 5, right: true}
	case "updated":
		return colLayout{name: name, label: "UPDATED", width: 9, right: true}
	case "diff":
		return colLayout{name: name, label: "DIFF", width: 11, right: true}
	case "branch":
		return colLayout{name: name, label: "BRANCH", width: 18}
	default:
		return colLayout{name: name, label: strings.ToUpper(name), width: 10}
	}
}

func sizeColumns(cols []colLayout, totalW int) []colLayout {
	// Gutter takes 3 cells ("│ " or "  " + selection glyph when needed).
	avail := totalW - 4
	gap := 2
	fixed := 0
	flexIdx := -1
	for i, c := range cols {
		if c.flex {
			flexIdx = i
			continue
		}
		fixed += c.width
	}
	if len(cols) > 1 {
		fixed += gap * (len(cols) - 1)
	}
	if flexIdx >= 0 {
		rem := avail - fixed
		if rem < 14 {
			rem = 14
		}
		cols[flexIdx].width = rem
	}
	return cols
}

func (m *Model) renderHeaderRow(cols []colLayout, sortCol, sortOrder string, base lipgloss.Style) string {
	var b strings.Builder
	b.WriteString(base.Render("   "))
	arrow := m.glyph("▼", "v")
	if sortOrder == "asc" {
		arrow = m.glyph("▲", "^")
	}
	for i, c := range cols {
		if i > 0 {
			b.WriteString(base.Render("  "))
		}
		label := c.label
		isSorted := c.name == sortCol
		if isSorted && label != " " {
			label += arrow
		}
		cell := fitCell(label, c.width, c.right)
		st := base.Foreground(lipgloss.Color(m.pal.Overlay1))
		if isSorted {
			st = base.Foreground(lipgloss.Color(m.pal.Text)).Bold(true)
		}
		b.WriteString(st.Render(cell))
	}
	return b.String()
}

func (m *Model) renderPRsTable(t *tabState, bodyH int, base lipgloss.Style) []string {
	prs := m.currentPRs()
	showMergedBy := false
	hasOpen := false
	for _, pr := range prs {
		if pr.IsOpen() {
			hasOpen = true
		}
		if pr.MergedBy != "" && !strings.EqualFold(pr.MergedBy, pr.Author) {
			showMergedBy = true
		}
	}
	cols := m.activeColumns(t, showMergedBy)
	rows := make([]string, 0, bodyH+1)
	rows = append(rows, m.renderHeaderRow(cols, t.SortCol, t.SortOrder, base))

	if len(prs) == 0 {
		msg := "No pull requests match this tab."
		if t.Loading {
			msg = m.spinner() + " Loading pull requests from GitHub..."
		} else if t.LastErr != "" {
			msg = "Failed to fetch pull requests. Press r to retry or Shift-L for logs."
		} else if m.searchQuery != "" {
			msg = fmt.Sprintf("No pull requests match %q. Press Esc to clear search.", m.searchQuery)
		}
		rows = append(rows, base.Foreground(lipgloss.Color(m.pal.Overlay1)).Render("   "+msg))
		for len(rows) < bodyH+1 {
			rows = append(rows, "")
		}
		return rows
	}

	now := m.now()
	end := min(len(prs), t.Scroll+bodyH)
	for i := t.Scroll; i < end; i++ {
		pr := prs[i]
		isCur := i == t.Cursor
		isSel := t.Selected[pr.Key()]
		rows = append(rows, m.renderPRRow(pr, cols, isCur, isSel, t.NewKeys[pr.Key()], hasOpen, now))
	}
	for len(rows) < bodyH+1 {
		rows = append(rows, "")
	}
	return rows
}

func (m *Model) renderPRRow(pr ghclient.PR, cols []colLayout, isCur, isSel, isNew, hasOpen bool, now time.Time) string {
	bgColor := m.pal.Base
	if isCur {
		bgColor = m.pal.Surface0
	}
	rowBG := lipgloss.NewStyle().Background(lipgloss.Color(bgColor))

	dim := (!pr.IsOpen() && hasOpen) || m.shouldDimDraft(pr)

	// Left gutter: active cursor bar + selection indicator.
	var gutter strings.Builder
	if isCur {
		gutter.WriteString(rowBG.Foreground(lipgloss.Color(m.pal.Blue)).Bold(true).Render(m.glyph("│", ">")))
	} else {
		gutter.WriteString(rowBG.Render(" "))
	}
	if isSel {
		gutter.WriteString(rowBG.Foreground(lipgloss.Color(m.pal.Green)).Bold(true).Render(m.glyph("◉", "*")))
	} else {
		gutter.WriteString(rowBG.Render(" "))
	}
	gutter.WriteString(rowBG.Render(" "))

	var b strings.Builder
	b.WriteString(gutter.String())
	for i, c := range cols {
		if i > 0 {
			b.WriteString(rowBG.Render("  "))
		}
		b.WriteString(m.renderPRCell(pr, c, rowBG, dim, isNew, now))
	}
	line := b.String()
	if w := lipgloss.Width(line); w < m.width {
		line += rowBG.Render(strings.Repeat(" ", m.width-w))
	}
	return line
}

func (m *Model) shouldDimDraft(pr ghclient.PR) bool {
	if !pr.Draft || !pr.IsOpen() {
		return false
	}
	switch m.cfg.UI.DimDrafts {
	case "all":
		return true
	case "mine":
		return strings.EqualFold(pr.Author, m.viewer.Login)
	case "theirs":
		return !strings.EqualFold(pr.Author, m.viewer.Login)
	default:
		return false
	}
}

func (m *Model) renderPRCell(pr ghclient.PR, c colLayout, rowBG lipgloss.Style, dim, isNew bool, now time.Time) string {
	textColor := m.pal.Text
	subColor := m.pal.Subtext0
	if dim {
		textColor = m.pal.Overlay0
		subColor = m.pal.Overlay0
	}
	switch c.name {
	case "approved":
		switch {
		case pr.ReviewDecision == "APPROVED" || len(pr.Approvers) > 0:
			return rowBG.Foreground(lipgloss.Color(m.pal.Green)).Bold(true).Render(fitCell(m.glyph("✓", "v"), c.width, false))
		case pr.ReviewDecision == "CHANGES_REQUESTED":
			return rowBG.Foreground(lipgloss.Color(m.pal.Red)).Bold(true).Render(fitCell("!", c.width, false))
		default:
			return rowBG.Render(strings.Repeat(" ", c.width))
		}
	case "author":
		col := subColor
		if pr.AuthorBot && !dim {
			col = m.pal.Overlay1
		}
		return rowBG.Foreground(lipgloss.Color(col)).Render(fitCell(pr.Author, c.width, false))
	case "repo":
		repo := pr.RepoName
		if m.wide {
			repo = pr.Repo
		}
		return rowBG.Foreground(lipgloss.Color(subColor)).Render(fitCell(repo, c.width, false))
	case "id":
		return rowBG.Foreground(lipgloss.Color(m.pal.Overlay1)).Render(fitCell("#"+strconv.Itoa(pr.Number), c.width, true))
	case "title":
		var prefix string
		var titlePrefixPlain int
		switch {
		case pr.State == "MERGED":
			g := m.glyph("✓ ", "M ")
			prefix += rowBG.Foreground(lipgloss.Color(m.pal.Mauve)).Render(g)
			titlePrefixPlain += runewidth.StringWidth(g)
		case pr.State == "CLOSED":
			g := m.glyph("✗ ", "C ")
			prefix += rowBG.Foreground(lipgloss.Color(m.pal.Red)).Render(g)
			titlePrefixPlain += runewidth.StringWidth(g)
		case pr.Draft:
			g := m.glyph("✎ ", "D ")
			prefix += rowBG.Foreground(lipgloss.Color(m.pal.Overlay1)).Render(g)
			titlePrefixPlain += runewidth.StringWidth(g)
		}
		if pr.UnresolvedThreads > 0 {
			g := m.glyph("💬 ", fmt.Sprintf("[%d] ", pr.UnresolvedThreads))
			prefix += rowBG.Foreground(lipgloss.Color(m.pal.Yellow)).Render(g)
			titlePrefixPlain += runewidth.StringWidth(g)
		}
		remW := max(4, c.width-titlePrefixPlain)
		titleText := fitCell(pr.Title, remW, false)
		st := rowBG.Foreground(lipgloss.Color(textColor))
		if isNew && !dim {
			st = rowBG.Foreground(lipgloss.Color(m.pal.Peach))
		}
		if pr.State == "CLOSED" {
			st = st.Strikethrough(true)
		}
		return prefix + st.Render(titleText)
	case "ci":
		g, col := m.ciGlyph(pr.ChecksState)
		return rowBG.Foreground(lipgloss.Color(col)).Render(fitCell(g, c.width, false))
	case "kritika":
		if pr.Kritika == nil {
			return rowBG.Foreground(lipgloss.Color(m.pal.Surface2)).Render(fitCell("—", c.width, false))
		}
		txt := fmt.Sprintf("%d/5", pr.Kritika.Score)
		col := m.pal.Red
		switch {
		case !pr.KritikaCurrent():
			txt += "*"
			col = m.pal.Overlay0
		case pr.Kritika.Score == 5:
			col = m.pal.Green
		case pr.Kritika.Score == 4:
			col = m.pal.Blue
		}
		return rowBG.Foreground(lipgloss.Color(col)).Render(fitCell(txt, c.width, false))
	case "state":
		lbl := pr.StatusLabel()
		if pr.AutoMerge && pr.IsOpen() {
			lbl = "Auto"
		}
		col := m.prStateColor(pr)
		return rowBG.Foreground(lipgloss.Color(col)).Render(fitCell(lbl, c.width, false))
	case "status":
		st := strings.ToLower(pr.State)
		if pr.Draft && pr.IsOpen() {
			st = "draft"
		}
		return rowBG.Foreground(lipgloss.Color(subColor)).Render(fitCell(st, c.width, false))
	case "assigned":
		val := formatUserList(pr.Assignees, m.cfg.UI.AssignedDisplay)
		return rowBG.Foreground(lipgloss.Color(subColor)).Render(fitCell(val, c.width, false))
	case "approver":
		val := formatUserList(pr.Approvers, m.cfg.UI.ApproverDisplay)
		return rowBG.Foreground(lipgloss.Color(m.pal.Green)).Render(fitCell(val, c.width, false))
	case "reviewer":
		val := formatUserList(pr.Reviewers, m.cfg.UI.ReviewerDisplay)
		return rowBG.Foreground(lipgloss.Color(subColor)).Render(fitCell(val, c.width, false))
	case "merged_by":
		val := ""
		if pr.MergedBy != "" && !strings.EqualFold(pr.MergedBy, pr.Author) {
			val = formatUserList([]string{pr.MergedBy}, m.cfg.UI.MergedByDisplay)
		}
		return rowBG.Foreground(lipgloss.Color(m.pal.Mauve)).Render(fitCell(val, c.width, false))
	case "age":
		return rowBG.Foreground(lipgloss.Color(subColor)).Render(fitCell(formatRelativeTime(pr.CreatedAt, now, m.cfg.UI.RelativeTimes), c.width, true))
	case "updated":
		return rowBG.Foreground(lipgloss.Color(subColor)).Render(fitCell(formatRelativeTime(pr.UpdatedAt, now, m.cfg.UI.RelativeTimes), c.width, true))
	case "diff":
		add := fmt.Sprintf("+%d", pr.Additions)
		del := fmt.Sprintf("-%d", pr.Deletions)
		plain := add + " " + del
		if len(plain) > c.width {
			return rowBG.Foreground(lipgloss.Color(subColor)).Render(fitCell(plain, c.width, true))
		}
		pad := strings.Repeat(" ", c.width-len(plain))
		return rowBG.Render(pad) +
			rowBG.Foreground(lipgloss.Color(m.pal.Green)).Render(add) +
			rowBG.Render(" ") +
			rowBG.Foreground(lipgloss.Color(m.pal.Red)).Render(del)
	case "branch":
		return rowBG.Foreground(lipgloss.Color(m.pal.Teal)).Render(fitCell(pr.HeadRef, c.width, false))
	default:
		return rowBG.Render(strings.Repeat(" ", c.width))
	}
}

func (m *Model) ciGlyph(state string) (string, string) {
	switch state {
	case "SUCCESS":
		return m.glyph("✓", "v"), m.pal.Green
	case "FAILURE", "ERROR":
		return m.glyph("✕", "x"), m.pal.Red
	case "PENDING":
		return m.glyph("»", ">"), m.pal.Yellow
	case "EXPECTED":
		return m.glyph("●", "o"), m.pal.Sapphire
	default:
		return " ", m.pal.Overlay0
	}
}

func (m *Model) prStateColor(pr ghclient.PR) string {
	switch pr.State {
	case "MERGED":
		return m.pal.Mauve
	case "CLOSED":
		return m.pal.Overlay0
	}
	switch {
	case pr.Draft:
		return m.pal.Overlay0
	case pr.Mergeable == "CONFLICTING" || pr.MergeState == "DIRTY":
		return m.pal.Red
	case pr.ChecksState == "FAILURE" || pr.ChecksState == "ERROR" || pr.ReviewDecision == "CHANGES_REQUESTED":
		return m.pal.Red
	case pr.AutoMerge:
		return m.pal.Sapphire
	case pr.Ready():
		return m.pal.Green
	case pr.ChecksState == "PENDING" || pr.ChecksState == "EXPECTED":
		return m.pal.Yellow
	case pr.MergeState == "BEHIND" || pr.MergeState == "BLOCKED":
		return m.pal.Peach
	default:
		return m.pal.Subtext0
	}
}

func (m *Model) renderRunsTable(t *tabState, bodyH int, base lipgloss.Style) []string {
	runs := m.currentRuns()
	cols := m.activeColumns(t, false)
	rows := make([]string, 0, bodyH+1)
	rows = append(rows, m.renderHeaderRow(cols, t.SortCol, t.SortOrder, base))

	if len(runs) == 0 {
		msg := "No workflow runs found for this tab."
		if t.Loading {
			msg = m.spinner() + " Loading workflow runs from GitHub..."
		} else if t.LastErr != "" {
			msg = "Failed to fetch runs. Press r to retry or Shift-L for logs."
		} else if m.searchQuery != "" {
			msg = fmt.Sprintf("No runs match %q. Press Esc to clear search.", m.searchQuery)
		}
		rows = append(rows, base.Foreground(lipgloss.Color(m.pal.Overlay1)).Render("   "+msg))
		for len(rows) < bodyH+1 {
			rows = append(rows, "")
		}
		return rows
	}

	now := m.now()
	end := min(len(runs), t.Scroll+bodyH)
	for i := t.Scroll; i < end; i++ {
		r := runs[i]
		isCur := i == t.Cursor
		rows = append(rows, m.renderRunRow(r, cols, isCur, now))
	}
	for len(rows) < bodyH+1 {
		rows = append(rows, "")
	}
	return rows
}

func (m *Model) renderRunRow(r ghclient.Run, cols []colLayout, isCur bool, now time.Time) string {
	bgColor := m.pal.Base
	if isCur {
		bgColor = m.pal.Surface0
	}
	rowBG := lipgloss.NewStyle().Background(lipgloss.Color(bgColor))

	var b strings.Builder
	if isCur {
		b.WriteString(rowBG.Foreground(lipgloss.Color(m.pal.Blue)).Bold(true).Render(m.glyph("│", ">") + "  "))
	} else {
		b.WriteString(rowBG.Render("   "))
	}
	for i, c := range cols {
		if i > 0 {
			b.WriteString(rowBG.Render("  "))
		}
		b.WriteString(m.renderRunCell(r, c, rowBG, now))
	}
	line := b.String()
	if w := lipgloss.Width(line); w < m.width {
		line += rowBG.Render(strings.Repeat(" ", m.width-w))
	}
	return line
}

func (m *Model) renderRunCell(r ghclient.Run, c colLayout, rowBG lipgloss.Style, now time.Time) string {
	switch c.name {
	case "status":
		g, col := m.runGlyph(r.Status, r.Conclusion, r.Stuck)
		return rowBG.Foreground(lipgloss.Color(col)).Bold(true).Render(fitCell(g, c.width, false))
	case "repo":
		repo := r.RepoName
		if m.wide {
			repo = r.Repo
		}
		return rowBG.Foreground(lipgloss.Color(m.pal.Subtext0)).Render(fitCell(repo, c.width, false))
	case "workflow":
		wf := r.WorkflowName
		if r.RunAttempt > 1 {
			wf += fmt.Sprintf(" (#%d)", r.RunAttempt)
		}
		return rowBG.Foreground(lipgloss.Color(m.pal.Blue)).Render(fitCell(wf, c.width, false))
	case "id":
		return rowBG.Foreground(lipgloss.Color(m.pal.Overlay1)).Render(fitCell("#"+strconv.Itoa(r.RunNumber), c.width, true))
	case "branch":
		return rowBG.Foreground(lipgloss.Color(m.pal.Teal)).Render(fitCell(r.HeadBranch, c.width, false))
	case "title":
		col := m.pal.Text
		if r.IsFailed() {
			col = m.pal.Peach
		}
		return rowBG.Foreground(lipgloss.Color(col)).Render(fitCell(r.Title, c.width, false))
	case "actor":
		col := m.pal.Subtext0
		if r.ActorBot {
			col = m.pal.Overlay1
		}
		return rowBG.Foreground(lipgloss.Color(col)).Render(fitCell(r.Actor, c.width, false))
	case "event":
		return rowBG.Foreground(lipgloss.Color(m.pal.Overlay1)).Render(fitCell(r.Event, c.width, false))
	case "duration":
		return rowBG.Foreground(lipgloss.Color(m.pal.Subtext0)).Render(fitCell(formatDurationSecs(r.DurationSecs), c.width, true))
	case "age":
		return rowBG.Foreground(lipgloss.Color(m.pal.Subtext0)).Render(fitCell(formatRelativeTime(r.CreatedAt, now, m.cfg.UI.RelativeTimes), c.width, true))
	default: // updated
		return rowBG.Foreground(lipgloss.Color(m.pal.Subtext0)).Render(fitCell(formatRelativeTime(r.UpdatedAt, now, m.cfg.UI.RelativeTimes), c.width, true))
	}
}

func (m *Model) runGlyph(status, conclusion string, stuck bool) (string, string) {
	if stuck {
		return m.glyph("⚠", "!"), m.pal.Peach
	}
	if status != "completed" {
		if status == "in_progress" {
			return m.glyph("»", ">"), m.pal.Yellow
		}
		return m.glyph("◷", "."), m.pal.Sapphire
	}
	switch conclusion {
	case "success":
		return m.glyph("✓", "v"), m.pal.Green
	case "failure", "timed_out", "startup_failure":
		return m.glyph("✕", "x"), m.pal.Red
	case "cancelled":
		return m.glyph("⊘", "-"), m.pal.Overlay1
	default:
		return m.glyph("·", "."), m.pal.Overlay0
	}
}

func (m *Model) renderStatusBar() string {
	base := lipgloss.NewStyle().Background(lipgloss.Color(m.pal.Base))
	if m.searchMode {
		return base.Foreground(lipgloss.Color(m.pal.Yellow)).Bold(true).Render(" /") +
			base.Foreground(lipgloss.Color(m.pal.Text)).Render(m.searchQuery) +
			base.Foreground(lipgloss.Color(m.pal.Blue)).Render("█") +
			base.Foreground(lipgloss.Color(m.pal.Overlay1)).Render("   (enter apply · esc cancel)")
	}
	if m.toastText != "" {
		col := m.pal.Green
		if m.toastError {
			col = m.pal.Red
		}
		return base.Foreground(lipgloss.Color(col)).Bold(true).Render(" " + m.toastText)
	}

	t := m.curTab()
	if t == nil {
		return ""
	}
	dot := base.Foreground(lipgloss.Color(m.pal.Surface2)).Render(" " + m.glyph("·", "|") + " ")
	total := m.currentRowCount()
	pos := "0/0"
	if total > 0 {
		pos = fmt.Sprintf("%d/%d", t.Cursor+1, total)
	}
	arrow := m.glyph("↓", "v")
	if t.SortOrder == "asc" {
		arrow = m.glyph("↑", "^")
	}
	parts := []string{
		base.Foreground(lipgloss.Color(m.pal.Subtext0)).Render(pos),
		base.Foreground(lipgloss.Color(m.pal.Overlay1)).Render("sort: ") +
			base.Foreground(lipgloss.Color(m.pal.Text)).Render(strings.ToUpper(t.SortCol)+" "+arrow),
	}
	if t.Filter.Kind == config.FilterKindPRs {
		dr := "hidden"
		if t.ShowDrafts {
			dr = "shown"
		}
		parts = append(parts, base.Foreground(lipgloss.Color(m.pal.Overlay1)).Render("drafts: "+dr))
	}
	if m.activity.Unread > 0 {
		parts = append(parts, base.Foreground(lipgloss.Color(m.pal.Peach)).Bold(true).Render(fmt.Sprintf("activity: %d", m.activity.Unread)))
	}
	if t.Loading {
		parts = append(parts, base.Foreground(lipgloss.Color(m.pal.Sapphire)).Render(m.spinner()+" refreshing"))
	} else if !t.NextRefresh.IsZero() {
		rem := time.Until(t.NextRefresh).Round(time.Second)
		if rem < 0 {
			rem = 0
		}
		parts = append(parts, base.Foreground(lipgloss.Color(m.pal.Green)).Render("next refresh in "+shortCountdown(rem)))
	}

	hints := "[space] select  [m] merge  [M] auto-merge  [d] details  [l] logs  [?] help"
	if t.Filter.Kind == config.FilterKindRuns {
		hints = "[d] jobs  [l] logs  [e] rerun  [c] cancel  [?] help"
	}
	parts = append(parts, base.Foreground(lipgloss.Color(m.pal.Overlay1)).Render(hints))
	return base.Render(" ") + strings.Join(parts, dot)
}

func shortCountdown(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return fmt.Sprintf("%dm", int(d.Minutes())+1)
}

func formatUserList(users []string, mode string) string {
	switch mode {
	case "yes_no":
		if len(users) > 0 {
			return "Yes"
		}
		return "No"
	case "trigram":
		if len(users) == 0 {
			return ""
		}
		parts := make([]string, 0, len(users))
		for _, u := range users {
			u = strings.TrimPrefix(u, "@")
			r := []rune(u)
			if len(r) > 3 {
				r = r[:3]
			}
			parts = append(parts, strings.ToUpper(string(r)))
		}
		return strings.Join(parts, ",")
	default: // username
		return strings.Join(users, ",")
	}
}

func fitCell(s string, width int, right bool) string {
	if width <= 0 {
		return ""
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "\t", " ")
	w := runewidth.StringWidth(s)
	if w > width {
		s = truncatePlain(s, width)
		w = runewidth.StringWidth(s)
	}
	pad := max(0, width-w)
	if right {
		return strings.Repeat(" ", pad) + s
	}
	return s + strings.Repeat(" ", pad)
}

func truncatePlain(s string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	if runewidth.StringWidth(s) <= maxW {
		return s
	}
	if maxW == 1 {
		return "…"
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := runewidth.RuneWidth(r)
		if w+rw > maxW-1 {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	b.WriteRune('…')
	return b.String()
}

func truncateStyled(s string, maxW int) string {
	if lipgloss.Width(s) <= maxW {
		return s
	}
	return lipgloss.NewStyle().MaxWidth(maxW).Render(s)
}
