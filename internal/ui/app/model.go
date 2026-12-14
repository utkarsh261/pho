package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/atotto/clipboard"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/utkarsh261/pho/internal/application/cmds"
	achdashboard "github.com/utkarsh261/pho/internal/application/dashboard"
	"github.com/utkarsh261/pho/internal/customcmd"
	"github.com/utkarsh261/pho/internal/domain"
	"github.com/utkarsh261/pho/internal/highlight"
	pholog "github.com/utkarsh261/pho/internal/log"
	"github.com/utkarsh261/pho/internal/release"
	"github.com/utkarsh261/pho/internal/state"
	"github.com/utkarsh261/pho/internal/ui/components/createpr"
	"github.com/utkarsh261/pho/internal/ui/components/keymapoverlay"
	"github.com/utkarsh261/pho/internal/ui/components/overlay"
	"github.com/utkarsh261/pho/internal/ui/components/stackmap"
	"github.com/utkarsh261/pho/internal/ui/components/whatsnew"
	"github.com/utkarsh261/pho/internal/ui/keymap"
	"github.com/utkarsh261/pho/internal/ui/layout"
	"github.com/utkarsh261/pho/internal/ui/theme"
	"github.com/utkarsh261/pho/internal/ui/views/commitdetail"
	"github.com/utkarsh261/pho/internal/ui/views/dashboard"
	"github.com/utkarsh261/pho/internal/ui/views/prdetail"
)

// SearchService combines the interactive palette search and index rebuild APIs.
type SearchService interface {
	overlay.SearchService
	cmds.SearchService
	AppendJumpPRs(repo string, prs []domain.PullRequestSummary)
	IsJumpIndexComplete(repo string) bool
	SetJumpIndexComplete(repo string)
}

// Dependencies wires the root model to application services.
type Dependencies struct {
	Viewer        cmds.ViewerService
	Discovery     cmds.DiscoveryService
	Dashboard     cmds.DashboardService
	Search        SearchService
	PR            cmds.PRService
	ViewedHistory domain.ViewedHistoryStore

	Root string
	Host string

	MaxJumpPRs int
	// MaxDashboardPRs caps how many open PRs the All tab loads.
	MaxDashboardPRs int
	// NoStackGrouping keeps stacked PRs in plain recency order.
	NoStackGrouping bool
	// SearchTabs are the config's custom tabs, shown after the built-ins.
	SearchTabs []domain.SearchTab
	// Highlights flag list rows that match a rule; nil shows no badges.
	Highlights []highlight.Rule
	// DefaultTab is the tab shown at startup; empty means My PRs.
	DefaultTab domain.DashboardTab
	// DiffLimits controls which diff files start collapsed; zero fields use
	// pho's defaults.
	DiffLimits prdetail.DiffLimits

	// InitialPRNumber, when > 0, deep-links startup: after repo discovery the
	// app opens this PR's detail view directly (`pho pr <number>`).
	InitialPRNumber int
	// CWD overrides the working directory used to resolve the deep-link repo;
	// empty means os.Getwd().
	CWD string

	Classifier achdashboard.SummaryTabClassifier
	Now        func() time.Time

	Logger *pholog.Logger

	// TerminalBackground keeps the terminal's own background even when the
	// theme paints one (config: [ui] background = "terminal").
	TerminalBackground bool

	// SaveTheme persists a theme chosen in the theme picker; nil keeps the
	// choice for the session only. ConfiguredTheme is [ui] theme as the
	// config has it, so the picker saves only choices that change it.
	SaveTheme       func(name string) error
	ConfiguredTheme string

	// AnnounceVersion is the version just upgraded to; WhatsNewSince the one
	// before it.
	Version         string
	AnnounceVersion string
	WhatsNewSince   string
	FetchReleases   func(ctx context.Context, n int) ([]release.Release, error)
	State           *state.Store

	CheckForUpdates bool
	LatestKnown     string
	LastUpdateCheck time.Time
	FetchLatest     func(ctx context.Context) (release.Release, error)
	// RunUpdate is nil unless pho was installed with Homebrew.
	RunUpdate func() tea.Cmd

	// Keybindings are the config's custom commands. RunCustom runs one;
	// nil means customcmd.Exec.
	Keybindings []customcmd.Binding
	RunCustom   func(key, command, dir string) tea.Cmd
}

type Model struct {
	deps Dependencies

	log   *pholog.Logger
	state domain.AppState

	// viewStack tracks the stack of base views. Top element is current view.
	// Always has at least one element (PrimaryViewDashboard).
	viewStack []domain.PrimaryView

	// pendingPRNumber is a `pho pr <n>` deep link awaiting repo discovery.
	pendingPRNumber int

	// prDetail holds the PR detail sub-model when the top view is PR detail.
	prDetail *prdetail.PRDetailModel

	// commitDetail holds the commit detail sub-model when the top view is commit detail.
	commitDetail *commitdetail.Model

	layout layout.LayoutState

	repoPanel     *dashboard.RepoPanelModel
	prList        *dashboard.PRListPanelModel
	preview       *dashboard.PreviewPanelModel
	status        *dashboard.StatusBarModel
	palette       overlay.Model
	keymapOverlay keymapoverlay.Model
	whatsNew      whatsnew.Model
	createPR      *createpr.Model

	announce        string
	whatsNewLoading bool

	latestKnown     string
	lastUpdateCheck time.Time
	// updateCheckFailing is set while checks keep failing.
	updateCheckFailing bool
	updateConfirm      bool
	updateTarget       string
	updateResult       string
	updated            bool

	// customNotice answers a custom key on the dashboard until the next key.
	customNotice string

	focus         domain.FocusTarget
	previousFocus domain.FocusTarget

	// configProblems are shown in the status bar until pho restarts, or,
	// for an unknown theme (unknownTheme), until the picker saves one.
	configProblems []domain.AppError
	unknownTheme   string

	// Theme picker: the theme to restore on Esc, and the ordered saver for
	// the theme kept with Enter.
	themePickFrom string
	pickThemes    map[string]*theme.Theme // themes built while the picker is open
	themeSaves    *themeSaves

	// Label picker: the PR it was opened for, numbered per opening.
	labelPick    labelPickTarget
	labelPickSeq uint64

	classifier achdashboard.SummaryTabClassifier

	currentDashboard domain.DashboardSnapshot
	currentInvolving domain.InvolvingSnapshot
	involvingRepo    string // the repo currentInvolving was loaded for
	// searchResults holds each custom tab's ungrouped results for the
	// selected repo, so they can be regrouped when stacks change.
	searchResults map[domain.DashboardTab]domain.SearchTabSnapshot
	stackPicker   stackmap.Picker
	previewBehind bool // the cursor moved while PR detail hid the preview
	// stacks indexes the selected repo's stacked PRs.
	stacks     domain.StackIndex
	highlights []highlight.Rule
	// Merge status for PRs a highlight rule needs it for, by MergeStatusKey;
	// the panels share this map.
	mergeStatus     map[string]domain.MergeStatus
	mergeInFlight   map[string]bool
	mergeRetries    map[string]int
	mergeAsked      map[string]mergeAsk
	mergeAlone      map[string]bool        // failed a request of its own
	mergeSplits     map[string]*mergeSplit // by the first PR's key of each half
	mergeStale      bool                   // tab lists changed since the last look
	mergeRetryDelay time.Duration
	openPages       openPRPages

	hydratedRepos     map[string]struct{}
	hydrationInFlight map[string]bool
	theme             *theme.Theme
}

var dashboardFocusCycle = []domain.FocusTarget{
	domain.FocusRepoPanel,
	domain.FocusPRListPanel,
	domain.FocusPreviewPanel,
}

// NewModel builds the root model with empty state and wired child views.
func NewModel(deps Dependencies) *Model {
	nowFn := deps.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	classifier := deps.Classifier
	if classifier == nil {
		classifier = achdashboard.DefaultSummaryTabClassifier{}
	}

	if deps.Host == "" {
		deps.Host = "github.com"
	}

	log := deps.Logger
	if log == nil {
		log = pholog.NewNop()
	}

	m := &Model{
		deps:              deps,
		log:               log,
		classifier:        classifier,
		pendingPRNumber:   deps.InitialPRNumber,
		hydratedRepos:     map[string]struct{}{},
		hydrationInFlight: map[string]bool{},
		layout:            layout.NewLayoutState(0, 0),
		viewStack:         []domain.PrimaryView{domain.PrimaryViewDashboard},
		repoPanel:         dashboard.NewRepoPanelModel(nil),
		prList:            dashboard.NewPRListPanelModel(),
		preview:           dashboard.NewPreviewPanelModel(),
		status:            dashboard.NewStatusBarModel(),
		palette:           overlay.NewModel(deps.Search),
		keymapOverlay:     keymapoverlay.NewModel(),
		whatsNew:          whatsnew.NewModel(),
		announce:          deps.AnnounceVersion,
		latestKnown:       deps.LatestKnown,
		lastUpdateCheck:   deps.LastUpdateCheck,
		createPR:          createpr.NewModel(),
		focus:             domain.FocusRepoPanel,
		previousFocus:     domain.FocusRepoPanel,
		state: domain.AppState{
			Session: domain.SessionState{
				ViewerByHost: make(map[string]string),
				ActiveHost:   deps.Host,
				StartedAt:    nowFn().UTC(),
			},
			Repos: domain.RepoState{
				SelectedIndex: -1,
				CursorIndex:   0,
			},
			Dashboard: domain.DashboardState{
				ActiveTab:      currentTabOrDefault(deps.DefaultTab),
				PRsByTab:       make(map[domain.DashboardTab][]domain.PullRequestSummary),
				LastRefreshAt:  make(map[domain.DashboardTab]time.Time),
				FreshnessByTab: make(map[domain.DashboardTab]domain.Freshness),
			},
			Search: domain.SearchState{
				Mode: domain.SearchModePRs,
			},
			Jobs: domain.JobState{
				InFlight: make(map[string]bool),
			},
		},
	}

	if deps.SaveTheme != nil {
		saved := ""
		if p, ok := theme.PaletteFor(deps.ConfiguredTheme); ok {
			saved = p.Name
		}
		m.themeSaves = &themeSaves{save: deps.SaveTheme, saved: saved}
	}

	m.syncPanels()
	if len(deps.SearchTabs) > 0 {
		m.prList.SetCustomTabs(deps.SearchTabs)
	}
	m.highlights = deps.Highlights
	m.mergeStatus = map[string]domain.MergeStatus{}
	m.mergeInFlight = map[string]bool{}
	m.mergeRetries = map[string]int{}
	m.mergeAsked = map[string]mergeAsk{}
	m.mergeAlone = map[string]bool{}
	m.mergeSplits = map[string]*mergeSplit{}
	m.mergeRetryDelay = mergeStatusRetryDelay
	m.prList.SetHighlights(deps.Highlights)
	m.prList.SetMergeStatus(m.mergeStatus)
	m.preview.SetHighlights(deps.Highlights)
	m.preview.SetMergeStatus(m.mergeStatus)
	m.prList.Active = m.state.Dashboard.ActiveTab
	m.syncStatus()
	m.syncPaletteStats()
	return m
}

// ReportConfigProblem shows a problem with the user's config in the status
// bar, for issues pho works around (such as an unknown theme) rather than
// stopping on.
// Unlike network errors it stays until pho restarts, since the config is
// still wrong.
func (m *Model) ReportConfigProblem(err error) {
	m.configProblems = append(m.configProblems, domain.AppError{Kind: domain.ErrorKindConfig, Message: err.Error()})
	m.recordError(domain.ErrorKindConfig, err, "")
}

