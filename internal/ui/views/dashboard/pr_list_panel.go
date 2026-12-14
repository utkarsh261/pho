package dashboard

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/utkarsh261/pho/internal/domain"
	"github.com/utkarsh261/pho/internal/highlight"
	"github.com/utkarsh261/pho/internal/ui/components/stackmap"
	"github.com/utkarsh261/pho/internal/ui/theme"
	"github.com/utkarsh261/pho/internal/ui/timefmt"
)

type tabSnapshot struct {
	PRs        []domain.PullRequestSummary
	TotalCount int
	Truncated  bool
	// Scanned is how many open PRs a filtered tab was classified from.
	Scanned int
	// Loading and Err describe a custom tab's search; built-in tabs leave
	// them unset.
	Loading bool
	Err     string
}

// PageStatus is the lazy-loading state of the All tab.
type PageStatus struct {
	Loading bool
	Failed  bool
	Capped  bool
}

type PRListPanelModel struct {
	Tabs    map[domain.DashboardTab]tabSnapshot
	Paging  PageStatus
	Active  domain.DashboardTab
	Cursor  int
	Scroll  int
	Width   int
	Height  int
	theme   *theme.Theme
	lastKey string
	stacks  domain.StackIndex

	order  []domain.DashboardTab // nil means the built-in tabs
	custom map[domain.DashboardTab]domain.SearchTab

	rules []highlight.Rule
	merge map[string]domain.MergeStatus // by domain.MergeStatusKey
	now   func() time.Time              // nil means time.Now
}

func NewPRListPanelModel() *PRListPanelModel {
	return &PRListPanelModel{
		Tabs:   make(map[domain.DashboardTab]tabSnapshot),
		Active: domain.TabMyPRs,
	}
}

func (m *PRListPanelModel) Init() tea.Cmd { return nil }

func (m *PRListPanelModel) SetRect(width, height int) {
	m.Width = width
	m.Height = height
	m.ensureVisible()
}

func (m *PRListPanelModel) SetTheme(th *theme.Theme) {
	m.theme = th
}

func (m *PRListPanelModel) SetHighlights(rules []highlight.Rule) {
	m.rules = rules
}

func (m *PRListPanelModel) SetMergeStatus(st map[string]domain.MergeStatus) {
	m.merge = st
}

// withMergeStatus attaches pr's fetched merge status, which list data lacks.
func withMergeStatus(pr domain.PullRequestSummary, st map[string]domain.MergeStatus) domain.PullRequestSummary {
	if ms, ok := st[domain.MergeStatusKey(pr.Repo, pr.Number)]; ok {
		pr.MergeStatus = &ms
	}
	return pr
}

func (m *PRListPanelModel) clock() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

// maxBadges is how many badges a row shows before folding the rest into +N.
const maxBadges = 2

// badges renders a row's highlight badges, right-aligned on its second line.
func (m *PRListPanelModel) badges(pr domain.PullRequestSummary) string {
	hits := highlight.Match(m.rules, m.Active, withMergeStatus(pr, m.merge), m.clock())
	if len(hits) == 0 {
		return ""
	}
	parts := make([]string, 0, maxBadges+1)
	for i, h := range hits {
		if i == maxBadges {
			parts = append(parts, m.flag(highlight.ToneMuted, fmt.Sprintf("+%d", len(hits)-maxBadges)))
			break
		}
		parts = append(parts, m.flag(h.Tone, h.Badge))
	}
	return strings.Join(parts, strings.Repeat(" ", badgeGap))
}

func (m *PRListPanelModel) flag(tone highlight.Tone, text string) string {
	if m.theme == nil {
		return "[" + text + "]"
	}
	return FlagStyle(m.theme, tone).Render(text)
}

// FlagStyle is the theme style for a badge's tone.
func FlagStyle(th *theme.Theme, tone highlight.Tone) lipgloss.Style {
	switch tone {
	case highlight.ToneSuccess:
		return th.FlagSuccess
	case highlight.ToneError:
		return th.FlagError
	case highlight.ToneMuted:
		return th.FlagMuted
	}
	return th.FlagWarning
}