// SetTheme applies a theme to all child panel models.
func (m *Model) SetTheme(th *theme.Theme) {
	m.theme = th
	m.repoPanel.SetTheme(th)
	m.prList.SetTheme(th)
	m.preview.SetTheme(th)
	m.status.SetTheme(th)
	m.palette.SetTheme(th)
	m.keymapOverlay.SetTheme(th)
	m.whatsNew.SetTheme(th)
	m.createPR.SetTheme(th)
	if m.prDetail != nil {
		m.prDetail.SetTheme(th)
	}
	if m.commitDetail != nil {
		m.commitDetail.SetTheme(th)
	}
}

// SetFocus changes the focused panel.
func (m *Model) SetFocus(f domain.FocusTarget) {
	m.previousFocus = m.focus
	m.focus = f
	m.syncStatus()
}

// Init kicks off startup discovery and auth bootstrap.
func (m *Model) Init() tea.Cmd {
	var cmdsOut []tea.Cmd

	m.logInfo("starting app", "root", m.deps.Root, "host", m.selectedHost())

	if m.deps.Discovery != nil {
		root := m.deps.Root
		if strings.TrimSpace(root) == "" {
			root = "."
		}
		m.logInfo("starting repo discovery", "root", root)
		cmdsOut = append(cmdsOut, cmds.DiscoverReposCmd(m.deps.Discovery, root))
	}
	if repo, ok := m.selectedRepo(); ok {
		cmdsOut = append(cmdsOut, m.loadRepoCmds(repo, false)...)
	}

	cmdsOut = append(cmdsOut, m.checkForUpdatesCmd())

	// Start spinner animations.
	cmdsOut = append(cmdsOut, m.preview.Init(), m.status.Init())

	return batch(cmdsOut...)
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	if mc := m.requestMergeStatus(); mc != nil {
		cmd = tea.Batch(cmd, mc)
	}
	return next, cmd
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case cmds.MergeStatusLoaded:
		return m, m.handleMergeStatusLoaded(msg)
	case mergeStatusRetry:
		m.markMergeStatusStale()
		return m, nil
	case tea.WindowSizeMsg:
		m.applyWindowSize(msg)
		// Also forward window size to active detail view.
		if m.currentView() == domain.PrimaryViewPRDetail && m.prDetail != nil {
			m.prDetail.Width = m.layout.Current.Width
			m.prDetail.Height = m.layout.Current.Height - 2
		}
		if m.currentView() == domain.PrimaryViewCommitDetail && m.commitDetail != nil {
			_, _ = m.commitDetail.Update(tea.WindowSizeMsg{Width: m.layout.Current.Width, Height: m.layout.Current.Height - 2})
		}
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	case prdetail.BackToDashboard:
		return m, m.handleBackToDashboard()
	case prdetail.OpenThemePicker:
		return m, m.openThemePicker()
	case prdetail.OpenFilePicker:
		return m, m.openFilePicker()
	case prdetail.OpenStackPicker:
		return m, m.openStackPicker()
	case prdetail.StackHop:
		return m, m.handleStackHop(msg)
	case prdetail.OpenLabelPicker:
		return m, m.openLabelPicker()
	case cmds.RepoLabelsLoaded, cmds.PRLabelsLoaded:
		m.handleLabelLists(msg)
		return m, nil
	case cmds.LabelsApplied:
		return m, m.handleLabelsApplied(msg)
	case ThemeSaved:
		return m, m.handleThemeSaved(msg)
	case WhatsNewLoaded:
		m.handleWhatsNewLoaded(msg)
		return m, nil
	case UpdateChecked:
		return m, m.handleUpdateChecked(msg)
	case updateCheckDue:
		return m, m.checkForUpdatesCmd()
	case stateSaveFailed:
		m.logWarn("could not save state", "what", msg.what, "err", msg.err)
		return m, nil
	case UpdateFinished:
		m.handleUpdateFinished(msg)
		return m, nil
	case prdetail.OpenBrowserFile:
		url := fileBrowserURL(m.selectedRepoForURL(msg.Repo), msg)
		return m, func() tea.Msg {
			if err := openURL(url); err != nil {
				return browserOpenFailed{URL: url, Err: err}
			}
			return nil
		}
	case prdetail.OpenBrowserPR:
		return m, openBrowserForPRCmd(m.selectedRepoForURL(msg.Repo), msg.Repo, msg.Number)
	case prdetail.OpenBrowserCI:
		return m, func() tea.Msg {
			if err := openURL(msg.URL); err != nil {
				return browserOpenFailed{URL: msg.URL, Err: err}
			}
			return nil
		}
	case prdetail.OpenCommitDetail:
		return m, m.handleOpenCommitDetail(msg)
	case prdetail.BackToPRDetail:
		return m, m.handleBackToPRDetail()
	case prdetail.ToggleKeymapOverlayMsg:
		return m, m.toggleKeymapOverlay()
	case prdetail.CustomKey:
		return m, m.runCustomInPRDetail(msg.Key)
	case customcmd.FinishedMsg:
		m.handleCustomFinished(msg)
		return m, nil
	case prdetail.OpenBrowserCommit:
		return m, func() tea.Msg {
			url := fmt.Sprintf("https://%s/%s/commit/%s", msg.Repo.Host, msg.Repo.FullName, msg.SHA)
			if err := openURL(url); err != nil {
				return browserOpenFailed{URL: url, Err: err}
			}
			return nil
		}
	case prdetail.CopyCommitPermalink:
		return m, func() tea.Msg {
			if err := clipboard.WriteAll(msg.URL); err != nil {
				m.log.Error("clipboard write failed", "err", err)
			}
			return nil
		}
	case prdetail.CopyCommitSHA:
		return m, func() tea.Msg {
			if err := clipboard.WriteAll(msg.SHA); err != nil {
				m.log.Error("clipboard write failed", "err", err)
			}
			return nil
		}
	case cmds.PRDetailLoaded:
		// Always route to prDetail if it exists, even when the dashboard is the
		// active view. If the user ESCs before an in-flight response arrives, the
		// data is still stored so same-PR reuse shows it immediately on reopen.
		if m.prDetail != nil {
			next, cmd := m.prDetail.Update(msg)
			m.prDetail = next
			if msg.Err == nil {
				m.refreshBareViewedSummary(msg.Repo, msg.Number)
			}
			m.syncStatus()
			return m, cmd
		}
		return m, nil
	case cmds.DiffLoaded:
		// Same rationale as PRDetailLoaded above.
		if m.prDetail != nil {
			next, cmd := m.prDetail.Update(msg)
			m.prDetail = next
			m.syncStatus()
			return m, cmd
		}
		return m, nil
	case cmds.CommitsLoaded:
		if m.prDetail != nil {
			next, cmd := m.prDetail.Update(msg)
			m.prDetail = next
			m.syncStatus()
			return m, cmd
		}
		return m, nil
	case cmds.CommitDiffLoaded:
		if m.commitDetail != nil {
			next, cmd := m.commitDetail.Update(msg)
			m.commitDetail = next
			m.syncStatus()
			return m, cmd
		}
		return m, nil
	case cmds.CommentPosted, cmds.CommentFailed:
		if m.prDetail != nil {
			next, cmd := m.prDetail.Update(msg)
			m.prDetail = next
			m.syncStatus()
			return m, cmd
		}
		return m, nil
	case prdetail.CINoticeClearMsg, prdetail.CIRefreshMsg:
		// Delayed follow-ups of a re-run: deliver them even if the user has
		// gone back to the dashboard, or a notice would stick and the checks
		// stay stale when the same PR (and model) is reopened.
		if m.prDetail != nil {
			next, cmd := m.prDetail.Update(msg)
			m.prDetail = next
			m.syncStatus()
			return m, cmd
		}
		return m, nil
	case cmds.MergeableChecked, cmds.MergePRMsg, cmds.PRStateChangedMsg, cmds.PRUpdated, cmds.UpdateBranchMsg,
		cmds.CILogLoaded, cmds.CIRerunMsg:
		if m.prDetail != nil {
			next, cmd := m.prDetail.Update(msg)
			m.prDetail = next
			m.syncStatus()
			switch stateMsg := msg.(type) {
			case cmds.MergePRMsg:
				if stateMsg.Err == nil {
					if repo, ok := m.findRepoByFullName(stateMsg.Repo); ok && m.deps.Dashboard != nil {
						_ = m.deps.Dashboard.InvalidateRepo(context.Background(), repo)
					}
				}
			case cmds.PRStateChangedMsg:
				if stateMsg.Err == nil {
					if repo, ok := m.findRepoByFullName(stateMsg.Repo); ok && m.deps.Dashboard != nil {
						_ = m.deps.Dashboard.InvalidateRepo(context.Background(), repo)
					}
				}
			case cmds.PRUpdated:
				if stateMsg.Err == nil {
					if repo, ok := m.findRepoByFullName(stateMsg.Repo); ok && m.deps.Dashboard != nil {
						_ = m.deps.Dashboard.InvalidateRepo(context.Background(), repo)
					}
				}
			case cmds.UpdateBranchMsg:
				if stateMsg.Err == nil {
					if repo, ok := m.findRepoByHostAndFullName(stateMsg.Host, stateMsg.Repo); ok && m.deps.Dashboard != nil {
						_ = m.deps.Dashboard.InvalidateRepo(context.Background(), repo)
					}
				}
			case cmds.CIRerunMsg:
				if stateMsg.Err == nil {
					if repo, ok := m.findRepoByHostAndFullName(stateMsg.Host, stateMsg.Repo); ok && m.deps.Dashboard != nil {
						_ = m.deps.Dashboard.InvalidateRepo(context.Background(), repo)
					}
				}
			}
			return m, cmd
		}
		return m, nil
	case cmds.CreatePRFormData:
		if m.createPR != nil && m.createPR.Active() {
			cmd := m.createPR.SetFormData(msg)
			m.syncStatus()
			return m, cmd
		}
		return m, nil
	case createpr.SubmitMsg:
		if m.createPR != nil && m.createPR.Active() {
			params, err := m.createPR.Submit()
			if err != nil {
				m.createPR.SetError(err)
				m.syncStatus()
				return m, nil
			}
			m.createPR.SetSubmitting()
			m.syncStatus()
			return m, cmds.CreatePRCmd(m.deps.PR, params)
		}
		return m, nil
	case cmds.PRCreated:
		if m.createPR != nil && m.createPR.Active() {
			if msg.Err != nil {
				m.createPR.SetError(msg.Err)
				m.syncStatus()
				return m, nil
			}
			m.createPR.Close()
			// Open the newly created PR in detail view.
			repo, _ := m.selectedRepo()
			if repo.FullName == "" {
				repo = domain.Repository{Host: m.selectedHost(), FullName: msg.Repo}
			}
			return m, m.openPRDetailForSummary(msg.Summary, repo)
		}
		return m, nil
	case createpr.CancelMsg:
		if m.createPR != nil {
			m.createPR.Close()
		}
		m.syncStatus()
		return m, nil
	default:
		// Always route unknown messages through applyMessage so dashboard state
		// (preview debounce, background loads) continues updating regardless of
		// which view is active. PR-detail-specific messages (PRDetailLoaded,
		// DiffLoaded, CommentPosted, CommentFailed) have explicit cases above.
		// Also forward to prDetail while it is the active view so compose-internal
		// messages (submitComposeMsg, openEditorComposeMsg, editorDoneMsg,
		// composeSuccessDismissMsg) reach it. The view guard prevents prDetail's
		// spinner from ticking forever after the user navigates back to the dashboard.
		var outCmds []tea.Cmd
		if m.createPR != nil && m.createPR.Active() {
			cmd := m.createPR.Update(msg)
			outCmds = append(outCmds, cmd)
		}
		if m.prDetail != nil && m.currentView() == domain.PrimaryViewPRDetail {
			next, cmd := m.prDetail.Update(msg)
			m.prDetail = next
			m.syncStatus()
			outCmds = append(outCmds, cmd)
		}
		if m.commitDetail != nil && m.currentView() == domain.PrimaryViewCommitDetail {
			next, cmd := m.commitDetail.Update(msg)
			m.commitDetail = next
			m.syncStatus()
			outCmds = append(outCmds, cmd)
		}
		outCmds = append(outCmds, m.applyMessage(msg))
		return m, tea.Batch(outCmds...)
	}
}

func (m *Model) View() string {
	return m.paintBase(m.viewFrame())
}

// paintBase fills every row of frame with the theme's Base colour, when the
// theme paints a background and the terminal has at least 256 colours. On
// 16-colour terminals Base would land on one of the user's own colours.
func (m *Model) paintBase(frame string) string {
	th := m.theme
	if th == nil || !th.PaintBackground || m.deps.TerminalBackground || m.layout.Width <= 0 {
		return frame
	}
	if p := lipgloss.ColorProfile(); p == termenv.ANSI || p == termenv.Ascii {
		return frame
	}
	lines := strings.Split(frame, "\n")
	for i, line := range lines {
		lines[i] = theme.PaintRow(th.Base, m.layout.Width, line)
	}
	return strings.Join(lines, "\n")
}

func (m *Model) viewFrame() string {
	defer m.log.Timer("render root view", "view", string(m.currentView()))()
	if m.filePicking() || m.labelPicking() {
		return m.palette.ViewOverStatus(m.diffViewBody(), m.status.View())
	}
	if m.state.Search.OverlayOpen && !m.palette.IsThemePick() {
		body, status := m.renderDashboardParts()
		return m.palette.ViewOverStatus(body, status)
	}

	var bg string
	switch m.currentView() {
	case domain.PrimaryViewPRDetail:
		if m.prDetail != nil {
			// PR detail renders content in a rect of width × (height - 2).
			// The "- 2" leaves exactly 2 rows for the shared status bar at the bottom.
			// This matches composeBody's contentH = height - 2.
			body := m.prDetail.View()
			status := m.status.View()
			if strings.TrimSpace(body) == "" {
				bg = status
			} else if strings.TrimSpace(status) == "" {
				bg = body
			} else {
				bg = body + "\n" + status
			}
		} else {
			bg = m.renderDashboard()
		}
	case domain.PrimaryViewCommitDetail:
		if m.commitDetail != nil {
			body := m.commitDetail.View()
			status := m.status.View()
			if strings.TrimSpace(body) == "" {
				bg = status
			} else if strings.TrimSpace(status) == "" {
				bg = body
			} else {
				bg = body + "\n" + status
			}
		} else {
			bg = m.renderDashboard()
		}
	default:
		bg = m.renderDashboard()
	}

	if m.themePicking() {
		return m.palette.ViewOver(bg)
	}
	if m.stackPicker.Visible {
		return m.stackPicker.ViewOver(bg)
	}
	if m.keymapOverlay.Visible {
		return m.keymapOverlay.ViewOver(bg)
	}
	if m.whatsNew.Visible {
		return m.whatsNew.ViewOver(bg)
	}
	return bg
}

func (m *Model) State() domain.AppState {
	copied := m.state
	copied.Repos.Discovered = append([]domain.Repository(nil), m.state.Repos.Discovered...)
	if m.state.Repos.SelectedRepo != nil {
		repo := *m.state.Repos.SelectedRepo
		copied.Repos.SelectedRepo = &repo
	}
	if m.state.Dashboard.PRsByTab != nil {
		copied.Dashboard.PRsByTab = make(map[domain.DashboardTab][]domain.PullRequestSummary, len(m.state.Dashboard.PRsByTab))
		for tab, prs := range m.state.Dashboard.PRsByTab {
			copied.Dashboard.PRsByTab[tab] = append([]domain.PullRequestSummary(nil), prs...)
		}
	}
	copied.Dashboard.RecentlyViewed = append([]domain.ViewedPRRecord(nil), m.state.Dashboard.RecentlyViewed...)
	if m.state.Dashboard.Preview != nil {
		preview := *m.state.Dashboard.Preview
		copied.Dashboard.Preview = &preview
	}
	if m.state.Dashboard.LastRefreshAt != nil {
		copied.Dashboard.LastRefreshAt = make(map[domain.DashboardTab]time.Time, len(m.state.Dashboard.LastRefreshAt))
		for tab, ts := range m.state.Dashboard.LastRefreshAt {
			copied.Dashboard.LastRefreshAt[tab] = ts
		}
	}
	if m.state.Dashboard.FreshnessByTab != nil {
		copied.Dashboard.FreshnessByTab = make(map[domain.DashboardTab]domain.Freshness, len(m.state.Dashboard.FreshnessByTab))
		for tab, freshness := range m.state.Dashboard.FreshnessByTab {
			copied.Dashboard.FreshnessByTab[tab] = freshness
		}
	}
	copied.Search.Results = append([]domain.SearchResult(nil), m.state.Search.Results...)
	if m.state.Jobs.InFlight != nil {
		copied.Jobs.InFlight = make(map[string]bool, len(m.state.Jobs.InFlight))
		for key, inFlight := range m.state.Jobs.InFlight {
			copied.Jobs.InFlight[key] = inFlight
		}
	}
	copied.Errors.Errors = append([]domain.AppError(nil), m.state.Errors.Errors...)
	if m.state.Errors.RateLimitReset != nil {
		reset := *m.state.Errors.RateLimitReset
		copied.Errors.RateLimitReset = &reset
	}
	return copied
}

func (m *Model) Layout() layout.LayoutState {
	return m.layout
}

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.customNotice != "" {
		m.customNotice = ""
		m.syncStatus()
	}
	// Keymap overlay takes priority when visible. Its Direct keys close it
	// and run straight away.
	if m.keymapOverlay.Visible {
		if key, ok := m.keymapOverlay.DirectKey(msg); ok {
			m.keymapOverlay.Visible = false
			switch key {
			case "T":
				return m, m.openThemePicker()
			case "ctrl+p":
				// In a PR or commit, the view's own ctrl+p decides: it
				// asks for the picker, or says why there are no files.
				if m.diffView() != nil {
					return m, m.forwardKey(msg)
				}
				return m, m.togglePalette()
			case "L":
				// PR detail's own L decides: it asks for the picker, or
				// says why labels can't be changed right now.
				if m.currentView() == domain.PrimaryViewPRDetail {
					return m, m.forwardKey(msg)
				}
				return m, nil
			case "W":
				return m, m.openWhatsNew()
			case "U":
				return m, m.startUpdate()
			}
		}
		m.keymapOverlay, _ = m.keymapOverlay.Update(msg)
		return m, nil
	}

	if m.whatsNew.Visible {
		m.whatsNew, _ = m.whatsNew.Update(msg)
		return m, nil
	}

	if m.updateConfirm {
		return m, m.handleUpdateConfirmKey(msg)
	}

	// Create PR overlay takes priority when active.
	if m.createPR != nil && m.createPR.Active() {
		cmd := m.createPR.Update(msg)
		return m, cmd
	}

	if m.stackPicker.Visible {
		return m, m.handleStackPickKey(msg)
	}
	// The theme picker can open over any view, so it routes its own keys.
	if m.themePicking() {
		return m, m.handleThemePickKey(msg)
	}
	if m.filePicking() {
		return m, m.handleFilePickKey(msg)
	}
	if m.labelPicking() {
		return m, m.handleLabelPickKey(msg)
	}

	// keymap.Dispatch is a dashboard-scoped concern. It understands the four
	// dashboard focus targets (repo panel, PR list, preview, command palette)
	// and maps keys to typed Actions that the root model then executes.
	//
	// PR detail is a separate view pushed onto the view stack. It has its own
	// internal focus axis (Files / CI / Content) that does not map to any
	// domain.FocusTarget, and it reuses keys that the dashboard keymap assigns
	// different meanings (e.g. esc → Quit on dashboard, esc → BackToDashboard
	// in PR detail; tab → CycleFocus on dashboard, tab → cycle sub-panels in
	// PR detail). Routing those keys through keymap.Dispatch would produce the
	// wrong actions.
	//
	// PRDetailModel.Update already contains complete, self-contained key
	// handling, so the right move is to forward directly and skip the
	// dashboard dispatcher altogether.
	if m.currentView() == domain.PrimaryViewPRDetail {
		return m, m.forwardKey(msg)
	}
	if m.currentView() == domain.PrimaryViewCommitDetail {
		return m, m.forwardKey(msg)
	}

	if m.focus != domain.FocusCmdPalette {
		if b, ok := m.customBinding(msg); ok {
			return m, m.runCustomOnDashboard(b)
		}
	}

	result := keymap.Dispatch(m.focus, msg)
	if isRootAction(result.Action) {
		return m, m.handleRootAction(result.Action)
	}
	return m, m.forwardKey(msg)
}

func (m *Model) handleRootAction(action keymap.Action) tea.Cmd {
	switch a := action.(type) {
	case keymap.ToggleCmdPalette:
		return m.togglePalette()
	case keymap.CloseCmdPalette:
		return m.closePalette()
	case keymap.CycleFocus:
		return m.cycleFocus(a.Direction)
	case keymap.TriggerRefresh:
		return m.refreshSelectedRepo(true)
	case keymap.OpenBrowser:
		return m.openBrowserForCurrentPR()
	case keymap.SelectPR:
		// Enter on PR list: select the PR and open detail.
		return m.handleSelectPRAndOpenDetail()
	case keymap.OpenPRDetail:
		return m.openPRDetail()
	case keymap.Quit:
		return tea.Quit
	case keymap.OpenDashboardFilter:
		return nil
	case keymap.ToggleKeymapOverlay:
		return m.toggleKeymapOverlay()
	case keymap.CreatePR:
		return m.openCreatePROverlay()
	case keymap.OpenThemePicker:
		return m.openThemePicker()
	case keymap.OpenStackPicker:
		return m.openStackPicker()
	case keymap.OpenWhatsNew:
		return m.openWhatsNew()
	case keymap.UpdatePho:
		return m.startUpdate()
	default:
		return nil
	}
}

func (m *Model) toggleKeymapOverlay() tea.Cmd {
	if m.keymapOverlay.Visible {
		m.keymapOverlay.Visible = false
		return nil
	}
	if m.themePicking() || m.whatsNew.Visible {
		return nil // ? from PR detail can arrive after T opened the picker
	}
	ctx := keymapoverlay.Context{
		View:   m.currentView(),
		Focus:  m.focus,
		Custom: m.customOverlayBindings(),
	}
	if m.currentView() == domain.PrimaryViewPRDetail && m.prDetail != nil {
		ctx.Tab = m.prDetail.ActiveTab()
		if m.prDetail.Detail != nil {
			ctx.PRState = m.prDetail.Detail.State
			ctx.Behind = m.prDetail.Detail.MergeState == "BEHIND"
		}
		ctx.DraftCount = m.prDetail.DraftCount()
		ctx.Checks = m.prDetail.ChecksActive()
		ctx.HasLastReview = m.prDetail.HasLastReview()
	}
	m.keymapOverlay.Groups = keymapoverlay.BuildBindings(ctx)
	m.keymapOverlay.Visible = true
	return nil
}