// withBadges cuts body so badges fit at the right edge of a width-wide line;
// lead is the part before body that must stay whole.
func withBadges(lead, body, badges string, width int) string {
	if badges == "" {
		return lead + body
	}
	lw, bw := lipgloss.Width(lead), lipgloss.Width(badges)
	room := width - lw - bw - badgeGap - 1 // trailing pad
	if room < 1 {
		return lead + ansi.Truncate(badges, max(width-lw-1, 0), "…")
	}
	if lipgloss.Width(body) > room {
		body = ansi.Truncate(body, room, "…")
	}
	gap := max(width-lw-lipgloss.Width(body)-bw-1, badgeGap)
	return lead + body + strings.Repeat(" ", gap) + badges + " "
}

// badgeGap keeps badges apart from each other and from the text before them,
// so they still read as separate when colour is off.
const badgeGap = 2

func (m *PRListPanelModel) SetTabSnapshot(tab domain.DashboardTab, prs []domain.PullRequestSummary, totalCount int, truncated bool) {
	if m.Tabs == nil {
		m.Tabs = make(map[domain.DashboardTab]tabSnapshot)
	}
	m.Tabs[tab] = tabSnapshot{
		PRs:        append([]domain.PullRequestSummary(nil), prs...),
		TotalCount: totalCount,
		Truncated:  truncated,
	}
	m.ensureVisible()
}

// SetCustomTabs appends the user's search tabs after the built-in ones.
func (m *PRListPanelModel) SetCustomTabs(tabs []domain.SearchTab) {
	m.order = append([]domain.DashboardTab(nil), domain.BuiltinTabs...)
	m.custom = make(map[domain.DashboardTab]domain.SearchTab, len(tabs))
	for _, t := range tabs {
		m.order = append(m.order, t.ID)
		m.custom[t.ID] = t
	}
}

// SetTabStatus marks a custom tab as loading or failed, keeping its PRs.
func (m *PRListPanelModel) SetTabStatus(tab domain.DashboardTab, loading bool, errMsg string) {
	if m.Tabs == nil {
		m.Tabs = make(map[domain.DashboardTab]tabSnapshot)
	}
	snap := m.Tabs[tab]
	snap.Loading = loading
	snap.Err = errMsg
	m.Tabs[tab] = snap
}

// SetStacks sets the stacks drawn as rails between list rows.
func (m *PRListPanelModel) SetStacks(idx domain.StackIndex) {
	m.stacks = idx
}

// SetTabScanned records how many open PRs a filtered tab was built from, so
// its footer can say the list may be incomplete.
func (m *PRListPanelModel) SetTabScanned(tab domain.DashboardTab, scanned int) {
	if m.Tabs == nil {
		return
	}
	snap := m.Tabs[tab]
	snap.Scanned = scanned
	m.Tabs[tab] = snap
}

// SelectNumber moves the cursor to the PR with this number in the active tab.
// Returns false (cursor unchanged) when the PR isn't in the list.
func (m *PRListPanelModel) SelectNumber(number int) bool {
	for i, pr := range m.currentPRs() {
		if pr.Number == number {
			m.Cursor = i
			m.ensureVisible()
			return true
		}
	}
	return false
}

// VisibleItemCount is how many PR rows fit in the panel.
func (m *PRListPanelModel) VisibleItemCount() int {
	return m.visibleItemCount()
}

func (m *PRListPanelModel) SetActiveTab(tab domain.DashboardTab) {
	m.Active = tab
	m.Cursor = 0
	m.Scroll = 0
	m.ensureVisible()
}