func (m *Model) forwardKey(msg tea.KeyMsg) tea.Cmd {
	if m.currentView() == domain.PrimaryViewPRDetail {
		if m.prDetail != nil {
			next, cmd := m.prDetail.Update(msg)
			m.prDetail = next
			m.syncStatus()
			return cmd
		}
		return nil
	}
	if m.currentView() == domain.PrimaryViewCommitDetail {
		if m.commitDetail != nil {
			next, cmd := m.commitDetail.Update(msg)
			m.commitDetail = next
			m.syncStatus()
			return cmd
		}
		return nil
	}

	switch m.focus {
	case domain.FocusCmdPalette:
		next, cmd := m.palette.Update(msg)
		m.palette = next
		m.syncPaletteState()
		return cmd
	case domain.FocusRepoPanel:
		if next, cmd := m.repoPanel.Update(msg); next != nil {
			if panel, ok := next.(*dashboard.RepoPanelModel); ok {
				m.repoPanel = panel
			}
			m.state.Repos.CursorIndex = m.repoPanel.Cursor
			m.syncStatus()
			return cmd
		}
		return nil
	case domain.FocusPRListPanel:
		if next, cmd := m.prList.Update(msg); next != nil {
			if panel, ok := next.(*dashboard.PRListPanelModel); ok {
				m.prList = panel
			}
			m.state.Dashboard.ActiveTab = m.prList.Active
			m.state.Dashboard.SelectedIndex = m.prList.Cursor
			m.syncStatus()
			return cmd
		}
		return nil
	case domain.FocusPreviewPanel:
		if next, cmd := m.preview.Update(msg); next != nil {
			if panel, ok := next.(*dashboard.PreviewPanelModel); ok {
				m.preview = panel
			}
			m.state.Dashboard.PreviewLoading = m.preview.Loading || m.preview.PendingFetch
			m.syncStatus()
			return cmd
		}
		return nil
	default:
		return nil
	}
}

func (m *Model) applyMessage(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case cmds.ViewerResolved:
		return m.handleViewerResolved(msg)
	case cmds.ReposDiscovered:
		return m.handleReposDiscovered(msg)
	case cmds.DashboardLoaded:
		return m.handleDashboardLoaded(msg)
	case cmds.InvolvingLoaded:
		return m.handleInvolvingLoaded(msg)
	case cmds.SearchTabLoaded:
		return m.handleSearchTabLoaded(msg)
	case cmds.PreviewLoaded:
		return m.handlePreviewLoaded(msg)
	case cmds.SearchIndexRebuilt:
		if msg.Err == nil && msg.Repo != "" {
			m.reappendOpenPRPages(msg.Repo)
		}
		return nil
	case cmds.RefreshStarted:
		m.state.Jobs.InFlight[msg.Key] = true
		m.syncStatus()
		return nil
	case cmds.RefreshFinished:
		delete(m.state.Jobs.InFlight, msg.Key)
		m.syncStatus()
		return nil
	case cmds.RefreshFailed:
		delete(m.state.Jobs.InFlight, msg.Key)
		m.logError("refresh failed", pholog.FieldJobKey, msg.Key, "err", msg.Err)
		m.recordError(domain.ErrorKindNetwork, msg.Err, "")
		m.syncStatus()
		return nil
	case dashboard.SelectRepoMsg:
		return m.handleSelectRepoMsg(msg)
	case dashboard.SelectPRMsg:
		return m.handleSelectPRMsg(msg)
	case dashboard.ChangeTabMsg:
		return m.handleChangeTabMsg(msg)
	case dashboard.PreviewFetchMsg:
		return m.handlePreviewFetchMsg(msg)
	case dashboard.PreviewLoadedMsg:
		return m.handlePreviewLoadedMsg(msg.Repo, msg.Number, msg.Preview, nil)
	case overlay.DispatchMsg:
		return m.handleOverlayDispatch(msg)
	case overlay.SelectRepo:
		if m.pendingPRNumber != 0 {
			return m.handleDeepLinkRepoPicked(msg.Repo)
		}
		return m.selectRepoByFullName(msg.Repo, false)
	case cmds.AllPRsPageLoaded:
		return m.handleAllPRsPage(msg)
	case cmds.OpenPRsPageLoaded:
		return m.handleOpenPRsPage(msg)
	case overlay.OpenPR:
		m.closePalette()
		return m.openPRDetailForJump(msg.Summary)
	case overlay.CloseCmdPalette:
		return m.closePalette()
	case browserOpenFailed:
		m.recordError(domain.ErrorKindNetwork, msg.Err, "")
		return nil
	case keymap.MoveRepoSelection, keymap.MovePRSelection, keymap.ScrollPreview, keymap.MovePaletteSelection, keymap.SelectRepo, keymap.SelectPR, keymap.ChangeTab, keymap.CycleFocus:
		// These are only expected when tests or future code send them directly.
		return nil
	default:
		return nil
	}
}

func (m *Model) handleViewerResolved(msg cmds.ViewerResolved) tea.Cmd {
	if msg.Err != nil {
		m.logError("viewer resolve failed", "host", msg.Host, "err", msg.Err)
		m.recordError(domain.ErrorKindAuth, msg.Err, m.selectedRepoName())
		return nil
	}
	m.clearErrors()
	m.state.Session.ViewerByHost[msg.Host] = msg.Login
	if m.prDetail != nil && m.prDetail.Repo.Host == msg.Host {
		m.prDetail.ViewerLogin = msg.Login
	}
	m.logDebug("viewer resolved", "host", msg.Host, "login", msg.Login)
	m.rebuildDashboardTabs()
	if repo, ok := m.selectedRepo(); ok && repo.Host == msg.Host && msg.Login != "" && m.deps.Dashboard != nil {
		m.syncStatus()
		return cmds.LoadInvolvingCmd(m.deps.Dashboard, repo, msg.Login, false)
	}
	m.syncStatus()
	return nil
}

func (m *Model) handleReposDiscovered(msg cmds.ReposDiscovered) tea.Cmd {
	if msg.Err != nil {
		m.logError("repo discovery failed", "root", m.deps.Root, "err", msg.Err)
		m.recordError(domain.ErrorKindDiscovery, msg.Err, "")
	}
	if len(msg.Repos) == 0 {
		m.state.Repos.Discovered = nil
		m.state.Repos.SelectedIndex = -1
		m.state.Repos.SelectedRepo = nil
		m.state.Repos.CursorIndex = 0
		m.state.Repos.OrderFrozen = false
		m.repoPanel.SetRepos(nil)
		m.resetRepoSelection()
		m.syncPaletteStats()
		m.syncStatus()
		return m.consumeInitialPR(nil)
	}

	repos := append([]domain.Repository(nil), msg.Repos...)
	m.repoPanel.SetRepos(repos)
	m.state.Repos.Discovered = append([]domain.Repository(nil), m.repoPanel.Repos...)
	m.state.Repos.OrderFrozen = m.repoPanel.OrderFrozen

	selected := m.state.Repos.SelectedRepo
	index := -1
	if selected != nil {
		index = findRepoIndex(m.state.Repos.Discovered, selected.FullName)
	}
	if index < 0 {
		index = 0
	}
	if index >= len(m.state.Repos.Discovered) {
		index = len(m.state.Repos.Discovered) - 1
	}

	if index >= 0 {
		cmd := m.selectRepoAt(index, m.repoPanel.Repos[index], false)
		m.state.Repos.LastScanAt = nowPtr(m.now())
		m.syncPaletteStats()
		m.syncStatus()
		var rebuild tea.Cmd
		if m.deps.Search != nil {
			rebuild = cmds.RebuildRepoIndexCmd(m.deps.Search, m.state.Repos.Discovered)
		}
		return batch(cmd, rebuild, m.consumeInitialPR(m.state.Repos.Discovered))
	}

	m.syncPaletteStats()
	m.syncStatus()
	if m.deps.Search != nil {
		return cmds.RebuildRepoIndexCmd(m.deps.Search, m.state.Repos.Discovered)
	}
	return nil
}

func (m *Model) handleDashboardLoaded(msg cmds.DashboardLoaded) tea.Cmd {
	repo, ok := m.selectedRepo()
	if !ok || !sameRepo(repo.FullName, msg.Repo) {
		return nil
	}

	if msg.Err != nil {
		m.logError("dashboard load failed", "repo", msg.Repo, "err", msg.Err)
		m.recordError(domain.ErrorKindNetwork, msg.Err, msg.Repo)
	}
	if isZeroDashboardSnapshot(msg.Snapshot) {
		return nil
	}

	if msg.Err == nil {
		m.clearErrors()
		// GitHub is reachable again, so let the All tab retry a failed page.
		m.openPages.failed = false
	}
	m.currentDashboard = msg.Snapshot
	m.hydratedRepos[msg.Repo] = struct{}{}
	m.state.Dashboard.LastRefreshAt[domain.TabMyPRs] = msg.Snapshot.FetchedAt
	m.state.Dashboard.FreshnessByTab[domain.TabMyPRs] = freshnessFor(msg.Err)
	m.state.Dashboard.FreshnessByTab[domain.TabNeedsReview] = freshnessFor(msg.Err)
	m.state.Dashboard.FreshnessByTab[domain.TabAll] = freshnessFor(msg.Err)
	m.rebuildDashboardTabs()
	m.syncPaletteStats()

	wasRefreshing := m.state.Jobs.InFlight[jobKey(msg.Repo, "dashboard")]
	delete(m.state.Jobs.InFlight, jobKey(msg.Repo, "dashboard"))
	m.logDebug("refresh completed", "repo", msg.Repo, "pr_count", len(msg.Snapshot.PRs), "err", msg.Err)
	m.syncStatus()

	var rebuild tea.Cmd
	if m.deps.Search != nil {
		rebuild = cmds.RebuildPRIndexCmd(m.deps.Search, repo, msg.Snapshot)
	}
	return batch(m.syncCurrentSelectionForce(wasRefreshing), rebuild, m.maybeLoadMoreOpenPRs())
}

func (m *Model) handleInvolvingLoaded(msg cmds.InvolvingLoaded) tea.Cmd {
	repo, ok := m.selectedRepo()
	if !ok || !sameRepo(repo.FullName, msg.Repo) {
		return nil
	}
	if msg.Err != nil {
		m.logError("involving load failed", "repo", msg.Repo, "err", msg.Err)
		m.recordError(domain.ErrorKindNetwork, msg.Err, msg.Repo)
	}
	if isZeroInvolvingSnapshot(msg.Snapshot) {
		return nil
	}

	if msg.Err == nil {
		m.clearErrors()
	}
	prev, hadPrev := m.currentSelectedPR()
	m.currentInvolving = msg.Snapshot
	m.involvingRepo = msg.Repo
	m.hydratedRepos[msg.Repo] = struct{}{}
	m.state.Dashboard.LastRefreshAt[domain.TabInvolving] = msg.Snapshot.FetchedAt
	m.state.Dashboard.FreshnessByTab[domain.TabInvolving] = freshnessFor(msg.Err)
	if isZeroDashboardSnapshot(m.currentDashboard) {
		m.rebuildStacks(m.allOpenPRs())
		m.regroupInvolving()
		m.prList.Active = m.state.Dashboard.ActiveTab
		m.restoreSelection(prev, hadPrev)
	} else {
		// Involving PRs can join or complete stacks, so every tab is
		// regrouped against the new stacks, Involving included.
		m.rebuildDashboardTabs()
	}
	m.syncPaletteStats()

	delete(m.state.Jobs.InFlight, jobKey(msg.Repo, "involving"))
	m.logDebug("refresh completed", "repo", msg.Repo, "pr_count", len(msg.Snapshot.PRs), "err", msg.Err)
	m.syncStatus()

	return m.syncCurrentSelection()
}

func (m *Model) handlePreviewLoaded(msg cmds.PreviewLoaded) tea.Cmd {
	if msg.Err != nil {
		m.logError("preview load failed", "pr", m.prSlug(msg.Repo, msg.Number), "err", msg.Err)
	} else {
		m.logDebug("preview loaded from service", "pr", m.prSlug(msg.Repo, msg.Number))
	}
	repo, ok := m.selectedRepo()
	if !ok {
		m.logDebug("preview dropped: no selected repo", "pr", m.prSlug(msg.Repo, msg.Number))
		return nil
	}
	if !sameRepo(repo.FullName, msg.Repo) {
		m.logDebug("preview dropped: repo mismatch", "selected", repo.FullName, "loaded", msg.Repo)
		return nil
	}
	current, ok := m.currentSelectedPR()
	if !ok {
		m.logDebug("preview dropped: no current PR", "loaded", m.prSlug(msg.Repo, msg.Number))
		return nil
	}
	if current.Number != msg.Number || !sameRepo(current.Repo, msg.Repo) {
		m.logDebug("preview dropped: PR mismatch", "current", m.prSlug(current.Repo, current.Number), "loaded", m.prSlug(msg.Repo, msg.Number))
		return nil
	}
	return m.handlePreviewLoadedMsg(msg.Repo, msg.Number, msg.Preview, msg.Err)
}

func (m *Model) handleSelectRepoMsg(msg dashboard.SelectRepoMsg) tea.Cmd {
	if msg.Index < 0 || msg.Index >= len(m.repoPanel.Repos) {
		return nil
	}
	selected := m.repoPanel.Repos[msg.Index]
	cmd := m.selectRepoAt(msg.Index, selected, false)
	// Move focus to the PR list panel after selecting a repo.
	m.focus = domain.FocusPRListPanel
	m.previousFocus = domain.FocusRepoPanel
	m.syncStatus()
	return cmd
}

func (m *Model) handleSelectPRAndOpenDetail() tea.Cmd {
	// openPRDetail now handles all state updates (preview, cursor, etc.).
	return m.openPRDetail()
}

func (m *Model) handleSelectPRMsg(msg dashboard.SelectPRMsg) tea.Cmd {
	if msg.Index < 0 {
		return nil
	}
	m.state.Dashboard.ActiveTab = msg.Tab
	m.state.Dashboard.SelectedIndex = msg.Index
	m.prList.Active = msg.Tab
	m.prList.Cursor = msg.Index
	m.prList.Scroll = clampScroll(msg.Index, m.prList.Scroll, len(m.currentPRsForTab(msg.Tab)))
	m.state.Dashboard.PreviewLoading = true
	derived := derivedPreview(msg.Summary)
	m.state.Dashboard.Preview = &derived
	next, cmd := m.preview.Update(msg)
	if panel, ok := next.(*dashboard.PreviewPanelModel); ok {
		m.preview = panel
	}
	m.state.Dashboard.PreviewLoading = m.preview.Loading || m.preview.PendingFetch
	m.syncStatus()
	return batch(cmd, m.maybeLoadMoreOpenPRs())
}

func (m *Model) handleChangeTabMsg(msg dashboard.ChangeTabMsg) tea.Cmd {
	m.state.Dashboard.ActiveTab = msg.Tab
	m.prList.Active = msg.Tab
	m.prList.Cursor = 0
	m.prList.Scroll = 0
	m.state.Dashboard.SelectedIndex = 0
	m.resetPreviewState()
	m.syncStatus()
	return batch(m.syncCurrentSelection(), m.maybeLoadMoreOpenPRs(), m.loadActiveSearchTabCmd(false))
}

func (m *Model) handlePreviewFetchMsg(msg dashboard.PreviewFetchMsg) tea.Cmd {
	// Always forward to preview panel to clear PendingFetch, regardless of whether
	// we proceed with the fetch. Without this, PendingFetch stays true permanently
	// after the debounce timer fires, and future SelectPRMsgs never start a new timer.
	next, _ := m.preview.Update(msg)
	if panel, ok := next.(*dashboard.PreviewPanelModel); ok {
		m.preview = panel
	}

	repo, ok := m.selectedRepo()
	if !ok {
		m.logDebug("preview fetch skipped: no selected repo", "fetch_repo", msg.Repo, "fetch_number", msg.Number)
		return nil
	}
	if !sameRepo(repo.FullName, msg.Repo) {
		m.logDebug("preview fetch skipped: repo mismatch", "selected", repo.FullName, "fetch_repo", msg.Repo)
		return nil
	}
	current, ok := m.currentSelectedPR()
	if !ok {
		m.logDebug("preview fetch skipped: no current PR", "fetch_repo", msg.Repo, "fetch_number", msg.Number)
		return nil
	}
	if current.Number != msg.Number || !sameRepo(current.Repo, msg.Repo) {
		m.logDebug("preview fetch skipped: PR mismatch", "current", m.prSlug(current.Repo, current.Number), "fetch", m.prSlug(msg.Repo, msg.Number))
		return nil
	}
	if m.deps.Dashboard == nil {
		m.logDebug("preview fetch skipped: no dashboard service")
		return nil
	}
	m.logDebug("preview fetch starting", "pr", m.prSlug(msg.Repo, msg.Number), "host", repo.Host, "repo_full_name", repo.FullName)
	key := jobKey(msg.Repo, "preview")
	m.state.Jobs.InFlight[key] = true
	m.syncStatus()
	return cmds.LoadPreviewCmd(m.deps.Dashboard, repo.FullName, msg.Number, repo.Host, msg.Force)
}

func (m *Model) handlePreviewLoadedMsg(repo string, number int, preview domain.PRPreviewSnapshot, err error) tea.Cmd {
	currentRepo, ok := m.selectedRepo()
	if !ok {
		m.logDebug("preview msg dropped: no selected repo", "pr", m.prSlug(repo, number))
		return nil
	}
	if !sameRepo(currentRepo.FullName, repo) {
		m.logDebug("preview msg dropped: repo mismatch", "selected", currentRepo.FullName, "loaded", repo)
		return nil
	}
	current, ok := m.currentSelectedPR()
	if !ok {
		m.logDebug("preview msg dropped: no current PR", "loaded", m.prSlug(repo, number))
		return nil
	}
	if current.Number != number || !sameRepo(current.Repo, repo) {
		m.logDebug("preview msg dropped: PR mismatch", "current", m.prSlug(current.Repo, current.Number), "loaded", m.prSlug(repo, number))
		return nil
	}
	delete(m.state.Jobs.InFlight, jobKey(repo, "preview"))
	m.state.Dashboard.PreviewLoading = false
	if err != nil {
		m.logError("preview load error", "pr", m.prSlug(repo, number), "err", err)
		m.recordError(domain.ErrorKindNetwork, err, repo)
	}
	if isZeroPreviewSnapshot(preview) {
		m.logDebug("preview snapshot is empty", "pr", m.prSlug(repo, number))
		return nil
	}
	m.logDebug("applying preview snapshot", "pr", m.prSlug(repo, number))
	if err == nil {
		m.clearErrors()
	}
	next, cmd := m.preview.Update(dashboard.PreviewLoadedMsg{
		Repo:    repo,
		Number:  number,
		Preview: preview,
	})
	if panel, ok := next.(*dashboard.PreviewPanelModel); ok {
		m.preview = panel
	}
	m.state.Dashboard.PreviewLoading = m.preview.Loading || m.preview.PendingFetch
	previewCopy := preview
	m.state.Dashboard.Preview = &previewCopy
	m.state.Dashboard.FreshnessByTab[m.state.Dashboard.ActiveTab] = freshnessFor(err)
	m.syncStatus()
	return cmd
}

func (m *Model) handleOverlayDispatch(msg overlay.DispatchMsg) tea.Cmd {
	var out []tea.Cmd
	for _, item := range msg.Messages {
		if item == nil {
			continue
		}
		if cmd := m.applyMessage(item); cmd != nil {
			out = append(out, cmd)
		}
	}
	return batch(out...)
}

func (m *Model) togglePalette() tea.Cmd {
	if m.state.Search.OverlayOpen {
		return m.closePalette()
	}
	m.previousFocus = m.focus
	m.state.Search.OverlayOpen = true
	m.focus = domain.FocusCmdPalette
	m.palette = overlay.NewModel(m.deps.Search)
	m.palette.SetTheme(m.theme)
	m.palette.SetActiveRepo(m.selectedRepoName())
	// Apply current terminal size so View() renders immediately (not blank).
	m.palette, _ = m.palette.Update(tea.WindowSizeMsg{Width: m.layout.Width, Height: m.layout.Height})
	m.syncPaletteStats()
	m.palette.RefreshResults()
	m.syncStatus()
	return m.startJumpHydrationIfNeeded()
}

func (m *Model) closePalette() tea.Cmd {
	if number := m.pendingPRNumber; number != 0 {
		m.pendingPRNumber = 0
		m.logDebug("deeplink cancelled", "pr", number)
	}
	m.closeOverlay()
	return nil
}

// closeOverlay hides the palette and gives focus back, without the deep-link
// cancellation closePalette does for the repo picker.
func (m *Model) closeOverlay() {
	m.state.Search.OverlayOpen = false
	if m.previousFocus == "" {
		m.focus = domain.FocusRepoPanel
	} else {
		m.focus = m.previousFocus
	}
	m.syncStatus()
}

func (m *Model) cycleFocus(direction keymap.CycleDirection) tea.Cmd {
	if m.state.Search.OverlayOpen {
		return nil
	}
	idx := max(indexOfFocus(m.focus), 0)
	switch direction {
	case keymap.FocusPrev:
		idx--
	default:
		idx++
	}
	if idx < 0 {
		idx = len(dashboardFocusCycle) - 1
	}
	if idx >= len(dashboardFocusCycle) {
		idx = 0
	}
	m.focus = dashboardFocusCycle[idx]
	m.syncStatus()
	return nil
}

func (m *Model) refreshSelectedRepo(force bool) tea.Cmd {
	repo, ok := m.selectedRepo()
	if !ok {
		return nil
	}

	m.logDebug("refresh initiated", "repo", repo.FullName, "force", force)

	// We do NOT clear PR data. if refresh fails, stale data remains visible
	// which is better than showing nothing maybe.
	m.state.Jobs.InFlight[jobKey(repo.FullName, "dashboard")] = true
	m.state.Jobs.InFlight[jobKey(repo.FullName, "recent")] = true
	if viewer := m.state.Session.ViewerByHost[repo.Host]; viewer != "" {
		m.state.Jobs.InFlight[jobKey(repo.FullName, "involving")] = true
	}

	// A manual refresh starts the All tab over from the first page, which
	// also clears a failed page load so it can be retried.
	if force {
		m.openPages.reset(repo.FullName)
		m.syncOpenPRsPaging()
	}

	// Trigger status bar update to show loading spinner
	m.syncStatus()

	return batch(append(m.loadRepoCmds(repo, force), m.loadActiveSearchTabCmd(force))...)
}

func (m *Model) selectRepoByFullName(fullName string, force bool) tea.Cmd {
	index := findRepoIndex(m.state.Repos.Discovered, fullName)
	if index < 0 {
		return nil
	}
	return m.selectRepoAt(index, m.repoPanel.Repos[index], force)
}