func (m *PRListPanelModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.SetRect(msg.Width, msg.Height)
		return m, nil
	case tea.KeyMsg:
		prevKey := m.lastKey
		if msg.String() != "g" {
			m.lastKey = ""
		}
		switch msg.String() {
		case "j", "down":
			if m.moveCursor(1) {
				return m, m.selectCurrentCmd()
			}
		case "k", "up":
			if m.moveCursor(-1) {
				return m, m.selectCurrentCmd()
			}
		case "g":
			if prevKey == "g" {
				if m.moveCursorTo(0) {
					return m, m.selectCurrentCmd()
				}
			} else {
				m.lastKey = "g"
			}
			return m, nil
		case "G":
			prs := m.currentPRs()
			if m.moveCursorTo(len(prs) - 1) {
				return m, m.selectCurrentCmd()
			}
			return m, nil
		case "ctrl+d":
			if m.moveCursor(m.visibleItemCount() / 2) {
				return m, m.selectCurrentCmd()
			}
			return m, nil
		case "ctrl+u":
			if m.moveCursor(-(m.visibleItemCount() / 2)) {
				return m, m.selectCurrentCmd()
			}
			return m, nil
		case "h", "left":
			next := m.nextTab(m.Active, -1)
			if next != m.Active {
				m.Active = next
				m.Cursor = 0
				m.Scroll = 0
				m.ensureVisible()
				return m, changeTabCmd(next)
			}
		case "l", "right":
			next := m.nextTab(m.Active, 1)
			if next != m.Active {
				m.Active = next
				m.Cursor = 0
				m.Scroll = 0
				m.ensureVisible()
				return m, changeTabCmd(next)
			}
		case "enter":
			if cmd := m.selectCurrentCmd(); cmd != nil {
				return m, cmd
			}
		}
	case SelectRepoMsg:
		return m, nil
	}
	return m, nil
}

func (m *PRListPanelModel) View() string {
	if m.Width <= 0 || m.Height <= 0 {
		return ""
	}
	header := " Pull requests"
	if m.theme != nil {
		header = m.theme.Header.Render(header)
	}
	header = fitLine(header, m.Width)
	lines := []string{
		header,
		fitLine("", m.Width),
		fitLine(m.renderTabBarThemed(), m.Width),
		fitLine("", m.Width),
	}
	rows := m.visibleRows()
	if len(rows) == 0 {
		empty := "  No pull requests here"
		if snap := m.currentSnapshot(); snap.Err != "" {
			empty = "  Couldn't load: " + snap.Err + " · R to retry"
		} else if snap.Loading {
			empty = "  Loading…"
		}
		if m.theme != nil {
			empty = m.theme.MutedTxt.Render(empty)
		}
		lines = append(lines, fitLine(empty, m.Width))
		lines = append(lines, fitLine("", m.Width))
		return renderBlock(lines, m.Width, m.Height)
	}
	for i, row := range rows {
		lines = append(lines, fitLine(row.line1, m.Width))
		lines = append(lines, fitLine(row.line2, m.Width))
		if i < len(rows)-1 {
			lines = append(lines, fitLine(row.sep, m.Width))
		}
	}
	if footer := m.footerLine(); footer != "" {
		lines = append(lines, fitLine("", m.Width))
		lines = append(lines, fitLine(footer, m.Width))
	} else {
		lines = append(lines, fitLine("", m.Width))
	}
	return renderBlock(lines, m.Width, m.Height)
}

func (m *PRListPanelModel) moveCursor(delta int) bool {
	prs := m.currentPRs()
	if len(prs) == 0 {
		m.Cursor = 0
		m.Scroll = 0
		return false
	}
	next := m.Cursor + delta
	if next < 0 {
		next = 0
	}
	if next >= len(prs) {
		next = len(prs) - 1
	}
	changed := next != m.Cursor
	m.Cursor = next
	m.ensureVisible()
	return changed
}

func (m *PRListPanelModel) moveCursorTo(pos int) bool {
	prs := m.currentPRs()
	if len(prs) == 0 {
		m.Cursor = 0
		m.Scroll = 0
		return false
	}
	if pos < 0 {
		pos = 0
	}
	if pos >= len(prs) {
		pos = len(prs) - 1
	}
	changed := pos != m.Cursor
	m.Cursor = pos
	m.ensureVisible()
	return changed
}