func (m *Model) selectRepoAt(index int, repo domain.Repository, force bool) tea.Cmd {
	if index < 0 {
		return nil
	}
	current, ok := m.selectedRepo()
	if ok && sameRepo(current.FullName, repo.FullName) && m.state.Repos.SelectedIndex == index {
		return nil
	}

	m.logDebug("selecting repo", "index", index, "repo", repo.FullName, "path", repo.LocalPath)

	selected := repo
	m.state.Repos.SelectedIndex = index
	m.state.Repos.SelectedRepo = &selected
	m.state.Repos.CursorIndex = index
	m.repoPanel.ActiveIndex = index
	m.repoPanel.Cursor = index
	m.state.Session.ActiveHost = repoHost(repo)

	m.state.Dashboard.ActiveTab = currentTabOrDefault(m.state.Dashboard.ActiveTab)
	m.prList.Active = m.state.Dashboard.ActiveTab
	m.prList.Cursor = 0
	m.prList.Scroll = 0
	m.state.Dashboard.SelectedIndex = 0
	m.resetDashboardsForRepo()
	m.clearSearchTabs()
	m.openPages.reset(repo.FullName)
	m.prList.Paging = dashboard.PageStatus{}
	m.resetPreviewState()
	m.loadViewedHistory(repo)
	m.palette.SetActiveRepo(repo.FullName)
	m.syncPaletteStats()
	m.syncStatus()

	cmdsOut := []tea.Cmd{}
	if m.deps.Viewer != nil && repo.Host != "" {
		cmdsOut = append(cmdsOut, cmds.ResolveViewerCmd(m.deps.Viewer, repo.Host))
	}
	// Always use cache first (force=false). The stale-while-revalidate
	// mechanism will schedule a background refresh if data is stale.
	cmdsOut = append(cmdsOut, m.loadRepoCmds(repo, false)...)
	cmdsOut = append(cmdsOut, m.loadActiveSearchTabCmd(false))
	return batch(cmdsOut...)
}

func (m *Model) loadRepoCmds(repo domain.Repository, force bool) []tea.Cmd {
	if m.deps.Dashboard == nil {
		return nil
	}
	out := []tea.Cmd{cmds.LoadDashboardCmd(m.deps.Dashboard, repo, force)}
	if viewer := m.state.Session.ViewerByHost[repo.Host]; viewer != "" {
		out = append(out, cmds.LoadInvolvingCmd(m.deps.Dashboard, repo, viewer, force))
	}
	return out
}

func (m *Model) syncCurrentSelection() tea.Cmd {
	return m.syncCurrentSelectionForce(false)
}

func (m *Model) syncCurrentSelectionForce(force bool) tea.Cmd {
	current, ok := m.currentSelectedPR()
	if !ok {
		m.logDebug("no PR selected for preview", "active_tab", string(m.prList.Active), "my_prs_count", len(m.currentPRsForTab(domain.TabMyPRs)), "needs_review_count", len(m.currentPRsForTab(domain.TabNeedsReview)))
		m.resetPreviewState()
		m.syncStatus()
		return nil
	}
	m.logDebug("sync preview", "pr", m.prSlug(current.Repo, current.Number), "tab", string(m.prList.Active), "force", force)
	m.state.Dashboard.SelectedIndex = m.prList.Cursor
	m.state.Dashboard.PreviewLoading = true
	derived := derivedPreview(current)
	m.state.Dashboard.Preview = &derived
	next, cmd := m.preview.Update(dashboard.SelectPRMsg{
		Tab:     m.prList.Active,
		Index:   m.prList.Cursor,
		Repo:    current.Repo,
		Number:  current.Number,
		Summary: current,
		Force:   force,
	})
	if panel, ok := next.(*dashboard.PreviewPanelModel); ok {
		m.preview = panel
	}
	m.state.Dashboard.PreviewLoading = m.preview.Loading || m.preview.PendingFetch
	m.syncStatus()
	return cmd
}

func (m *Model) applyWindowSize(msg tea.WindowSizeMsg) {
	m.layout = m.layout.Update(msg)
	bodyH := m.bodyHeight()
	m.repoPanel.SetRect(m.layout.Current.Repo, bodyH-repoLogoPanelHeight(m.layout.Current.Repo, bodyH))
	m.prList.SetRect(m.layout.Current.PR, bodyH)
	m.preview.SetRect(m.layout.Current.Preview, bodyH-2)
	m.status.SetRect(m.layout.Current.Width)
	m.palette, _ = m.palette.Update(msg)
	m.keymapOverlay.SetSize(msg.Width, msg.Height)
	m.stackPicker.SetSize(msg.Width, msg.Height)
	m.whatsNew.SetSize(msg.Width, msg.Height)
	m.syncPaletteStats()
	m.syncStatus()
}

func (m *Model) syncPanels() {
	if m.repoPanel == nil {
		m.repoPanel = dashboard.NewRepoPanelModel(nil)
	}
	if m.prList == nil {
		m.prList = dashboard.NewPRListPanelModel()
	}
	if m.preview == nil {
		m.preview = m.newPreviewPanel()
	}
	if m.status == nil {
		m.status = dashboard.NewStatusBarModel()
	}
}

func (m *Model) syncStatus() {
	m.status.Focus = m.focus
	m.status.Mode = ""
	m.status.Loading = len(m.state.Jobs.InFlight) > 0 || m.state.Dashboard.PreviewLoading
	m.status.Freshness = m.state.Dashboard.FreshnessByTab[m.state.Dashboard.ActiveTab]
	m.status.Errors = m.state.Errors
	m.status.CurrentTab = m.state.Dashboard.ActiveTab
	if repo, ok := m.selectedRepo(); ok {
		m.status.SelectedRepo = repo.FullName
	} else {
		m.status.SelectedRepo = ""
	}
	m.status.Stacked = false
	if sel, ok := m.currentSelectedPR(); ok {
		m.status.Stacked = m.stacks.Lookup(sel.Repo, sel.Number) != nil
	}
	if m.stackPicker.Visible {
		m.status.HintOverride = stackPickHint
	} else if m.themePicking() {
		m.status.HintOverride = themePickHint
	} else if m.filePicking() {
		m.status.HintOverride = filePickHint
	} else if m.labelPicking() {
		m.status.HintOverride = labelPickHint
	} else if m.updateConfirm {
		m.status.HintOverride = m.updateConfirmHint()
	} else if m.createPR != nil && m.createPR.Active() {
		m.status.HintOverride = "Tab: Next field   ←/→: Change option   Ctrl+S: Create PR   Esc: Cancel"
	} else if m.currentView() == domain.PrimaryViewPRDetail && m.prDetail != nil {
		m.status.HintOverride = m.prDetail.StatusHint()
		m.status.Mode = m.prDetail.StatusMode()
	} else if m.currentView() == domain.PrimaryViewCommitDetail && m.commitDetail != nil {
		m.status.HintOverride = m.commitDetail.StatusHint()
	} else {
		m.status.HintOverride = ""
	}
	m.status.Notice = ""
	if m.currentView() == domain.PrimaryViewDashboard && m.status.HintOverride == "" &&
		m.focus != domain.FocusCmdPalette {
		m.status.Notice = m.notice()
	}
	m.syncPRDetailSearchStatus()
}

// syncPRDetailSearchStatus shows the PR detail search in the status bar. A
// picker open over PR detail owns the bar, so the search waits until it
// closes.
func (m *Model) syncPRDetailSearchStatus() {
	if m.currentView() != domain.PrimaryViewPRDetail || m.prDetail == nil || m.state.Search.OverlayOpen {
		m.status.SetSearchState("", 0, 0)
		return
	}
	query, matchIndex, matchCount, active := m.prDetail.SearchStatusState()
	if !active {
		m.status.SetSearchState("", 0, 0)
		return
	}
	m.status.SetSearchState(query, matchIndex, matchCount)
}

// ViewStack methods

func (m *Model) pushView(v domain.PrimaryView) {
	// Guard: prevent double-push of the same view.
	if m.currentView() == v {
		return
	}
	m.viewStack = append(m.viewStack, v)
}

func (m *Model) popView() domain.PrimaryView {
	if len(m.viewStack) <= 1 {
		return m.viewStack[0]
	}
	m.viewStack = m.viewStack[:len(m.viewStack)-1]
	return m.viewStack[len(m.viewStack)-1]
}

func (m *Model) currentView() domain.PrimaryView {
	return m.viewStack[len(m.viewStack)-1]
}

func (m *Model) syncPaletteStats() {
	m.palette.SetActiveRepo(m.selectedRepoName())
}

func (m *Model) syncPaletteState() {
	m.state.Search.OverlayOpen = m.focus == domain.FocusCmdPalette
	m.syncPaletteStats()
}

func (m *Model) resetDashboardsForRepo() {
	// Do NOT clear PR data — stale cache should remain visible while fresh data loads.
	// Only reset per-repo transient state.
	m.state.Dashboard.SelectedIndex = 0
	m.state.Dashboard.Preview = nil
	m.state.Dashboard.PreviewLoading = false
	// Clear tab counts and freshness — these are per-repo and will be
	// repopulated when DashboardLoaded messages arrive from the cache.
	m.state.Dashboard.TotalCount = 0
	m.state.Dashboard.Truncated = false
}

// newPreviewPanel builds a preview panel with the current theme, size and
// stacks.
func (m *Model) newPreviewPanel() *dashboard.PreviewPanelModel {
	p := dashboard.NewPreviewPanelModel()
	p.SetTheme(m.theme)
	p.SetRect(m.layout.Current.Preview, m.bodyHeight()-2)
	p.SetStacks(m.stacks)
	p.SetHighlights(m.highlights)
	p.SetMergeStatus(m.mergeStatus)
	return p
}

func (m *Model) resetPreviewState() {
	if m.preview == nil {
		m.preview = m.newPreviewPanel()
	} else {
		m.preview.Reset()
	}
	m.state.Dashboard.Preview = nil
	m.state.Dashboard.PreviewLoading = false
}

func (m *Model) resetRepoSelection() {
	m.repoPanel.ActiveIndex = -1
	m.repoPanel.Cursor = 0
	m.state.Repos.SelectedIndex = -1
	m.state.Repos.SelectedRepo = nil
	m.state.Repos.CursorIndex = 0
	m.resetDashboardsForRepo()
	m.resetPreviewState()
	m.syncStatus()
}

func (m *Model) selectedRepo() (domain.Repository, bool) {
	if m.state.Repos.SelectedRepo == nil {
		return domain.Repository{}, false
	}
	return *m.state.Repos.SelectedRepo, true
}

func (m *Model) selectedRepoName() string {
	if repo, ok := m.selectedRepo(); ok {
		return repo.FullName
	}
	return ""
}

func (m *Model) selectedRepoForURL(fallback string) domain.Repository {
	if repo, ok := m.selectedRepo(); ok {
		if fallback != "" && !sameRepo(repo.FullName, fallback) {
			return domain.Repository{Host: repoHost(repo), FullName: fallback}
		}
		return repo
	}
	if fallback != "" {
		return domain.Repository{Host: m.selectedHost(), FullName: fallback}
	}
	return domain.Repository{Host: m.selectedHost()}
}

func (m *Model) selectedHost() string {
	host := strings.TrimSpace(m.state.Session.ActiveHost)
	if host != "" {
		return host
	}
	if host = strings.TrimSpace(m.deps.Host); host != "" {
		return host
	}
	return "github.com"
}

func (m *Model) currentPRsForTab(tab domain.DashboardTab) []domain.PullRequestSummary {
	return append([]domain.PullRequestSummary(nil), m.state.Dashboard.PRsByTab[tab]...)
}