func (m *PRListPanelModel) currentSnapshot() tabSnapshot {
	if m.Tabs == nil {
		return tabSnapshot{}
	}
	snap, ok := m.Tabs[m.Active]
	if !ok {
		return tabSnapshot{}
	}
	return snap
}

func (m *PRListPanelModel) currentPRs() []domain.PullRequestSummary {
	return m.currentSnapshot().PRs
}

func (m *PRListPanelModel) currentSelected() (domain.PullRequestSummary, bool) {
	prs := m.currentPRs()
	if len(prs) == 0 || m.Cursor < 0 || m.Cursor >= len(prs) {
		return domain.PullRequestSummary{}, false
	}
	return prs[m.Cursor], true
}

func (m *PRListPanelModel) selectCurrentCmd() tea.Cmd {
	pr, ok := m.currentSelected()
	if !ok {
		return nil
	}
	return selectPRCmd(m.Active, m.Cursor, pr)
}

func (m *PRListPanelModel) visibleRows() []prRow {
	prs := m.currentPRs()
	if len(prs) == 0 || m.Width <= 0 || m.Height <= 0 {
		return nil
	}
	maxRows := m.visibleItemCount()
	if maxRows <= 0 {
		return nil
	}
	start := m.Scroll
	if start < 0 {
		start = 0
	}
	if start > len(prs) {
		start = len(prs)
	}
	end := start + maxRows
	if end > len(prs) {
		end = len(prs)
	}
	rows := make([]prRow, 0, end-start)
	for i := start; i < end; i++ {
		rows = append(rows, m.renderRow(prs[i], i))
	}
	return rows
}

func (m *PRListPanelModel) renderRow(pr domain.PullRequestSummary, index int) prRow {
	selected := index == m.Cursor
	if m.theme == nil {
		return m.renderRowPlain(pr, index, selected)
	}
	th := m.theme

	edge := " "
	if selected {
		edge = th.PrimaryTxt.Render("▎")
	}
	rail := m.railAt(index)
	glyph := m.stateGlyph(pr)
	num := th.Number.Render(fmt.Sprintf("#%d", pr.Number))
	meta := m.ciIconStyled(pr.CIStatus) + " " + m.reviewIconStyled(pr.ReviewDecision, pr.IsDraft)

	prefixW := 1 + 1 + 1 + lipgloss.Width(num) + 1 // edge glyph sp num sp
	metaW := lipgloss.Width(meta) + 1              // trailing pad
	titleMax := max(m.Width-prefixW-metaW-2, 1)
	titleStyle := lipgloss.NewStyle().Foreground(th.Text)
	if selected {
		titleStyle = titleStyle.Bold(true).Foreground(th.TextBright)
	}
	title := titleStyle.Render(truncateText(pr.Title, titleMax))
	left := edge + glyph + " " + num + " " + title
	gap := max(m.Width-lipgloss.Width(left)-metaW, 1)
	line1 := left + strings.Repeat(" ", gap) + meta + " "

	branch := pr.HeadRefName
	if branch == "" {
		branch = pr.BaseRefName
	}
	var sub []string
	if branch != "" {
		sub = append(sub, branch)
	}
	if pr.Author != "" {
		sub = append(sub, pr.Author)
	}
	if age := timefmt.Relative(pr.UpdatedAt, m.clock()); age != "" {
		sub = append(sub, age)
	}
	subText := th.MutedTxt.Render(strings.Join(sub, " · "))
	railStyle := th.FaintTxt
	if rail.active {
		railStyle = th.PrimaryTxt
	}
	var lead, body, sep string
	switch {
	case rail.stack == nil:
		lead, body = edge+"   ", subText
	case !rail.grouped:
		// Its stackmates aren't in this tab: say where it sits instead.
		lead, body = edge+"   ", subText+th.FaintTxt.Render(fmt.Sprintf(" · stack %d/%d", rail.member.Layer, rail.stack.Height()))
	case rail.continues:
		lead, body = edge+railStyle.Render("│")+"  ", subText+th.MutedTxt.Render(rail.forkNote)
		sep = " " + railStyle.Render("│")
	default:
		lead, body = edge+railStyle.Render("╰─")+" ", subText+th.MutedTxt.Render(rail.baseNote)
	}
	line2 := withBadges(lead, body, m.badges(pr), m.Width)

	if selected {
		line1 = th.FillRow(th.Highlight, m.Width, line1)
		line2 = th.FillRow(th.Highlight, m.Width, line2)
	}
	return prRow{line1: line1, line2: line2, sep: sep}
}