func (m *Model) rebuildDashboardTabs() {
	if isZeroDashboardSnapshot(m.currentDashboard) {
		return
	}
	viewer := ""
	if repo, ok := m.selectedRepo(); ok {
		viewer = m.state.Session.ViewerByHost[repo.Host]
	}
	prev, hadPrev := m.currentSelectedPR()

	// My PRs and Needs Review are classified from every loaded open PR, so
	// pages loaded by the All tab also fill them in for repos with >100 open.
	open := m.allOpenPRs()
	_, hasMore := m.nextOpenPRsPage()
	total := m.currentDashboard.TotalCount
	classified := m.classifier.Classify(viewer, open)
	m.rebuildStacks(open)
	m.state.Dashboard.PRsByTab[domain.TabMyPRs] = m.groupStacks(classified[domain.TabMyPRs])
	m.state.Dashboard.PRsByTab[domain.TabNeedsReview] = m.groupStacks(classified[domain.TabNeedsReview])
	m.state.Dashboard.PRsByTab[domain.TabAll] = m.groupStacks(open)
	m.regroupInvolving() // new pages can complete a stack that Involving shows part of
	m.regroupSearchTabs()
	m.state.Dashboard.TotalCount = total
	m.state.Dashboard.Truncated = hasMore
	for _, tab := range []domain.DashboardTab{domain.TabMyPRs, domain.TabNeedsReview, domain.TabAll} {
		m.state.Dashboard.LastRefreshAt[tab] = m.currentDashboard.FetchedAt
		m.prList.SetTabSnapshot(tab, m.state.Dashboard.PRsByTab[tab], total, hasMore)
	}
	m.prList.SetTabScanned(domain.TabMyPRs, len(open))
	m.prList.SetTabScanned(domain.TabNeedsReview, len(open))
	m.syncOpenPRsPaging()

	// Build Recent tab from per-repo viewed history.
	recent, lastViewed := m.recentTabPRs()
	m.state.Dashboard.PRsByTab[domain.TabRecent] = recent
	m.prList.SetTabSnapshot(domain.TabRecent, recent, len(recent), false)
	if !lastViewed.IsZero() {
		m.state.Dashboard.LastRefreshAt[domain.TabRecent] = lastViewed
		m.state.Dashboard.FreshnessByTab[domain.TabRecent] = domain.FreshnessFresh
	} else {
		m.state.Dashboard.LastRefreshAt[domain.TabRecent] = time.Time{}
		m.state.Dashboard.FreshnessByTab[domain.TabRecent] = domain.FreshnessFresh
	}

	m.prList.Active = m.state.Dashboard.ActiveTab
	m.restoreSelection(prev, hadPrev)
	m.markMergeStatusStale()
}

func (m *Model) recentTabPRs() ([]domain.PullRequestSummary, time.Time) {
	repo, ok := m.selectedRepo()
	if !ok {
		return nil, time.Time{}
	}
	out := make([]domain.PullRequestSummary, 0, len(m.state.Dashboard.RecentlyViewed))
	var latestView time.Time
	for _, r := range m.state.Dashboard.RecentlyViewed {
		if sameRepo(r.Repo, repo.FullName) {
			out = append(out, r.Summary)
			if r.LastViewedAt.After(latestView) {
				latestView = r.LastViewedAt
			}
		}
	}
	return out, latestView
}

func (m *Model) currentSelectedPR() (domain.PullRequestSummary, bool) {
	prs := m.state.Dashboard.PRsByTab[m.prList.Active]
	if len(prs) == 0 {
		return domain.PullRequestSummary{}, false
	}
	if m.prList.Cursor < 0 || m.prList.Cursor >= len(prs) {
		return domain.PullRequestSummary{}, false
	}
	return prs[m.prList.Cursor], true
}

func (m *Model) now() time.Time {
	if m.deps.Now != nil {
		return m.deps.Now()
	}
	return time.Now()
}

func (m *Model) loadViewedHistory(repo domain.Repository) {
	if m.deps.ViewedHistory == nil {
		return
	}
	records, err := m.deps.ViewedHistory.LoadViewedHistory(context.Background(), repo)
	if err != nil {
		m.logDebug("failed to load viewed history", "repo", repo.FullName, "err", err)
		return
	}
	m.state.Dashboard.RecentlyViewed = records
	m.logDebug("loaded viewed history", "repo", repo.FullName, "count", len(records))
}

func (m *Model) saveViewedHistory(repo domain.Repository) {
	if m.deps.ViewedHistory == nil {
		return
	}
	// Filter to repo-scoped records before saving.
	var repoRecords []domain.ViewedPRRecord
	for _, r := range m.state.Dashboard.RecentlyViewed {
		if sameRepo(r.Repo, repo.FullName) {
			repoRecords = append(repoRecords, r)
		}
	}
	if err := m.deps.ViewedHistory.SaveViewedHistory(context.Background(), repo, repoRecords); err != nil {
		m.logDebug("failed to save viewed history", "repo", repo.FullName, "err", err)
	}
}

func (m *Model) recordPRViewed(summary domain.PullRequestSummary, repo domain.Repository, now time.Time) {
	viewed := m.state.Dashboard.RecentlyViewed
	// Remove existing entry for this PR (dedupe by repo+number).
	filtered := make([]domain.ViewedPRRecord, 0, len(viewed))
	for _, r := range viewed {
		if !(sameRepo(r.Repo, summary.Repo) && r.Number == summary.Number) {
			filtered = append(filtered, r)
		}
	}
	// Prepend new record.
	filtered = append([]domain.ViewedPRRecord{{
		Repo:         summary.Repo,
		Number:       summary.Number,
		Summary:      summary,
		LastViewedAt: now,
	}}, filtered...)
	// Trim to 50 entries for the PR's repo.
	const maxViewed = 50
	repoFiltered := make([]domain.ViewedPRRecord, 0, len(filtered))
	for _, r := range filtered {
		if sameRepo(r.Repo, summary.Repo) {
			repoFiltered = append(repoFiltered, r)
		}
	}
	if len(repoFiltered) > maxViewed {
		repoFiltered = repoFiltered[:maxViewed]
	}
	// Rebuild full list: keep entries for other repos, add trimmed repo entries.
	other := make([]domain.ViewedPRRecord, 0, len(filtered))
	for _, r := range filtered {
		if !sameRepo(r.Repo, summary.Repo) {
			other = append(other, r)
		}
	}
	m.state.Dashboard.RecentlyViewed = append(repoFiltered, other...)

	// Persist to the PR's repo store.
	m.saveViewedHistory(repo)
}

func (m *Model) recordError(kind domain.ErrorKind, err error, repo string) {
	if err == nil {
		return
	}
	m.state.Errors.Errors = []domain.AppError{{
		Kind:    kind,
		Message: err.Error(),
		Repo:    repo,
	}}
	m.syncStatus()
}

// refreshBareViewedSummary re-records a viewed-history entry that was saved
// before its summary was known — deep links record a bare {repo, number} at
// open time and only learn the title/author once the PR loads.
func (m *Model) refreshBareViewedSummary(repo string, number int) {
	if m.prDetail == nil {
		return
	}
	for _, rec := range m.state.Dashboard.RecentlyViewed {
		if sameRepo(rec.Repo, repo) && rec.Number == number && rec.Summary.Title == "" {
			m.recordPRViewed(m.prDetail.Summary, m.prDetail.Repo, m.now())
			return
		}
	}
}

// clearErrors drops errors from earlier loads; config problems stay.
func (m *Model) clearErrors() {
	m.state.Errors.Errors = append([]domain.AppError(nil), m.configProblems...)
	m.state.Errors.RateLimitReset = nil
}

func (m *Model) bodyHeight() int {
	if m.layout.Current.Height <= 2 {
		return 0
	}
	return m.layout.Current.Height - 2
}

func (m *Model) startJumpHydrationIfNeeded() tea.Cmd {
	repo, ok := m.selectedRepo()
	if !ok || m.deps.Dashboard == nil || m.deps.Search == nil {
		return nil
	}
	repoName := repo.FullName
	if m.deps.Search.IsJumpIndexComplete(repoName) {
		return nil
	}
	if m.hydrationInFlight[repoName] {
		m.palette.SetHydrating(true)
		return nil
	}
	m.hydrationInFlight[repoName] = true
	m.palette.SetHydrating(true)
	return cmds.FetchAllPRsPageCmd(m.deps.Dashboard, repo, "", m.maxJumpPagesLeft())
}

func (m *Model) maxJumpPagesLeft() int {
	maxPRs := m.deps.MaxJumpPRs
	if maxPRs <= 0 {
		maxPRs = 300
	}
	pages := (maxPRs + 99) / 100
	if pages <= 1 {
		return 0
	}
	return pages - 1
}

func (m *Model) handleAllPRsPage(msg cmds.AllPRsPageLoaded) tea.Cmd {
	if msg.Err != nil {
		m.logError("all-PRs page failed", "repo", msg.Repo, "err", msg.Err)
		delete(m.hydrationInFlight, msg.Repo)
		if m.state.Search.OverlayOpen {
			m.palette.SetHydrating(false)
		}
		return nil
	}

	if m.deps.Search != nil && len(msg.Entries) > 0 {
		m.deps.Search.AppendJumpPRs(msg.Repo, msg.Entries)
	}

	if m.state.Search.OverlayOpen {
		m.palette.RefreshResults()
	}

	if msg.HasMore && msg.PagesLeft > 0 {
		if repo, ok := m.findRepoByFullName(msg.Repo); ok && m.deps.Dashboard != nil {
			return cmds.FetchAllPRsPageCmd(m.deps.Dashboard, repo, msg.NextCursor, msg.PagesLeft-1)
		}
	}

	delete(m.hydrationInFlight, msg.Repo)
	if m.deps.Search != nil {
		m.deps.Search.SetJumpIndexComplete(msg.Repo)
	}
	if m.state.Search.OverlayOpen {
		m.palette.SetHydrating(false)
		m.palette.RefreshResults()
	}
	return nil
}

func (m *Model) openCreatePROverlay() tea.Cmd {
	repo, ok := m.selectedRepo()
	if !ok {
		return nil
	}
	if m.createPR == nil {
		m.createPR = createpr.NewModel()
		m.createPR.SetTheme(m.theme)
	}
	m.createPR.SetSize(m.layout.Current.Width, m.layout.Current.Height)
	m.createPR.Open(repo)
	m.syncStatus()
	return cmds.LoadCreatePRFormDataCmd(repo, m.deps.PR)
}

func (m *Model) openPRDetailForSummary(summary domain.PullRequestSummary, repo domain.Repository) tea.Cmd {
	if m.prDetail != nil && m.prDetail.Summary.Repo == summary.Repo && m.prDetail.Summary.Number == summary.Number {
		m.recordPRViewed(summary, repo, m.now())
		m.pushView(domain.PrimaryViewPRDetail)
		m.syncStatus()
		return nil
	}

	m.recordPRViewed(summary, repo, m.now())
	m.prDetail = prdetail.NewModel(summary, repo, m.deps.PR)
	m.prDetail.Log = m.log
	m.prDetail.Limits = m.deps.DiffLimits
	m.prDetail.SetTheme(m.theme)
	m.prDetail.SetStack(m.stacks.Lookup(m.prDetail.Summary.Repo, m.prDetail.Summary.Number))
	m.prDetail.ViewerLogin = m.state.Session.ViewerByHost[repo.Host]
	m.prDetail.Width = m.layout.Current.Width
	m.prDetail.Height = m.layout.Current.Height - 2
	m.pushView(domain.PrimaryViewPRDetail)
	m.syncStatus()
	return m.prDetail.Init()
}