// stackRail is how a list row joins the rail drawn through its stack.
type stackRail struct {
	stack     *domain.Stack
	member    domain.StackMember
	grouped   bool   // a stackmate is listed right above or below
	continues bool   // the next row is in the same stack
	active    bool   // the cursor is somewhere in this stack
	forkNote  string // " · ↳ on #12" when the row below isn't its base
	baseNote  string // " · onto main" on the last row of a group
}

func (m *PRListPanelModel) railAt(index int) stackRail {
	prs := m.currentPRs()
	if m.stacks == nil || index < 0 || index >= len(prs) {
		return stackRail{}
	}
	pr := prs[index]
	st := m.stacks.Lookup(pr.Repo, pr.Number)
	if st == nil {
		return stackRail{}
	}
	// A rail joins two rows only when they read top-first, as grouping lists
	// them; in recency order a stack's PRs can sit the other way up.
	joined := func(upper, lower int) bool {
		if upper < 0 || lower >= len(prs) {
			return false
		}
		a, b := prs[upper], prs[lower]
		return m.stacks.Lookup(a.Repo, a.Number) == st && m.stacks.Lookup(b.Repo, b.Number) == st &&
			st.IndexOf(a.Number) < st.IndexOf(b.Number)
	}
	r := stackRail{stack: st, continues: joined(index, index+1)}
	r.grouped = r.continues || joined(index-1, index)
	r.member, _ = st.Member(pr.Number)
	if sel, ok := m.currentSelected(); ok {
		r.active = m.stacks.Lookup(sel.Repo, sel.Number) == st
	}
	switch {
	case r.continues && r.member.Parent != 0 && prs[index+1].Number != r.member.Parent:
		r.forkNote = fmt.Sprintf(" · ↳ on #%d", r.member.Parent)
	case !r.continues && r.member.Parent != 0 && !parentMerged(st, r.member):
		r.baseNote = fmt.Sprintf(" · on #%d", r.member.Parent)
	case !r.continues:
		r.baseNote = " · onto " + st.Trunk
	}
	return r
}

// parentMerged reports whether the PR below mem has landed, which leaves mem
// based on the trunk.
func parentMerged(st *domain.Stack, mem domain.StackMember) bool {
	p, ok := st.Member(mem.Parent)
	return ok && p.State == domain.PRStateMerged
}

func (m *PRListPanelModel) renderRowPlain(pr domain.PullRequestSummary, index int, selected bool) prRow {
	bar := " "
	if selected {
		bar = "▌"
	}
	meta := fmt.Sprintf("%s %s", ciIcon(pr.CIStatus), reviewIcon(pr.ReviewDecision, pr.IsDraft))
	prefix := m.prNumberStyled(pr.Number)
	titleMax := max(m.Width-lipgloss.Width(bar)-lipgloss.Width(prefix)-1-lipgloss.Width(meta)-2, 1)
	line1 := fmt.Sprintf("%s%s %s  %s", bar, prefix, truncateText(pr.Title, titleMax), meta)
	branch := pr.HeadRefName
	if branch == "" {
		branch = pr.BaseRefName
	}
	badges := m.badges(pr)
	if rail := m.railAt(index); rail.grouped {
		if rail.continues {
			return prRow{line1: line1, line2: withBadges(bar+"| ", branch+rail.forkNote, badges, m.Width), sep: " |"}
		}
		return prRow{line1: line1, line2: withBadges(bar+"`-", branch+rail.baseNote, badges, m.Width)}
	}
	return prRow{line1: line1, line2: strings.TrimRight(withBadges(bar+" ", branch, badges, m.Width), " ")}
}

// stateGlyph renders a coloured dot for the PR's state.
func (m *PRListPanelModel) stateGlyph(pr domain.PullRequestSummary) string {
	c := m.theme.StateOpen
	switch {
	case pr.IsDraft:
		c = m.theme.StateDraft
	case pr.State == domain.PRStateMerged:
		c = m.theme.StateMerged
	case pr.State == domain.PRStateClosed:
		c = m.theme.StateClosed
	}
	return lipgloss.NewStyle().Foreground(c).Render("●")
}

func (m *PRListPanelModel) renderTabBar() string {
	order := m.tabOrder()
	parts := make([]string, 0, len(order))
	for _, tab := range order {
		count := len(m.currentSnapshotFor(tab).PRs)
		label := fmt.Sprintf("%s(%d)", m.tabLabel(tab), count)
		if tab == m.Active {
			label = "[" + label + "]"
		}
		parts = append(parts, label)
	}
	return strings.Join(parts, " | ")
}

// tabBarTier controls how much of the tab bar is shown; higher tiers are
// more compact and are used when the panel is too narrow.
type tabBarTier int

const (
	tabBarFull       tabBarTier = iota // full labels, every count
	tabBarShort                        // short labels, every count
	tabBarActiveOnly                   // short labels, count on the active tab
	tabBarSingle                       // only the active tab, with position
)

// renderTabBarThemed picks the widest tab bar tier that fits the panel, so
// the active tab is never clipped off the end.
func (m *PRListPanelModel) renderTabBarThemed() string {
	if m.theme == nil {
		return m.renderTabBar()
	}
	for _, tier := range []tabBarTier{tabBarFull, tabBarShort, tabBarActiveOnly} {
		if bar := m.renderTabBarTier(tier); lipgloss.Width(bar) <= m.Width {
			return bar
		}
	}
	return m.renderTabBarTier(tabBarSingle)
}

func (m *PRListPanelModel) renderTabBarTier(tier tabBarTier) string {
	th := m.theme
	order := m.tabOrder()
	if tier == tabBarSingle {
		idx := max(m.indexOfTab(m.Active), 0)
		label := m.tabShortLabel(m.Active)
		pos := " " + th.FaintTxt.Render(fmt.Sprintf("%d/%d", idx+1, len(order)))
		render := func(label, pos string) string {
			active := th.TabActive.Render(fmt.Sprintf("%s %d", label, m.tabCount(m.Active)))
			return th.FaintTxt.Render("‹") + active + th.FaintTxt.Render("›") + pos
		}
		// Shorten the label to fit, and drop the position if that's not enough.
		fit := func(pos string) string {
			over := lipgloss.Width(render(label, pos)) - m.Width
			if over <= 0 {
				return render(label, pos)
			}
			return render(ansi.Truncate(label, max(lipgloss.Width(label)-over, 1), "…"), pos)
		}
		if bar := fit(pos); lipgloss.Width(bar) <= m.Width {
			return bar
		}
		return fit("")
	}
	parts := make([]string, 0, 2*len(order))
	for i, tab := range order {
		label := m.tabLabel(tab)
		if tier != tabBarFull {
			label = m.tabShortLabel(tab)
		}
		count := m.tabCount(tab)
		if tab == m.Active {
			parts = append(parts, th.TabActive.Render(fmt.Sprintf("%s %d", label, count)))
		} else if tier == tabBarActiveOnly {
			parts = append(parts, th.TabInactive.Render(label))
		} else {
			parts = append(parts, th.TabInactive.Render(label+" "+th.FaintTxt.Render(fmt.Sprint(count))))
		}
		if i < len(order)-1 {
			parts = append(parts, " ")
		}
	}
	return strings.Join(parts, "")
}