func (m *Model) openPRDetailForJump(summary domain.PullRequestSummary) tea.Cmd {
	repo, ok := m.findRepoByFullName(summary.Repo)
	if !ok {
		repo = m.selectedRepoForURL(summary.Repo)
	}

	if m.prDetail != nil && m.prDetail.Summary.Repo == summary.Repo && m.prDetail.Summary.Number == summary.Number {
		m.recordPRViewed(summary, repo, m.now())
		m.pushView(domain.PrimaryViewPRDetail)
		m.syncStatus()
		return nil
	}

	m.recordPRViewed(summary, repo, m.now())
	m.prDetail = prdetail.NewModel(summary, repo, m.deps.PR)
	m.prDetail.Log = m.log
	m.prDetail.Limits = m.deps.DiffLimits
	m.prDetail.SetTheme(m.theme)
	m.prDetail.SetStack(m.stacks.Lookup(m.prDetail.Summary.Repo, m.prDetail.Summary.Number))
	m.prDetail.ViewerLogin = m.state.Session.ViewerByHost[repo.Host]
	m.prDetail.Width = m.layout.Current.Width
	m.prDetail.Height = m.layout.Current.Height - 2
	m.pushView(domain.PrimaryViewPRDetail)
	m.syncStatus()
	return m.prDetail.Init()
}

func (m *Model) findRepoByFullName(fullName string) (domain.Repository, bool) {
	return m.findRepoByHostAndFullName("", fullName)
}

// cwd returns the working directory used to resolve `pho pr <n>` deep links.
// deps.CWD overrides for tests; empty falls back to the process working dir.
func (m *Model) cwd() string {
	if m.deps.CWD != "" {
		return m.deps.CWD
	}
	if wd, err := os.Getwd(); err == nil {
		return wd
	}
	return ""
}

// consumeInitialPR resolves the pending `pho pr <n>` deep link after repo
// discovery. The CWD repo or a sole discovered repo opens straight away;
// multiple unrelated repos raise the picker (pending stays set until the user
// picks or cancels); no repos records an error and stays on the dashboard.
func (m *Model) consumeInitialPR(repos []domain.Repository) tea.Cmd {
	number := m.pendingPRNumber
	if number == 0 {
		return nil
	}

	// A palette opened before discovery finished would either float over the
	// pushed detail or be replaced mid-query by the picker; close it first.
	// A theme picker is cancelled as if by Esc.
	if m.themePicking() {
		m.cancelThemePicker()
	} else if m.state.Search.OverlayOpen {
		m.pendingPRNumber = 0
		m.closePalette()
		m.pendingPRNumber = number
	}

	repo, ok := resolveDeepLinkRepo(repos, m.cwd())
	if ok {
		m.pendingPRNumber = 0
		m.logDebug("deeplink opening pr detail", "pr", m.prSlug(repo.FullName, number), "repo", repo.FullName)
		return m.openPRDetailForSummary(domain.PullRequestSummary{Repo: repo.FullName, Number: number}, repo)
	}
	if len(repos) == 0 {
		m.pendingPRNumber = 0
		err := fmt.Errorf("cannot open PR #%d: no repositories found under %s", number, m.deps.Root)
		m.logError("deeplink unresolved", "err", err)
		m.recordError(domain.ErrorKindDiscovery, err, "")
		m.syncStatus()
		return nil
	}
	m.logDebug("deeplink ambiguous, opening repo picker", "pr", number, "repos", len(repos))
	return m.openRepoPickOverlay(number, repos)
}

// resolveDeepLinkRepo picks the repo a bare PR number refers to: the only
// discovered repo, or the one checked out at the CWD. ok=false means ambiguous.
func resolveDeepLinkRepo(repos []domain.Repository, cwd string) (domain.Repository, bool) {
	if len(repos) == 1 {
		return repos[0], true
	}
	if cwd == "" {
		return domain.Repository{}, false
	}
	cwdAbs, err := filepath.Abs(cwd)
	if err != nil {
		return domain.Repository{}, false
	}
	for _, r := range repos {
		lp, err := filepath.Abs(r.LocalPath)
		if err == nil && sameDir(lp, cwdAbs) {
			return r, true
		}
	}
	return domain.Repository{}, false
}

// sameDir compares absolute paths, resolving symlinks best-effort — on macOS,
// for instance, /tmp is a symlink to /private/tmp, so textual equality
// misses real matches.
func sameDir(a, b string) bool {
	if ra, err := filepath.EvalSymlinks(a); err == nil {
		a = ra
	}
	if rb, err := filepath.EvalSymlinks(b); err == nil {
		b = rb
	}
	return a == b
}

// openRepoPickOverlay asks the user which repo a deep-linked PR number
// belongs to.
func (m *Model) openRepoPickOverlay(number int, repos []domain.Repository) tea.Cmd {
	m.previousFocus = m.focus
	m.state.Search.OverlayOpen = true
	m.focus = domain.FocusCmdPalette
	m.palette = overlay.NewModel(m.deps.Search)
	m.palette.SetTheme(m.theme)
	m.palette.SetActiveRepo(m.selectedRepoName())
	m.palette.OpenRepoPick(repos, fmt.Sprintf("Open PR #%d in:", number))
	// Apply current terminal size so View() renders immediately (not blank).
	m.palette, _ = m.palette.Update(tea.WindowSizeMsg{Width: m.layout.Width, Height: m.layout.Height})
	m.syncPaletteStats()
	m.syncStatus()
	return nil
}

func (m *Model) handleDeepLinkRepoPicked(fullName string) tea.Cmd {
	number := m.pendingPRNumber
	m.pendingPRNumber = 0
	m.closePalette()
	repo, ok := m.findRepoByFullName(fullName)
	if !ok {
		err := fmt.Errorf("cannot open PR #%d: repo %s not found", number, fullName)
		m.logError("deeplink unresolved", "err", err)
		m.recordError(domain.ErrorKindDiscovery, err, "")
		m.syncStatus()
		return nil
	}
	m.logDebug("deeplink opening pr detail", "pr", m.prSlug(repo.FullName, number), "repo", repo.FullName)
	return m.openPRDetailForSummary(domain.PullRequestSummary{Repo: repo.FullName, Number: number}, repo)
}

func (m *Model) findRepoByHostAndFullName(host, fullName string) (domain.Repository, bool) {
	for _, r := range m.state.Repos.Discovered {
		if sameRepo(r.FullName, fullName) && (host == "" || strings.EqualFold(r.Host, host)) {
			return r, true
		}
	}
	return domain.Repository{}, false
}

func (m *Model) openPRDetail() tea.Cmd {
	current, ok := m.currentSelectedPR()
	if !ok {
		return nil
	}
	repo, ok := m.selectedRepo()
	if !ok {
		return nil
	}

	m.logDebug("opening pr detail", "pr", m.prSlug(current.Repo, current.Number), "repo", repo.FullName)
	m.recordPRViewed(current, repo, m.now())

	// Same PR reuse: if prDetail exists and matches repo+number, reuse it without
	// re-init — Init() would re-fire network requests and overwrite scroll state.
	// Preview state is left untouched; it was already set by the j/k SelectPRMsg path.
	if m.prDetail != nil && m.prDetail.Summary.Repo == current.Repo && m.prDetail.Summary.Number == current.Number {
		m.logDebug("reusing existing pr detail model", "pr", m.prSlug(current.Repo, current.Number))
		m.pushView(domain.PrimaryViewPRDetail)
		m.syncStatus()
		return nil
	}

	// Different PR or nil — construct fresh model.
	// PR service may be nil (not wired yet) — model still renders from summary.
	m.prDetail = prdetail.NewModel(current, repo, m.deps.PR)
	m.prDetail.Log = m.log
	m.prDetail.Limits = m.deps.DiffLimits
	m.prDetail.SetTheme(m.theme)
	m.prDetail.SetStack(m.stacks.Lookup(m.prDetail.Summary.Repo, m.prDetail.Summary.Number))
	m.prDetail.ViewerLogin = m.state.Session.ViewerByHost[repo.Host]
	m.prDetail.Width = m.layout.Current.Width
	m.prDetail.Height = m.layout.Current.Height - 2 // minus status bar
	m.pushView(domain.PrimaryViewPRDetail)
	m.syncStatus()

	return m.prDetail.Init()
}

func (m *Model) openBrowserForCurrentPR() tea.Cmd {
	current, ok := m.currentSelectedPR()
	if !ok {
		return nil
	}
	repo := m.selectedRepoForURL(current.Repo)
	m.logDebug("opening browser", "pr", m.prSlug(current.Repo, current.Number))
	return openBrowserForPRCmd(repo, current.Repo, current.Number)
}

// handleBackToDashboard pops the PR detail view and restores dashboard focus.
// Preview state is untouched: it was set when the PR was selected via j/k navigation
// and continues updating in the background via applyMessage while detail was open.
func (m *Model) handleBackToDashboard() tea.Cmd {
	if m.prDetail != nil {
		m.logDebug("pr detail closed", "pr", m.prSlug(m.prDetail.Summary.Repo, m.prDetail.Summary.Number))
	}
	m.popView()
	m.focus = domain.FocusPRListPanel
	m.previousFocus = domain.FocusPreviewPanel
	m.rebuildDashboardTabs()
	m.syncStatus()
	if m.previewBehind {
		// The cursor moved while hopping along a stack.
		m.previewBehind = false
		return m.syncCurrentSelection()
	}
	return nil
}

func (m *Model) handleOpenCommitDetail(msg prdetail.OpenCommitDetail) tea.Cmd {
	m.commitDetail = commitdetail.NewModel(msg.Repo, msg.Commit, m.deps.PR)
	m.commitDetail.Log = m.log
	m.commitDetail.Inner().Limits = m.deps.DiffLimits
	m.commitDetail.SetTheme(m.theme)
	if m.layout.Current.Width > 0 {
		_, _ = m.commitDetail.Update(tea.WindowSizeMsg{Width: m.layout.Current.Width, Height: m.layout.Current.Height - 2})
	}
	m.pushView(domain.PrimaryViewCommitDetail)
	m.syncStatus()
	return m.commitDetail.Init()
}

func (m *Model) handleBackToPRDetail() tea.Cmd {
	m.popView()
	m.syncStatus()
	return nil
}

func openBrowserForPRCmd(repo domain.Repository, fallbackRepo string, number int) tea.Cmd {
	return func() tea.Msg {
		url := browserURL(repo, fallbackRepo, number)
		if err := openURL(url); err != nil {
			return browserOpenFailed{URL: url, Err: err}
		}
		return nil
	}
}

type browserOpenFailed struct {
	URL string
	Err error
}

func (m *Model) slug() string {
	if repo, ok := m.selectedRepo(); ok {
		return repo.FullName
	}
	return ""
}

func (m *Model) prSlug(repo string, number int) string {
	return fmt.Sprintf("%s#%d", repo, number)
}

func (m *Model) logInfo(msg string, attrs ...any) {
	pairs := append([]any{pholog.FieldRepo, m.slug()}, attrs...)
	m.log.Info(msg, pairs...)
}

func (m *Model) logWarn(msg string, attrs ...any) {
	pairs := append([]any{pholog.FieldRepo, m.slug()}, attrs...)
	m.log.Warn(msg, pairs...)
}

func (m *Model) logError(msg string, attrs ...any) {
	pairs := append([]any{pholog.FieldRepo, m.slug()}, attrs...)
	m.log.Error(msg, pairs...)
}

func (m *Model) logDebug(msg string, attrs ...any) {
	pairs := append([]any{pholog.FieldRepo, m.slug()}, attrs...)
	m.log.Debug(msg, pairs...)
}