// tabCount is the number shown next to a tab label. The All tab shows the
// repo's open-PR total rather than how many pages have loaded so far.
func (m *PRListPanelModel) tabCount(tab domain.DashboardTab) int {
	snap := m.currentSnapshotFor(tab)
	if tab == domain.TabAll && snap.TotalCount > len(snap.PRs) {
		return snap.TotalCount
	}
	return len(snap.PRs)
}

func (m *PRListPanelModel) ciIconStyled(status domain.CIStatus) string {
	if m.theme == nil {
		return ciIcon(status)
	}
	return stackmap.CIIcon(m.theme, status)
}

func (m *PRListPanelModel) reviewIconStyled(decision domain.ReviewDecision, isDraft bool) string {
	if m.theme == nil {
		return reviewIcon(decision, isDraft)
	}
	return stackmap.ReviewIcon(m.theme, decision, isDraft)
}

func (m *PRListPanelModel) prNumberStyled(number int) string {
	s := fmt.Sprintf("#%d ", number)
	if m.theme != nil {
		return m.theme.Number.Render(s)
	}
	return s
}

func (m *PRListPanelModel) currentSnapshotFor(tab domain.DashboardTab) tabSnapshot {
	if m.Tabs == nil {
		return tabSnapshot{}
	}
	return m.Tabs[tab]
}

func (m *PRListPanelModel) footerLine() string {
	snap := m.currentSnapshot()
	if !snap.Truncated {
		return ""
	}
	total := max(snap.TotalCount, len(snap.PRs))
	var line string
	switch m.Active {
	case domain.TabAll:
		line = fmt.Sprintf("%d of %d open", len(snap.PRs), total)
		switch {
		case m.Paging.Failed:
			line += " · couldn't load more · R to retry"
		case m.Paging.Loading:
			line += " · loading…"
		case m.Paging.Capped:
			line += " · limit reached · search the palette for more"
		default:
			line += " · ↓ for more"
		}
	case domain.TabMyPRs, domain.TabNeedsReview:
		// Filtered tabs are classified from the loaded open PRs only.
		line = fmt.Sprintf("%d from newest %d of %d open", len(snap.PRs), max(snap.Scanned, len(snap.PRs)), total)
	default:
		if m.Active.IsCustom() {
			line = fmt.Sprintf("Showing %d of %d PRs", len(snap.PRs), total)
		} else {
			line = fmt.Sprintf("Showing %d of %d open PRs", len(snap.PRs), total)
		}
	}
	if m.theme != nil {
		return " " + m.theme.MutedTxt.Render(line)
	}
	return line
}

func (m *PRListPanelModel) visibleItemCount() int {
	if m.Height <= 6 {
		return 0
	}
	available := m.Height - 6
	if available < 2 {
		return 0
	}
	return (available + 1) / 3
}

func (m *PRListPanelModel) ensureVisible() {
	prs := m.currentPRs()
	if len(prs) == 0 {
		m.Cursor = 0
		m.Scroll = 0
		return
	}
	if m.Cursor < 0 {
		m.Cursor = 0
	}
	if m.Cursor >= len(prs) {
		m.Cursor = len(prs) - 1
	}
	visible := m.visibleItemCount()
	if visible <= 0 {
		m.Scroll = 0
		return
	}
	if m.Cursor < m.Scroll {
		m.Scroll = m.Cursor
	}
	if m.Cursor >= m.Scroll+visible {
		m.Scroll = m.Cursor - visible + 1
	}
	maxScroll := len(prs) - visible
	if maxScroll < 0 {
		maxScroll = 0
	}
	if m.Scroll > maxScroll {
		m.Scroll = maxScroll
	}
	if m.Scroll < 0 {
		m.Scroll = 0
	}
}

type prRow struct {
	line1 string
	line2 string
	sep   string // the blank line below the row, which may carry a stack rail
}
