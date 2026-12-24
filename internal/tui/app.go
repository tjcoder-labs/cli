package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/tjcoder-labs/cli/internal/agent"
	"github.com/tjcoder-labs/cli/internal/appdir"
	"github.com/tjcoder-labs/cli/internal/auth"
	"github.com/tjcoder-labs/cli/internal/client"
	ctxpkg "github.com/tjcoder-labs/cli/internal/context"
	"github.com/tjcoder-labs/cli/internal/convsync"
	"github.com/tjcoder-labs/cli/internal/mcp"
	"github.com/tjcoder-labs/cli/internal/mcpserver"
	"github.com/tjcoder-labs/cli/internal/memories"
	"github.com/tjcoder-labs/cli/internal/providers"
	"github.com/tjcoder-labs/cli/internal/render"
	"github.com/tjcoder-labs/cli/internal/session"
	"github.com/tjcoder-labs/cli/internal/tasks"
	"github.com/tjcoder-labs/cli/internal/theme"
	"github.com/tjcoder-labs/cli/internal/tooling"
	"github.com/tjcoder-labs/cli/internal/tools"
	"github.com/tjcoder-labs/cli/internal/update"
	"github.com/tjcoder-labs/cli/internal/workspace"

	"unicode"
)

// Palette holds every colour the TUI draws, as tcell colours and as
// "#rrggbb" strings for tview markup. It is always derived from a
// theme.Theme (see internal/theme), which in turn derives every shade
// from ONE primary colour, so a palette swap (e.g. a future /theme
// command) restyles the whole UI. Do not add hard-coded colours here or
// anywhere else; status is conveyed by glyphs (✓ ✗ ! •), shade and
// bold/dim, never by a different hue.
type Palette struct {
	Theme theme.Theme

	BgRoot      tcell.Color
	BgReasoning tcell.Color
	BgActivity  tcell.Color
	BgInput     tcell.Color
	BgModal     tcell.Color
	BgSelect    tcell.Color
	TextMain    tcell.Color
	TextDim     tcell.Color
	TextFaint   tcell.Color
	Purple      tcell.Color // theme Primary
	Lavender    tcell.Color // theme Bright
	Violet      tcell.Color // theme Deep
	Soft        tcell.Color // theme Soft
	Muted       tcell.Color // theme Muted
	HexMain     string
	HexDim      string
	HexFaint    string
	HexRoot     string
	HexPurple   string
	HexLavender string
	// HexWhite is pure white, used for text on filled purple surfaces
	// (the user message bubble) where the theme's Text tint would read
	// as off-white. It is hue-neutral, so it is exempt from the
	// one-primary-colour rule.
	HexWhite  string
	HexViolet string
	HexSoft   string
	HexMuted  string
	// HexAlert is the emphasis shade used for errors and warnings. It
	// is deliberately an on-scheme shade (Bright); callers must pair it
	// with a glyph and bold (see errMark / warnMark).
	HexAlert string
}

func hexColor(hex string) tcell.Color {
	r, g, b := theme.RGB(hex)
	return tcell.NewRGBColor(r, g, b)
}

// paletteFromTheme maps theme roles onto the TUI palette.
func paletteFromTheme(t theme.Theme) Palette {
	return Palette{
		Theme:       t,
		BgRoot:      hexColor(t.BgRoot),
		BgReasoning: hexColor(t.BgReasoning),
		BgActivity:  hexColor(t.BgActivity),
		BgInput:     hexColor(t.BgInput),
		BgModal:     hexColor(t.BgModal),
		BgSelect:    hexColor(t.BgSelect),
		TextMain:    hexColor(t.Text),
		TextDim:     hexColor(t.Dim),
		TextFaint:   hexColor(t.Faint),
		Purple:      hexColor(t.Primary),
		Lavender:    hexColor(t.Bright),
		Violet:      hexColor(t.Deep),
		Soft:        hexColor(t.Soft),
		Muted:       hexColor(t.Muted),
		HexMain:     t.Text,
		HexDim:      t.Dim,
		HexFaint:    t.Faint,
		HexRoot:     t.BgRoot,
		HexPurple:   t.Primary,
		HexLavender: t.Bright,
		HexWhite:    "#FFFFFF",
		HexViolet:   t.Deep,
		HexSoft:     t.Soft,
		HexMuted:    t.Muted,
		HexAlert:    t.Bright,
	}
}

// darkPalette returns the default dark palette (brand purple primary).
func darkPalette() Palette { return paletteFromTheme(theme.MustNew(theme.Current().Primary, true)) }

// lightPalette returns the light variant of the current primary.
func lightPalette() Palette { return paletteFromTheme(theme.MustNew(theme.Current().Primary, false)) }

// applyTviewStyles points tview's global defaults (used by forms,
// lists, dropdowns, modals and anything else that does not set its own
// colours) at the palette, so no stock green/yellow/blue can appear.
func applyTviewStyles(p Palette) {
	tview.Styles = tview.Theme{
		PrimitiveBackgroundColor:    p.BgRoot,
		ContrastBackgroundColor:     p.BgInput,
		MoreContrastBackgroundColor: p.BgSelect,
		BorderColor:                 p.TextFaint,
		TitleColor:                  p.Purple,
		GraphicsColor:               p.TextFaint,
		PrimaryTextColor:            p.TextMain,
		SecondaryTextColor:          p.Purple,
		TertiaryTextColor:           p.Lavender,
		InverseTextColor:            p.BgRoot,
		ContrastSecondaryTextColor:  p.Lavender,
	}
}

var spinner = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// panelGutter is the width/height of the thin negative-space gutter used
// between every panel-level surface (main columns and rows), so spacing
// reads as consistent throughout.
const panelGutter = 1

// marginX is the standard horizontal content inset used by header, footer,
// and every panel's internal padding (SetBorderPadding left/right). The
// input row's outer margin uses the same value so it lines up with the
// panels above it.
// NOTE: kept as 3 to match the conversation panel's left padding.
const marginX = 3

// promptTextInset is shared by input text/hints and sibling prompt surfaces.
const promptTextInset = 2

// mainLeftProportion / mainRightProportion are the flex proportions of
// the two main columns (left: conversation or /about splash, right: the
// stacked Cognition/Activity column or the /about intro). Every main
// layout goes through newMainSplit so the right column has exactly the
// same width in every mode.
const (
	mainLeftProportion  = 5
	mainRightProportion = 3
)

// newMainSplit lays out left | gutter | right using the shared column
// proportions. Use it for every main-area layout (normal and /about) so
// the right-hand pane cannot drift between modes.
func (a *App) newMainSplit(left, right tview.Primitive) *tview.Flex {
	main := tview.NewFlex().
		AddItem(left, 0, mainLeftProportion, false).
		AddItem(spacerBox(a.palette.BgRoot), panelGutter, 0, false).
		AddItem(right, 0, mainRightProportion, false)
	main.SetBackgroundColor(a.palette.BgRoot)
	return main
}

// buildAboutLeft returns the left side of the /about layout: the
// startup splash (rendered into the bare transcript, so there is no
// "Conversation" title) plus the optional ergo-ascii.txt art beside it.
// It fills whatever the shared right column leaves over; the intro
// (a.aboutBody) is the right column.
func (a *App) buildAboutLeft() tview.Primitive {
	left := tview.NewFlex().
		AddItem(a.transcript, 0, 1, false)
	if a.aboutAscii != nil && strings.TrimSpace(a.aboutAscii.GetText(true)) != "" {
		left.AddItem(spacerBox(a.palette.BgRoot), panelGutter, 0, false).
			AddItem(a.aboutAscii, 0, 1, false)
	}
	left.SetBackgroundColor(a.palette.BgRoot)
	return left
}

// inputRowHeight is the prompt surface's full height: the 3-row input
// plus the 3-row hint line. Sizing the row to the whole surface keeps
// the bottom hint row inside the surface (left beam and full-width
// bgInput) instead of spilling into the gutter below, which used to
// leave that row 2 columns short on each end with no beam. The gutter
// between the prompt and the footer is absorbed into this row so the
// overall vertical layout is unchanged.
const inputRowHeight = 5

const modelLoadTimeout = 12 * time.Second

// slashCommand describes a single "/" command for the inline command
// palette rendered on the input hint line. This is the single source of
// truth used both by the input change handler (to build live matches)
// and by Tab/Shift+Tab cycling.
type slashCommand struct {
	cmd  string
	desc string
}

// slashCommands is the ordered set of commands offered by the inline
// palette. Keep in sync with handleSlashCommand's switch.
var slashCommands = []slashCommand{
	{"help", "Show this command reference"},
	{"voice", "Spoken replies on or off; /voice call talks both ways, /voice listen dictates"},
	{"agent", "Open the agent selector"},
	{"agentinfo", "View the current agent prompt"},
	{"tools", "Toggle tools on or off"},
	{"model", "Choose a model"},
	{"scroll", "Scroll the transcript"},
	{"clear", "Clear the session"},
	{"compact", "Summarize the transcript to free context"},
	{"quit", "Quit"},
	{"rename", "Name this computer for MCP tunnels: /rename <name>"},
	{"whatsnew", "Show the release notes for this version"},
	{"upgrade", "Open your MCP tunnel plans to upgrade (F9 with a tunnel open)"},
	{"trigger", "Trigger an event"},
	{"reminder", "Create a reminder"},
	{"task", "Create a task"},
	{"tasks", "Toggle the tasks panel"},
	{"reminders", "Toggle the reminders panel"},
	{"memory", "Store a memory"},
	{"memories", "Toggle the memories panel"},
	{"config", "Edit user config"},
	{"environment", "Edit the injected environment template"},
	{"login", "Sign in, switch account, or pick a provider: /login [provider]"},
	{"logout", "Sign out of the TJ Coder gateway"},
	{"balance", "Wallet balance and top-up"},
	{"usage", "Token usage (and cost) for this session"},
	{"activity", "Open the activity panel"},
	{"canvas", "Open a file or range in the canvas"},
	{"watch", "Watch a command's live colorized output: /watch [-n secs] <cmd>"},
	{"add", "Add a workspace: path or ssh <host>[:<path>]"},
	{"dirs", "List workspaces; /dirs rm <name> removes"},
	{"use", "Set the active workspace"},
	{"about", "Open the about screen"},
	{"mcp", "Connect servers or open a secret MCP tunnel"},
	{"capture", "Record screen: start or stop"},
	{"screenshot", "Save the current screen as a PNG"},
	{"ask", "Send a message to a subsession: /ask @name <message>"},
	{"btw", "Alias for /ask: /btw @name <message>"},
	{"providers", "Manage model providers"},
	{"update", "Check for and install an update"},
	{"reinvoke", "Relaunch coder, no build; /reinvoke build [path] builds from source first"},
	{"telemetry", "Anonymous usage stats: on, off, or status"},
}

type App struct {
	// activityCapture, when set, collects activity lines written while a
	// tool-invoked slash command runs. UI goroutine only.
	activityCapture *strings.Builder
	slashUnknown    bool
	tv              *tview.Application
	// running is true between App.Run() entering tv.Run() and
	// tv.Run() returning. It gates which goroutine is allowed to
	// touch tview primitives that the event loop owns (focus,
	// redraw, etc.). Reading it from any goroutine is safe; the
	// only mutations happen in Run() under the caller's stack.
	running bool

	provider client.Provider
	// loginCancel cancels an in-flight device-code /login (nil when idle).
	loginCancel context.CancelFunc
	// ergoKeyRejected is set when the gateway rejected the saved key (401/403
	// other than account_inactive) and cleared on sign-in, sign-out, or a
	// turn that succeeds. /login opens its "Sign in again" hub while it is set.
	ergoKeyRejected bool
	// pendingResend is the message waiting on a sign-in (set by the login
	// hub when it opens with a stashed prompt). The sign-in success screen
	// offers it as "Send my message"; nothing is ever sent automatically.
	pendingResend *resendOffer
	// loginHubOpen is true while a login hub card is on screen, so a second
	// /login (or first message) does not stack another one.
	loginHubOpen bool
	// balanceCancel cancels the wallet pane's balance poll (nil when idle).
	balanceCancel context.CancelFunc
	// ergoBalanceCents is the last known wallet balance; valid only when
	// ergoBalanceKnown. Touched only on the UI goroutine.
	ergoBalanceCents int64
	ergoBalanceKnown bool
	// usage is the session's cumulative token usage (persisted as
	// session.State.Usage); guarded by usageMu because saveSession can
	// run off the UI goroutine.
	usageMu  sync.Mutex
	usage    *session.UsageStats
	registry *tools.Registry
	runner   *tooling.Runner
	// steeringCh carries mid-turn user steering messages from the
	// TUI's submit() handler to Runner.Steering. It is buffered so
	// a quick double-Enter doesn't drop; submit() does a non-blocking
	// send and falls back to an activity-log warning if the buffer
	// is saturated (per the contract documented on Runner.Steering).
	steeringCh chan string
	// lastTurnPrompt is the user text of the in-flight turn, so an error
	// card can offer to retry it.
	lastTurnPrompt string
	mcpClient      *mcp.Client
	// globalMCP is the user-level server set; see mcpServers.
	globalMCP map[string]MCPServerConfig
	mcpTunnel *interactiveMCPTunnel
	// mcpBlocked keeps the tunnel bar up with a quota or plan notice after the
	// relay refused to open a tunnel, so the reason is not lost in activity.
	mcpBlocked *mcpBlockedNotice
	// mcpTunnelStart, when set, replaces the live relay (tests only).
	mcpTunnelStart mcpTunnelStartFunc
	// startupTunnel is set by `coder mcp tunnel`: open a tunnel (signing in
	// first if needed) as soon as the TUI starts. tunnelAutoSave persists it
	// once ready (--save).
	startupTunnel *startupMCPTunnel
	// whatsNewRefresh redraws the What's New pane when the tunnel comes up.
	whatsNewRefresh func()
	tunnelAutoSave  bool
	// watch is the canvas's watch mode: a command's live, colourised
	// output rendered in the canvas (see watch.go).
	watch watchPane
	// slashFromAgent is true while invoke_cli_command is running a
	// slash command, so commands that start processes (/watch) can
	// apply agent limits. UI goroutine only.
	slashFromAgent bool
	mcpExecuting   bool
	mcpURLView     *tview.TextView
	mcpURLHint     *tview.TextView
	mcpURLBar      *tview.Flex
	inputDock      *tview.Flex
	terminalScreen tcell.Screen
	sessionState   session.State
	palette        Palette
	// sessionID keys this conversation for transcript sync (session.State.SessionID).
	sessionID string
	// convSync mirrors saved transcripts to the gateway account (nil in tests / opted out).
	convSync *convsync.Syncer
	voice    VoiceState
	// warm holds a speech engine that is ready to talk (Termux).
	warm warmSlot

	workspaceRoot             string
	productName               string
	author                    string
	appVersion                string
	agents                    []agent.Config
	currentAgent              agent.Config
	currentModel              string
	ergoModels                []string // gateway model set (from /v1/models or the fallback); ergo provider only
	modelChosen               bool     // user/CLI picked a model this run
	explicitModel             string   // --model value for this run (wins over gateway validation)
	previousAgentDefaultModel string   // tracks the last agent's default model so switching agents can swap models
	models                    []client.ModelInfo
	enabledTools              map[string]bool
	enabledMu                 sync.RWMutex    // guards enabledTools and disabledTools; the runner reads them via LiveEnabledTools
	disabledTools             map[string]bool // switched off in /tools: off for every agent and MCP tunnel
	livePrompt                *livePrompt     // mounted prompt card, UI goroutine only
	liveCards                 []*livePrompt   // every mounted card, oldest first (livePrompt is the last); UI goroutine only
	burstTail                 keyBurst        // tail of a keystroke paste that finished a card
	burstTailUntil            time.Time       // swallow burstTail keys until then; UI goroutine only
	history                   []client.Message
	busy                      bool
	lastInteractionAt         string   // completed assistant turn; UI goroutine only
	idleQueue                 []func() // slash work deferred until the turn settles (whenIdle)
	ctxUsage                  client.ContextUsage
	// gitBranch caches the workspace branch for the context bar. Reading
	// it must never fork a subprocess on the keystroke path (gitBranchName
	// used to run `git rev-parse` on every SetChangedFunc → refreshContextBar,
	// which lagged typing badly on Intel macOS). The value is computed once
	// asynchronously, then refreshed when stale (gitBranchTTL).
	gitBranch              string
	gitBranchAt            time.Time
	gitBranchBusy          bool
	refSet                 map[string]struct{}
	refOrder               []string
	spinIdx                int
	spinStop               chan struct{}
	assistantState         string
	assistantStamp         string
	inputPlaceholder       string
	inputPlaceholderActive bool

	header          *tview.TextView
	transcript      *tview.TextView
	transcriptTitle *tview.TextView
	transcriptPanel *tview.Flex
	reasoning       *tview.TextView
	reasoningTitle  *tview.TextView
	tasksTitle      *tview.TextView
	memoriesTitle   *tview.TextView
	reasoningPanel  *tview.Flex
	activity        *tview.TextView
	activityTitle   *tview.TextView
	activityPanel   *tview.Flex
	// tasksList is the interactive tview.List shown in the right
	// column when the user opens /tasks. The user navigates with
	// Up/Down and presses Enter to toggle a task between done and
	// its previous open status.
	tasksList  *tview.List
	tasksPanel *tview.Flex
	// memoriesList is the interactive tview.List shown in the right
	// column when the user opens /memories. The user navigates with
	// Up/Down and presses Delete to remove a memory.
	memoriesList  *tview.List
	memoriesPanel *tview.Flex
	// remindersList is the read-only /reminders pane: one row per
	// reminders.json entry with its cron readout and next run.
	// remindersStop ends the watcher that keeps it current while it
	// is open; remindersKey/remindersDrawn record what it last drew.
	remindersList  *tview.List
	remindersTitle *tview.TextView
	remindersPanel *tview.Flex
	remindersStop  chan struct{}
	remindersKey   string
	remindersDrawn time.Time
	testView       *tview.TextView
	testPanel      *tview.Flex
	// right is the right-column Flex (Cognition stacked over the
	// active body). Cached so buildRightColumn can read its current
	// size for adaptive height calculations.
	right *tview.Flex
	// leftPane, when non-nil, replaces the Conversation column in the
	// normal layout branch. It is how modal-style commands (/config,
	// /environment, /agent, /model, /tools, form editors, etc.) render
	// in-place in the left column instead of as a floating window, so
	// the right column (cognition/activity) stays visible alongside.
	leftPane tview.Primitive
	// leftPaneByAgent marks a pane the agent opened, not the user, so a
	// question or approval card may close it. leftPaneWaiting shows or
	// clears "waiting for your answer" in a pane the user opened.
	leftPaneByAgent bool
	leftPaneWaiting func(waiting bool)
	input           *tview.InputField
	contextBar      *tview.TextView
	footer          *tview.TextView
	statusBar       *tview.TextView
	pages           *tview.Pages

	// Inline input-hint palette state. The line beneath the input
	// (contextBar) alternates between session meta (cwd/context/refs)
	// and a horizontally-scrolling command/reference palette driven by
	// the first character of the input: "" = meta, "command" (leading
	// "/"), "reference" (leading "@", stubbed for now). hintMatches is
	// the current filtered command list and hintSelected the index of
	// the highlighted entry (used for Tab cycling and marquee windowing).
	hintMode     string
	hintMatches  []slashCommand
	hintSelected int

	// Workspaces (workspaces.go): the set shared with the runner, the
	// lazily started askpass bridge, per-host ssh backends, and the
	// "wsargs" hint-line state for /add, /use and /dirs arguments.
	// UI goroutine only (the Set itself is locked).
	workspaces        *workspace.Set
	askBridge         *workspace.Bridge
	sshFS             map[string]*workspace.SSHFS
	sshHosts          []workspace.SSHHost
	sshHostsAt        time.Time
	sshConfigOverride string // tests
	remoteDirs        map[string]remoteDirEntry
	remoteDirsBusy    map[string]bool
	wsArgCmd          string
	wsArgTitle        string
	wsArgs            []wsArg
	wsArgSel          int

	// "@" file-mention picker state (attachments.go). refMatches holds
	// the filtered workspace files for the trailing "@query" token;
	// refDismissed is the token text the user cancelled with Esc, so the
	// palette stays hidden until that token changes. fileIndex caches the
	// workspace listing for fileIndexTTL.
	refMatches   []string
	refDismissed string
	fileIndex    []string
	fileIndexAt  time.Time

	// multiLineInput is true while the input field contains a newline
	// (e.g. a pasted multi-line block). It suppresses the command /
	// reference palette so the hint line can show a "multi-line" cue.
	multiLineInput bool

	// Global input history (decoupled from session.json). Stored
	// in ~/.config/tjcoder/coder-cli/input_history.json so it
	// persists across sessions and workspaces. The index tracks
	// the current position when the user navigates with Up/Down;
	// -1 means "at the bottom (new input)".
	inputHistory      []string
	inputHistoryIdx   int
	inputHistoryDraft string

	startupSplashVisible   bool
	reasoningSplashVisible bool
	cognitionActive        bool

	// activePanel is the name of the right-column body currently
	// showing in the unified right-hand pane ("activity", "tasks",
	// "articles", "canvas"). It is independent of fullscreen; fullscreen
	// controls visibility of the entire right column.
	activePanel string
	// canvasPath/canvasStart/canvasEnd hold the file and optional
	// 1-based line range currently rendered in the "canvas" panel.
	canvasPath string
	// canvasMode is what the canvas renders: canvasModeFile (a.canvasPath)
	// or canvasModeWatch (the live /watch output, see watch.go).
	canvasMode  string
	canvasStart int
	canvasEnd   int
	// canvasWidth is the inner width the canvas was last wrapped to;
	// canvasReflow is set while a re-render for a new width is queued.
	canvasWidth  int
	canvasReflow bool
	// activityLog is the durable activity stream. The visible pane
	// (a.activity) is shared with tasks/articles/canvas, so the log
	// cannot live in that TextView: while the canvas is up its content
	// would bleed into the rendered file, and saveSession would persist
	// the file as the activity log. Keeping the log here lets the
	// activity panel be rebuilt on demand.
	activityLog strings.Builder

	// captureRecording is true between /capture start and /capture stop.
	// captureFrames accumulates rendered PNG frames (one per draw pass
	// while recording, throttled by captureMinInterval). captureLastSample
	// is the last time a frame was actually captured.
	captureRecording   bool
	captureFrames      [][]byte
	captureMinInterval time.Duration
	captureLastSample  time.Time

	// mdOut / mdCog render streamed assistant commentary (transcript)
	// and reasoning (cognition pane) as markdown, one turn at a time.
	mdOut *render.Stream
	mdCog *render.Stream

	// firstDrawTranscript is pendingTranscript handed to afterDraw by
	// Run; it is rendered (once) on the first draw pass.
	firstDrawTranscript []session.TranscriptEntry
	// introShown gates the one-shot first-launch INTRO.md render.
	introShown bool
	// fullscreen hides the right column so the transcript can use the
	// full terminal width (useful for copying long output).
	fullscreen bool
	// aboutMode hides the Conversation label and reorients the
	// transcript body to the About splash: ASCII art on the left, the
	// product intro on the right. It is toggled by the /about slash
	// command and cleared automatically when the user starts typing.
	aboutMode bool
	// aboutBody is the right-hand intro TextView used while aboutMode
	// is active. We keep it pre-built and just toggle its visibility
	// in the layout rebuild so toggling is idempotent and cheap.
	aboutBody *tview.TextView
	// aboutAscii is the left-hand ASCII TextView used while aboutMode
	// is active.
	aboutAscii *tview.TextView
	// headerRight is a small TextView rendered to the right of the
	// header showing [Alt+I] About / [Alt+F] Fullscreen.
	headerRight *tview.TextView
	// firstRun is true until the TUI has had a chance to warm up the
	// cognition pane via a non-interactive recap. After the first
	// run (or first user turn), it flips to false so we don't recap
	// on every launch.
	firstRun bool
	rootFlex tview.Primitive
	inputRow tview.Primitive

	mu sync.Mutex
	// uiq is the ordered, non-blocking UI post queue behind postUI /
	// postUIWait (see uiqueue.go). Never call tv.QueueUpdate* directly.
	uiq uiQueue
	// contextWindows caches context-window lookups (per provider) for the
	// status bar and the /compact hint. 0 = unknown / in flight. Guarded
	// by ctxWinMu — NOT mu — because the lookup runs inside saveSession
	// and refreshContextBar, which callers (submit, submitScheduled) invoke
	// while already holding the non-reentrant mu. ctxWinMu is a leaf lock:
	// it may be taken while holding mu, never the other way round, and
	// nothing blocking (no network, no UI post) happens under it.
	ctxWinMu sync.Mutex
	// ctxWinGen is bumped (under ctxWinMu) whenever the cache is reset on
	// a provider switch, so an in-flight lookup for the old provider
	// never writes into the new provider's cache.
	ctxWinGen      uint64
	contextWindows map[string]int

	// config holds the persisted user-tunable settings loaded from
	// .ergo-cli-go/config.json. Mutated by /config and read by the
	// agent runner for the tool-step cap.
	config AppConfig

	// scheduler is the in-session schedule worker (scheduler.go).
	// Started in Run(), stopped when Run() returns; it injects due
	// schedules into the live conversation via submitScheduled.
	scheduler *scheduleWorker

	// pendingTranscript holds persisted transcript entries that have
	// not yet been rendered into the transcript TextView. It is populated
	// by loadSession() and flushed after the first draw pass (via the
	// after-draw callback installed in Run()), because user-message
	// bubbles are sized from a.transcript.GetRect(), which is 0×0 until
	// the layout is actually drawn. Rendering them before that forces
	// every reloaded message into the fixed-width fallback.
	pendingTranscript []session.TranscriptEntry
}

func New(provider client.Provider, registry *tools.Registry, workspaceRoot, modelOverride, productName, author, appVersion string) *App {
	agents := agent.AllWithWorkspace(workspaceRoot)
	current := agents[0]
	model := current.DefaultModel
	provKey := client.ProviderKey(provider)
	_, isErgo := provider.(*client.Ergo)
	if modelOverride != "" {
		model = modelOverride
		// Persist the explicit override to the per-provider prefs so the
		// next launch (in any workspace) starts on the model the user just
		// selected. An ergo override that the gateway does not serve is
		// honored for this run (explicit wins) but not remembered.
		if !isErgo || client.ErgoModelAllowed(modelOverride, client.ErgoFallbackModels()) {
			_ = session.SetModelForProvider(provKey, modelOverride)
		}
	} else if saved, ok := session.GetModelForProvider(provKey); ok && saved != "" {
		// No explicit override on this launch: fall through to the
		// user's remembered choice for THIS provider (an Ollama tag
		// remembered earlier is never sent to the ergo gateway).
		model = saved
	}
	if isErgo {
		// Gateway models only: ignore agent/Ollama defaults and stale
		// saved values; default to ergo/pro. Legacy saved ids are migrated
		// on disk. /v1/models refines this once the async model load
		// completes (see applyErgoModels), restoring a saved xai/… pick.
		if modelOverride == "" {
			if s := savedErgoModel(); s != "" {
				model = s
			}
		}
		model = client.ResolveErgoModel(modelOverride, model, client.ErgoFallbackModels())
	}
	state, _, err := session.Load(workspaceRoot)
	if err != nil {
		state = session.State{}
	}
	cfg := loadConfigFromDisk(workspaceRoot)
	app := &App{
		tv:            tview.NewApplication(),
		provider:      provider,
		registry:      registry,
		runner:        &tooling.Runner{Provider: provider, Registry: registry, WorkspaceRoot: workspaceRoot, MaxSteps: cfg.ToolMax},
		steeringCh:    make(chan string, 16),
		mcpClient:     mcp.NewClient(appVersion),
		sessionState:  state,
		workspaceRoot: workspaceRoot,
		productName:   productName,
		author:        author,
		appVersion:    appVersion,
		agents:        agents,
		currentAgent:  current,
		currentModel:  model,
		modelChosen:   modelOverride != "",
		explicitModel: modelOverride,
		enabledTools:  map[string]bool{},
		refSet:        map[string]struct{}{},
		palette:       darkPalette(),
		config:        cfg,
	}
	applyTviewStyles(app.palette)
	if tz := app.config.Timezone; tz != "" {
		if err := SetTimezone(tz); err != nil {
			app.appendActivity(fmt.Sprintf("Failed to load TUI timezone %q: %v", tz, err))
		}
	}
	// Set up sinks for tool integration (highlight_code, invoke_cli_command, etc.)
	app.runner.CLICommandSink = app
	app.runner.LiveEnabledTools = app.enabledToolList
	app.runner.Prompter = app
	app.runner.Sudo = &tools.SudoPolicy{}
	app.initWorkspaces(workspaceRoot)
	registry.RegisterTool(tools.ManageItemsBridge{Impl: app.manageItemsFor(&app.sessionState, workspaceRoot)})
	registry.RegisterTool(tools.AnnounceTool{Announcer: app})
	registry.SetDelegationFactory(newSpecialistDelegationRunner(app))
	app.resetEnabledTools(current.ToolNames)
	app.runner.SessionState = &app.sessionState
	app.runner.PersistSession = app.saveSession
	app.runner.NotifyBackgroundJob = app.recordBackgroundJobNotice
	app.runner.SyncSession = func() { app.postUIWait(func() { _ = app.saveSession() }) }
	// A run_command promoted to a background job finished. If a turn is
	// running it picks the result up before its next model call; else
	// (or once the current turn settles) continue the conversation with
	// the result, without re-sending the user's last prompt.
	app.runner.OnAsyncReady = func() {
		app.postUI(func() { app.whenIdle(app.resumeAsyncResults) })
	}
	// Wire the steering channel last: it must exist on the App
	// before we hand a reference to the runner so a submit() that
	// races with the very first turn still has somewhere to send.
	app.runner.Steering = app.steeringCh
	app.scheduler = newScheduleWorker(app)
	app.initConvSync()
	app.build()
	app.tv.SetAfterDrawFunc(app.afterDraw)
	app.tv.SetBeforeDrawFunc(app.beforeDraw)
	app.loadSession()
	app.loadModelsAsync()
	app.loadMCPServers()
	// Load the global input history (decoupled from session.json).
	if h, err := session.LoadInputHistory(); err == nil {
		app.inputHistory = h
	}
	app.inputHistoryIdx = -1
	// Persist defaults on first run so the file exists for the
	// in-app editor and so a config write is always recoverable.
	if workspaceRoot != "" {
		if _, err := os.Stat(app.configPath()); os.IsNotExist(err) {
			_ = app.saveConfig(cfg)
		}
	}
	return app
}

// loadMCPServers hydrates the in-memory mcpClient from the persisted
// global and per-folder servers. Each enabled entry is registered; failures
// (network errors during tools/list discovery, bad URLs) are recorded
// in the activity log so the user knows why a server didn't come up.
// It is safe to call before the TUI event loop starts — appendActivity
// just appends to a TextView and is benign if the view isn't yet
// attached to a page.
func (a *App) loadMCPServers() {
	if a.mcpClient == nil {
		return
	}
	var err error
	if a.globalMCP, err = readGlobalMCP(); err != nil {
		a.appendActivity(fmt.Sprintf("[%s::b]✗ Global MCP servers not loaded[-::B]: %s", a.palette.HexAlert, tview.Escape(err.Error())))
	}
	for name, sc := range a.mcpServers() {
		if !sc.Enabled {
			continue
		}
		if err := a.connectMCPServer(name, sc); err != nil {
			a.appendActivity(fmt.Sprintf("[%s::b]✗ MCP %s failed[-::B]: %v", a.palette.HexAlert, name, err))
			continue
		}
		a.appendActivity(fmt.Sprintf("MCP server [%s]%s[-] restored from config", a.palette.HexLavender, name))
	}
}

func (a *App) Run() error {
	if a.mcpClient != nil {
		defer a.mcpClient.Close()
	}
	defer a.closeWorkspaces()
	defer a.stopRemindersWatch()
	defer a.closeConvSync() // runs after the final saveSession below
	defer a.saveSession()
	defer a.shutdownMCPTunnel()
	defer a.shutdownWatch()
	defer a.stopSpinner()
	a.running = true
	defer func() { a.running = false }()
	// Start the in-session schedule worker for the lifetime of the
	// event loop. Due schedules are injected into the conversation
	// as attributable user messages; the watcher stops with the app.
	if a.scheduler != nil {
		a.scheduler.start()
		defer a.scheduler.stop()
	}
	// Flush any persisted transcript entries deferred from loadSession()
	// once the layout has actually been drawn. This runs on the very
	// first draw pass, at which point a.transcript.GetRect() returns a
	// real width, so user-message bubbles size to the pane instead of
	// the fixed-width fallback. We install the callback lazily (on Run)
	// rather than in New() so the app is always fully constructed first.
	// Persisted transcript entries render once, on the first draw
	// pass (see afterDraw), so bubbles size to the real pane width.
	a.firstDrawTranscript = a.pendingTranscript
	a.pendingTranscript = nil
	// Enable bracketed paste so terminals deliver a multi-line paste as
	// a single unit to the focused primitive's PasteHandler instead of a
	// stream of keystrokes. Without this, each newline in a pasted block
	// arrives as KeyEnter and triggers submit(), splitting the paste at
	// the first line break and dropping the remainder.
	if err := a.installScreen(); err != nil {
		return err
	}
	a.tv.EnablePaste(true)
	bgCtx, stopBackground := context.WithCancel(context.Background())
	defer stopBackground()
	a.startBackground(bgCtx)
	a.submitAfterReinvoke()
	a.reopenTunnelAfterReinvoke()
	if a.startupTunnel != nil {
		a.postUI(a.runStartupTunnel)
	}
	a.postUI(a.maybeShowWhatsNew)
	return a.runUI()
}

// focusOrQueue moves keyboard focus to p. tview's SetFocus is
// safe to call from any goroutine (it acquires a lock and sets a
// field; the next Draw picks it up). We do not route focus through
// QueueUpdate/QueueUpdateDraw (nor postUIWait) because those send on a channel that
// the event loop drains — and when the caller is already executing
// inside a QueueUpdate closure, the inner send would block forever
// and stall the event loop. That channel-send pattern was the
// trigger for the /tasks hang. The historical reason people route
// focus through QueueUpdate is ordering with respect to other
// queued updates; for our use case (user just opened a panel via
// slash command) ordering does not matter — the next event-loop
// tick will redraw with the new focus.
func (a *App) focusOrQueue(p tview.Primitive) {
	if p == nil {
		return
	}
	a.tv.SetFocus(p)
}

func (a *App) build() {
	a.header = tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(false).
		SetTextAlign(tview.AlignLeft)
	a.header.SetBackgroundColor(a.palette.BgRoot)
	a.header.SetTextColor(a.palette.TextMain)
	a.header.SetBorderPadding(1, 1, 2, 2)
	a.headerRight = tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(false).
		SetTextAlign(tview.AlignRight)
	a.headerRight.SetBackgroundColor(a.palette.BgRoot)
	a.headerRight.SetTextColor(a.palette.TextDim)
	a.headerRight.SetBorderPadding(1, 1, 2, 2)

	var transcriptPanel, reasoningPanel, activityPanel *tview.Flex
	a.transcript, a.transcriptTitle, transcriptPanel = a.newPanel("Conversation", a.palette.BgRoot, 0)
	a.transcriptPanel = transcriptPanel
	a.reasoning, a.reasoningTitle, reasoningPanel = a.newPanel("COGNITION", a.palette.BgReasoning, 1)
	a.reasoningPanel = reasoningPanel
	// Use a unified background for the right-hand column so reasoning
	// and activity read as a single connected pane.
	a.activity, a.activityTitle, activityPanel = a.newPanel("ACTIVITY", a.palette.BgReasoning, 1)
	a.activityPanel = activityPanel
	a.reasoning.SetTextColor(a.palette.TextDim)
	// The right-column body (activity/canvas) is scrollable once focused.
	// Esc hands focus back to the chat input; the transcript/input are
	// re-focused via Ctrl+Left (see globalKeys).
	a.activity.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		// In watch mode the canvas takes the watch keys (follow, stop, …).
		if a.watchCanvasShowing() {
			return a.watchKey(event)
		}
		switch event.Key() {
		case tcell.KeyEscape:
			a.restoreDefaultFocus()
			return nil
		}
		return event
	})

	// Interactive tasks list. The list is built once and populated
	// each time the user opens /tasks. Toggling a task (Enter)
	// rewrites the entry in place rather than rebuilding the list,
	// so the cursor stays put and the activity log gets a single
	// concise entry per toggle.
	a.tasksList = tview.NewList().
		ShowSecondaryText(false).
		SetHighlightFullLine(true)
	a.tasksList.SetBackgroundColor(a.palette.BgReasoning)
	a.tasksList.SetMainTextColor(a.palette.TextMain)
	a.tasksList.SetSelectedBackgroundColor(a.palette.BgSelect)
	a.tasksList.SetSelectedTextColor(a.palette.Lavender)
	a.tasksList.SetBorderPadding(1, 1, 3, 2)
	a.tasksTitle = tview.NewTextView().SetDynamicColors(true)
	a.tasksTitle.SetBackgroundColor(a.palette.BgReasoning)
	a.tasksTitle.SetText(fmt.Sprintf(" [%s]TASKS[-]", a.palette.HexPurple))
	a.tasksTitle.SetBorderPadding(0, 0, 2, 2)
	a.tasksPanel = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.tasksTitle, 1, 0, false).
		AddItem(a.tasksList, 0, 1, true)
	a.tasksPanel.SetBackgroundColor(a.palette.BgReasoning)

	a.memoriesList = tview.NewList().
		ShowSecondaryText(true).
		SetHighlightFullLine(true)
	a.memoriesList.SetBackgroundColor(a.palette.BgReasoning)
	a.memoriesList.SetMainTextColor(a.palette.TextMain)
	a.memoriesList.SetSecondaryTextColor(a.palette.TextDim)
	a.memoriesList.SetSelectedBackgroundColor(a.palette.BgSelect)
	a.memoriesList.SetSelectedTextColor(a.palette.Lavender)
	a.memoriesList.SetBorderPadding(1, 1, 3, 2)
	a.memoriesList.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyDelete, tcell.KeyBackspace2:
			a.deleteSelectedMemory()
			return nil
		}
		return event
	})
	a.memoriesTitle = tview.NewTextView().SetDynamicColors(true)
	a.memoriesTitle.SetBackgroundColor(a.palette.BgReasoning)
	a.memoriesTitle.SetText(fmt.Sprintf(" [%s]MEMORIES[-] [%s]Delete removes · Enter clears hint[-]", a.palette.HexPurple, a.palette.HexFaint))
	a.memoriesTitle.SetBorderPadding(0, 0, 2, 2)
	a.memoriesPanel = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.memoriesTitle, 1, 0, false).
		AddItem(a.memoriesList, 0, 1, true)
	a.memoriesPanel.SetBackgroundColor(a.palette.BgReasoning)
	a.buildRemindersPanel()

	a.testView = tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(true)
	a.testView.SetBackgroundColor(a.palette.BgReasoning)
	a.testView.SetTextColor(a.palette.TextMain)
	a.testView.SetBorderPadding(1, 1, 3, 2)
	a.testPanel = tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.testView, 0, 1, true)
	a.testPanel.SetBackgroundColor(a.palette.BgReasoning)

	a.footer = tview.NewTextView().SetDynamicColors(true)
	a.footer.SetBackgroundColor(a.palette.BgRoot)
	a.footer.SetBorderPadding(1, 1, 2, 2)

	// Lower-left agent + state pill. Renders "agent: <name> · <state>"
	// alongside the [Ctl+A] switch hint, mirroring the same vocabulary
	// used by the per-turn assistant label.
	a.statusBar = tview.NewTextView().SetDynamicColors(true)
	a.statusBar.SetBackgroundColor(a.palette.BgRoot)
	a.statusBar.SetBorderPadding(1, 1, 2, 2)

	// The cwd/ctx/refs status line now lives inside the same card as the
	// input field (see inputCard below), sharing its background so the
	// two read as one cohesive component.
	a.contextBar = tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignLeft).
		SetWrap(false)
	a.contextBar.SetBackgroundColor(a.palette.BgInput)
	a.contextBar.SetTextColor(a.palette.TextDim)
	a.contextBar.SetBorderPadding(0, 1, promptTextInset, promptTextInset)

	// The prompt bar gets generous padding in its own background color so
	// it "feels larger" and unmistakably reads as the text-entry surface,
	// rather than growing an actual border. The "›" indicator lives inside
	// the field itself (as its label), with its background explicitly
	// pinned to bgInput so it always matches the field surface exactly.
	a.input = tview.NewInputField().
		SetFieldBackgroundColor(a.palette.BgInput).
		SetFieldTextColor(a.palette.TextMain)
	a.input.SetLabel("")
	a.input.SetLabelStyle(tcell.StyleDefault.Foreground(a.palette.Lavender).Background(a.palette.BgInput))
	// Use tview's native placeholder so the field remains empty while the
	// hint is shown — this keeps GetText() returning "" (so submit guards
	// don't trip on the placeholder) and lets cursor/backspace behave
	// normally without a manual SetInputCapture shim.
	a.input.SetPlaceholder("Type a command or message (use / for commands)")
	a.input.SetPlaceholderTextColor(a.palette.TextFaint)
	a.input.SetPlaceholderStyle(tcell.StyleDefault.Foreground(a.palette.TextFaint).Background(a.palette.BgInput))
	// The input hint line (contextBar) alternates between session meta
	// and an inline command/reference palette based on the input's
	// first character. updateInputHint recomputes that state and
	// refreshContextBar renders it.
	a.input.SetChangedFunc(func(text string) {
		// Any non-empty text input (including slash commands) exits
		// about mode automatically so the user can chat without
		// having to type /about again to dismiss the splash.
		if a.aboutMode && text != "" {
			a.setAboutMode(false)
		}
		// A pasted (or typed) block spanning multiple lines is kept as
		// one message rather than being split at each newline; flag it
		// so the hint line can show a "multi-line" cue instead of the
		// command/reference palette.
		a.multiLineInput = strings.Contains(text, "\n")
		a.updateInputHint(text)
		a.refreshContextBar()
	})
	a.input.SetBackgroundColor(a.palette.BgInput)
	a.input.SetBorderPadding(1, 0, promptTextInset, promptTextInset)
	a.input.SetDoneFunc(func(key tcell.Key) {
		if key == tcell.KeyEnter {
			a.submit()
		}
	})
	// Tab / Shift+Tab cycle the highlighted entry in the command
	// palette while it is active; Enter completes the highlighted
	// command into the input unless the typed token is already an
	// exact command (then it submits normally). Arrow keys are left
	// untouched so the text cursor behaves as usual.
	a.input.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		// Global input history navigation (Up/Down). This takes
		// priority over the command palette so the user can always
		// recall prior input regardless of what hint mode is active.
		// When hintMode is "command" (slash palette), Up/Down still
		// navigate history rather than the palette — Tab/Shift+Tab
		// remain the palette navigation keys.
		// "@" file picker: Up/Down move, Tab/Enter select, Esc cancels.
		if ev, handled := a.handleReferenceKey(event); handled {
			return ev
		}
		// Esc in the input closes a side pane (tasks, reminders,
		// canvas, …) and returns the right column to activity.
		if event.Key() == tcell.KeyEscape && a.closeSidePanel() {
			return nil
		}
		// /add, /use, /dirs argument hints: Tab completes the
		// highlighted suggestion, Shift+Tab moves the highlight.
		if a.hintMode == "wsargs" && len(a.wsArgs) > 0 {
			switch event.Key() {
			case tcell.KeyTab:
				a.completeWorkspaceArg()
				return nil
			case tcell.KeyBacktab:
				a.wsArgSel = (a.wsArgSel + 1) % len(a.wsArgs)
				a.refreshContextBar()
				return nil
			}
		}
		// Tab hops to a mounted question card, unless the slash
		// palette is using Tab to cycle its matches.
		if event.Key() == tcell.KeyTab && !(a.hintMode == "command" && len(a.hintMatches) > 0) {
			if v := a.liveCardView(); v != nil {
				a.tv.SetFocus(v)
				return nil
			}
		}
		switch event.Key() {
		case tcell.KeyCtrlU:
			a.killInputToLineStart()
			return nil
		case tcell.KeyUp:
			a.navigateInputHistory(-1)
			return nil
		case tcell.KeyDown:
			a.navigateInputHistory(1)
			return nil
		}
		if a.hintMode != "command" || len(a.hintMatches) == 0 {
			return event
		}
		switch event.Key() {
		case tcell.KeyTab:
			a.hintSelected = (a.hintSelected + 1) % len(a.hintMatches)
			a.refreshContextBar()
			return nil
		case tcell.KeyBacktab:
			a.hintSelected = (a.hintSelected - 1 + len(a.hintMatches)) % len(a.hintMatches)
			a.refreshContextBar()
			return nil
		case tcell.KeyEnter:
			typed := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(a.input.GetText()), "/"))
			// Compare the command token only, so "/telemetry off" runs
			// with its argument instead of being completed back to
			// "/telemetry " (which silently dropped the argument).
			if i := strings.IndexAny(typed, " \t"); i != -1 {
				typed = typed[:i]
			}
			// Exact match already typed: let submit run it.
			for _, c := range a.hintMatches {
				if c.cmd == typed {
					return event
				}
			}
			// Otherwise complete to the highlighted command and stay
			// in the field so the user can add arguments / confirm.
			sel := a.hintMatches[a.hintSelected]
			a.input.SetText("/" + sel.cmd + " ")
			return nil
		}
		return event
	})

	// Pre-build the About TextViews so toggling aboutMode (via
	// /about) is just a layout swap rather than a rebuild. The ASCII
	// view is left-aligned, the intro is a wrapped body mirroring
	// the splash used by renderStartupSplash / renderAboutSplash.
	a.aboutAscii = tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(false).
		SetTextAlign(tview.AlignLeft)
	a.aboutAscii.SetBackgroundColor(a.palette.BgRoot)
	a.aboutAscii.SetTextColor(a.palette.Purple)
	a.aboutAscii.SetBorderPadding(2, 1, 4, 2)
	a.aboutAscii.SetText(a.loadAsciiArt())

	a.aboutBody = tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(true)
	a.aboutBody.SetBackgroundColor(a.palette.BgRoot)
	a.aboutBody.SetTextColor(a.palette.TextMain)
	// Left padding 3 matches newPanel's body padding so the intro text
	// starts in the same column as the Cognition/Activity text.
	a.aboutBody.SetBorderPadding(2, 1, 3, 2)
	a.aboutBody.SetText(a.renderAboutIntro())

	// Stack reasoning and activity directly so their backgrounds connect.
	// Activity gets priority over Cognition (2:3 ratio) so longer event
	// logs don't get squeezed off the bottom of the screen. We use
	// proportion 0 (flex) for activity so it grows to fit its
	// contents up to a sensible cap, while cognition is held at a
	// minimum 3 share so the model monologue always has room to
	// stream.
	right := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(reasoningPanel, 0, 2, false).
		AddItem(activityPanel, 0, 3, false)
	right.SetBackgroundColor(a.palette.BgReasoning)

	// In aboutMode the "Conversation" title is hidden by using the
	// bare transcript TextView in place of the full panel, so the
	// ASCII art reads from the very top of the surface. The intro
	// takes the right column at exactly the normal right-column width.
	var main *tview.Flex
	if a.aboutMode {
		main = a.newMainSplit(a.buildAboutLeft(), a.aboutBody)
	} else {
		main = a.newMainSplit(transcriptPanel, right)
	}

	inputRow := a.newInputRow()
	a.inputRow = inputRow

	headerRow := tview.NewFlex().
		AddItem(a.header, 0, 1, false).
		AddItem(a.headerRight, 0, 1, false)
	headerRow.SetBackgroundColor(a.palette.BgRoot)

	// Footer row: lower-left agent + state pill, lower-right
	// panel shortcuts. The two TextViews share the bottom row so the
	// the bottom edge of the screen stays anchored while the rest of
	// the layout flexes.
	footerRow := tview.NewFlex().
		AddItem(a.statusBar, 0, 1, false).
		AddItem(a.footer, 0, 1, false)
	footerRow.SetBackgroundColor(a.palette.BgRoot)

	layout := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(headerRow, 3, 0, false).
		AddItem(spacerBox(a.palette.BgRoot), panelGutter, 0, false).
		AddItem(main, 0, 1, false).
		AddItem(spacerBox(a.palette.BgRoot), panelGutter, 0, false).
		AddItem(a.newInputDock(), a.inputDockHeight(), 0, true).
		AddItem(footerRow, 3, 0, false)
	layout.SetBackgroundColor(a.palette.BgRoot)

	a.pages = tview.NewPages().
		AddPage("main", layout, true, true)
	a.rootFlex = layout

	a.tv.SetRoot(a.pages, true)
	a.tv.SetFocus(a.input)
	a.tv.SetInputCapture(a.globalKeys)
	a.refreshHeader()
	a.refreshHeaderRight()
	a.refreshContextBar()
	a.refreshFooter()
	a.setActivePanel("activity")
	a.appendActivity("Developed by TJ Coder / AI Labs")
	a.appendActivity("Loaded provider " + a.provider.BaseURL())
	// Signed out: a soft hint only. Opening the sign-in form on launch took
	// the screen before the user had said anything; /login (or sending a
	// first message) opens the same options when they are ready.
	signedOut := false
	if e, ok := a.provider.(*client.Ergo); ok && !e.Authenticated() {
		signedOut = true
		a.appendActivity("Not signed in to tjcoder. Type a message or /login to get started.")
	}
	a.refreshErgoBalanceAsync()
	a.appendActivity("Enabled tools: " + strings.Join(a.enabledToolList(), ", "))

	// If the agent has not yet had a chance to respond (no history),
	// kick off the cognition-recap trigger so the Cognition pane warms
	// up with a one-paragraph summary of the current session state.
	a.firstRun = true
	// The recap is a model call: skip it while signed out (it would only
	// fail with an auth error). It is not re-run after sign-in.
	if len(a.history) == 0 && !signedOut {
		a.appendActivity("[cognition] priming with a non-interactive recap...")
		go a.runCognitionRecap()
	}
}

// userMessageMaxWidth returns the widest line, in cells, that a
// user message is allowed to occupy before it is word-wrapped to
// fit. The cap derives from the live conversation-pane width so
// bubbles track the available space on any terminal size. The
// minimum guarantees the bubble is always at least 24 cells wide
// even on extremely narrow terminals so it remains readable.
//
// A "wrapped" message (one whose text must break across lines) is
// sized to fill the entire pane so every line shares one continuous
// highlight edge, like a modern messaging bubble. Short messages stay
// compact.
const (
	userMessageMinWidth = 24
	// userMessageMaxWidth is the historical hard ceiling. It is no longer
	// applied as a cap on the live pane width (bubbles now track the
	// actual conversation-pane width). It is retained only as an upper
	// bound for the explicit /config override so a bad value can't
	// overflow the screen.
	userMessageMaxWidth = 80
	// userMessagePadding is the inner horizontal inset (left + right, in
	// cells) applied to user-message bubbles so text sits comfortably
	// inside the purple highlight instead of hugging its edge.
	userMessagePadding = 2
)

func (a *App) userMessageMaxWidth() int {
	// 1. If the user pinned an explicit cap in /config, honor it
	//    (clamped to sane bounds so a bad value can't make bubbles
	//    invisible or wider than the screen).
	if a.config.UserMessageMaxWidth > 0 {
		w := a.config.UserMessageMaxWidth
		if w < userMessageMinWidth {
			return userMessageMinWidth
		}
		if w > userMessageMaxWidth {
			return userMessageMaxWidth
		}
		return w
	}
	// 2. Otherwise, derive from the live conversation body width.
	//    Read it from tview so the cap matches what the user is
	//    actually *seeing*, not a constant estimate. Falls back to
	//    a sane default (80-col terminal) during unit tests where
	//    no screen is mounted.
	cols := 0
	if a.transcript != nil {
		_, _, w, _ := a.transcript.GetRect()
		cols = w
	}
	if cols <= 0 {
		return 38
	}
	// Subtract the 3-left + 2-right border padding the body has
	// so we never overflow the visible cell area.
	body := cols - 5
	if body < userMessageMinWidth {
		return userMessageMinWidth
	}
	return body
}

// wordWrap breaks s on whitespace so no output line exceeds width
// cells. Existing newlines are preserved as hard breaks. Words
// longer than width are emitted on their own line rather than
// split (we don't slice inside runes).
func wordWrap(s string, width int) []string {
	if width <= 0 {
		return strings.Split(s, "\n")
	}
	var out []string
	for _, paragraph := range strings.Split(s, "\n") {
		if paragraph == "" {
			out = append(out, "")
			continue
		}
		words := strings.Fields(paragraph)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		var line string
		for _, w := range words {
			if utf8.RuneCountInString(w) > width {
				// Flush whatever we have, emit the oversized
				// word on its own line, then start fresh.
				if line != "" {
					out = append(out, line)
					line = ""
				}
				out = append(out, w)
				continue
			}
			candidate := w
			if line != "" {
				candidate = line + " " + w
			}
			if utf8.RuneCountInString(candidate) > width {
				out = append(out, line)
				line = w
			} else {
				line = candidate
			}
		}
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func (a *App) renderUserMessage(prompt string) string {
	maxWidth := a.userMessageMaxWidth()
	// Inner horizontal padding around the message text.
	padding := userMessagePadding
	// Wrap to the *inner* content width (maxWidth minus the two padding
	// cells) so a wrapped line plus its padding never exceeds maxWidth.
	// Wrapping to maxWidth directly produced content lines one cell wider
	// than the bubble border, which broke the continuous purple edge.
	innerWidth := maxWidth - padding*2
	if innerWidth < userMessageMinWidth {
		innerWidth = userMessageMinWidth
	}
	lines := wordWrap(prompt, innerWidth)
	maxLen := 0
	for _, line := range lines {
		if l := utf8.RuneCountInString(line); l > maxLen {
			maxLen = l
		}
	}
	width := maxLen + padding*2
	// A "wrapped" message is one whose whitespace-normalized length exceeds
	// a single line, i.e. the text had to break across lines. In that case
	// the bubble takes the full conversation-pane width so that every line
	// (long and short alike) shares one continuous highlight edge — like a
	// modern messaging bubble that fills the available space when narrow.
	// Hard newlines are deliberately collapsed here so a short multi-line
	// message stays compact instead of stretching edge-to-edge.
	normalized := utf8.RuneCountInString(strings.Join(strings.Fields(prompt), " "))
	if normalized > innerWidth {
		width = maxWidth
	}
	// Use non-breaking spaces so tview doesn't trim trailing spaces and the
	// background color fills the entire bubble width.
	nbsp := "\u00A0"
	blank := strings.Repeat(nbsp, width)
	innerPad := strings.Repeat(nbsp, padding)

	// Border and content lines use explicit fg+bg color tags (rather than
	// shorthand like "[-:%s:-]") so tview's color-region tracker carries
	// the bubble's background through any SetText/GetText round trip
	// (e.g. updateAssistantTurnLabel re-stitches the whole transcript
	// when the assistant label changes). The closing tag re-states the
	// bubble's background so the colored region is properly closed
	// before the newline and adjacent lines don't bleed into each
	// other. The visible output is identical: the border lines are
	// still non-breaking spaces fully painted in HexPurple.
	purple := a.palette.HexPurple
	main := a.palette.HexWhite
	root := a.palette.HexRoot
	var b strings.Builder
	fmt.Fprintf(&b, "[%[1]s:%[1]s:-]%[3]s[%[2]s:%[2]s:-]\n", purple, root, blank)
	for _, line := range lines {
		padded := innerPad + line
		// Pad with non-breaking spaces to preserve trailing space width
		extra := width - utf8.RuneCountInString(padded)
		if extra > 0 {
			padded += strings.Repeat(nbsp, extra)
		}
		fmt.Fprintf(&b, "[%[1]s:%[2]s:b]%[4]s[%[3]s:%[3]s:-]\n", main, purple, root, padded)
	}
	// Final border line followed by an explicit `[-:-:-]` reset on its
	// own so the bubble's purple background does not bleed into the
	// following assistant label / body. Without the trailing reset,
	// tview's tag parser carries the prior `bg=purple` style into the
	// next region's "no-bg-specified" tag (e.g. `[purple::b]`) and the
	// label ends up rendered as purple-on-purple, which is what the
	// user reported as "transparent lettering on a purple background".
	fmt.Fprintf(&b, "[%[1]s:%[1]s:-]%[3]s[%[2]s:%[2]s:-]\n", purple, root, blank)
	fmt.Fprint(&b, "[-:-:-]\n")
	return b.String()
}

func (a *App) restyleLegacyUserMessages(text string) string {
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	var out []string
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		// Detect old user message format (with or without the old "You" label)
		if strings.Contains(line, "["+a.palette.HexLavender+"::b]You[-:-:-]") ||
			(strings.Contains(line, "["+a.palette.HexMain+":"+a.palette.HexPurple+":b]") && i > 0 && strings.Contains(lines[i-1], "You")) {
			// Collect all lines until blank or next label
			var content []string
			for j := i + 1; j < len(lines); j++ {
				next := lines[j]
				if strings.TrimSpace(next) == "" {
					break
				}
				if strings.Contains(next, "Coder is thinking") || strings.Contains(next, "Coder replied:") || strings.Contains(next, "Coder says:") {
					break
				}
				// Extract content from styled lines
				if strings.Contains(next, "["+a.palette.HexMain+":"+a.palette.HexPurple+":b]") {
					payload := strings.TrimSpace(strings.SplitN(next, "]", 2)[1])
					payload = strings.TrimSuffix(payload, "[-:-:-]")
					content = append(content, strings.TrimSpace(payload))
				} else if strings.Contains(next, "[-:"+a.palette.HexPurple+":-]") {
					// Skip a.palette.Purple border lines
					continue
				} else {
					content = append(content, strings.TrimSpace(next))
				}
				i = j
			}
			if len(content) > 0 {
				out = append(out, a.renderUserMessage(strings.Join(content, "\n")))
			}
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// restyleLegacyAssistantMessages ensures older assistant turns include a
// consistent label, a timestamp line, and applies the same transcript
// highlighting we use for new content.
func (a *App) restyleLegacyAssistantMessages(text string) string {
	if text == "" {
		return ""
	}
	lines := strings.Split(text, "\n")
	var out []string
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		out = append(out, line)
		// If this line is an assistant label, ensure the next non-empty
		// line is a timestamp. Then restyle the following content block.
		if strings.Contains(line, "Coder is thinking") || strings.Contains(line, "Coder replied:") || strings.Contains(line, "Coder says:") {
			// Look ahead for a timestamp line; if absent, insert one.
			nextIdx := i + 1
			for nextIdx < len(lines) && strings.TrimSpace(lines[nextIdx]) == "" {
				nextIdx++
			}
			needsStamp := true
			if nextIdx < len(lines) && strings.Contains(lines[nextIdx], a.palette.HexDim) {
				needsStamp = false
			}
			if needsStamp {
				stamp := formatTimestamp(time.Now())
				out = append(out, fmt.Sprintf("[%s]%s[-]", a.palette.HexDim, stamp))
			}
			// Find content block until blank line or next label and run highlight
			contentStart := i + 1
			if !needsStamp {
				contentStart = nextIdx + 1
			}
			contentEnd := contentStart
			for contentEnd < len(lines) {
				l := strings.TrimSpace(lines[contentEnd])
				if l == "" {
					break
				}
				if strings.Contains(lines[contentEnd], "Coder is thinking") || strings.Contains(lines[contentEnd], "Coder replied:") || strings.Contains(lines[contentEnd], "Coder says:") {
					break
				}
				contentEnd++
			}
			if contentEnd > contentStart {
				block := strings.Join(lines[contentStart:contentEnd], "\n")
				highlighted := a.highlightTranscriptText(block)
				out = append(out, strings.Split(highlighted, "\n")...)
				i = contentEnd - 1
			}
		}
	}
	return strings.Join(out, "\n")
}

// spacerBox is a plain, borderless filler used to create a thin gutter of
// negative space between adjacent panels without introducing a border.
func spacerBox(bg tcell.Color) *tview.Box {
	b := tview.NewBox()
	b.SetBackgroundColor(bg)
	return b
}

// newInputRow insets the prompt surface horizontally. The left beam sits
// in the last column of the standard marginX inset, and the right inset
// mirrors the left one (marginX-1 BgRoot columns) so both ends of every
// surface row carry the same number of edge columns.
func (a *App) newInputRow() *tview.Flex {
	return a.insetPromptSurface(a.newInputSurface(), true)
}

// insetPromptSurface gives sibling surfaces the exact same root gutters.
func (a *App) insetPromptSurface(surface tview.Primitive, focus bool) *tview.Flex {
	row := tview.NewFlex().
		AddItem(spacerBox(a.palette.BgRoot), marginX-1, 0, false).
		AddItem(surface, 0, 1, focus).
		AddItem(spacerBox(a.palette.BgRoot), marginX-1, 0, false)
	row.SetBackgroundColor(a.palette.BgRoot)
	return row
}

// newInputSurface builds the bgInput-backed prompt surface. Its edges are
// symmetric on every row: the beam plus marginX-1 bgInput columns on the
// left, marginX bgInput columns on the right.
func (a *App) newInputSurface() *tview.Flex {
	inner := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.input, 3, 0, true).
		AddItem(a.contextBar, 2, 0, false)
	inner.SetBackgroundColor(a.palette.BgInput)
	return a.newPromptSurface(inner, true)
}

// newPromptSurface is the shared chrome for the chat input and tunnel banner:
// BgInput fill, symmetric inner padding, and the focus-sensitive accent beam.
func (a *App) newPromptSurface(inner tview.Primitive, focusable bool) *tview.Flex {
	leftBeam := tview.NewBox()
	leftBeam.SetBackgroundColor(a.palette.BgInput)
	leftBeam.SetDrawFunc(func(screen tcell.Screen, x, y, width, height int) (int, int, int, int) {
		focus := false
		if a.input != nil {
			focus = a.input.HasFocus()
		}
		style := tcell.StyleDefault.Foreground(a.palette.Purple).Background(a.palette.BgInput)
		if !focus {
			style = tcell.StyleDefault.Foreground(a.palette.Muted).Background(a.palette.BgInput)
		}
		for row := 0; row < height; row++ {
			screen.SetContent(x, y+row, '│', nil, style)
		}
		return x, y, width, height
	})

	surface := tview.NewFlex().
		AddItem(leftBeam, 1, 0, false).
		AddItem(spacerBox(a.palette.BgInput), marginX-1, 0, false).
		AddItem(inner, 0, 1, focusable).
		AddItem(spacerBox(a.palette.BgInput), marginX, 0, false)
	surface.SetBackgroundColor(a.palette.BgInput)
	return surface
}

func (a *App) setInputPlaceholder() {
	// Native placeholder: tview renders the hint only when the field is
	// empty, so we just push the text into SetPlaceholder.
	if a.input == nil {
		return
	}
	a.input.SetPlaceholder("Type a command or message (use / for commands)")
	a.input.SetPlaceholderTextColor(a.palette.TextFaint)
	a.input.SetPlaceholderStyle(tcell.StyleDefault.Foreground(a.palette.TextFaint).Background(a.palette.BgInput))
}

// (a *App) newPanel builds a borderless content panel: a single-line label row
// (used in place of a box title) stacked above a scrollable body, both
// sharing the same subtly-elevated background so the pair reads as one
// surface without needing a border. topGap adds extra blank rows above
// the label (still within the panel's own background) for panels that
// need breathing room before their title, e.g. the two right-hand panels.
func (a *App) newPanel(title string, bg tcell.Color, topGap int) (*tview.TextView, *tview.TextView, *tview.Flex) {
	label := tview.NewTextView().SetDynamicColors(true)
	label.SetBackgroundColor(bg)
	label.SetText(fmt.Sprintf(" [%s]%s[-]", a.palette.HexPurple, strings.ToUpper(title)))
	label.SetBorderPadding(topGap, 0, 2, 2)

	body := tview.NewTextView().
		SetDynamicColors(true).
		SetWrap(true).
		SetScrollable(true)
	body.SetBackgroundColor(bg)
	body.SetTextColor(a.palette.TextMain)
	// The label text has a literal leading space before its color tag (see
	// above), so its visible text starts one column right of its own
	// padding edge. Give the body one extra column of left padding here
	// (and only here) so its content lines up directly under the title
	// instead of sitting one column to its left.
	body.SetBorderPadding(1, 1, 3, 2)

	container := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(label, 1+topGap, 0, false).
		AddItem(body, 0, 1, false)
	container.SetBackgroundColor(bg)

	return body, label, container
}

func (a *App) refreshHeader() {
	// Minimal header: program name + version. Everything else (agent,
	// model, provider, cwd, tool count, etc.) lives in the context bar
	// and footer so the top of the screen stays clean.
	title := fmt.Sprintf(
		"[%s::b] %s[-:-:-] [%s]v%s[-]",
		a.palette.HexPurple, a.productName,
		a.palette.HexDim, a.appVersion,
	)
	a.header.SetText(title)
}

func (a *App) refreshFooter() {
	// Right-aligned bottom bar: panel shortcuts only. The agent + state
	// indicator (with the [Ctl+A] hint) lives on the lower-left, so the
	// right side stays free for global Alt-shortcut hints.
	hint := func(key, label string) string {
		return fmt.Sprintf("[%s]%s[-] %s", a.palette.HexLavender, key, label)
	}
	a.footer.SetTextAlign(tview.AlignRight)
	counter := a.usageCounterSegment()
	if counter != "" {
		counter += "   "
	}
	a.footer.SetText(fmt.Sprintf(
		"  %s%s  %s  %s",
		counter,
		hint("[Alt+A]", "Activity"),
		hint("[Alt+T]", "Tasks"),
		hint("[Alt+C]", "Code"),
	))
	a.refreshStatusIndicator()
}

// agentStateLabel returns a small word describing the agent's current
// state ("online", "thinking", or "replying") so the lower-left
// indicator can flip through them in real time.
func (a *App) agentStateLabel() string {
	if a.busy {
		// Distinguish "thinking" (model mid-stream) from "replying" (model
		// has produced its first commentary chunk). assistantState is set
		// by the runner event handlers as the response streams in.
		if a.assistantState == "replied" {
			return "replying"
		}
		return "thinking"
	}
	return "online"
}

// refreshStatusIndicator renders the lower-left agent + state pill
// ("agent: ergo · online"), plus the [Ctl+A] hint. It is called from
// refreshFooter so the two halves of the bottom row stay in sync.
func (a *App) refreshStatusIndicator() {
	if a.statusBar == nil {
		return
	}
	agentName := a.currentAgent.Name
	if agentName == "" {
		agentName = "coder"
	}
	// Always "agent · provider/model", for tjcoder and ollama alike.
	// If the model id already starts with the provider, don't double it.
	providerName := client.ProviderKey(a.provider)
	modelName := a.currentModel
	if modelName == "" {
		modelName = "—"
	}
	switch {
	case providerName != "" && strings.HasPrefix(modelName, providerName+"/"):
		// already provider/model
	case providerName != "" && modelName != "—":
		modelName = providerName + "/" + modelName
	case providerName != "":
		modelName = providerName
	}
	state := a.agentStateLabel()
	stateColor := a.palette.HexLavender
	stateBold := false
	switch state {
	case "thinking":
		stateColor = a.palette.HexPurple
		stateBold = true
	case "replying":
		stateColor = a.palette.HexViolet
		stateBold = true
	}
	var stateTag string
	if stateBold {
		stateTag = fmt.Sprintf("[%s::b]%s[-:-:-]", stateColor, state)
	} else {
		stateTag = fmt.Sprintf("[%s]%s[-]", stateColor, state)
	}
	a.statusBar.SetTextAlign(tview.AlignLeft)
	// Identity + wallet take the place of the old online/thinking word.
	// Thinking still shows as a bold suffix when a turn is in flight.
	account := a.accountStatus()
	if account == "" {
		account = stateTag
	} else if state == "thinking" || state == "replying" {
		account = account + " · " + stateTag
	}
	status := fmt.Sprintf(
		"[%s::b]%s[-:-:-] [%s]·[-] [%s::b]%s[-:-:-] · %s   [%s][Ctl+A][-] switch agent",
		a.palette.HexLavender, agentName,
		a.palette.HexDim, a.palette.HexLavender, modelName,
		account, a.palette.HexLavender,
	)
	a.statusBar.SetText(status)
}

// accountStatus is "email · $balance" for a signed-in ergo user, or "".
func (a *App) accountStatus() string {
	id, ok := auth.LoadErgoIdentity()
	email := ""
	if ok {
		email = strings.TrimSpace(id.Email)
	}
	if email == "" && !a.ergoBalanceKnown {
		return ""
	}
	var parts []string
	if email != "" {
		parts = append(parts, fmt.Sprintf("[%s]%s[-]", a.palette.HexLavender, tview.Escape(email)))
	}
	if a.ergoBalanceKnown {
		parts = append(parts, fmt.Sprintf("[%s]%s[-]", a.palette.HexDim, formatCents(a.ergoBalanceCents)))
	}
	return strings.Join(parts, fmt.Sprintf(" [%s]·[-] ", a.palette.HexDim))
}

// refreshHeaderRight updates the right-aligned [Alt+I] / [Ctl+F] /
// [F11] hints. The "Fullscreen" label flips to "Exit Fullscreen"
// when the right column is hidden. Both Ctrl+F and F11 trigger
// fullscreen so the user can pick whichever is more natural; Ctrl+F
// is the mnemonic primary and F11 is the muscle-memory alias from
// browsers / editors.
func (a *App) refreshHeaderRight() {
	if a.headerRight == nil {
		return
	}
	fsLabel := "Fullscreen"
	if a.fullscreen {
		fsLabel = "Exit Fullscreen"
	}
	a.headerRight.SetText(fmt.Sprintf(
		"[%s][Alt+I][-] About   [%s][Ctl+F][-] %s   [%s][Ctl+E][-] Panel",
		a.palette.HexLavender, a.palette.HexLavender, fsLabel, a.palette.HexLavender,
	))
}

func (a *App) refreshContextBar() string {
	// The hint line alternates between the inline command/reference
	// palette (while the user is typing a "/" or "@" prefix) and the
	// session meta line (cwd / context / refs) otherwise.
	var line string
	switch a.hintMode {
	case "command":
		line = a.renderCommandPalette()
	case "mcp":
		line = tview.Escape(a.mcpTip(a.hintInput()))
	case "wsargs":
		line = a.renderWorkspaceArgPalette()
	case "reference":
		line = a.renderReferencePalette()
	case "multiline":
		line = a.renderMultiLineHint()
	default:
		line = a.renderMetaBar()
	}
	if a.contextBar != nil {
		a.contextBar.SetWrap(a.hintMode == "mcp")
		a.contextBar.SetText(line)
	}
	return line
}

// updateInputHint inspects the current input text and sets the hint-line
// mode and (for command mode) the filtered command matches. A leading
// "/" activates the command palette; a leading "@" activates the
// reference palette (stubbed pending a workspace file index); anything
// else reverts the line to session meta.
func (a *App) updateInputHint(text string) {
	switch {
	case a.multiLineInput:
		// Multi-line input (pasted block): no palette. The meta bar
		// renders a dedicated multi-line cue instead.
		a.hintMode = "multiline"
		a.hintMatches = nil
		a.hintSelected = 0
	case strings.HasPrefix(text, "/") && a.wsArgHint(text):
		// "/add …", "/use …", "/dirs rm …", "/mcp …": argument palette.
	case isMCPHint(text) && strings.ContainsAny(text, " \t"):
		// Free-form /mcp add arguments: keep the contextual usage tip.
		a.hintMode = "mcp"
		a.hintMatches = nil
		a.hintSelected = 0
	case strings.HasPrefix(text, "/"):
		q := strings.ToLower(strings.TrimPrefix(text, "/"))
		// Match on the first token only so arguments don't disturb the
		// palette once a command has been chosen.
		if i := strings.IndexAny(q, " \t"); i != -1 {
			q = q[:i]
		}
		matches := make([]slashCommand, 0, len(slashCommands))
		for _, c := range slashCommands {
			if q == "" || strings.HasPrefix(c.cmd, q) {
				matches = append(matches, c)
			}
		}
		a.hintMode = "command"
		a.hintMatches = matches
		if a.hintSelected >= len(matches) {
			a.hintSelected = 0
		}
	case a.updateReferenceHint(text):
		// "@query" being typed: reference palette (state set inside).
	default:
		a.hintMode = ""
		a.hintMatches = nil
		a.hintSelected = 0
		a.refMatches = nil
	}
}

// paletteWidth returns the number of columns available for the hint line
// content, accounting for the contextBar's horizontal border padding.
func (a *App) paletteWidth() int {
	if a.contextBar == nil {
		return 80
	}
	_, _, w, _ := a.contextBar.GetInnerRect()
	if w <= 0 {
		w = 80
	}
	return w
}

// renderCommandPalette renders the matched "/" commands as a single
// horizontally-windowed line. The highlighted entry (hintSelected) is
// always kept within the visible window; minimal chevrons ("‹" / "›")
// flag content clipped off either edge.
func (a *App) renderCommandPalette() string {
	if len(a.hintMatches) == 0 {
		return fmt.Sprintf(" [%s]no matching commands[-] ", a.palette.HexFaint)
	}
	// Plain (untagged) label per entry, used for width accounting.
	labels := make([]string, len(a.hintMatches))
	for i, c := range a.hintMatches {
		labels[i] = "/" + c.cmd
	}
	const sep = "  "
	width := a.paletteWidth()
	// Reserve two columns for potential chevrons on each side.
	budget := width - 4
	if budget < 8 {
		budget = 8
	}

	// Grow a window around hintSelected until it no longer fits.
	start, end := a.hintSelected, a.hintSelected+1
	used := len(labels[a.hintSelected])
	for {
		grew := false
		if end < len(labels) {
			if cost := len(sep) + len(labels[end]); used+cost <= budget {
				used += cost
				end++
				grew = true
			}
		}
		if start > 0 {
			if cost := len(sep) + len(labels[start-1]); used+cost <= budget {
				used += cost
				start--
				grew = true
			}
		}
		if !grew {
			break
		}
	}

	var b strings.Builder
	b.WriteString(" ")
	if start > 0 {
		b.WriteString(fmt.Sprintf("[%s]‹[-] ", a.palette.HexPurple))
	}
	for i := start; i < end; i++ {
		if i > start {
			b.WriteString(sep)
		}
		if i == a.hintSelected {
			// Highlighted entry: bright lavender + description hint.
			b.WriteString(fmt.Sprintf("[%s::b]%s[-:-:-]", a.palette.HexLavender, labels[i]))
		} else {
			b.WriteString(fmt.Sprintf("[%s]%s[-]", a.palette.HexPurple, labels[i]))
		}
	}
	if end < len(labels) {
		b.WriteString(fmt.Sprintf(" [%s]›[-]", a.palette.HexPurple))
	}
	// Append the highlighted command's description as a faint trailer
	// when there's room, so the user knows what the selection does.
	desc := a.hintMatches[a.hintSelected].desc
	if a.hintMatches[a.hintSelected].cmd == "mcp" {
		desc = tview.Escape(a.mcpTip(a.hintInput()))
	}
	if a.hintMatches[a.hintSelected].cmd == "compact" {
		// /compact: show which model will summarise and how full the
		// context is relative to that model's window.
		desc = a.compactTip(strings.TrimPrefix(a.hintInput(), "/"))
	}
	if desc != "" && used+len([]rune(desc))+3 <= budget {
		b.WriteString(fmt.Sprintf("   [%s]%s[-]", a.palette.HexFaint, desc))
	}
	b.WriteString(" ")
	return b.String()
}

// renderMultiLineHint renders the hint line while the input field holds a
// multi-line block (typically a paste). It reports the line count and
// reminds the user that Enter submits the whole block as one message.
func (a *App) renderMultiLineHint() string {
	lines := 1
	if a.input != nil {
		if t := a.input.GetText(); t != "" {
			lines = strings.Count(t, "\n") + 1
		}
	}
	return fmt.Sprintf(" [%s]%d-line input[-] [%s]Enter to send as one message[-] ",
		a.palette.HexPurple, lines, a.palette.HexDim)
}

// gitBranchName returns the current git branch for the workspace root, or
// "" when it can't be determined (not a repo, git missing, detached HEAD).
// It's used to annotate the context bar's cwd with e.g. "[feat/capture]".
func (a *App) gitBranchName() string {
	// Serve the cache; refresh in the background once it is stale (a
	// non-empty name must still be refreshed, or a branch switch would
	// never show up).
	if !a.gitBranchAt.IsZero() && time.Since(a.gitBranchAt) < gitBranchTTL {
		return a.gitBranch
	}
	a.refreshGitBranchAsync()
	return a.gitBranch
}

// gitBranchTTL is how long a cached branch name stays fresh before
// gitBranchName triggers an async refresh. Long enough that a burst of
// keystrokes never forks a process, short enough that a branch switch
// is picked up within a few seconds.
const gitBranchTTL = 5 * time.Second

// refreshGitBranchAsync runs `git rev-parse` on a background goroutine
// (at most one at a time) and updates the cached branch name. It is
// deliberately off the UI goroutine: the subprocess fork is the expensive
// part on Intel macOS, and it must never sit in the keystroke path.
func (a *App) refreshGitBranchAsync() {
	if a.gitBranchBusy {
		return
	}
	root := a.workspaceRoot
	if root == "" {
		return
	}
	a.gitBranchBusy = true
	go func() {
		name := ""
		if out, err := exec.Command("git", "-C", root, "rev-parse", "--abbrev-ref", "HEAD").Output(); err == nil {
			name = strings.TrimSpace(string(out))
			if name == "HEAD" {
				name = ""
			}
		}
		a.postUI(func() {
			a.gitBranchBusy = false
			a.gitBranchAt = time.Now()
			if name != a.gitBranch {
				a.gitBranch = name
				a.refreshContextBar()
			}
		})
	}()
}

func (a *App) renderMetaBar() string {
	cwd := a.workspaceRoot
	if cwd == "" {
		cwd = "."
	}
	if b := a.gitBranchName(); b != "" {
		cwd = fmt.Sprintf("%s [%s]", cwd, b)
	}
	contextText := a.contextStatusText()
	if contextText == "" {
		contextText = "unavailable"
	}

	refsText := strings.TrimSpace(strings.TrimPrefix(a.referenceSummary(), "refs:"))
	refsText = strings.TrimSpace(refsText)
	focus := false
	if a.input != nil {
		focus = a.input.HasFocus()
	}
	accent := a.palette.HexPurple
	if !focus {
		accent = a.palette.HexFaint
	}
	// Build context bar with conditional bullets:
	// - No leading bullet before cwd
	// - Skip context bullet and label if context is "unavailable"
	// - Skip refs bullet and label if refs are empty
	var line string
	if contextText == "unavailable" {
		// No context shown, no context bullet
		if refsText == "" {
			// No refs either: just progress + cwd + trailing space
			line = fmt.Sprintf("[%s]%s[-] [%s]%s[-] ",
				accent, a.progressGlyph(), a.palette.HexDim, cwd)
		} else {
			// Refs only, no context: progress + cwd + refs (no bullet before refs)
			line = fmt.Sprintf("[%s]%s[-] [%s]%s[-]   [%s]%s[-] ",
				accent, a.progressGlyph(), a.palette.HexDim, cwd, a.palette.HexDim, refsText)
		}
	} else {
		// Context is shown
		if refsText == "" {
			// Context only, no refs: progress + cwd + bullet + context (no trailing refs)
			line = fmt.Sprintf("[%s]%s[-] [%s]%s[-]   [%s]●[-] [%s]%s[-] ",
				accent, a.progressGlyph(), a.palette.HexDim, cwd, accent, a.palette.HexDim, contextText)
		} else {
			// Both context and refs: progress + cwd + bullet + context + bullet + refs
			line = fmt.Sprintf("[%s]%s[-] [%s]%s[-]   [%s]●[-] [%s]%s[-]   [%s]●[-] [%s]%s[-] ",
				accent, a.progressGlyph(), a.palette.HexDim, cwd, accent, a.palette.HexDim, contextText, accent, a.palette.HexDim, refsText)
		}
	}
	if ws := a.workspaceStatus(); ws != "" {
		line += fmt.Sprintf("[%s]%s[-]   ", a.palette.HexFaint, tview.Escape(ws))
	}
	line = a.fitMetaLine(line, cwd, refsText)
	if a.contextBar != nil {
		a.contextBar.SetText(line)
		a.contextBar.ScrollToBeginning()
	}
	return line
}

// fitMetaLine keeps the file names fully visible. A line longer than the
// bar was scrolling to its tail, so a short name like AGENTS.md rendered
// as ENTS.md. Shorten the cwd only when the line truly does not fit, and
// keep the project name (the tail) rather than the prefix.
func (a *App) fitMetaLine(line, cwd, refs string) string {
	width := a.paletteWidth()
	if width <= 0 || tview.TaggedStringWidth(line) <= width {
		return line
	}
	if cwd == "" || !strings.Contains(line, cwd) {
		return line
	}
	over := tview.TaggedStringWidth(line) - width
	// Leave a little slack so a borderline path is not cut.
	over -= 4
	if over < 1 {
		return line
	}
	short := shortenPath(cwd, utf8.RuneCountInString(cwd)-over)
	if short == cwd {
		return line
	}
	return strings.Replace(line, cwd, short, 1)
}

// shortenPath middle-ellipsizes a path, always keeping the last segment.
func shortenPath(path string, keep int) string {
	runes := []rune(path)
	if keep >= len(runes) {
		return path
	}
	if keep < 12 {
		keep = 12
	}
	base := path
	if i := strings.LastIndex(path, "/"); i >= 0 && i < len(path)-1 {
		base = path[i+1:]
	}
	tail := "…/" + base
	if utf8.RuneCountInString(tail) >= keep {
		return tail
	}
	head := keep - utf8.RuneCountInString(tail)
	if head > len(runes) {
		head = len(runes)
	}
	return string(runes[:head]) + tail
}

// renderProgressBar builds a compact 12-segment bar with a highlighted
// current segment; an over-full window fills every segment.
func (a *App) renderProgressBar(used, total int) string {
	const segments = 12
	if total <= 0 {
		return ""
	}
	pct := float64(used) / float64(total)
	consumed := int(pct * float64(segments))
	if consumed < 0 {
		consumed = 0
	}
	if consumed > segments-1 {
		consumed = segments - 1
	}
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i < segments; i++ {
		switch {
		case i < consumed:
			b.WriteString(fmt.Sprintf("[%s]%s[-]", a.palette.HexDim, "━"))
		case i == consumed:
			b.WriteString(fmt.Sprintf("[%s]%s[-]", a.palette.HexPurple, "▮"))
		default:
			b.WriteString(fmt.Sprintf("[%s]%s[-]", a.palette.HexDim, "·"))
		}
	}
	b.WriteString("]")
	return b.String()
}

// formatWithCommas formats an integer with comma separators, e.g. 126980 -> "126,980"
func formatWithCommas(n int) string {
	if n < 0 {
		n = -n
		return "-" + formatWithCommas(n)
	}
	s := strconv.FormatInt(int64(n), 10)
	if len(s) <= 3 {
		return s
	}
	var parts []string
	for len(s) > 3 {
		parts = append([]string{s[len(s)-3:]}, parts...)
		s = s[:len(s)-3]
	}
	if s != "" {
		parts = append([]string{s}, parts...)
	}
	return strings.Join(parts, ",")
}

// formatTokensCompactTUI renders a token count using K/M suffixes.
// Mirrors tooling.formatTokensCompact but lives in the tui package
// to avoid a cross-package dependency.
func formatTokensCompactTUI(n int) string {
	if n < 1000 {
		return fmt.Sprintf("%d", n)
	}
	if n < 1_000_000 {
		v := float64(n) / 1000
		if v == float64(int(v)) {
			return fmt.Sprintf("%dK", int(v))
		}
		return fmt.Sprintf("%.1fK", v)
	}
	v := float64(n) / 1_000_000
	if v == float64(int(v)) {
		return fmt.Sprintf("%dM", int(v))
	}
	return fmt.Sprintf("%.1fM", v)
}

func (a *App) progressGlyph() string {
	if !a.busy {
		// Use the larger filled bullet so it matches other separators.
		return "●"
	}
	return spinner[a.spinIdx%len(spinner)]
}

func (a *App) startSpinner() {
	a.stopSpinner()
	stop := make(chan struct{})
	a.spinStop = stop
	go func() {
		ticker := time.NewTicker(120 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				a.postUIWait(func() {
					if !a.busy {
						return
					}
					a.spinIdx = (a.spinIdx + 1) % len(spinner)
					a.refreshContextBar()
				})
			case <-stop:
				return
			}
		}
	}()
}

func (a *App) stopSpinner() {
	if a.spinStop != nil {
		close(a.spinStop)
		a.spinStop = nil
	}
}

// altPanel maps Alt/Option+letter to a panel. On macOS the Option key
// usually arrives as the composed character (å for Option+A) with no
// ModAlt bit, so both forms are accepted.
func altPanel(event *tcell.EventKey) string {
	r := event.Rune()
	if event.Modifiers()&tcell.ModAlt != 0 {
		switch unicode.ToLower(r) {
		case 'a':
			return "activity"
		case 't':
			return "tasks"
		case 'c':
			return "canvas"
		case 'i':
			return "about"
		case 'f':
			return "fullscreen"
		}
	}
	switch r {
	case 'å', 'Å': // Option+A
		return "activity"
	case '†': // Option+T
		return "tasks"
	case 'ç', 'Ç': // Option+C
		return "canvas"
	case 'ˆ': // Option+I
		return "about"
	case 'ƒ': // Option+F
		return "fullscreen"
	}
	return ""
}

func (a *App) globalKeys(event *tcell.EventKey) *tcell.EventKey {
	if os.Getenv("CODER_DEBUG_FOCUS") == "1" && a.leftPane != nil {
		f := a.tv.GetFocus()
		fmt.Fprintf(os.Stderr, "[focus-debug] key=%v focus=%T\n", event.Key(), f)
	}
	if event.Key() == tcell.KeyCtrlC {
		a.tv.Stop()
		return nil
	}
	// Voice barge-in: Esc while speaking aborts TTS and yields the floor.
	if event.Key() == tcell.KeyEscape && a.voiceSpeaking() {
		a.onBargeIn()
		return nil
	}
	if a.swallowBurstTail(event) {
		return nil
	}
	if a.handleMCPTunnelBarKey(event) {
		return nil
	}
	// Alt-letter shortcuts for panel display (informational only, focus stays on input).
	if panel := altPanel(event); panel != "" {
		switch panel {
		case "activity":
			a.showPanel("activity")
		case "tasks":
			a.showPanel("tasks")
		case "canvas":
			a.showPanel("canvas")
		case "about":
			a.setReasoningSplash()
		case "fullscreen":
			a.toggleFullscreen()
		}
		return nil
	}
	if event.Key() == tcell.KeyCtrlA {
		a.openAgentModal()
		return nil
	}
	if event.Key() == tcell.KeyCtrlT {
		a.openToolModal()
		return nil
	}
	// Ctrl+E focuses the right-column body (canvas/activity/tasks) so
	// the user can scroll it with arrows/PgUp/PgDn; Esc returns focus to
	// the chat input (see the activity TextView's input capture).
	if event.Key() == tcell.KeyCtrlE {
		if a.activePanel != "" && a.activePanel != "activity" {
			switch a.activePanel {
			case "tasks":
				if a.tasksList != nil {
					a.tv.SetFocus(a.tasksList)
				}
			case "memories":
				if a.memoriesList != nil {
					a.tv.SetFocus(a.memoriesList)
				}
			case "reminders":
				if a.remindersList != nil {
					a.tv.SetFocus(a.remindersList)
				}
			default:
				if a.activity != nil {
					a.tv.SetFocus(a.activity)
				}
			}
		} else if a.activity != nil {
			a.tv.SetFocus(a.activity)
		}
		return nil
	}
	if event.Key() == tcell.KeyCtrlP || event.Key() == tcell.KeyF2 {
		a.openModelModal()
		return nil
	}
	if event.Key() == tcell.KeyCtrlL {
		a.dispatchSlash("/clear") // same mid-turn policy as /clear
		return nil
	}
	// Ctrl-U edits text (readline "kill to start of line") when a text
	// field has focus; only scroll the transcript when it doesn't, so
	// the chat input (and modal form fields) actually receive it.
	if event.Key() == tcell.KeyCtrlU && a.textEntryFocused() {
		return event
	}
	if event.Key() == tcell.KeyPgUp || event.Key() == tcell.KeyCtrlU {
		a.scrollTranscript(-12)
		return nil
	}
	if event.Key() == tcell.KeyPgDn || event.Key() == tcell.KeyCtrlD {
		a.scrollTranscript(12)
		return nil
	}
	return event
}

// textEntryFocused reports whether keyboard focus is on a widget that
// edits text (the chat input or a modal form field), so editing keys
// such as Ctrl-U reach it instead of a global shortcut.
func (a *App) textEntryFocused() bool {
	if a.tv == nil {
		return false
	}
	f := a.tv.GetFocus()
	switch f.(type) {
	case *tview.InputField, *tview.TextArea:
		return true
	}
	// A question card typing an Other… answer or a password clears
	// its own buffer on Ctrl-U.
	if lp := a.livePrompt; lp != nil && f == tview.Primitive(lp.view) && lp.textEntry != nil {
		return lp.textEntry()
	}
	return false
}

// killInputToLineStart implements readline's Ctrl-U on the chat input:
// delete from the cursor back to the start of the current line, keeping
// whatever follows the cursor. tview's own Ctrl-U deletes the whole line
// and InputField exposes no cursor position, so this replays
// Shift+Home (select back to the line start) and Backspace (delete the
// selection) through the field's own handler. It runs synchronously on
// the event loop and takes no locks.
func (a *App) killInputToLineStart() {
	if a.input == nil {
		return
	}
	h := a.input.InputHandler()
	setFocus := func(p tview.Primitive) {
		if a.tv != nil {
			a.tv.SetFocus(p)
		}
	}
	h(tcell.NewEventKey(tcell.KeyHome, 0, tcell.ModShift), setFocus)
	h(tcell.NewEventKey(tcell.KeyBackspace2, 0, tcell.ModNone), setFocus)
}

// handleProvidersCommand dispatches the /providers slash command:
//
//	/providers              → open the provider manager
//	/providers list         → print the registry to the activity log
//	/providers add          → open the new-provider editor
//	/providers use <name>   → activate a provider
func (a *App) handleProvidersCommand(parts []string) {
	if len(parts) > 1 {
		switch strings.ToLower(parts[1]) {
		case "list":
			reg := providers.Load()
			for _, p := range reg.Providers {
				marker := " "
				if p.Name == reg.Active {
					marker = "*"
				}
				a.appendActivity(fmt.Sprintf("%s %s — %s (auth: %s)", marker, p.Name, p.BaseURL, p.Auth))
			}
			return
		case "add":
			a.openProviderEditor(providers.Config{})
			return
		case "use", "activate":
			if len(parts) < 3 {
				a.appendActivity("usage: /providers use <name>")
				return
			}
			name := strings.TrimSpace(parts[2])
			cfg, ok := providers.Get(name)
			if !ok {
				a.appendActivity(fmt.Sprintf("Provider %q not found", name))
				return
			}
			a.useProvider(cfg)
			return
		}
	}
	a.openProvidersModal()
}

func (a *App) handleSlashCommand(cmd string) {
	parts := strings.Fields(strings.TrimPrefix(cmd, "/"))
	if len(parts) > 0 && strings.EqualFold(parts[0], "mcp") {
		var err error
		parts, err = splitMCPArgs(strings.TrimPrefix(cmd, "/"))
		if err != nil {
			a.appendActivity(err.Error())
			return
		}
	}

	if len(parts) == 0 {
		return
	}
	command := strings.ToLower(parts[0])
	for _, sc := range slashCommands {
		if sc.cmd == command {
			emit("command_used", map[string]any{"command": command})
			break
		}
	}
	switch command {
	case "help", "?":
		a.showHelp()
	case "agent":
		a.openAgentModal()
	case "about":
		// /about toggles the welcome/About screen (ASCII on the
		// left, intro on the right). Typing anything automatically
		// exits about mode via the input change handler.
		a.setAboutMode(!a.aboutMode)
	case "tools":
		a.openToolModal()
	case "model":
		if len(parts) > 1 {
			if a.isErgoProvider() {
				a.selectErgoAgentByName(parts[1])
			} else {
				a.selectModel(parts[1])
				a.refreshFooter()
				a.appendActivity("Selected model: " + parts[1])
				a.saveSession()
				a.refreshContextForModel(parts[1])
			}
		} else {
			a.openModelModal()
		}
	case "scroll":
		// /scroll [up|down] [lines] — scroll transcript
		dir := "down"
		lines := 12
		if len(parts) > 1 {
			dir = strings.ToLower(parts[1])
		}
		if len(parts) > 2 {
			if n, err := strconv.Atoi(parts[2]); err == nil {
				lines = n
			}
		}
		if dir == "up" {
			a.scrollTranscript(-lines)
		} else {
			a.scrollTranscript(lines)
		}
		a.appendActivity(fmt.Sprintf("Scrolled %s by %d lines", dir, lines))
	case "clear":
		a.clearSession()
	case "compact":
		a.compactHistory(parts)
	case "telemetry":
		a.handleTelemetryCommand(parts)
	case "update":
		go a.runUpdate(parts)
	case "reinvoke":
		a.runReinvoke(parts)
	case "rename":
		msg, err := mcpserver.RenameCommand(slashRest(cmd, parts[0]))
		if err != nil {
			msg = "Rename failed: " + err.Error()
		}
		a.appendActivity(tview.Escape(msg))
	case "quit":
		a.tv.Stop()
	case "whatsnew":
		a.handleWhatsNewCommand(parts)
	case "upgrade":
		a.openMCPPlans()
	case "agentinfo":
		a.openAgentInfoModal()
	case "trigger", "event":
		a.openTriggerModal()
	case "voice":
		a.handleVoiceCommand(parts)
	case "reminder":
		a.openReminderModal()
	case "task":
		a.openTaskModal()
	case "memory", "memories":
		a.openMemoryModal()
	case "config":
		a.openConfigModal()
	case "providers":
		a.handleProvidersCommand(parts)
	case "environment", "env":
		a.openEnvironmentModal()
	case "tasks", "reminders", "test", "articles":
		// Running a pane command again closes the pane.
		a.togglePanel(command)
	case "activity":
		a.showPanel("activity")
	case "watch":
		a.handleWatchCommand(slashRest(cmd, parts[0]))
	case "canvas", "code", "reference":
		// /canvas [path] [start[-end]] — open a file (optionally a
		// line range) in the canvas panel. With no path it shows the
		// current canvas (or placeholder).
		if len(parts) > 1 {
			start, end := 0, 0
			if len(parts) > 2 {
				start, end = parseLineRange(parts[2])
			}
			a.openCanvas(parts[1], start, end)
		} else {
			a.togglePanel("canvas")
		}
	case "mcp":
		a.handleMCPCommand(parts)
	case "capture":
		a.handleCapture(parts)
	case "screenshot":
		a.handleScreenshot()
	case "ask", "btw":
		a.handleSubsessionCommand(parts)
	case "login":
		a.handleLoginSlash(parts)
	case "logout":
		a.handleLogoutCommand()
	case "balance":
		a.handleBalanceCommand()
	case "usage":
		a.handleUsageCommand()
	case "add", "add-dir":
		a.handleAddCommand(commandArgs(cmd))
	case "dirs", "workspaces":
		a.handleDirsCommand(commandArgs(cmd))
	case "use":
		a.handleUseCommand(commandArgs(cmd))
	default:
		a.slashUnknown = true
		a.appendActivity(fmt.Sprintf("Unknown command: /%s. Type /help for the command reference.", command))
	}
}

// showHelp writes a grouped command reference to the activity pane.
func (a *App) showHelp() {
	const help = "" +
		"Commands  (type / and Tab to browse)\n" +
		"  /help                 this reference\n" +
		"  /agent                switch agent          /agentinfo  view the prompt\n" +
		"  /model                choose a model        /tools      toggle tools\n" +
		"  /clear                clear the session     /compact    free context\n" +
		"  /reinvoke             relaunch, no build    /reinvoke build [path]  build from source, then relaunch\n" +
		"  /scroll up|down [n]   scroll the transcript /quit       quit\n" +
		"  /rename <name>        name this computer for MCP tunnels\n" +
		"\n" +
		"Work\n" +
		"  /task                 create a task         /tasks      toggle tasks\n" +
		"  /reminder             create a reminder     /reminders  toggle reminders\n" +
		"  /memory               store a memory        /memories   same\n" +
		"  /canvas [path] [a-b]  open a file or range in the canvas\n" +
		"  /watch [-n s] <cmd>   live colorized command output; stop|restart|clear|close\n" +
		"                        Ctrl+E focus · f follow · s stop · r rerun · c clear\n" +
		"\n" +
		"Workspace\n" +
		"  /add <path|ssh host>  add a workspace\n" +
		"  /dirs                 list workspaces       /dirs rm <name>  remove\n" +
		"  /use <name>           set the active workspace\n" +
		"\n" +
		"Gateway\n" +
		"  /login [provider]  sign in or switch provider    /logout     sign out\n" +
		"  /balance              wallet and top-up     /providers  manage providers\n" +
		"  /usage                session token usage and cost by model\n" +
		"\n" +
		"Session\n" +
		"  /config               edit config           /environment  edit the env template\n" +
		"  /mcp                  Servers + tunnel      /telemetry    on, off, or status\n" +
		"  /mcp tunnel           pinned secret link; F7 or /mcp tunnel show/hide, F8 or /mcp tunnel copy\n" +
		"                        sudo is gated by your TUI approval\n" +
		"  /mcp tunnel show      reveal the token (for devices without function keys)\n" +
		"  /mcp tunnel hide      mask the token again\n" +
		"  /mcp tunnel copy      copy the revealed link (reveal first)\n" +
		"  /mcp tunnel save      persist the token so a later /mcp tunnel reattaches\n" +
		"  /mcp tunnel stop      revoke the link and cancel its tool calls\n" +
		"  /update               check for an update   /about        about screen\n" +
		"  /activity             activity panel\n" +
		"\n" +
		"Capture\n" +
		"  /screenshot           save the screen as PNG (to your capture dir)\n" +
		"  /capture start|stop   begin or end a recording\n" +
		"\n" +
		"Subsessions\n" +
		"  /ask @name <message>  send a message to a named subsession\n" +
		"  /btw @name <message>  alias for /ask; subsessions auto-create\n" +
		"\n" +
		"Mid-turn: send another message to steer the running agent. It appears\n" +
		"immediately as 'you steered'. Thinking streams in the Cognition pane.\n" +
		"Keys: Alt+I about  Ctl+F/F11 fullscreen  Alt+A activity  Alt+T tasks  Alt+C code  Ctl+A switch agent  Ctl+E focus panel (Esc back)"
	a.appendActivity(help)
}

// InvokeCLICommand implements the tools.CLICommandSink interface,
// allowing tools to proactively invoke slash commands on behalf of the agent.
// It is normally called from the runner goroutine. The command runs on
// the UI goroutine via postUIWait: inline when already there, otherwise
// queued in order behind earlier runner events and waited for. Slash
// handlers may themselves post (e.g. /telemetry → Record); those run
// inline on the event loop, so this can no longer deadlock.
// It returns the text the command wrote to the activity pane, and an error
// for a command that does not exist.
func (a *App) InvokeCLICommand(command string) (string, error) {
	var output string
	var err error
	a.postUIWait(func() {
		a.slashFromAgent = true
		var captured strings.Builder
		previous := a.activityCapture
		a.activityCapture = &captured
		a.slashUnknown = false
		defer func() {
			a.slashFromAgent = false
			a.activityCapture = previous
		}()
		a.handleSlashCommand("/" + command)
		output = captured.String()
		if a.slashUnknown {
			err = fmt.Errorf("unknown command: /%s", command)
		}
	})
	return output, err
}

// remoteSlashCommands are the slash commands an MCP consumer may run in the
// session. The value says whether arguments are accepted. Anything that quits,
// signs out, discards history, changes connections or runs a shell command is
// left out.
var remoteSlashCommands = map[string]bool{
	"help": false, "?": false, "about": false, "agentinfo": false,
	"agent": false, "model": true, "tools": false, "usage": false,
	"balance": false, "tasks": false, "reminders": false, "memories": false,
	"articles": false, "activity": false, "test": false, "scroll": true,
	"canvas": true, "code": true, "reference": true, "whatsnew": false,
	"config": false, "environment": false, "env": false, "providers": false,
	"mcp": false, "dirs": false, "workspaces": false, "rename": true,
}

// remoteCommandSink applies remoteSlashCommands to calls from an MCP consumer.
type remoteCommandSink struct{ app *App }

func (s remoteCommandSink) InvokeCLICommand(command string) (string, error) {
	parts := strings.Fields(strings.TrimPrefix(command, "/"))
	if len(parts) == 0 {
		return "", fmt.Errorf("command is required")
	}
	takesArgs, ok := remoteSlashCommands[strings.ToLower(parts[0])]
	if !ok || (len(parts) > 1 && !takesArgs) {
		return "", fmt.Errorf("/%s is not available to remote callers; run it in the session itself", strings.Join(parts, " "))
	}
	return s.app.InvokeCLICommand(strings.Join(parts, " "))
}

func (a *App) openTriggerModal() {
	form := a.newModalForm(nil)
	var name, payload string
	form.AddInputField("Event name", "", 20, nil, func(s string) { name = s })
	form.AddInputField("Payload (optional)", "", 40, nil, func(s string) { payload = s })
	form.AddButton("Trigger", func() {
		a.appendActivity(fmt.Sprintf("Triggered event: %s payload=%s", name, payload))
		a.closeModal()
	})
	form.AddButton("Cancel", func() { a.closeModal() })
	a.showModal("Trigger Event", form)
}

func (a *App) openTaskModal() {
	form := a.newModalForm(nil)
	var title, due string
	form.AddInputField("Title", "", 40, nil, func(s string) { title = s })
	form.AddInputField("Due (optional)", "", 20, nil, func(s string) { due = s })
	form.AddButton("Create", func() {
		result, err := tasks.NewStore().Create(a.sessionState, tasks.CreateInput{Title: title, Owner: "user", Meta: map[string]any{"due": due}})
		if err != nil {
			a.appendActivity(fmt.Sprintf("Task creation failed: %v", err))
			return
		}
		a.sessionState = result.State
		a.saveSession()
		a.appendActivity(fmt.Sprintf("Created task: %s due=%s", title, due))
		a.closeModal()
	})
	form.AddButton("Cancel", func() { a.closeModal() })
	a.showModal("New Task", form)
}

func (a *App) openMemoryModal() {
	form := a.newModalForm(nil)
	var title, body, tags string
	form.AddInputField("Title", "", 40, nil, func(s string) { title = s })
	form.AddInputField("Body", "", 60, nil, func(s string) { body = s })
	form.AddInputField("Tags (comma separated)", "", 30, nil, func(s string) { tags = s })
	form.AddButton("Save", func() {
		parsedTags := []string{}
		for _, part := range strings.Split(tags, ",") {
			part = strings.TrimSpace(part)
			if part != "" {
				parsedTags = append(parsedTags, part)
			}
		}
		result, err := memories.NewStore().Create(a.sessionState, memories.CreateInput{Title: title, Body: body, Tags: parsedTags, Source: "local"})
		if err != nil {
			a.appendActivity(fmt.Sprintf("Memory creation failed: %v", err))
			return
		}
		a.sessionState = result.State
		a.saveSession()
		a.appendActivity(fmt.Sprintf("Stored memory: %s", title))
		a.closeModal()
	})
	form.AddButton("Cancel", func() { a.closeModal() })
	a.showModal("New Memory", form)
}

// openConfigModal shows a small JSON editor preloaded with the
// current AppConfig, plus a read-only defaults panel showing the
// live runtime settings (agent, model, provider, host, etc.).
// The user can edit values in place and hit "Save" to persist;
// "Cancel" discards changes. Validation errors are surfaced in the
// activity log rather than as a popup so the editor stays focused
// for quick corrections.
func (a *App) openConfigModal() {
	bg := a.palette.BgInput

	// Build a read-only info panel showing live runtime defaults.
	infoView := tview.NewTextView().SetDynamicColors(true)
	infoView.SetBackgroundColor(bg)
	infoView.SetTextColor(a.palette.TextDim)
	infoView.SetBorder(true)
	infoView.SetTitle(" Current Defaults ")
	infoView.SetBorderColor(a.palette.TextDim)

	agentName := a.currentAgent.Name
	if agentName == "" {
		agentName = "coder"
	}
	modelName := a.currentModel
	if modelName == "" {
		modelName = "(agent default)"
	}
	compactModel := a.config.CompactModel
	if compactModel == "" {
		compactModel = "(uses current model)"
	}
	providerURL := a.provider.BaseURL()

	infoText := fmt.Sprintf(
		" [%s]agent[-]   [%s::b]%s[-:-:-]\n"+
			" [%s]model[-]   [%s::b]%s[-:-:-]\n"+
			" [%s]compact[-] [%s::b]%s[-:-:-]\n"+
			" [%s]provider[-] [%s::b]%s[-:-:-]\n"+
			" [%s]toolMax[-] [%s::b]%d[-:-:-]\n"+
			" [%s]path[-]   [%s]%s[-]",
		a.palette.HexDim, a.palette.HexLavender, agentName,
		a.palette.HexDim, a.palette.HexLavender, modelName,
		a.palette.HexDim, a.palette.HexLavender, compactModel,
		a.palette.HexDim, a.palette.HexLavender, providerURL,
		a.palette.HexDim, a.palette.HexLavender, a.config.ToolMax,
		a.palette.HexDim, a.palette.HexDim, a.configPath(),
	)
	infoView.SetText(infoText)

	// A working copy of the config, mutated live by the form widgets
	// below. This decouples the form from a.config so the user can
	// cancel without touching the live values, and lets us save the
	// whole struct at once without re-reading individual fields.
	work := a.config

	form := a.newModalForm(nil)
	form.SetItemPadding(1)

	// --- Agent ---
	agentNames := make([]string, 0, len(a.agents))
	agentIdx := 0
	for i, cfg := range a.agents {
		agentNames = append(agentNames, cfg.Name)
		if cfg.Name == work.Agent {
			agentIdx = i
		}
	}
	agentNames = append(agentNames, "(use first agent)")
	form.AddDropDown("Agent (default)", agentNames, agentIdx, func(option string, _ int) {
		if option == "(use first agent)" {
			work.Agent = ""
		} else {
			work.Agent = option
		}
	})

	// --- Model ---
	modelNames := make([]string, 0, len(a.models)+1)
	modelIdx := 0
	modelNames = append(modelNames, "(agent default)")
	for i, m := range a.models {
		label := m.Name
		if m.ParameterSize != "" {
			label = fmt.Sprintf("%s (%s)", m.Name, m.ParameterSize)
		}
		modelNames = append(modelNames, label)
		if m.Name == work.Model {
			modelIdx = i + 1
		}
	}
	form.AddDropDown("Model (default)", modelNames, modelIdx, func(option string, _ int) {
		// The dropdown shows "name (size)" but the config stores the
		// bare name. Strip any " (…)" suffix before persisting.
		if option == "(agent default)" {
			work.Model = ""
			return
		}
		if idx := strings.Index(option, " ("); idx > 0 {
			option = option[:idx]
		}
		work.Model = option
	})

	// --- Compact model ---
	compactNames := make([]string, 0, len(a.models)+1)
	compactIdx := 0
	compactNames = append(compactNames, "(use current model)")
	for i, m := range a.models {
		compactNames = append(compactNames, m.Name)
		if m.Name == work.CompactModel {
			compactIdx = i + 1
		}
	}
	form.AddDropDown("Compact model", compactNames, compactIdx, func(option string, _ int) {
		if option == "(use current model)" {
			work.CompactModel = ""
		} else {
			work.CompactModel = option
		}
	})

	// --- Voice model ---
	voiceNames := append([]string{"(automatic)", "(no progress lines)"}, compactNames[1:]...)
	voiceIdx := 0
	if work.VoiceModel == "off" {
		voiceIdx = 1
	} else {
		for i, name := range voiceNames {
			if name == work.VoiceModel {
				voiceIdx = i
				break
			}
		}
	}
	form.AddDropDown("Voice progress model", voiceNames, voiceIdx, func(option string, _ int) {
		switch option {
		case "(automatic)":
			work.VoiceModel = ""
		case "(no progress lines)":
			work.VoiceModel = "off"
		default:
			work.VoiceModel = option
		}
	})

	// --- Voice auto-submit ---
	form.AddCheckbox("Auto-send each dictation", !work.VoiceNoAutoSubmit, func(checked bool) {
		work.VoiceNoAutoSubmit = !checked
	})

	// --- Voice sound cues ---
	form.AddCheckbox("Sound cues on a call", !work.VoiceNoCues, func(checked bool) {
		work.VoiceNoCues = !checked
	})

	// --- Voice name (macOS say voice) ---
	//
	// Building this list shells out to `swift`, which can take seconds, so it
	// is enumerated on a background goroutine: warm the cache here (cheap on
	// every later call) and, until it lands, show a placeholder instead of
	// blocking the event loop. The dropdown is filled in when the cache
	// arrives so the modal never has to be reopened.
	warmVoiceCache()
	buildVoiceOptions := func() ([]string, map[string]string, int) {
		options := []string{"(system default)"}
		byLabel := make(map[string]string)
		idx := 0
		for _, v := range installedVoices() {
			label := v.Name + " (" + v.Language + ")"
			if v.Quality != "" && v.Quality != "default" {
				label = v.Name + " (" + v.Language + ", " + v.Quality + ")"
			}
			if _, dup := byLabel[label]; dup {
				continue
			}
			options = append(options, label)
			byLabel[label] = v.Name
			if strings.EqualFold(work.VoiceName, v.Name) {
				idx = len(options) - 1
			}
		}
		if !voicesReady() {
			// Enumeration is still running; the real entries replace this
			// placeholder once it finishes.
			options = append(options, "(loading voices…)")
			byLabel["(loading voices…)"] = work.VoiceName
			if work.VoiceName == "" {
				idx = len(options) - 1
			}
		}
		if work.VoiceName != "" && idx == 0 {
			// The saved voice is not in the enumerated list (e.g. an installed
			// Siri voice); keep it selectable rather than silently resetting.
			label := work.VoiceName + " (configured)"
			options = append(options, label)
			byLabel[label] = work.VoiceName
			idx = len(options) - 1
		}
		return options, byLabel, idx
	}
	voiceOptions, voiceByLabel, voiceOptionIdx := buildVoiceOptions()
	voiceSelect := func(option string, _ int) {
		if option == "(loading voices…)" {
			return
		}
		work.VoiceName = voiceByLabel[option]
	}
	voiceDD := tview.NewDropDown().
		SetLabel("Voice (name + language)").
		SetOptions(voiceOptions, voiceSelect).
		SetCurrentOption(voiceOptionIdx)
	form.AddFormItem(voiceDD)

	// Fill the dropdown in when the background enumeration lands. The wait
	// happens off the event loop and the mutation is posted back to it; if
	// the user has already closed the modal the stale dropdown is simply no
	// longer in the layout, so updating it is harmless.
	go func() {
		<-voicesReadyChan()
		a.postUI(func() {
			opts, byLabel, idx := buildVoiceOptions()
			voiceByLabel = byLabel
			voiceDD.SetOptions(opts, voiceSelect)
			voiceDD.SetCurrentOption(idx)
		})
	}()

	// --- Auto-compact threshold ---
	form.AddInputField("Auto-compact at % (0=off)", strconv.Itoa(work.AutoCompactPercent), 4,
		func(textToCheck string, _ rune) bool {
			if textToCheck == "" {
				return true
			}
			n, err := strconv.Atoi(textToCheck)
			return err == nil && n >= 0 && n <= 100
		},
		func(text string) {
			if text == "" {
				work.AutoCompactPercent = 0
				return
			}
			if n, err := strconv.Atoi(text); err == nil && n >= 0 && n <= 100 {
				work.AutoCompactPercent = n
			}
		})

	// --- Tool step cap ---
	form.AddInputField("Tool steps per turn", strconv.Itoa(work.ToolMax), 6,
		func(textToCheck string, _ rune) bool {
			n, err := strconv.Atoi(textToCheck)
			return err == nil && n > 0
		},
		func(text string) {
			if n, err := strconv.Atoi(text); err == nil && n > 0 {
				work.ToolMax = n
			}
		})

	// --- User bubble width ---
	form.AddInputField("User bubble width", strconv.Itoa(work.UserMessageMaxWidth), 6,
		func(textToCheck string, _ rune) bool {
			if textToCheck == "" {
				return true
			}
			n, err := strconv.Atoi(textToCheck)
			return err == nil && n >= 0
		},
		func(text string) {
			if text == "" {
				work.UserMessageMaxWidth = 0
				return
			}
			if n, err := strconv.Atoi(text); err == nil && n >= 0 {
				work.UserMessageMaxWidth = n
			}
		})

	// --- Automatic updates (user-level settings.json, not AppConfig) ---
	autoWas := update.AutoUpdateSetting()
	autoUpdate := autoWas
	autoIdx := 0
	if !autoUpdate {
		autoIdx = 1
	}
	form.AddDropDown("Automatic updates", []string{"On", "Off"}, autoIdx, func(option string, _ int) {
		autoUpdate = option == "On"
	})

	// --- Capture directory ---
	captureDirDefault := ""
	if home, err := os.UserHomeDir(); err == nil {
		captureDirDefault = filepath.Join(home, "Downloads")
	}
	captureDirLabel := work.CaptureDir
	if captureDirLabel == "" {
		captureDirLabel = captureDirDefault + " (default)"
	}
	form.AddInputField("Screenshot/capture directory", captureDirLabel, 0,
		nil,
		func(text string) {
			trimmed := strings.TrimSpace(text)
			if strings.HasSuffix(trimmed, " (default)") {
				trimmed = strings.TrimSuffix(trimmed, " (default)")
				trimmed = strings.TrimSpace(trimmed)
			}
			work.CaptureDir = trimmed
		})

	// --- Actions ---
	save := func() {
		if err := a.saveConfig(work); err != nil {
			a.appendActivity(fmt.Sprintf("["+a.palette.HexAlert+"::b]✗ config save failed[-:-:-]: %v", err))
			return
		}
		if autoUpdate != autoWas {
			on := autoUpdate
			if _, err := appdir.Update(func(s *appdir.Settings) { s.AutoUpdate = &on }); err != nil {
				a.appendActivity(fmt.Sprintf("["+a.palette.HexAlert+"::b]✗ config save failed[-:-:-]: automatic updates: %v", err))
				return
			}
			state := map[bool]string{true: "on", false: "off"}[on]
			a.appendActivity("Automatic updates " + state)
			if ok, why := update.AutoUpdateEnabled(); on && !ok && why == update.AutoUpdateEnv {
				a.appendActivity(update.AutoUpdateEnv + "=0 is set in the environment and still keeps automatic updates off")
			}
		}
		a.config = work
		// The runner reads MaxSteps on every step of a running
		// turn; apply the new cap once the turn settles.
		maxSteps := work.ToolMax
		a.whenIdle(func() { a.runner.MaxSteps = maxSteps })
		a.appendActivity(fmt.Sprintf("Saved config to %s (toolMax=%d, compactModel=%s)", a.configPath(), work.ToolMax, work.CompactModel))
		a.closeModal()
	}
	form.AddButton("Save", save)
	form.AddButton("Cancel", func() { a.closeModal() })

	help := tview.NewTextView().SetDynamicColors(true)
	help.SetBackgroundColor(bg)
	help.SetTextColor(a.palette.TextDim)
	help.SetText(fmt.Sprintf(
		" [%s]tab[-] next field · [%s]enter[-] edit dropdown · [%s]0 bubble width[-] = auto (pane width)",
		a.palette.HexLavender, a.palette.HexLavender, a.palette.HexLavender))

	body := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(infoView, 7, 0, false).
		AddItem(spacerBox(bg), 1, 0, false).
		AddItem(form, 0, 1, true).
		AddItem(help, 1, 0, false)
	body.SetBackgroundColor(bg)

	a.showModal("Config", body)
}

// buildEnvironmentInfo gathers live runtime context for template
// interpolation, including the currently selected model and agent.
func (a *App) buildEnvironmentInfo() ctxpkg.Info {
	info := ctxpkg.Build(os.Args[0], a.appVersion, a.workspaceRoot)
	info.Model = a.currentModel
	info.Provider = providerLabel(a.provider)
	info.Agent = a.currentAgent.Name
	if a.voiceOn() {
		info.Voice = "on"
	}
	return info
}

// renderedEnvironment returns the interpolated environment block to
// prepend to the agent system prompt, or "" when the user has cleared
// the template.
func (a *App) renderedEnvironment() string {
	tmpl := ctxpkg.LoadTemplate(a.workspaceRoot)
	return strings.TrimSpace(a.buildEnvironmentInfo().Render(tmpl))
}

// openEnvironmentModal shows an in-pane editor for the environment
// template injected into the agent's system prompt. The template
// supports {{token}} interpolation (cwd, shell, os, model, agent, …)
// resolved live at each turn. Ctrl+S saves, Esc cancels.
func (a *App) openEnvironmentModal() {
	bg := a.palette.BgInput
	editor := tview.NewTextArea()
	editor.SetBackgroundColor(bg)
	editor.SetText(ctxpkg.LoadTemplate(a.workspaceRoot), true)

	preview := tview.NewTextView().SetDynamicColors(true).SetWrap(true)
	preview.SetBackgroundColor(bg)
	preview.SetTextColor(a.palette.TextDim)
	renderPreview := func() {
		out := a.buildEnvironmentInfo().Render(editor.GetText())
		preview.SetText(fmt.Sprintf("[%s]preview (interpolated):[-]\n%s", a.palette.HexFaint, out))
	}
	renderPreview()

	hint := tview.NewTextView().SetDynamicColors(true)
	hint.SetBackgroundColor(bg)
	hint.SetTextColor(a.palette.TextDim)
	hint.SetText(fmt.Sprintf(" [%s]%s[-]   [%s]ctrl+s[-] save · [%s]esc[-] cancel",
		a.palette.HexFaint, ctxpkg.TemplatePath(a.workspaceRoot), a.palette.HexLavender, a.palette.HexLavender))

	help := tview.NewTextView().SetDynamicColors(true)
	help.SetBackgroundColor(bg)
	help.SetTextColor(a.palette.TextDim)
	help.SetText(fmt.Sprintf(" [%s]tokens:[-] {{cwd}} {{workspace}} {{shell}} {{os}} {{arch}} {{user}} {{hostname}} {{time}} {{timezone}} {{home}} {{locale}} {{model}} {{agent}} {{cli_path}} {{cli_version}}   [%s]expr:[-] {{$(command)}}",
		a.palette.HexFaint, a.palette.HexFaint))

	closeEnv := func() { a.closeModal() }
	save := func() {
		if err := ctxpkg.SaveTemplate(a.workspaceRoot, editor.GetText()); err != nil {
			a.appendActivity(fmt.Sprintf("["+a.palette.HexAlert+"::b]✗ environment save failed[-:-:-]: %v", err))
			return
		}
		a.appendActivity(fmt.Sprintf("Saved environment template to %s", ctxpkg.TemplatePath(a.workspaceRoot)))
		closeEnv()
	}

	editor.SetChangedFunc(renderPreview)

	body := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(hint, 1, 0, false).
		AddItem(help, 2, 0, false).
		AddItem(editor, 0, 2, true).
		AddItem(preview, 0, 1, false)
	body.SetBackgroundColor(bg)

	editor.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		switch event.Key() {
		case tcell.KeyEsc:
			closeEnv()
			return nil
		case tcell.KeyCtrlS:
			save()
			return nil
		}
		return event
	})

	a.showModal("Environment", body)
}

func (a *App) openAgentInfoModal() {
	bg := a.palette.BgInput
	body := tview.NewTextView().SetDynamicColors(true).SetWrap(true).SetScrollable(true)
	body.SetBackgroundColor(bg)
	body.SetTextColor(a.palette.TextMain)
	prompt := strings.TrimSpace(a.currentAgent.Prompt)
	if prompt == "" {
		prompt = "<no system prompt available>"
	}
	p := a.palette.HexPurple
	body.SetText(fmt.Sprintf("[%s]Agent:[-] %s\n[%s]Title:[-] %s\n[%s]Default model:[-] %s\n[%s]Tools:[-] %s\n\n[%s]System prompt:[-]\n%s\n\n[%s]esc[-] close",
		p, a.currentAgent.Name,
		p, a.currentAgent.Title,
		p, a.currentAgent.DefaultModel,
		p, strings.Join(a.currentAgent.ToolNames, ", "),
		p, prompt,
		a.palette.HexLavender,
	))
	body.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEsc {
			a.closeModal()
			return nil
		}
		return event
	})
	a.showModal("Agent Info", body)
}

// setActivePanel records which right-column body is currently
// showing so the panel shortcuts can highlight the active entry.
func (a *App) setActivePanel(name string) {
	if name != "reminders" {
		a.stopRemindersWatch()
	}
	a.activePanel = name
}

// toggleFullscreen hides the right column so the transcript can use
// the full terminal width. The current panel state is preserved and
// restored when fullscreen is toggled back off.
func (a *App) toggleFullscreen() {
	a.fullscreen = !a.fullscreen
	a.appendActivity(fmt.Sprintf("[%s]fullscreen[-] %s", a.palette.HexDim, map[bool]string{true: "on (right column hidden)", false: "off"}[a.fullscreen]))
	a.rebuildLayout()
	a.refreshHeaderRight()
}

// runCognitionRecap spawns a non-interactive `coder` agent in the
// background, asks it to summarize the most recent transcript and
// session state, and pipes the result into the Cognition pane. It
// is safe to call multiple times; subsequent invocations are no-ops
// because the firstRun flag flips off on first use.
func (a *App) runCognitionRecap() {
	defer func() { a.firstRun = false }()
	var prompt string
	if len(a.history) == 0 {
		prompt = fmt.Sprintf("Please review recent messages and output a one paragraph recap of the discussion which will be appended to the cognition pane of the tj coder CLI. The user has not yet sent a message; produce a brief welcome that summarises the current session context and what kinds of tasks the user might want help with. Use exactly these session facts and do not invent others: workspace=%q, model=%q, agent=%q.", a.workspaceRoot, a.currentModel, a.currentAgent.Name)
	} else {
		prompt = fmt.Sprintf("Please review recent messages and output a one paragraph recap of the discussion which will be appended to the cognition pane of the tj coder CLI. If you reference the active model or agent, use exactly these session facts and do not invent others: model=%q, agent=%q.", a.currentModel, a.currentAgent.Name)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Use the internal runner to avoid the overhead and risks of spawning a subprocess.
	// We disable tools for the recap to ensure it's a plain text summary.
	newHistory, err := a.runner.Run(ctx, a.history, prompt, a.currentAgent, a.currentModel, nil, nil)
	if err != nil {
		a.postUI(func() {
			fmt.Fprintf(a.reasoning, "\n[%s::b]✗ cognition recap failed[-:-:-] %s\n", a.palette.HexAlert, tview.Escape(err.Error()))
			a.reasoning.ScrollToEnd()
		})
		return
	}

	if len(newHistory) == 0 {
		return
	}
	recapped := newHistory[len(newHistory)-1].Content
	if recapped == "" {
		return
	}
	recapped = strings.TrimSpace(recapped)

	a.postUI(func() {
		fmt.Fprintf(a.reasoning, "\n\n%s\n", a.highlightTranscriptText(recapped))
		a.reasoning.ScrollToEnd()
	})
}

// showPanel switches the activity panel between 'activity', 'tasks', and 'articles'.
// Panels are display-only; focus returns to the default target (a mounted
// question card, otherwise the input field) so the user can keep going.
// Use Alt+[letter] to switch panels without losing that focus.
func (a *App) showPanel(name string) {
	name = strings.ToLower(strings.TrimSpace(name))
	switch name {
	case "tasks":
		a.refreshTasksList()
		a.setActivePanel("tasks")
		a.rebuildLayout()
		a.restoreDefaultFocus()
		return
	case "reminders":
		a.refreshRemindersList()
		a.setActivePanel("reminders")
		a.startRemindersWatch()
		a.rebuildLayout()
		a.restoreDefaultFocus()
		return
	case "memories":
		a.refreshMemoriesList()
		a.setActivePanel("memories")
		a.rebuildLayout()
		a.restoreDefaultFocus()
		return
	case "articles":
		a.setActivePanel("articles")
		a.setActivityTitle("ARTICLES", "")
		a.activity.SetText("[articles] Not implemented yet\n")
		a.rebuildLayout()
		a.restoreDefaultFocus()
		return
	case "canvas", "code", "reference":
		a.setActivePanel("canvas")
		a.refreshCanvasPanel()
		a.rebuildLayout()
		a.restoreDefaultFocus()
		return
	case "watch":
		// The watch is a canvas content mode, not its own pane.
		a.canvasMode = canvasModeWatch
		a.showPanel("canvas")
		return
	case "test":
		a.setActivePanel("test")
		a.testView.SetText("Test Pane: Active\n\nThis is an empty test pane used for troubleshooting hangs.")
		a.rebuildLayout()
		a.restoreDefaultFocus()
		return
	default:
		a.setActivePanel("activity")
		a.setActivityTitle("ACTIVITY", "")
		a.restoreActivityLog()
		a.rebuildLayout()
		a.restoreDefaultFocus()
	}
}

// restoreActivityLog repaints the activity panel from the durable log.
// The visible TextView is shared with the canvas, so switching back to
// activity must replace whatever file was rendered there.
func (a *App) restoreActivityLog() {
	if a.activity == nil {
		return
	}
	if a.activityLog.Len() > 0 {
		a.activity.SetText(a.activityLog.String())
		a.activity.ScrollToEnd()
		return
	}
	if state, ok, err := session.Load(a.workspaceRoot); err == nil && ok && state.Activity != "" {
		restored := a.palette.Theme.Normalize(state.Activity)
		a.activityLog.WriteString(restored)
		a.activity.SetText(restored)
	}
}

// refreshTasksList rebuilds the interactive tasks list from the
// current session state. Each task is rendered with its status
// glyph and (when done) a struck-through, dimmed title. The user
// navigates with Up/Down and presses Enter to toggle the task
// between done and its previous open status.
func (a *App) refreshTasksList() {
	if a.tasksList == nil {
		return
	}
	a.tasksList.Clear()
	list := tasks.Load(a.sessionState)
	if list.Len() == 0 {
		// No tasks: render an empty-state hint as a single
		// non-interactive entry so the panel still shows something
		// useful.
		a.tasksList.AddItem(
			fmt.Sprintf("[%s]No tasks yet.[-] [%s]Use /task <title> to add one.[-]",
				a.palette.HexDim, a.palette.HexFaint),
			"", 0, nil,
		)
		return
	}
	for _, t := range list.All() {
		task := t
		line := a.formatTaskLine(task)
		a.tasksList.AddItem(line, "", 0, func() {
			a.toggleTask(task.ID)
		})
	}
}

// refreshMemoriesList rebuilds the interactive memories list from the
// current session state. Each memory is rendered with its title as the
// main line and body/tags as secondary text. The user navigates with
// Up/Down and presses Delete to remove a memory.
func (a *App) refreshMemoriesList() {
	if a.memoriesList == nil {
		return
	}
	a.memoriesList.Clear()
	list := memories.Load(a.sessionState)
	if list.Len() == 0 {
		a.memoriesList.AddItem(
			fmt.Sprintf("[%s]No memories yet.[-] [%s]Use /memory to add one.[-]",
				a.palette.HexDim, a.palette.HexFaint),
			"", 0, nil,
		)
		return
	}
	for _, m := range list.All() {
		mem := m
		secondary := ""
		if mem.Body != "" {
			secondary = mem.Body
		}
		if len(mem.Tags) > 0 {
			if secondary != "" {
				secondary += " · "
			}
			secondary += "tags: " + strings.Join(mem.Tags, ", ")
		}
		a.memoriesList.AddItem(mem.Title, secondary, 0, func() {
			a.deleteSelectedMemory()
		})
	}
}

// deleteSelectedMemory removes the currently highlighted memory from
// the session and refreshes the list in place.
func (a *App) deleteSelectedMemory() {
	if a.memoriesList == nil {
		return
	}
	idx := a.memoriesList.GetCurrentItem()
	list := memories.Load(a.sessionState)
	items := list.All()
	if idx < 0 || idx >= len(items) {
		return
	}
	mem := items[idx]
	newState, removed := memories.NewStore().Delete(a.sessionState, mem.ID)
	if !removed {
		return
	}
	a.sessionState = newState
	a.saveSession()
	a.appendActivity(fmt.Sprintf("Removed memory: %s", mem.Title))
	a.refreshMemoriesList()
}

// formatTaskLine returns the single-line display string for a task,
// including its status glyph and (for done tasks) a struck-through,
// dimmed title.
func (a *App) formatTaskLine(t tasks.Task) string {
	glyph := tasks.GlyphFor(t.Status)
	title := t.Title
	if tasks.Status(t.Status) == tasks.StatusDone {
		// Strike through the title using Unicode combining chars so
		// the dimming + strikethrough combination reads as
		// "checked off" at a glance.
		title = strikeThrough(title)
		return fmt.Sprintf("%s [%s]%s[-]", glyph, a.palette.HexFaint, title)
	}
	// Open tasks: keep the title in the main text color and use the
	// dim tint for the status glyph's surrounding bullet so the
	// user can scan the list quickly.
	_ = title
	return fmt.Sprintf("%s [%s]%s[-]", glyph, a.palette.TextMain, t.Title)
}

// strikeThrough returns s with Unicode combining long stroke overlay
// characters appended to each rune so terminals render the text as
// strikethrough. We avoid modifying whitespace runs to keep the
// output compact and grep-friendly.
func strikeThrough(s string) string {
	if s == "" {
		return s
	}
	const combining = "\u0336"
	var b strings.Builder
	b.Grow(len(s) * 2)
	for _, r := range s {
		b.WriteRune(r)
		if r == ' ' || r == '\t' {
			continue
		}
		b.WriteString(combining)
	}
	return b.String()
}

// toggleTask flips a task between done and its previous open
// status, persists the change, and re-renders the list so the
// glyph + strikethrough update in place. The activity log records
// a single concise line per toggle. This function is called from
// the tasksList item callback, which is already executing in the
// tview event loop, so list mutations are safe to perform directly
// without QueueUpdateDraw.
func (a *App) toggleTask(id string) {
	// Capture the cursor's numeric position *before* mutating the
	// list, so we can restore it after the refresh without
	// depending on a fragile string match against freshly
	// formatted (possibly strikethrough) line text.
	prevIndex := -1
	if a.tasksList != nil {
		prevIndex = a.tasksList.GetCurrentItem()
	}
	store := tasks.NewStore()
	state, t, ok, err := store.ToggleDone(a.sessionState, id)
	if err != nil {
		a.appendActivity(fmt.Sprintf("[%s::b]✗ toggle failed[-::B]: %v", a.palette.HexAlert, err))
		return
	}
	if !ok {
		return
	}
	a.sessionState = state
	a.saveSession()
	verb := "checked"
	if tasks.Status(t.Status) == tasks.StatusDone {
		verb = "checked"
	} else {
		verb = "reopened"
	}
	a.appendActivity(fmt.Sprintf("[%s]%s[-] %s", a.palette.HexLavender, verb, t.Title))
	// Perform list mutations directly since we're already in the event loop
	// via the item callback. No QueueUpdateDraw needed here.
	a.refreshTasksList()
	if a.tasksList == nil {
		return
	}
	count := a.tasksList.GetItemCount()
	if count == 0 {
		return
	}
	next := prevIndex
	if next < 0 {
		next = 0
	}
	if next >= count {
		next = count - 1
	}
	a.tasksList.SetCurrentItem(next)
}

// setActivityTitle updates the right-column body label (the row that
// normally reads ACTIVITY). The canvas view retitles it CANVAS, with an
// optional dim suffix (e.g. the file path and range).
func (a *App) setActivityTitle(title, suffix string) {
	if a.activityTitle == nil {
		return
	}
	text := fmt.Sprintf(" [%s]%s[-]", a.palette.HexPurple, strings.ToUpper(title))
	if suffix != "" {
		text += fmt.Sprintf("  [%s]%s[-]", a.palette.HexDim, tview.Escape(suffix))
	}
	a.activityTitle.SetText(text)
}

// refreshCanvasPanel renders the canvas view into the right-column body.
// When no file is loaded it shows a short placeholder; otherwise it
// renders a.canvasPath (optionally scrolled to a.canvasStart..canvasEnd)
// with line numbers and a highlighted range. The panel label row is
// retitled CANVAS (with the path as a dim suffix) instead of an inner
// header line.
func (a *App) refreshCanvasPanel() {
	if a.activity == nil {
		return
	}
	if a.canvasMode == canvasModeWatch {
		a.watch.drawn = 0 // the shared TextView held something else
		a.renderWatch()
		return
	}
	if strings.TrimSpace(a.canvasPath) == "" {
		a.setActivityTitle("CANVAS", "")
		a.activity.SetText(fmt.Sprintf(
			"[%s]Files the agent reads or drafts appear here. The agent uses ui_control (panel=canvas, path, start_line, end_line) to open a file and range. Use [%s]/canvas <path> [start[-end]][-] or [%s]Alt+C[-] to open one yourself, or [%s]/watch <command>[-] to stream a command's live output here.[-]",
			a.palette.HexLavender, a.palette.HexLavender, a.palette.HexLavender, a.palette.HexLavender,
		))
		return
	}
	rangeLabel := ""
	if a.canvasStart > 0 {
		if a.canvasEnd > a.canvasStart {
			rangeLabel = fmt.Sprintf(":%d-%d", a.canvasStart, a.canvasEnd)
		} else {
			rangeLabel = fmt.Sprintf(":%d", a.canvasStart)
		}
	}
	a.setActivityTitle("CANVAS", a.canvasPath+rangeLabel)
	a.canvasWidth = innerWidth(a.activity)
	body, row := a.renderCanvas(a.canvasPath, a.canvasStart, a.canvasEnd, a.canvasWidth)
	a.activity.SetText(body)
	a.activity.ScrollTo(a.canvasScrollTo(row+1), 0)
}

// canvasScrollTo returns the body row the canvas should scroll to so
// the highlighted range is comfortably in view (a couple of lines of lead-in).
func (a *App) canvasScrollTo(start int) int {
	if start <= 3 {
		return 0
	}
	return start - 3
}

// renderCanvasBody reads path and returns a tview-markup string with a
// header, line numbers, and the [start,end] range highlighted. Reads are
// capped so an accidental huge file cannot stall the UI.
func (a *App) renderCanvasBody(path string, start, end int) string {
	out, _ := a.renderCanvas(path, start, end, innerWidth(a.activity))
	return out
}

// renderCanvas renders path by file type (markdown, JSON, XML/HTML,
// YAML, source code, plain text) with a line-number gutter, the
// [start,end] range marked, and every line wrapped to width. It also
// returns the visual row where line `start` begins, for scrolling.
func (a *App) renderCanvas(path string, start, end, width int) (string, int) {
	full := path
	if !filepath.IsAbs(full) {
		full = filepath.Join(a.workspaceRoot, path)
	}
	data, err := os.ReadFile(full)
	if err != nil {
		return a.palette.Theme.Err("could not open "+path) + " " + tview.Escape(err.Error()), 0
	}

	const maxBytes = 512 * 1024
	truncated := false
	if len(data) > maxBytes {
		data = data[:maxBytes]
		truncated = true
	}
	body := string(data)
	const maxLines = 2000
	if n := strings.Count(body, "\n"); n >= maxLines {
		idx := 0
		for k := 0; k < maxLines; k++ {
			idx += strings.IndexByte(body[idx:], '\n') + 1
		}
		body = body[:idx-1]
		truncated = true
	}
	lines := render.Source(path, body, a.palette.Theme)
	out, row := render.Gutter(lines, start, end, width, a.palette.Theme)
	out += "\n"
	if truncated {
		out += fmt.Sprintf("\n[%s]… output truncated[-]\n", a.palette.HexDim)
	}
	return out, row
}

// afterDraw runs on the event loop after every draw pass.
func (a *App) afterDraw(tcell.Screen) {
	if len(a.firstDrawTranscript) > 0 {
		p := a.firstDrawTranscript
		a.firstDrawTranscript = nil
		a.renderTranscriptFromEntries(p)
	}
	if !a.introShown {
		a.introShown = true
		a.showIntroIfFirstLaunch()
	}
	// Re-wrap the canvas when its width changed (terminal resize,
	// fullscreen toggle). The re-render is queued, never run inside
	// the draw pass.
	a.checkCanvasWidth()
	a.checkPromptWidth()
	// While a capture is recording, sample the current frame. Sampling
	// is throttled to captureMinInterval and rendered on a separate
	// simulation screen so it never touches the live terminal.
	a.sampleCaptureFrame()
}

// checkCanvasWidth runs after every draw. When the canvas is showing a
// file and its pane width changed since the last render, it queues a
// re-render (never inline: we are inside the draw pass).
func (a *App) checkCanvasWidth() {
	if a.activity == nil || a.canvasReflow || strings.TrimSpace(a.canvasPath) == "" || a.canvasMode == canvasModeWatch {
		return
	}
	switch a.activePanel {
	case "canvas", "code", "reference":
	default:
		return
	}
	if w := innerWidth(a.activity); w > 0 && w != a.canvasWidth {
		a.canvasReflow = true
		a.enqueueUI(func() {
			a.canvasReflow = false
			a.refreshCanvasPanel()
		})
	}
}

// parseLineRange parses "12", "12-40" or "12:40" into (start, end).
// A bare number yields end==0 (single-line highlight); invalid input
// yields (0, 0).
func parseLineRange(s string) (int, int) {
	s = strings.TrimSpace(s)
	sep := strings.IndexAny(s, "-:")
	if sep < 0 {
		n, _ := strconv.Atoi(s)
		return n, 0
	}
	start, _ := strconv.Atoi(strings.TrimSpace(s[:sep]))
	end, _ := strconv.Atoi(strings.TrimSpace(s[sep+1:]))
	return start, end
}

// openCanvas loads a file (and optional 1-based line range) into the canvas
// panel and makes it the active right-hand panel. Callers on background
// goroutines must wrap this via QueueUpdateDraw.
func (a *App) openCanvas(path string, start, end int) {
	a.canvasMode = canvasModeFile
	a.canvasPath = strings.TrimSpace(path)
	a.canvasStart = start
	a.canvasEnd = end
	a.showPanel("canvas")
}

// reloadTasksIfChanged checks if tasks were modified (e.g., by the agent),
// reloads them from the saved session, and refreshes the pane if they changed.
func (a *App) reloadTasksIfChanged() {
	// Load the current session state from disk
	saved, exists, err := session.Load(a.workspaceRoot)
	if err != nil || !exists {
		return
	}

	// Simple comparison: if task count differs, tasks changed
	if len(saved.Tasks) != len(a.sessionState.Tasks) {
		a.sessionState.Tasks = append([]session.Task(nil), saved.Tasks...)
		// Only refresh if the pane is currently visible
		if a.activePanel == "tasks" && a.tasksList != nil {
			a.refreshTasksList()
		}
		return
	}

	// Check if any task content changed
	for i, t := range saved.Tasks {
		if i >= len(a.sessionState.Tasks) ||
			t.ID != a.sessionState.Tasks[i].ID ||
			t.Title != a.sessionState.Tasks[i].Title ||
			t.Status != a.sessionState.Tasks[i].Status {
			a.sessionState.Tasks = append([]session.Task(nil), saved.Tasks...)
			// Only refresh if the pane is currently visible
			if a.activePanel == "tasks" && a.tasksList != nil {
				a.refreshTasksList()
			}
			return
		}
	}
}

// refreshItemPanes redraws the task or memory list if it is open, after an MCP
// consumer has changed it.
func (a *App) refreshItemPanes() {
	switch {
	case a.activePanel == "tasks" && a.tasksList != nil:
		a.refreshTasksList()
	case a.activePanel == "memories" && a.memoriesList != nil:
		a.refreshMemoriesList()
	}
}

// renderTasks loads session state and formats tasks for display
func (a *App) renderTasks(maxLines int) string {
	list := tasks.Load(a.sessionState)
	return tasks.FormatPromptBlock(list, maxLines)
}

func (a *App) clearSession() {
	// Reset UI panels to default state
	a.showPanel("activity")
	a.history = nil
	// A cleared session is a new conversation.
	a.sessionID = session.NewSessionID()
	a.transcript.Clear()
	a.reasoning.Clear()
	a.activity.Clear()
	a.ctxUsage = client.ContextUsage{}
	a.setUsage(nil)
	a.refreshFooter()
	a.refSet = map[string]struct{}{}
	a.refOrder = nil
	a.setTranscriptSplash()
	a.setReasoningSplash()
	a.refreshContextBar()
	a.appendActivity("Session cleared.")
	a.saveSession()
}

// compactHistory summarizes the current transcript to free context
// space. The model is asked to produce a structured summary of every
// user request, every assistant decision, and any code/file changes;
// the in-memory history is then replaced with a small "compaction
// marker" pair so subsequent turns see a compact but complete
// narrative.
//
// If the transcript is already short, the operation is a no-op with
// an activity log notice. If the summarization call fails, history
// is left untouched so the user does not lose context.
// compactHistory summarizes the current transcript to free context
// space. The model is asked to produce a structured summary of every
// user request, every assistant decision, and any code/file changes;
// the in-memory history is then replaced with a small "compaction
// marker" pair so subsequent turns see a compact but complete
// narrative.
//
// The compaction runs asynchronously in a goroutine so the event
// loop is never blocked. While the model is working, an indeterminate
// progress indicator ("compacting…") is shown in the transcript and
// the context-bar spinner animates. When the summary returns, the
// transcript is updated with the result and the context bar is
// refreshed to reflect the freed tokens.
//
// /compact [model] optionally specifies the model used for the
// compaction; it defaults to the current model.
// maybeAutoCompact triggers a compaction when the context window has
// passed the configured AutoCompactPercent threshold. It runs after a
// turn settles (postUI) and is a no-op when the threshold is 0
// (disabled), the window is unknown, or a compact is already in flight.
func (a *App) maybeAutoCompact() {
	limit := a.config.AutoCompactPercent
	if limit <= 0 {
		return
	}
	if a.busy {
		return
	}
	u := a.contextUsageFor(a.currentModel)
	if u.Window <= 0 {
		return
	}
	if _, ok := u.Percent(); !ok {
		return
	}
	pct := int(float64(u.Used) / float64(u.Window) * 100)
	if pct < limit {
		return
	}
	a.appendActivity(fmt.Sprintf("[%s]auto-compact[-]: context at %d%% (threshold %d%%)", a.palette.HexLavender, pct, limit))
	a.compactHistory(nil)
}

func (a *App) compactHistory(parts []string) {
	if len(a.history) < 4 {
		a.appendActivity(fmt.Sprintf("[%s]compact[-]: nothing to compact (history has %d messages)", a.palette.HexFaint, len(a.history)))
		return
	}

	// Explicit arg > CompactModel config override (a cheaper / faster
	// summariser) > the active model. Shared with the /compact hint.
	model := a.compactionModel(parts)

	preCount := len(a.history)
	preChars := 0
	for _, m := range a.history {
		preChars += len(m.Content)
	}

	prompt := strings.Join([]string{
		"Please produce a structured, compact summary of our entire conversation above. The summary will replace the prior messages in the transcript, so it must be sufficient to continue the work without re-asking any question I have already answered.",
		"",
		"Format the summary as Markdown with these sections:",
		"- **Goal**: the user's overarching objective in one or two sentences",
		"- **Decisions**: numbered list of every concrete decision the assistant made, with one-line rationale each",
		"- **Files touched**: list of file paths modified, created, or read, with one-sentence reason each",
		"- **Open questions**: any unresolved question or TODO the user or assistant flagged",
		"- **Next steps**: the most likely next thing the user will ask for",
		"",
		"Be specific (function names, command names, exact paths). Do not include pleasantries or meta-commentary. Do not exceed ~600 words.",
	}, "\n")

	// Show indeterminate progress in the transcript immediately.
	stamp := formatTimestamp(time.Now())
	fmt.Fprintf(a.transcript, "[%s]%s[-]\n", a.palette.HexDim, stamp)
	fmt.Fprintf(a.transcript, "[%s::b]Coder is compacting[-:-:-] [%s]using %s…[-]\n", a.palette.HexPurple, a.palette.HexDim, model)
	a.transcript.ScrollToEnd()

	// Set busy state and start spinner.
	a.mu.Lock()
	a.busy = true
	a.mu.Unlock()
	a.startSpinner()
	a.appendActivity(fmt.Sprintf("[%s]compacting history using model %s…[-] ", a.palette.HexLavender, model))

	// Capture the history snapshot for the goroutine.
	history := append([]client.Message(nil), a.history...)
	agentCfg := a.currentAgent
	if env := a.renderedEnvironment(); env != "" {
		agentCfg.Prompt = env + "\n\n" + agentCfg.Prompt
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		newHistory, err := a.runner.Run(ctx, history, prompt, agentCfg, model, nil, nil)

		a.postUI(func() {
			// Work deferred while compacting runs once this settles.
			defer a.runIdleQueue()
			a.mu.Lock()
			a.busy = false
			a.mu.Unlock()
			a.stopSpinner()

			if err != nil {
				a.appendActivity(fmt.Sprintf("[%s::b]✗ compact failed[-::B]: %v", a.palette.HexAlert, err))
				fmt.Fprintf(a.transcript, "[%s::b]✗ compact failed: %v[-::B]\n", a.palette.HexAlert, err)
				a.transcript.ScrollToEnd()
				return
			}
			if len(newHistory) <= len(history) {
				a.appendActivity(fmt.Sprintf("[%s::b]✗ compact failed[-::B]: runner produced no new messages", a.palette.HexAlert))
				fmt.Fprintf(a.transcript, "[%s::b]✗ compact failed: no summary produced[-::B]\n", a.palette.HexAlert)
				a.transcript.ScrollToEnd()
				return
			}

			summary := newHistory[len(newHistory)-1].Content
			if strings.TrimSpace(summary) == "" {
				a.appendActivity(fmt.Sprintf("[%s::b]✗ compact failed[-::B]: model returned an empty summary", a.palette.HexAlert))
				fmt.Fprintf(a.transcript, "[%s::b]✗ compact failed: empty summary[-::B]\n", a.palette.HexAlert)
				a.transcript.ScrollToEnd()
				return
			}

			// Replace in-memory history with a two-message marker.
			a.history = []client.Message{
				{Role: "user", Content: "[Compaction] The prior conversation has been summarized to free context. Treat the assistant's summary below as authoritative for any earlier decision, file change, or open question."},
				{Role: "assistant", Content: summary},
			}
			a.resetContextUsage()

			// Persist immediately.
			if err := a.saveSession(); err != nil {
				a.appendActivity(fmt.Sprintf("[%s::b]✗ compact saved in-memory but session persist failed[-::B]: %v", a.palette.HexAlert, err))
			}

			postChars := 0
			for _, m := range a.history {
				postChars += len(m.Content)
			}
			a.appendActivity(fmt.Sprintf("[%s]compacted[-]: %d → %d messages, %d → %d chars",
				a.palette.HexLavender, preCount, len(a.history), preChars, postChars))

			// Update the transcript with the RECAP label (uppercase, primary
			// color, matching the ACTIVITY/CONVERSATION/COGNITION label style)
			// followed by the stats line and the summary body.
			fmt.Fprintf(a.transcript, "\n\n[%s]%s[-]\n", a.palette.HexDim, formatTimestamp(time.Now()))
			fmt.Fprintf(a.transcript, "[%s::b]RECAP[-:-:-]\n", a.palette.HexPurple)
			fmt.Fprintf(a.transcript, "[%s]%d → %d messages, %d → %d chars[-]\n\n", a.palette.HexDim, preCount, len(a.history), preChars, postChars)
			fmt.Fprint(a.transcript, a.highlightTranscriptText(summary))
			fmt.Fprint(a.transcript, "\n\n")
			a.transcript.ScrollToEnd()

			// Refresh the context bar to reflect freed tokens.
			a.refreshContextBar()
		})
	}()
}

// navigateInputHistory moves through the global input history in
// response to Up/Down arrow keys. Up (-1) goes to older entries;
// Down (+1) goes to newer, eventually returning to the draft the
// user was typing before they started navigating. The current
// draft is saved when the user first presses Up so pressing Down
// all the way back restores it.
func (a *App) navigateInputHistory(dir int) {
	if len(a.inputHistory) == 0 {
		return
	}

	// On the first Up press, save the current draft text.
	if a.inputHistoryIdx == -1 && dir < 0 {
		a.inputHistoryDraft = a.input.GetText()
	}

	// The slice is append-ordered, so the newest entry lives at the
	// last index. -1 means "at the draft, past the newest entry".
	var newIdx int
	if dir < 0 {
		// Up: from the draft, jump to the newest entry; then walk
		// towards older entries and clamp at the oldest (index 0).
		if a.inputHistoryIdx == -1 {
			newIdx = len(a.inputHistory) - 1
		} else {
			newIdx = a.inputHistoryIdx - 1
			if newIdx < 0 {
				newIdx = 0
			}
		}
	} else {
		// Down: walk towards newer entries; past the newest returns
		// to the saved draft.
		if a.inputHistoryIdx == -1 {
			return
		}
		newIdx = a.inputHistoryIdx + 1
		if newIdx >= len(a.inputHistory) {
			newIdx = -1
		}
	}
	a.inputHistoryIdx = newIdx

	if newIdx == -1 {
		a.input.SetText(a.inputHistoryDraft)
	} else {
		a.input.SetText(a.inputHistory[newIdx])
	}
}

// recordInputHistory appends prompt to the global input history
// (both in-memory and on-disk) and resets the navigation index so
// the next Up press starts from the newest entry. The disk write
// is non-blocking: it runs in a goroutine so the event loop is
// never stalled by file I/O.
func (a *App) recordInputHistory(prompt string) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return
	}
	// Update in-memory copy (dedup against last entry).
	if len(a.inputHistory) > 0 && a.inputHistory[len(a.inputHistory)-1] == prompt {
		a.inputHistoryIdx = -1
		return
	}
	a.inputHistory = append(a.inputHistory, prompt)
	a.inputHistoryIdx = -1
	// Persist asynchronously.
	go func() {
		_ = session.AppendInputHistory(prompt)
	}()
}

func (a *App) submit() {
	a.mu.Lock()
	if a.mcpExecuting && !isSlashCommandLine(strings.TrimSpace(a.input.GetText())) {
		a.mu.Unlock()
		a.appendActivity("An MCP tool call is running; answer its approval card or wait before sending a message. /mcp tunnel stop cancels it.")
		return
	}
	if a.busy {
		// Mid-turn: route the prompt into the runner's steering
		// channel instead of dropping it. Non-blocking send: if the
		// channel buffer is saturated (the runner is mid-drain or
		// the user pasted a wall of text faster than we can keep
		// up), surface a warning in the activity log so the user
		// knows to retry, instead of silently swallowing the input.
		prompt := strings.TrimSpace(a.input.GetText())
		if prompt == "" {
			a.mu.Unlock()
			return
		}
		// Record in global input history (non-blocking best-effort).
		a.recordInputHistory(prompt)
		// A slash command is never steering text: run it now, queue it
		// for the end of the turn, or refuse it (see slashModeFor).
		if isSlashCommandLine(prompt) {
			a.mu.Unlock()
			a.input.SetText("")
			a.setInputPlaceholder()
			a.dispatchSlash(prompt)
			return
		}
		select {
		case a.steeringCh <- prompt:
			a.appendActivity(fmt.Sprintf("[%s::b]steering[-::B]: queued %q for the in-flight turn", a.palette.HexPurple, truncateForActivity(prompt)))
			// Render immediately. The runner emits EventSteering only when it
			// drains the channel (after the in-flight model call aborts or
			// finishes). With long tjcoder/ergo reasoning that delay is large;
			// the user must see their steer in the transcript at once.
			a.appendSteeredMessage(prompt)
		default:
			a.appendActivity(fmt.Sprintf("[%s::b]! steering[-::B]: queue full, message dropped; wait for the current turn to settle and try again", a.palette.HexPurple))
		}
		a.input.SetText("")
		a.setInputPlaceholder()
		a.refreshContextBar()
		a.mu.Unlock()
		return
	}
	prompt := strings.TrimSpace(a.input.GetText())
	if prompt == "" {
		a.mu.Unlock()
		return
	}

	// Record in global input history (non-blocking best-effort).
	a.recordInputHistory(prompt)

	// Handle slash commands. A multi-line block is treated as a plain
	// message even if it begins with "/" (a pasted snippet shouldn't be
	// misinterpreted as a command), and an exact single-line "/cmd" is
	// routed to the command dispatcher.
	if isSlashCommandLine(prompt) {
		a.mu.Unlock()
		a.input.SetText("")
		a.setInputPlaceholder()
		a.dispatchSlash(prompt)
		return
	}

	// Unauthenticated ergo: onboard into login instead of failing the turn.
	// The typed message stays in the input and is offered back ("Try
	// again" / "Send my message") once the user has signed in or switched.
	if e, ok := a.provider.(*client.Ergo); ok && !e.Authenticated() {
		a.mu.Unlock()
		a.openLoginHub(&resendOffer{Preview: previewPrompt(prompt), Run: func() { a.resubmit(prompt) }}, false)
		return
	}

	a.busy = true
	a.spinIdx = 0
	a.assistantState = "thinking"
	a.assistantStamp = ""
	a.mu.Unlock()

	// "@path" mentions become attachments (persisted with the message so
	// follow-ups still see the file). The <tui_context> block is built now,
	// from the live layout, and is ephemeral: it rides on the request only.
	atts := loadAttachmentsMulti(a.workspaceRoot, a.localWorkspaceRoots(), mentionedPaths(prompt), attachMaxFileBytes, attachMaxTotalBytes)
	turnCtx := a.buildTurnContext(atts)
	modelPrompt := prompt
	if block := formatAttachmentsBlock(atts); block != "" {
		modelPrompt = prompt + "\n\n" + block
	}

	a.startSpinner()
	a.input.SetText("")
	a.setInputPlaceholder()
	a.refreshFooter()
	a.refreshContextBar()
	a.appendUserMessage(modelPrompt)
	a.appendAssistantTurnLabel()
	a.transcript.ScrollToEnd()
	a.clearReasoningSplash()
	a.cognitionActive = true
	// New cognition entries are appended inline; no per-turn divider is
	// rendered here so the pane does not accumulate blank header lines
	// on a quiet session.
	a.addReferencesFromText(prompt)
	a.refreshContextBar()

	// CRITICAL: Save the session immediately and synchronously after rendering
	// the user message. This must complete before we start the runner goroutine,
	// so that if the user quits immediately, the message is already persisted.
	// We hold the mutex during save to prevent concurrent modifications.
	a.mu.Lock()
	if err := a.saveSession(); err != nil {
		a.mu.Unlock()
		a.appendActivity(fmt.Sprintf("["+a.palette.HexPurple+"::b]! warning[-:-:-]: failed to save session: %v", err))
	} else {
		a.mu.Unlock()
	}

	a.launchTurnWithContext(modelPrompt, "", turnCtx)
}

// friendlyError turns a raw provider error into a short sentence. HTML
// bodies (nginx 502 pages) are never shown.
func friendlyError(err error) string {
	if err == nil {
		return "something went wrong"
	}
	msg := err.Error()
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "502") || strings.Contains(lower, "bad gateway"):
		return "The gateway didn't respond (502)."
	case strings.Contains(lower, "503") || strings.Contains(lower, "504") || strings.Contains(lower, "timeout") || strings.Contains(lower, "connection refused"):
		return "The gateway is unavailable."
	}
	if i := strings.Index(lower, "<html"); i >= 0 {
		msg = strings.TrimSpace(msg[:i])
		if msg == "" {
			return "The gateway returned an error page."
		}
	}
	if len(msg) > 180 {
		msg = msg[:180] + "…"
	}
	return msg
}

// offerRetry mounts a red error card asking the user to retry the last
// message. Called off the UI goroutine (Ask blocks).
func (a *App) offerRetry(prompt string, err error) {
	if a.tv == nil {
		return
	}
	reason := friendlyError(err)
	// Out of credits: add a second numbered option that opens the wallet
	// pane (balance + numbered Stripe packs) so the user can top up in one
	// keypress instead of leaving the error to run /balance manually.
	req := tools.PromptRequest{
		Kind:     tools.PromptError,
		Title:    "ERROR",
		Question: reason,
		Detail:   "Retry sending this message?",
		Options:  []string{"Retry"},
	}
	topup := client.IsInsufficientCredits(err)
	if topup {
		req.Options = append(req.Options, "Top up now (Stripe)")
	}
	ans, askErr := a.Ask(context.Background(), req)
	if askErr != nil || ans.Cancelled || strings.TrimSpace(prompt) == "" {
		return
	}
	if topup && ans.Index == 1 {
		// Open the wallet pane on the UI thread; it already shows the
		// balance and numbered Stripe packs and opens checkout on pick.
		a.postUI(a.handleBalanceCommand)
		return
	}
	if ans.Index != 0 {
		return
	}
	a.postUI(func() { a.relaunchTurn(prompt) })
}

// relaunchTurn re-sends prompt as a new turn without re-adding the user
// message (it is already in the transcript). UI goroutine.
func (a *App) relaunchTurn(prompt string) {
	if a.busy {
		a.appendActivity("A turn is already running — wait for it to finish, then try again")
		return
	}
	a.busy = true
	a.assistantState = "thinking"
	a.assistantStamp = ""
	a.startSpinner()
	a.refreshFooter()
	a.appendAssistantTurnLabel()
	a.transcript.ScrollToEnd()
	a.launchTurnWithContext(prompt, "", "")
}

// resubmit sends prompt again through the input, as if typed: used after
// the user signs in or switches provider following a first message. It
// leaves the input alone when the user has typed something new meanwhile.
func (a *App) resubmit(prompt string) {
	if a.busy {
		a.appendActivity("A turn is already running — wait for it to finish, then try again")
		return
	}
	cur := strings.TrimSpace(a.input.GetText())
	if cur != "" && cur != strings.TrimSpace(prompt) {
		a.appendActivity("The input has a newer message — press Enter to send it")
		return
	}
	a.input.SetText(prompt)
	a.submit()
}

// launchTurn runs one agent turn as a background goroutine against a
// snapshot of the current history, then merges the result back onto
// the UI thread. agentNameOverride selects a different agent persona
// for this turn only (scheduled runs); "" uses the current agent.
//
// History is shared with the live conversation, so whatever the
// scheduled turn does is visible to (and remembered by) the main
// agent on subsequent turns — the user never has to restate context.
func (a *App) launchTurn(prompt, agentNameOverride string) {
	a.launchTurnWithContext(prompt, agentNameOverride, "")
}

// launchTurnWithContext is launchTurn plus an ephemeral <tui_context>
// block that the runner attaches to the latest user message of each
// request (never to stored history). "" sends no block.
func (a *App) launchTurnWithContext(prompt, agentNameOverride, turnContext string) {
	a.launchTurnOpts(prompt, agentNameOverride, turnContext, false)
}

// resumeAsyncResults starts a continuation turn when promoted run_command
// results are queued and no turn is running. UI goroutine (via whenIdle).
func (a *App) resumeAsyncResults() {
	if a.busy || a.runner.PendingAsync() == 0 {
		return
	}
	a.appendActivity("A background command finished; continuing with its result")
	a.busy = true
	a.assistantState = "thinking"
	a.assistantStamp = ""
	a.startSpinner()
	a.refreshFooter()
	a.appendAssistantTurnLabel()
	a.transcript.ScrollToEnd()
	a.launchTurnOpts(a.lastTurnPrompt, "", "", true)
}

// launchTurnOpts is launchTurnWithContext; continuation runs the agent on
// the existing history (new async results) without a new user message.
func (a *App) launchTurnOpts(prompt, agentNameOverride, turnContext string, continuation bool) {
	if !continuation {
		a.lastTurnPrompt = prompt
	}
	// A turn is starting, so whatever message was waiting on a sign-in has
	// been superseded.
	a.pendingResend = nil
	enabled := a.enabledToolList()
	history := append([]client.Message(nil), a.history...)
	agentCfg := a.currentAgent
	if agentNameOverride != "" && agentNameOverride != agentCfg.Name {
		if alt, ok := agent.FindWithWorkspace(agentNameOverride, a.workspaceRoot); ok {
			agentCfg = alt
		} else {
			a.appendActivity(fmt.Sprintf("["+a.palette.HexPurple+"::b]! warning[-:-:-]: schedule agent %q not found; using %s", agentNameOverride, agentCfg.Name))
		}
	}
	// Inject the (interpolated) environment/context block ahead of the
	// agent's own system prompt, mirroring headless mode. Editable via
	// /environment. Empty template => no injection.
	if env := a.renderedEnvironment(); env != "" {
		agentCfg.Prompt = env + "\n\n" + agentCfg.Prompt
	}
	if a.voiceOn() {
		agentCfg.Prompt += "\n\n" + voiceCallPrompt
	}
	model := a.currentModel
	if agentCfg.DefaultModel != "" && agentNameOverride != "" {
		// A scheduled turn naming a different agent runs on that
		// agent's preferred model rather than whichever model the
		// interactive session happens to have selected.
		model = agentCfg.DefaultModel
	}
	// Never send an Ollama tag to the ergo gateway (or vice versa).
	if m := a.sanitizeModel(model); m != "" {
		model = m
	} else {
		model = a.currentModel
	}

	a.resetMarkdownStreams()
	a.startVoiceTurn(prompt)
	go func() {
		// Use a timeout context to prevent indefinite hangs on API calls or tool execution.
		// Timeout is set to 15 minutes to accommodate long-running tasks while preventing
		// infinite hangs that require shell termination.
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		ctx = tooling.WithTurnContext(ctx, turnContext)
		if continuation {
			ctx = tooling.WithContinuation(ctx)
		}
		nextHistory, err := a.runner.Run(ctx, history, prompt, agentCfg, model, enabled, a.handleEvent)
		a.postUI(func() {
			a.flushMarkdownStreams()
			if err != nil {
				a.endVoiceTurn()
				a.resetVoiceTurn()
				if !errors.Is(err, context.Canceled) {
					a.queueCue(cueError, false)
				}
				errText := fmt.Sprintf("error: %v", err)
				if isReasoningRelated(errText) {
					fmt.Fprintf(a.reasoning, "\n["+a.palette.HexAlert+"::b]✗ %s[-:-:-]\n", tview.Escape(errText))
					a.reasoning.ScrollToEnd()
				} else if note, ok := a.handleModelNotFound(err); ok {
					a.appendActivity(fmt.Sprintf("[%s::b]! %s[-::B]", a.palette.HexPurple, tview.Escape(note)))
					fmt.Fprintf(a.transcript, "\n[%s::b]! model[-:-:-] [%s]%s[-]\n", a.palette.HexPurple, a.palette.HexLavender, tview.Escape(note))
				} else {
					a.appendActivity(fmt.Sprintf("["+a.palette.HexAlert+"::b]✗ error[-:-:-]: %s", tview.Escape(friendlyError(err))))
					if note := a.ergoRunErrorNote(err); note != "" {
						a.appendActivity(note)
					}
					retryPrompt := a.lastTurnPrompt
					if client.IsErgoAuthError(err) && !client.IsAccountInactive(err) {
						// The gateway refused the key: instead of a red error,
						// invite the user to sign in again (or use another
						// provider) and offer the message back afterwards.
						// account_inactive stays a plain error: signing in
						// again cannot fix a suspended account.
						a.ergoKeyRejected = true
						a.openLoginHub(&resendOffer{Preview: previewPrompt(retryPrompt), Run: func() { a.relaunchTurn(retryPrompt) }}, true)
					} else {
						// Red error card with a retry, instead of dumping the raw
						// body (nginx HTML, etc.) into the transcript.
						go a.offerRetry(retryPrompt, err)
					}
				}
			} else {
				a.flushVoiceSpeech()
				a.ergoKeyRejected = false
				a.assistantState = "replied"
				a.assistantStamp = formatTimestamp(time.Now())
				a.updateAssistantTurnLabel()
				fmt.Fprint(a.transcript, "\n\n")
				a.refreshErgoBalanceAsync()
			}
			if len(nextHistory) > 0 {
				a.history = nextHistory
			}
			a.history = a.runner.DrainBackgroundNotices(a.history)
			if err == nil && len(a.history) > 0 && a.history[len(a.history)-1].Role == "assistant" {
				a.lastInteractionAt = time.Now().UTC().Format(time.RFC3339)
			}
			a.busy = false
			a.stopSpinner()
			a.refreshContextBar()
			a.refreshFooter()
			a.restoreDefaultFocus()
			a.saveSession()

			// Auto-refresh tasks pane if visible and tasks were modified by the agent
			a.reloadTasksIfChanged()
			// Slash commands deferred mid-turn run now.
			a.runIdleQueue()
			// Provider-level compaction mandate: when the context window is
			// past the configured threshold, compact automatically.
			a.maybeAutoCompact()
		})
	}()
}

// submitScheduled injects a fired schedule's prompt into the live
// conversation. It is invoked from the scheduler worker goroutine, so
// all UI mutation is marshalled onto the event loop.
//
// When a turn is already in flight the prompt is delivered via the
// steering channel instead: the schedule doesn't pile up a second
// turn (single-flight), and the in-flight agent receives the
// schedule's instruction as user steering.
func (a *App) submitScheduled(agentName, prompt string) {
	a.postUIWait(func() {
		a.mu.Lock()
		if a.busy {
			select {
			case a.steeringCh <- prompt:
				a.appendActivity(fmt.Sprintf("[%s::b]schedule[-::B]: turn in flight; prompt steered into the running turn",
					a.palette.HexPurple))
				a.appendSteeredMessage(prompt)
			default:
				a.appendActivity("[" + a.palette.HexPurple + "::b]! warning[-:-:-]: schedule fired while busy and steering queue is full; prompt dropped")
			}
			a.mu.Unlock()
			return
		}
		a.busy = true
		a.spinIdx = 0
		a.assistantState = "thinking"
		a.assistantStamp = ""
		a.mu.Unlock()

		a.startSpinner()
		a.refreshFooter()
		a.refreshContextBar()
		a.appendScheduledMessage(agentName, prompt)
		a.appendAssistantTurnLabel()
		a.transcript.ScrollToEnd()
		a.clearReasoningSplash()
		a.cognitionActive = true
		a.addReferencesFromText(prompt)
		a.refreshContextBar()

		a.mu.Lock()
		if err := a.saveSession(); err != nil {
			a.mu.Unlock()
			a.appendActivity(fmt.Sprintf("["+a.palette.HexPurple+"::b]! warning[-:-:-]: failed to save session: %v", err))
		} else {
			a.mu.Unlock()
		}

		a.launchTurn(prompt, agentName)
	})
}

// appendScheduledMessage renders the fired schedule's prompt as a
// user-style message, visually attributed to the schedule + agent so
// it is distinguishable from something the user typed:
//
//	17:50  ⚙ schedule …512af0 → social-researcher (*/10 * * * *)
//	> <prompt body>
func (a *App) appendScheduledMessage(agentName, prompt string) {
	stamp := formatTimestamp(time.Now())
	label := "⚙ schedule"
	if agentName != "" {
		label += " → " + agentName
	}
	fmt.Fprintf(a.transcript, "[%s]%s[-]\n", a.palette.HexDim, stamp)
	fmt.Fprintf(a.transcript, "[%s::b]%s[-:-:-]\n", a.palette.HexViolet, label)
	fmt.Fprintf(a.transcript, "[%s]%s[-]\n\n", a.palette.HexDim, tview.Escape(prompt))
}

func (a *App) handleEvent(event tooling.Event) {
	a.postUIWait(func() {
		switch event.Type {
		case tooling.EventReasoning:
			a.assistantState = "thinking"
			a.clearReasoningSplash()
			a.cognitionActive = true
			fmt.Fprint(a.reasoning, a.cogStream().Write(event.Text))
			a.reasoning.ScrollToEnd()
			a.addReferencesFromText(event.Text)
		case tooling.EventCommentary:
			a.onCommentary(event.Text)
			// Only set timestamp and update label on the first reply transition;
			// subsequent commentary chunks just append text to avoid repeat timestamps.
			if a.assistantState != "replied" {
				a.assistantState = "replied"
				a.assistantStamp = formatTimestamp(time.Now())
				a.updateAssistantTurnLabel()
			}
			fmt.Fprint(a.transcript, a.outStream().Write(event.Text))
			a.transcript.ScrollToEnd()
			a.addReferencesFromText(event.Text)
		case tooling.EventToolStart:
			a.onVoiceTool(event.ToolName, event.Text)
			a.appendActivity(fmt.Sprintf("["+a.palette.HexViolet+"]→ %s[-] %s", tview.Escape(event.ToolName), tview.Escape(event.Text)))
			a.addReferencesFromText(event.Text)
		case tooling.EventToolResult:
			a.onVoiceToolDone(event.ToolName, event.Text, false)
			// ui_control tool: event.Text contains a marker 'panel:<name>:<action>'
			if event.ToolName == "ui_control" && strings.HasPrefix(strings.TrimSpace(event.Text), watchMarkerPrefix) {
				a.handleWatchMarker(strings.TrimSpace(event.Text))
				return
			}
			if event.ToolName == "ui_control" && strings.HasPrefix(strings.TrimSpace(event.Text), "panel:") {
				marker := strings.TrimSpace(event.Text)
				parts := strings.SplitN(marker, ":", 6)
				if len(parts) >= 3 {
					panel := parts[1]
					action := parts[2]
					// canvas markers carry an optional
					// start:end:path tail (parts[3..5]).
					if panel == "canvas" && len(parts) >= 6 {
						start, _ := strconv.Atoi(parts[3])
						end, _ := strconv.Atoi(parts[4])
						path := parts[5]
						// Log BEFORE switching: canvas reuses the
						// activity TextView, so logging after would
						// append onto the rendered file and wreck
						// the scroll position.
						a.appendActivity(fmt.Sprintf("[%s]ui_control: canvas %s %s[-]", a.palette.HexLavender, tview.Escape(action), tview.Escape(path)))
						switch strings.ToLower(action) {
						case "show", "toggle":
							a.openCanvas(path, start, end)
						case "hide":
							a.showPanel("activity")
						}
						return
					}
					// Log BEFORE switching panels for the same reason.
					a.appendActivity(fmt.Sprintf("[%s]ui_control: %s %s[-]", a.palette.HexLavender, tview.Escape(panel), tview.Escape(action)))
					switch strings.ToLower(action) {
					case "show", "toggle":
						a.showPanel(panel)
					case "hide":
						a.showPanel("activity")
					}
					return
				}
			}
			a.appendActivity(fmt.Sprintf("["+a.palette.HexLavender+"::b]✓ %s[-:-:-] %s", tview.Escape(event.ToolName), tview.Escape(event.Text)))
			a.addReferencesFromText(event.Text)
		case tooling.EventError:
			a.onVoiceToolDone(event.ToolName, event.Text, true)
			if isReasoningRelated(event.Text) {
				fmt.Fprintf(a.reasoning, "\n["+a.palette.HexAlert+"::b]✗ %s[-:-:-] %s\n", tview.Escape(event.ToolName), tview.Escape(event.Text))
				a.reasoning.ScrollToEnd()
			} else {
				a.appendActivity(fmt.Sprintf("["+a.palette.HexAlert+"::b]✗ %s[-:-:-] %s", tview.Escape(event.ToolName), tview.Escape(event.Text)))
			}
		case tooling.EventContext:
			if event.Usage != nil {
				a.recordContextUsage(*event.Usage)
			}
			a.refreshContextBar()
		case tooling.EventUsage:
			if event.Turn != nil {
				a.recordTurnUsage(*event.Turn)
			}
		case tooling.EventSteering:
			a.resetVoiceTurn() // the cut-off reply is not worth saying
			// Transcript line was already drawn at queue time
			// (submit / submitScheduled) so the user sees it
			// immediately. Emitting again here would duplicate it.
			// The runner still injects the text into history for the
			// next model call, including tjcoder/ergo gateway models.
		}
	})
}

func (a *App) assistantLabel() string {
	if a.assistantState == "thinking" {
		return "Coder is thinking..."
	}
	if a.assistantState == "replied" {
		return "Coder replied:"
	}
	return "Coder says:"
}

func (a *App) appendAssistantTurnLabel() {
	if a.transcript == nil {
		return
	}
	// Place timestamp above the label for clarity
	if a.assistantState == "replied" && a.assistantStamp != "" {
		fmt.Fprintf(a.transcript, "[%s]%s[-]\n", a.palette.HexDim, a.assistantStamp)
	}
	// Explicit bg=root (not the `[purple::b]` shorthand) so the label
	// never inherits the user bubble's purple background; this matches
	// the label updateAssistantTurnLabel writes.
	fmt.Fprintf(a.transcript, "[%s:%s:b]%s[-:-:-]\n", a.palette.HexPurple, a.palette.HexRoot, a.assistantLabel())
	a.transcript.ScrollToEnd()
}

func (a *App) updateAssistantTurnLabel() {
	if a.transcript == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// IMPORTANT: pass `false` here so the raw color tags are preserved.
	// GetText(true) strips all style/region tags from the buffer, which
	// was the source of the "colorization shifts after the assistant
	// responds" symptom: the round-trip through SetText would discard
	// the user bubble's purple-background tags and the rest of the
	// transcript would re-render with a different style stack.
	text := a.transcript.GetText(false)
	if text == "" {
		return
	}
	lines := strings.Split(text, "\n")
	idx := -1
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		if strings.Contains(line, "Coder is thinking") || strings.Contains(line, "Coder replied:") || strings.Contains(line, "Coder says:") {
			idx = i
			break
		}
	}
	if idx < 0 || idx >= len(lines) {
		// Defensive: a label could not be found, or the index is somehow
		// out of range relative to the current text (e.g. after a
		// concurrent setText). Fall back to appending a fresh label.
		a.appendAssistantTurnLabel()
		return
	}
	// The timestamp is rendered on the line *above* the label (see
	// appendAssistantTurnLabel). When this function is called more than
	// once per turn — first on the initial commentary transition, then
	// again when the turn completes — we must remove the previously
	// inserted timestamp line so it is not duplicated. Start the
	// replacement at the preceding dim timestamp line when present.
	start := idx
	if start > 0 && strings.Contains(lines[start-1], a.palette.HexDim) && timestampLineRe.MatchString(lines[start-1]) {
		start--
	}
	var replacement []string
	// Timestamp first, then label. The label uses an explicit
	// `bg=root` for the same reason as appendAssistantTurnLabel: to
	// guard against a leaked `bg=purple` from the user bubble.
	if a.assistantState == "replied" && a.assistantStamp != "" {
		replacement = append(replacement, fmt.Sprintf("[%s]%s[-]", a.palette.HexDim, a.assistantStamp))
	}
	replacement = append(replacement, fmt.Sprintf("[%s:%s:b]%s[-:-:-]", a.palette.HexPurple, a.palette.HexRoot, a.assistantLabel()))
	newLines := append([]string{}, lines[:start]...)
	newLines = append(newLines, replacement...)
	if idx+1 < len(lines) {
		newLines = append(newLines, lines[idx+1:]...)
	}
	a.transcript.SetText(strings.Join(newLines, "\n"))
}

// timestampLineRe matches a rendered clock stamp such as "5:04 PM" or
// "11:15 AM" inside a transcript line. It is used to detect and
// replace a previously inserted timestamp line so per-turn timestamps
// are never duplicated.
var timestampLineRe = regexp.MustCompile(`\d{1,2}:\d{2}`)

// formatTimestamp renders a wall-clock stamp in the user's local time
// using a 12-hour format with seconds (e.g. "5:04:04 PM"). It is the
// single source of truth for timestamp rendering in the TUI: the
// cognition pane, the activity log, and the per-turn transcript labels
// all share this helper so the format stays consistent across panels.
func formatTimestamp(t time.Time) string {
	if timestampLocation != nil {
		t = t.In(timestampLocation)
	}
	return t.Format("3:04 PM")
}

// timestampLocation is the zone every TUI wall-clock stamp is rendered
// in. nil means "the host's local zone". The host is often a container
// or VM running with TZ unset and /etc/localtime pointing at UTC, which
// made every timestamp read as UTC even though the user is somewhere
// else; config.Timezone overrides that without changing the system
// clock. It is set once during New()/loadConfig and never written from
// the UI goroutine afterwards.
var timestampLocation *time.Location

// SetTimezone pins the zone used for TUI timestamps. An empty name
// restores "host local". It reports an error for an unknown zone so
// the caller can fall back instead of silently rendering UTC again.
func SetTimezone(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		timestampLocation = nil
		return nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return fmt.Errorf("unknown timezone %q: %w", name, err)
	}
	timestampLocation = loc
	return nil
}

func (a *App) highlightTranscriptText(text string) string {
	if text == "" {
		return ""
	}
	return render.Markdown(text, a.palette.Theme, render.Options{Width: innerWidth(a.transcript)})
}

// innerWidth is the drawable width of a TextView (0 before first draw,
// which disables wrapping).
func innerWidth(tv *tview.TextView) int {
	if tv == nil {
		return 0
	}
	_, _, w, _ := tv.GetInnerRect()
	return w
}

// outStream / cogStream return the per-turn markdown streams, sized to
// the current pane width.
func (a *App) outStream() *render.Stream {
	if a.mdOut == nil {
		a.mdOut = render.NewStream(a.palette.Theme, render.Options{})
	}
	a.mdOut.SetWidth(innerWidth(a.transcript))
	return a.mdOut
}

func (a *App) cogStream() *render.Stream {
	if a.mdCog == nil {
		a.mdCog = render.NewStream(a.palette.Theme, render.Options{})
	}
	a.mdCog.SetWidth(innerWidth(a.reasoning))
	return a.mdCog
}

// resetMarkdownStreams starts a fresh markdown context for a new turn.
func (a *App) resetMarkdownStreams() {
	if a.mdOut != nil {
		a.mdOut.Reset()
	}
	if a.mdCog != nil {
		a.mdCog.Reset()
	}
}

// flushMarkdownStreams writes any held-back partial markdown (an open
// fence, a pending table) at the end of a turn.
func (a *App) flushMarkdownStreams() {
	if a.mdOut != nil && a.transcript != nil {
		if rest := a.mdOut.Flush(); rest != "" {
			fmt.Fprint(a.transcript, rest)
		}
	}
	if a.mdCog != nil && a.reasoning != nil {
		if rest := a.mdCog.Flush(); rest != "" {
			fmt.Fprint(a.reasoning, rest)
		}
	}
}

// renderMarkdownTables finds GFM-style pipe tables in the input and
// re-renders them as box-drawn tables with tview color markup. A table
// block is:
//
//	| col1 | col2 |       <- header row (required)
//	| ---- | :--- |  ...  <- separator row (required)
//	| a    | b    |       <- zero or more body rows
//
// Header row is bold-tinted with HexPurple; separator and borders use
// HexFaint box-drawing runes. Column widths are derived from the widest
// visible cell in each column (color tags stripped). Empty cells are
// padded to width. The original lines are replaced in-place.
func (a *App) renderMarkdownTables(text string) string {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines)+8)
	i := 0
	for i < len(lines) {
		// Look for a header row: starts and ends with '|', has at least one inner '|'.
		if !isTableRow(lines[i]) || i+1 >= len(lines) || !isTableSeparator(lines[i+1]) {
			out = append(out, lines[i])
			i++
			continue
		}
		// Collect rows: header at i, separator at i+1, then consecutive table rows.
		header := parseTableRow(lines[i])
		sepCells := parseTableRow(lines[i+1])
		// Sanity: column counts should match (or be tolerant).
		if len(header) == 0 {
			out = append(out, lines[i])
			i++
			continue
		}
		ncols := len(header)
		if len(sepCells) > ncols {
			ncols = len(sepCells)
		}
		bodyRows := [][]string{}
		j := i + 2
		for j < len(lines) && isTableRow(lines[j]) {
			cells := parseTableRow(lines[j])
			// Pad/truncate to ncols so rendering is uniform.
			if len(cells) < ncols {
				padded := make([]string, ncols)
				copy(padded, cells)
				cells = padded
			} else if len(cells) > ncols {
				// Merge overflow into the last column with ' | ' — preserves content.
				merged := append([]string{}, cells[:ncols-1]...)
				merged = append(merged, strings.Join(cells[ncols-1:], " | "))
				cells = merged
			}
			bodyRows = append(bodyRows, cells)
			j++
		}
		// Header may also be short — normalize.
		if len(header) < ncols {
			padded := make([]string, ncols)
			copy(padded, header)
			header = padded
		}
		// Compute column widths from visible rune lengths.
		widths := make([]int, ncols)
		measure := func(cells []string) {
			for k, c := range cells {
				w := runeDisplayWidth(stripTviewTags(c))
				if w > widths[k] {
					widths[k] = w
				}
			}
		}
		measure(header)
		for _, r := range bodyRows {
			measure(r)
		}
		// Minimum column width 3 so borders don't collapse.
		for k := range widths {
			if widths[k] < 3 {
				widths[k] = 3
			}
		}
		// Render rows.
		faint := a.palette.HexFaint
		prim := a.palette.HexPurple
		renderRow := func(cells []string, bold bool) string {
			var b strings.Builder
			b.WriteString(fmt.Sprintf("[%s]│[-]", faint))
			for k := 0; k < ncols; k++ {
				cell := ""
				if k < len(cells) {
					cell = cells[k]
				}
				pad := widths[k] - runeDisplayWidth(stripTviewTags(cell))
				if pad < 0 {
					pad = 0
				}
				padding := strings.Repeat(" ", pad)
				content := cell
				if bold {
					content = fmt.Sprintf("[%s::b]%s%s[-:-:-]", prim, cell, padding)
				} else {
					content = cell + padding
				}
				b.WriteString(" " + content + " ")
				b.WriteString(fmt.Sprintf("[%s]│[-]", faint))
			}
			return b.String()
		}
		renderBorder := func(left, mid, right string) string {
			var b strings.Builder
			b.WriteString(fmt.Sprintf("[%s]%s[-]", faint, left))
			for k := 0; k < ncols; k++ {
				b.WriteString(fmt.Sprintf("[%s]%s[-]", faint, strings.Repeat("─", widths[k]+2)))
				if k < ncols-1 {
					b.WriteString(fmt.Sprintf("[%s]%s[-]", faint, mid))
				} else {
					b.WriteString(fmt.Sprintf("[%s]%s[-]", faint, right))
				}
			}
			return b.String()
		}
		out = append(out, renderBorder("┌", "┬", "┐"))
		out = append(out, renderRow(header, true))
		out = append(out, renderBorder("├", "┼", "┤"))
		for _, r := range bodyRows {
			out = append(out, renderRow(r, false))
		}
		out = append(out, renderBorder("└", "┴", "┘"))
		i = j
	}
	return strings.Join(out, "\n")
}

// isTableRow reports whether a line looks like a markdown pipe-table row:
// starts with '|', has at least one more '|', and isn't the separator line.
func isTableRow(line string) bool {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "|") {
		return false
	}
	if strings.Count(trimmed, "|") < 2 {
		return false
	}
	return !isTableSeparator(trimmed)
}

// isTableSeparator matches the |---|---|:---:| divider line under the header.
func isTableSeparator(line string) bool {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "|") {
		return false
	}
	inner := strings.Trim(trimmed, "|")
	if inner == "" {
		return false
	}
	for _, cell := range strings.Split(inner, "|") {
		c := strings.TrimSpace(cell)
		if c == "" {
			continue
		}
		// Allow ":" and "-" only.
		for _, r := range c {
			if r != '-' && r != ':' {
				return false
			}
		}
	}
	return true
}

// parseTableRow splits a pipe row into cells, trimming spaces and dropping
// an empty leading/trailing cell from the outer pipes.
func parseTableRow(line string) []string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return nil
	}
	// Strip outer pipes if present.
	if strings.HasPrefix(trimmed, "|") {
		trimmed = trimmed[1:]
	}
	if strings.HasSuffix(trimmed, "|") {
		trimmed = trimmed[:len(trimmed)-1]
	}
	parts := strings.Split(trimmed, "|")
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = strings.TrimSpace(p)
	}
	return out
}

// runeDisplayWidth counts runes (not bytes) — sufficient for monospace
// table alignment since tview cell widths are rune-based for non-wide
// CJK. Wide CJK chars are treated as width 2; combining runes as 0.
func runeDisplayWidth(s string) int {
	w := 0
	for _, r := range s {
		if r == '\u0300' || r == '\u0301' || r == '\u0302' || r == '\u0303' ||
			r == '\u0304' || r == '\u0336' || r == '\u200B' {
			continue
		}
		if r >= 0x1100 && (r <= 0x115F || r == 0x2329 || r == 0x232A ||
			(r >= 0x2E80 && r <= 0xA4CF) || (r >= 0xAC00 && r <= 0xD7A3) ||
			(r >= 0xF900 && r <= 0xFAFF) || (r >= 0xFE30 && r <= 0xFE4F) ||
			(r >= 0xFF00 && r <= 0xFF60) || (r >= 0xFFE0 && r <= 0xFFE6)) {
			w += 2
			continue
		}
		w++
	}
	return w
}

// stripTviewTags removes tview color/region tags so widths measure visible
// characters only. Tags look like [#A77CF8], [-], [-:-:-], [-:bg:b],
// [region-id]. The regex requires the opening bracket be followed by '#',
// '-', or an alphanumeric region-id — and crucially does NOT span across
// a ']' to reach another '[', which would let it swallow text content
// between two adjacent tags (the original "any chars in brackets" pattern
// ate the literal string "Name" between "[#A77CF8::b]" and "[-:-:-]").
var tviewTagRe = regexp.MustCompile(`\[(?:#[0-9a-fA-F]{3,8}|-(?::[^\[\]-]*){0,3}|[A-Za-z_][A-Za-z0-9_]*)\]`)

func stripTviewTags(s string) string {
	return tviewTagRe.ReplaceAllString(s, "")
}

func (a *App) appendActivity(line string) {
	stamp := formatTimestamp(time.Now())
	entry := fmt.Sprintf("["+a.palette.HexFaint+"]%s[-] %s\n", stamp, line)
	a.activityLog.WriteString(entry)
	if a.activityCapture != nil {
		plain := tview.NewTextView().SetDynamicColors(true).SetText(line).GetText(true)
		a.activityCapture.WriteString(strings.TrimRight(plain, "\n") + "\n")
	}
	// Only touch the shared TextView when the activity stream actually
	// owns it. While the canvas (or articles) is showing, writing here
	// would splice log lines into the rendered file.
	if a.activePanel == "activity" || a.activePanel == "" {
		fmt.Fprint(a.activity, entry)
		a.activity.ScrollToEnd()
	}
}

// activityLogText returns the durable activity stream for persistence.
// It never reads the shared TextView, which may be showing a canvas
// file while the user is looking at code.
func (a *App) activityLogText() string {
	if a.activityLog.Len() > 0 {
		return a.activityLog.String()
	}
	return ""
}

// truncateForActivity shortens a user-typed prompt so that activity
// log entries (which appear in a narrow right column on most
// terminals) stay on a single line. Long prompts are clipped with
// an ellipsis at 60 runes; short prompts are returned verbatim.
func truncateForActivity(s string) string {
	const max = 60
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max-1]) + "…"
}

// appendUserMessage renders the user's prompt as a filled ergo-a.palette.Purple
// rectangular bubble in the conversation panel, using the same padding
// standard as the rest of the TUI. A timestamp line is rendered above
// the bubble so both user and assistant messages carry a consistent
// attribution header.
func (a *App) appendUserMessage(prompt string) {
	if a.transcript == nil {
		return
	}
	a.clearStartupSplash()
	// Timestamp above the user attribution, matching the assistant label style.
	fmt.Fprintf(a.transcript, "[%s]%s[-]\n", a.palette.HexDim, formatTimestamp(time.Now()))
	fmt.Fprint(a.transcript, a.renderUserTurn(prompt))
	a.transcript.ScrollToEnd()
}

// appendSteeredMessage renders a mid-turn user steer immediately.
// Distinct from a fresh-turn bubble so the user can see exactly what
// was injected into the in-flight conversation. Called at queue time
// (not when the runner later drains the channel) so long tjcoder/ergo
// reasoning does not hide the message.
func (a *App) appendSteeredMessage(prompt string) {
	if a.transcript == nil || strings.TrimSpace(prompt) == "" {
		return
	}
	a.clearStartupSplash()
	fmt.Fprintf(a.transcript, "[%s]%s[-]\n", a.palette.HexDim, formatTimestamp(time.Now()))
	fmt.Fprintf(a.transcript, "[%s::b]you steered[-:-:-] %s\n", a.palette.HexLavender, tview.Escape(prompt))
	a.transcript.ScrollToEnd()
}

func (a *App) clearStartupSplash() {
	if !a.startupSplashVisible || a.transcript == nil {
		return
	}
	a.transcript.Clear()
	a.startupSplashVisible = false
}

func (a *App) setTranscriptSplash() {
	if a.transcript == nil {
		return
	}
	a.transcript.SetText(a.renderStartupSplash())
	a.startupSplashVisible = true
}

// setReasoningSplash puts the Cognition/ABOUT pane back into its empty
// idle state, renaming the panel title to ABOUT and rendering the intro
// copy in the body.

// rightColumnHeights returns the (cognition, body) row allocations for
// the right column given the panel sizes available in the parent Flex.
// The model is intentionally simple: the active body (activity, tasks,
// articles, code) gets a generous floor so it never collapses to a
// useless sliver, while cognition gets enough room to stream a few
// paragraphs but never enough to crowd out the body.
//
// Heuristics (rows = terminal rows the right column will have):
//   - bodyMin       = max(6, rows * 0.30)        // at least 6, or 30%
//   - bodyMax       = max(bodyMin, rows * 0.75)  // never more than 75%
//   - cogMin        = max(3, rows * 0.15)        // at least 3, or 15%
//   - cogMax        = max(cogMin, rows - bodyMin)
//   - finalBody     = clamp(bodyTarget, bodyMin, bodyMax)
//   - finalCog      = clamp(cogTarget,  cogMin,  cogMax)
//
// When the user is focused on a non-activity body (tasks, articles,
// code) cognition is also capped harder (40% of rows) since the body
// is the primary surface the user is reading.
func (a *App) rightColumnHeights(rows int) (cog, body int) {
	if rows <= 0 {
		rows = 24 // sensible default before the first Draw gives us a real size
	}
	// Target heights before clamping. Cognition starts at 8 rows
	// (enough for a couple of paragraphs of streaming model output)
	// and grows with rows; body starts at 10 and grows faster.
	cogTarget := 8
	bodyTarget := 10
	if rows >= 30 {
		cogTarget = 10
		bodyTarget = rows - cogTarget
	} else if rows >= 20 {
		cogTarget = 7
		bodyTarget = rows - cogTarget
	}
	// Compute the floors / caps.
	bodyMin := 6
	if rows*30/100 > bodyMin {
		bodyMin = rows * 30 / 100
	}
	bodyMax := bodyMin
	if rows*75/100 > bodyMax {
		bodyMax = rows * 75 / 100
	}
	cogMin := 3
	if rows*15/100 > cogMin {
		cogMin = rows * 15 / 100
	}
	// Hard cap on cognition. When the user is looking at a panel
	// other than activity (tasks, articles, code, memories), shrink
	// the cognition ceiling further so the focused body has more
	// room.
	cogCeiling := rows - bodyMin
	if a.activePanel != "" && a.activePanel != "activity" {
		if rows*40/100 < cogCeiling {
			cogCeiling = rows * 40 / 100
		}
	}
	if cogCeiling < cogMin {
		cogCeiling = cogMin
	}
	// Apply clamps.
	body = bodyTarget
	if body < bodyMin {
		body = bodyMin
	}
	if body > bodyMax {
		body = bodyMax
	}
	// Make sure we never exceed the available rows. If the body
	// alone would overflow, trim it down so cognition keeps its
	// minimum.
	if body+cogMin > rows {
		body = rows - cogMin
		if body < bodyMin {
			body = bodyMin
		}
	}
	cog = rows - body
	if cog < cogMin {
		cog = cogMin
	}
	if cog > cogCeiling {
		cog = cogCeiling
	}
	// Final safety: ensure we never return negative heights. If
	// rows is absurdly small (e.g. 2) split the leftover evenly.
	if body < 1 {
		body = 1
	}
	if cog < 1 {
		cog = 1
	}
	if body+cog > rows {
		overflow := body + cog - rows
		if body-overflow >= 1 {
			body -= overflow
		} else if cog-overflow >= 1 {
			cog -= overflow
		}
	}
	return cog, body
}

// buildRightColumn assembles the right-hand Flex (Cognition stacked
// above the active body) using adaptive heights from
// rightColumnHeights. The function is cheap and idempotent so it can
// be called whenever the active panel changes, cognition state
// changes, or the parent Flex resizes.
//
// The active body is whichever panel the user has selected via
// /tasks, /articles, /code, or the default activity stream. The
// activity panel is the only "log"-style surface; the others
// buildRightColumn constructs the right-hand column with adaptive, content-aware
// height allocation. The reasoning (cognition) and body (activity/tasks/code) panes
// use proportional heights that adapt to content, preventing background bleed-through.
// (tasks, articles, code) are navigable / interactive views and
// are managed by their own primitives.
func (a *App) buildRightColumn() *tview.Flex {
	// Determine the proportion of space for cognition vs body based on active panel
	// and content. Using flex proportions (1:2 or 2:3) instead of fixed heights
	// allows content to adapt without leaving empty space.
	cogProp := 1  // Cognition gets 1 part
	bodyProp := 2 // Activity gets 2 parts (1:2)

	// A non-activity pane (tasks, reminders, memories, test, articles)
	// is what the user asked to look at, so it takes the larger share
	// and cognition contracts to a third of the column. Canvas takes
	// the whole column (below).
	if a.activePanel != "" && a.activePanel != "activity" {
		cogProp, bodyProp = rightColumnSidePaneRatio()
	}

	// Pick the body primitive that matches the active panel.
	// Defaults to the activity TextView so the right column still
	// works even if a panel name is unknown.
	var bodyPrim tview.Primitive = a.activityPanel
	switch a.activePanel {
	case "tasks":
		bodyPrim = a.tasksPanel
	case "memories":
		bodyPrim = a.memoriesPanel
	case "reminders":
		bodyPrim = a.remindersPanel
	case "test":
		bodyPrim = a.testPanel
	case "articles", "code", "canvas", "reference":
		// Articles reuse the activity TextView placeholder; canvas
		// (and its /code, /reference aliases) renders file content
		// into that same TextView, so the body stays this primitive.
		bodyPrim = a.activityPanel
	}
	right := tview.NewFlex().SetDirection(tview.FlexRow)
	switch a.activePanel {
	case "canvas", "code", "reference":
		// The canvas takes the full right-column height; the
		// cognition pane returns when another panel is shown
		// (showPanel -> rebuildLayout rebuilds this column).
		right.AddItem(bodyPrim, 0, 1, false)
	default:
		right.AddItem(a.reasoningPanel, 0, cogProp, false).
			AddItem(bodyPrim, 0, bodyProp, false)
	}
	right.SetBackgroundColor(a.palette.BgReasoning)
	a.right = right
	return right
}

// rebuildLayout reconstructs the page tree, hiding or showing the
// right column based on a.fullscreen. We rebuild the layout from
// scratch so fullscreen is fully reversible and idempotent.
func (a *App) rebuildLayout() {
	if a.tv == nil || a.pages == nil {
		return
	}
	var mainFlex *tview.Flex
	if a.fullscreen {
		// Fullscreen: hide the right column, the gutter, AND the
		// "Conversation" title row so the transcript is the only
		// thing on screen. The bare a.transcript TextView is used
		// (rather than a.transcriptPanel) so the user can copy a
		// contiguous block of text without also pulling in the
		// "Conversation" label or any title-row padding. The same
		// marginX insets are kept so the left edge still lines up
		// with the input surface below.
		transcriptOnly := tview.NewFlex().
			AddItem(spacerBox(a.palette.BgRoot), marginX-1, 0, false).
			AddItem(a.transcript, 0, 1, false).
			AddItem(spacerBox(a.palette.BgRoot), marginX, 0, false)
		transcriptOnly.SetBackgroundColor(a.palette.BgRoot)
		mainFlex = tview.NewFlex().
			AddItem(transcriptOnly, 0, 1, false)
		// a.right is now stale; clear it so buildRightColumn
		// recomputes from scratch the next time it is called.
		a.right = nil
	} else if a.aboutMode {
		// About mode: splash (and optional ASCII art) on the left,
		// intro on the right at exactly the normal right-column
		// width, no "Conversation" title bar.
		mainFlex = a.newMainSplit(a.buildAboutLeft(), a.aboutBody)
	} else {
		// Delegate to buildRightColumn so the active body primitive
		// tracks a.activePanel (tasks, articles, code, activity)
		// rather than being hardcoded to the activity stream.
		// Without this, showPanel("tasks") would build a tasksList
		// that is never attached to the page tree, and focusing it
		// would crash the TUI.
		right := a.buildRightColumn()
		leftPrim := tview.Primitive(a.transcriptPanel)
		if a.leftPane != nil {
			leftPrim = a.leftPane
		}
		mainFlex = a.newMainSplit(leftPrim, right)
	}
	mainFlex.SetBackgroundColor(a.palette.BgRoot)

	headerRow := tview.NewFlex().
		AddItem(a.header, 0, 1, false).
		AddItem(a.headerRight, 0, 1, false)
	headerRow.SetBackgroundColor(a.palette.BgRoot)

	footerRow := tview.NewFlex().
		AddItem(a.statusBar, 0, 1, false).
		AddItem(a.footer, 0, 1, false)
	footerRow.SetBackgroundColor(a.palette.BgRoot)

	layout := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(headerRow, 3, 0, false).
		AddItem(spacerBox(a.palette.BgRoot), panelGutter, 0, false).
		AddItem(mainFlex, 0, 1, false).
		AddItem(spacerBox(a.palette.BgRoot), panelGutter, 0, false).
		AddItem(a.newInputDock(), a.inputDockHeight(), 0, true).
		AddItem(footerRow, 3, 0, false)
	layout.SetBackgroundColor(a.palette.BgRoot)

	// Remove the old "main" page if it exists, then add the new layout.
	// This ensures the page stack stays clean and focus updates work properly.
	a.pages.RemovePage("main")
	a.pages.AddPage("main", layout, true, true)
	a.rootFlex = layout
	// AddPage just pushed focus to the input (the layout's focus
	// item). A visible question card must keep it; showModal sets its
	// own focus right after this.
	if a.liveCardView() != nil {
		a.restoreDefaultFocus()
	}
}

func (a *App) setReasoningSplash() {
	if a.reasoning == nil {
		return
	}
	a.cognitionActive = false
	if a.reasoningTitle != nil {
		a.reasoningTitle.SetText(fmt.Sprintf(" [%s]%s[-]", a.palette.HexPurple, "ABOUT"))
	}
	a.reasoning.Clear()
	fmt.Fprint(a.reasoning, a.renderAboutSplash())
	a.reasoningSplashVisible = true
}

// clearReasoningSplash removes the ABOUT splash from the Cognition pane
// (without re-rendering it) and flips the panel title back to COGNITION
// so the inner monologue can take over.
func (a *App) clearReasoningSplash() {
	if !a.reasoningSplashVisible || a.reasoning == nil {
		// Even if the splash was already cleared, make sure the title is
		// correct in case we re-enter cognition mid-session.
		if !a.reasoningSplashVisible && a.cognitionActive && a.reasoningTitle != nil {
			a.reasoningTitle.SetText(fmt.Sprintf(" [%s]%s[-]", a.palette.HexPurple, "COGNITION"))
		}
		return
	}
	a.reasoning.Clear()
	a.reasoningSplashVisible = false
	if a.reasoningTitle != nil {
		a.reasoningTitle.SetText(fmt.Sprintf(" [%s]%s[-]", a.palette.HexPurple, "COGNITION"))
	}
}

func (a *App) renderStartupSplash() string {
	ascii := strings.TrimRight(a.loadAsciiArt(), "\n")

	var b strings.Builder
	if ascii != "" {
		b.WriteString(fmt.Sprintf("[%s]", a.palette.HexPurple))
		b.WriteString(ascii)
		b.WriteString("[-]")
		b.WriteString("\n\n")
	}
	b.WriteString(fmt.Sprintf("[%s]Made with love in Salt Lake City by TJ Coder AI Labs.  %s[-]",
		a.palette.HexFaint, "@tjcoder/cli"))
	return b.String()
}

// renderAboutIntro is the body copy shown on the right half of the
// About screen. It re-uses the same voice as renderAboutSplash but
// keeps things short so the ASCII art on the left has room to
// breathe.
func (a *App) renderAboutIntro() string {
	product := a.productName
	if product == "" {
		product = "Coder CLI"
	}
	handle := "@tjcoder/cli"
	var b strings.Builder
	fmt.Fprintf(&b, "[%s::b]%s[-:-:-]\n", a.palette.HexLavender, handle)
	fmt.Fprintf(&b, "[%s]%s[-]\n\n", a.palette.HexFaint, product)
	fmt.Fprintf(&b, "[%s]A terminal-first coding TUI for the TJ Coder gateway[-]\n", a.palette.HexDim)
	fmt.Fprintf(&b, "[%s](tjcoder/ergo-flash, ergo-pro, ergo-genius) and local models.[-]\n", a.palette.HexDim)
	fmt.Fprintf(&b, "[%s]Thinking streams in the Cognition pane. Send a message mid-turn[-]\n", a.palette.HexDim)
	fmt.Fprintf(&b, "[%s]to steer the running agent. Type /help for every command.[-]\n\n", a.palette.HexDim)
	fmt.Fprintf(&b, "[%s]Made with love in Salt Lake City by TJ Coder AI Labs.[-]\n\n", a.palette.HexFaint)
	if a.appVersion != "" {
		fmt.Fprintf(&b, "[%s]version  %s[-]\n", a.palette.HexPurple, a.appVersion)
	} else {
		fmt.Fprintf(&b, "[%s]version  dev[-]\n", a.palette.HexPurple)
	}
	fmt.Fprintf(&b, "[%s]%s[-]", a.palette.HexFaint, "Type to start chatting. /about toggles this view.")
	return b.String()
}

// setAboutMode flips aboutMode on/off and rebuilds the layout so the
// transcript title is hidden and the right column is swapped for the
// About split (ASCII on the left, intro on the right). When
// re-entering the chat surface, the previous transcript state is
// restored via setTranscriptSplash / clearReasoningSplash.
func (a *App) setAboutMode(on bool) {
	if a.aboutMode == on {
		return
	}
	a.aboutMode = on
	if on {
		// Seed the transcript body with the startup splash so the
		// left half reads as the ASCII art context rather than
		// whatever chat history the user was looking at.
		a.transcript.SetText(a.renderStartupSplash())
		a.startupSplashVisible = true
		a.appendActivity("Opened /about screen")
	} else {
		a.appendActivity("Closed /about screen")
	}
	a.rebuildLayout()
}

// renderAboutSplash is shown in the Cognition/ABOUT pane while the
// model is idle. It reintroduces the product and surfaces the running
// version. (Kept for compatibility with the splash path.)
func (a *App) renderAboutSplash() string {
	product := a.productName
	if product == "" {
		product = "Coder CLI"
	}
	handle := "@tjcoder/cli"
	var b strings.Builder
	fmt.Fprintf(&b, "[%s::b]Welcome to %s[-:-:-]\n", a.palette.HexLavender, handle)
	fmt.Fprintf(&b, "[%s]%s[-]\n\n", a.palette.HexFaint, product)
	fmt.Fprintf(&b, "[%s]A terminal-first coding TUI that talks to local and remote models,[-]\n", a.palette.HexDim)
	fmt.Fprintf(&b, "[%s]streams its thinking in a side panel, and routes tool calls through a[-]\n", a.palette.HexDim)
	fmt.Fprintf(&b, "[%s]curated terminal/code toolkit.[-]\n\n", a.palette.HexDim)
	if a.appVersion != "" {
		fmt.Fprintf(&b, "[%s]version  %s[-]", a.palette.HexPurple, a.appVersion)
	} else {
		fmt.Fprintf(&b, "[%s]version  dev[-]", a.palette.HexPurple)
	}
	return b.String()
}

func (a *App) loadAsciiArt() string {
	paths := []string{
		filepath.Join(a.workspaceRoot, "ergo-ascii.txt"),
		"ergo-ascii.txt",
	}
	for _, path := range paths {
		if path == "" {
			continue
		}
		if data, err := os.ReadFile(path); err == nil {
			return string(data)
		}
	}
	return ""
}

func (a *App) resetEnabledTools(names []string) {
	a.enabledMu.Lock()
	defer a.enabledMu.Unlock()
	a.enabledTools = map[string]bool{}
	for _, name := range names {
		a.enabledTools[name] = true
	}
}

// enabledToolList returns the agent's enabled tools followed by every
// registered MCP tool (mcp_*, sorted). MCP tools default to enabled;
// one the user toggled off (enabledTools[name] == false) is omitted.
func (a *App) enabledToolList() []string {
	a.enabledMu.RLock()
	defer a.enabledMu.RUnlock()
	names := make([]string, 0, len(a.enabledTools))
	for _, name := range a.currentAgent.ToolNames {
		if a.enabledTools[name] && !a.disabledTools[name] {
			names = append(names, name)
		}
	}
	for _, name := range a.mcpToolNames() {
		if on, set := a.enabledTools[name]; (set && !on) || a.disabledTools[name] {
			continue
		}
		names = append(names, name)
	}
	return names
}

// toolRow is one /tools checkbox.
type toolRow struct {
	name           string
	on, tunnelOnly bool
}

// toolRows lists every tool that can be switched off: the agent's own and
// the mcp_* ones, then the rest of the registry, which only an MCP tunnel
// offers.
func (a *App) toolRows() []toolRow {
	own := append(append([]string(nil), a.currentAgent.ToolNames...), a.mcpToolNames()...)
	var registered []string
	if a.registry != nil {
		registered = a.registry.Names()
	}
	a.enabledMu.RLock()
	defer a.enabledMu.RUnlock()
	rows := make([]toolRow, 0, len(own)+len(registered))
	for _, name := range own {
		on, set := a.enabledTools[name]
		if strings.HasPrefix(name, "mcp_") && !set {
			on = true
		}
		rows = append(rows, toolRow{name: name, on: on && !a.disabledTools[name]})
	}
	for _, name := range registered {
		if !slices.Contains(own, name) {
			rows = append(rows, toolRow{name: name, on: !a.disabledTools[name], tunnelOnly: true})
		}
	}
	return rows
}

// setToolOn records a /tools choice. Off sticks across agents, restarts and
// MCP tunnels until the user checks the tool again.
func (a *App) setToolOn(name string, on bool) {
	own := slices.Contains(a.currentAgent.ToolNames, name) || strings.HasPrefix(name, "mcp_")
	a.enabledMu.Lock()
	defer a.enabledMu.Unlock()
	if a.disabledTools == nil {
		a.disabledTools = map[string]bool{}
	}
	if on {
		delete(a.disabledTools, name)
	} else {
		a.disabledTools[name] = true
	}
	if own {
		if a.enabledTools == nil {
			a.enabledTools = map[string]bool{}
		}
		a.enabledTools[name] = on
	}
}

// disabledToolList is the switched-off set, sorted and never nil.
func (a *App) disabledToolList() []string {
	a.enabledMu.RLock()
	defer a.enabledMu.RUnlock()
	names := make([]string, 0, len(a.disabledTools))
	for name := range a.disabledTools {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// restoreDisabledTools reloads the switched-off set. A session saved before
// it was recorded counts the agent's unchecked tools as switched off.
func (a *App) restoreDisabledTools(state session.State) {
	off := map[string]bool{}
	for _, name := range state.DisabledTools {
		off[name] = true
	}
	if state.DisabledTools == nil && len(state.EnabledTools) > 0 && state.CurrentAgent == a.currentAgent.Name {
		for _, name := range a.currentAgent.ToolNames {
			if name != "announce" && !slices.Contains(state.EnabledTools, name) {
				off[name] = true
			}
		}
	}
	a.enabledMu.Lock()
	defer a.enabledMu.Unlock()
	a.disabledTools = off
}

// mcpToolNames lists registered mcp_* tools in sorted order.
func (a *App) mcpToolNames() []string {
	if a.registry == nil {
		return nil
	}
	var out []string
	for _, name := range a.registry.Names() {
		if strings.HasPrefix(name, "mcp_") {
			out = append(out, name)
		}
	}
	return out
}

// enableMCPTools marks every registered MCP tool not yet seen as on.
func (a *App) enableMCPTools() {
	a.enabledMu.Lock()
	defer a.enabledMu.Unlock()
	if a.enabledTools == nil {
		a.enabledTools = map[string]bool{}
	}
	for _, name := range a.mcpToolNames() {
		if _, set := a.enabledTools[name]; !set {
			a.enabledTools[name] = true
		}
	}
}

// switchProvider swaps the live provider to cfg, rebuilds the runner's
// provider reference, clears the stale model list, and kicks off an async
// reload so the /model picker repopulates immediately after the switch.
// It must be called on the UI goroutine (inside QueueUpdateDraw or an
// event handler).
func (a *App) switchProvider(cfg providers.Config) {
	p, err := client.NewProviderFromConfig(cfg, client.DefaultRequestTimeout)
	if err != nil {
		a.appendActivity(fmt.Sprintf(a.palette.Theme.Err("Provider build failed")+": %v", err))
		return
	}
	a.mu.Lock()
	a.ctxWinMu.Lock()
	a.provider = p
	a.contextWindows = nil // windows are per provider
	a.ctxWinGen++
	a.ctxWinMu.Unlock()
	a.mu.Unlock()
	a.runner.Provider = p
	// Clear stale model list so openModelModal triggers a fresh fetch.
	a.models = nil
	a.ergoModels = nil
	// Re-resolve the current model for the new provider.
	a.currentModel = a.sanitizeModel(a.currentModel)
	a.refreshHeader()
	a.refreshFooter()
	a.refreshContextForModel(a.currentModel)
	a.appendActivity(fmt.Sprintf("Switched to provider %s (%s)", cfg.Name, cfg.BaseURL))
	a.loadModelsAsync()
	if e, ok := p.(*client.Ergo); ok && !e.Authenticated() {
		a.appendActivity("Not signed in to TJ Coder — opening sign-in")
		a.handleLoginCommand()
	}
}

// listModels dispatches to the provider's model enumeration. For the ergo
// gateway we prefer ListAllModels (the full internal catalogue: ergo tiers +
// ollama/* + xai/* + google/*) and fall back to ListModels on any error.
func (a *App) listModels(ctx context.Context) ([]client.ModelInfo, error) {
	if e, ok := a.provider.(*client.Ergo); ok {
		if models, err := e.ListAllModels(ctx); err == nil {
			return models, nil
		}
	}
	return a.provider.ListModels(ctx)
}

func (a *App) loadModels() {
	ctx, cancel := context.WithTimeout(context.Background(), modelLoadTimeout)
	defer cancel()
	models, err := a.listModels(ctx)
	if err != nil {
		a.appendActivity(fmt.Sprintf("["+a.palette.HexAlert+"::b]✗ model load failed[-:-:-]: %v", err))
		return
	}
	a.models = models
	a.afterModelsLoaded()
	if a.currentModel == "" && len(models) > 0 {
		a.currentModel = models[0].Name
	}
	a.refreshHeader()
}

// afterModelsLoaded syncs provider-specific model state from a fresh list.
func (a *App) afterModelsLoaded() {
	if a.isErgoProvider() {
		names := make([]string, 0, len(a.models))
		for _, m := range a.models {
			names = append(names, m.Name)
		}
		if note := a.applyErgoModels(names); note != "" {
			a.appendActivity(fmt.Sprintf("[%s]%s[-]", a.palette.HexLavender, note))
		}
		return
	}
	if _, ok := a.provider.(*client.OpenAICompatible); !ok || a.modelChosen {
		return
	}
	model, changed := modelFromProviderModels(a.currentModel, a.models)
	if changed {
		old := a.currentModel
		a.currentModel = model
		a.appendActivity(fmt.Sprintf("[%s]model %q is not available from this provider — using %s[-]", a.palette.HexLavender, old, model))
	}
}

func (a *App) loadModelsAsync() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), modelLoadTimeout)
		defer cancel()
		models, err := a.listModels(ctx)
		a.postUI(func() {
			if err != nil {
				a.appendActivity(fmt.Sprintf("["+a.palette.HexViolet+"]model load deferred[-]: %v", err))
				return
			}
			a.models = models
			a.afterModelsLoaded()
			if a.currentModel == "" && len(models) > 0 {
				a.currentModel = models[0].Name
			}
			a.refreshHeader()
			a.refreshFooter()
		})
	}()
}

func (a *App) openAgentModal() {
	list := tview.NewList().ShowSecondaryText(true)
	a.styleModalList(list)
	for _, cfg := range a.agents {
		agentCfg := cfg
		list.AddItem(agentCfg.Name, agentCfg.Title, 0, func() {
			a.currentAgent = agentCfg
			a.resetEnabledTools(agentCfg.ToolNames)
			// If no explicit model was chosen by the user, adopt the
			// agent's DefaultModel so switching agents also switches
			// to the right model family.
			if agentCfg.DefaultModel != "" && !a.isErgoProvider() && (a.currentModel == "" || a.currentModel == a.previousAgentDefaultModel) {
				// (Skipped for ergo: agent defaults are Ollama tags and
				// the gateway serves ergo/* and provider-prefixed ids.)
				if m := a.sanitizeModel(agentCfg.DefaultModel); m != "" {
					a.currentModel = m
				}
			}
			a.previousAgentDefaultModel = agentCfg.DefaultModel
			a.refreshFooter()
			a.appendActivity("Selected agent: " + agentCfg.Name)
			a.appendActivity("Enabled tools: " + strings.Join(a.enabledToolList(), ", "))
			a.saveSession()
			a.closeModal()
			// Agent switch may have implicitly switched the model
			// (to the agent's default). Recompute the token bar so
			// the user sees the new model's context window at once.
			a.refreshContextForModel(a.currentModel)
		})
	}
	list.SetDoneFunc(func() {
		a.closeModal()
	})
	a.showModal("Select Agent", list)
}

func (a *App) openModelModal() {
	list := tview.NewList().ShowSecondaryText(true)
	a.styleModalList(list)

	if len(a.models) == 0 {
		// Show a spinner item and kick off an async fetch so the UI stays
		// responsive. The async loader calls QueueUpdateDraw which will
		// re-render, but since the modal is already open we need to rebuild
		// it once models arrive. We do this by re-opening the modal from
		// within the async completion path.
		list.AddItem("⠋ loading models…", "fetching from "+a.provider.BaseURL(), 0, nil)
		list.SetDoneFunc(func() { a.closeModal() })
		a.showModal("Select Model", list)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), modelLoadTimeout)
			defer cancel()
			models, err := a.listModels(ctx)
			a.postUI(func() {
				if err != nil {
					a.appendActivity(fmt.Sprintf("["+a.palette.HexAlert+"::b]✗ model load failed[-:-:-]: %v", err))
					a.closeModal()
					return
				}
				a.models = models
				a.afterModelsLoaded()
				if a.currentModel == "" && len(models) > 0 {
					a.currentModel = models[0].Name
				}
				a.refreshHeader()
				a.refreshFooter()
				// Re-open modal now that models are loaded.
				a.openModelModal()
			})
		}()
		return
	}

	addModel := func(item client.ModelInfo) {
		label := item.Name
		if item.ParameterSize != "" {
			label = fmt.Sprintf("%s (%s)", item.Name, item.ParameterSize)
		}
		secondary := item.Family
		if a.isErgoProvider() {
			if item.Name == a.currentModel {
				label = "● " + label
			}
			if d := client.ErgoAgentDesc(item.Name); d != "" {
				secondary = d
			}
		}
		list.AddItem(label, secondary, 0, func() {
			a.selectModel(item.Name)
			a.refreshFooter()
			a.appendActivity("Selected model: " + item.Name)
			// Remembered per provider so it persists across program
			// sessions and workspaces (and is honored by headless runs).
			a.saveSession()
			a.closeModal()
			// Different model → different context window. Recompute
			// the token indicator immediately so the user sees the
			// bar move to the new model's total, not the old one.
			a.refreshContextForModel(item.Name)
		})
	}
	if a.isErgoProvider() {
		// Unified catalogue grouped by provider prefix, ergo tiers first.
		// Group headers are inert rows.
		for _, g := range groupErgoModels(a.models) {
			for _, m := range g.Models {
				addModel(m)
			}
		}
	} else {
		for _, m := range a.models {
			addModel(m)
		}
	}
	list.SetDoneFunc(func() {
		a.closeModal()
	})
	a.showModal("Select Model", list)
}

func (a *App) openToolModal() {
	list := tview.NewList().ShowSecondaryText(false)
	a.styleModalList(list)
	var rebuild func()
	rebuild = func() {
		list.Clear()
		for _, row := range a.toolRows() {
			label := "[ ] "
			if row.on {
				label = "[x] "
			}
			label += row.name
			if row.tunnelOnly {
				label += "  (MCP tunnel only)"
			}
			list.AddItem(label, "", 0, func() {
				a.setToolOn(row.name, !row.on)
				rebuild()
				a.appendActivity("Enabled tools: " + strings.Join(a.enabledToolList(), ", "))
				a.saveSession()
			})
		}
	}
	rebuild()
	list.SetDoneFunc(func() {
		a.closeModal()
	})
	a.showModal("Toggle Tools (Enter toggles, Esc closes)", list)
}

// showModal renders a modal-style primitive (editor, form, or selector
// list) in place of the Conversation column, keeping the right column
// visible alongside. This replaces the old floating-window presentation
// so the UI adapts consistently for every applicable command. The modal
// borrows the borderless design language of the prompt bar
// (newInputSurface): a subtly elevated bgInput surface fronted by a
// single left accent beam instead of a box border, with an uppercase
// purple title label matching the panels. Use closeModal to dismiss and
// restore the transcript.
func (a *App) showModal(title string, primitive tview.Primitive) {
	bg := a.palette.BgInput

	label := tview.NewTextView().SetDynamicColors(true)
	label.SetBackgroundColor(bg)
	// No leading space: the label's own left padding (2) already lines the
	// heading up with the list and form content below it.
	label.SetBorderPadding(1, 0, 2, 2)

	inner := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(label, 2, 0, false).
		AddItem(primitive, 0, 1, true)
	inner.SetBackgroundColor(bg)

	// Signature left accent beam (mirrors newInputSurface): a single
	// vertical rule that lights up in purple while the modal owns focus
	// and dims when it does not, standing in for a box border.
	beam := tview.NewBox()
	beam.SetBackgroundColor(bg)
	beam.SetDrawFunc(func(screen tcell.Screen, x, y, width, height int) (int, int, int, int) {
		style := tcell.StyleDefault.Foreground(a.palette.Purple).Background(bg)
		if !primitive.HasFocus() {
			style = tcell.StyleDefault.Foreground(a.palette.Muted).Background(bg)
		}
		for row := 0; row < height; row++ {
			screen.SetContent(x, y+row, '│', nil, style)
		}
		return x, y, width, height
	})

	panel := tview.NewFlex().
		AddItem(beam, 1, 0, false).
		AddItem(spacerBox(bg), marginX-1, 0, false).
		AddItem(inner, 0, 1, true).
		AddItem(spacerBox(bg), marginX, 0, false)
	panel.SetBackgroundColor(bg)

	// About and fullscreen modes own the left column too; clear them so
	// the modal pane is what actually renders.
	a.aboutMode = false
	a.fullscreen = false
	a.leftPane = panel
	a.leftPaneByAgent = a.slashFromAgent
	a.leftPaneWaiting = func(waiting bool) {
		text := fmt.Sprintf("[%s]%s[-]", a.palette.HexPurple, strings.ToUpper(title))
		if waiting {
			text += fmt.Sprintf("  [%s::b]● waiting for your answer · Esc[-:-:-]", a.palette.HexLavender)
		}
		label.SetText(text)
	}
	a.leftPaneWaiting(a.livePrompt != nil)
	a.rebuildLayout()
	a.tv.SetFocus(primitive)
}

// closeModal dismisses an in-pane modal and restores the Conversation
// column, returning focus to the question card when one is mounted,
// otherwise to the input field.
func (a *App) closeModal() {
	a.leftPane, a.leftPaneByAgent, a.leftPaneWaiting = nil, false, nil
	a.rebuildLayout()
	a.restoreDefaultFocus()
}

func (a *App) styleModalList(list *tview.List) {
	list.SetBackgroundColor(a.palette.BgInput)
	list.SetBorderPadding(1, 1, 2, 2)
	list.SetMainTextColor(a.palette.TextMain)
	list.SetSecondaryTextColor(a.palette.TextDim)
	list.SetSelectedBackgroundColor(a.palette.BgSelect)
	list.SetSelectedTextColor(a.palette.Lavender)
}

// newModalForm returns a form styled for the in-pane modal surface
// whose Esc key cancels it. tview routes Esc from any form item
// (input field, closed dropdown, checkbox, button) to the form's
// cancel func, and without one Esc was silently ignored: the modal
// stayed open and kept focus, so typing went into the form instead of
// the chat input. onCancel should do whatever the form's Cancel button
// does; nil means a.closeModal (close and refocus the chat input).
// It runs on the event loop, so it must not call QueueUpdate(Draw);
// tview redraws after the key handler returns.
//
// Esc while a dropdown's option list is open only closes that list:
// tview reports that Esc to the form's cancel func too, so it is
// filtered out here instead of discarding the whole form.
func (a *App) newModalForm(onCancel func()) *tview.Form {
	form := tview.NewForm()
	a.styleModalForm(form)
	if onCancel == nil {
		onCancel = a.closeModal
	}
	dropDownOpen := false
	form.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			dropDownOpen = formHasOpenDropDown(form)
		}
		return event
	})
	form.SetCancelFunc(func() {
		if dropDownOpen {
			dropDownOpen = false
			return
		}
		onCancel()
	})
	return form
}

// formHasOpenDropDown reports whether any dropdown in form currently
// shows its option list.
func formHasOpenDropDown(form *tview.Form) bool {
	for i := 0; i < form.GetFormItemCount(); i++ {
		if dd, ok := form.GetFormItem(i).(*tview.DropDown); ok && dd.IsOpen() {
			return true
		}
	}
	return false
}

// styleModalForm applies the borderless modal surface palette to a form
// so input fields and buttons read as part of the same bgInput surface
// as the rest of the modal rather than tview's default black widgets.
func (a *App) styleModalForm(form *tview.Form) {
	form.SetBackgroundColor(a.palette.BgInput)
	// Left padding 2 matches the modal heading and list items (tview's
	// default is 1, which left form fields one column right of the title).
	form.SetBorderPadding(1, 1, 2, 1)
	form.SetFieldBackgroundColor(a.palette.BgSelect)
	form.SetFieldTextColor(a.palette.TextMain)
	form.SetLabelColor(a.palette.Lavender)
	form.SetButtonBackgroundColor(a.palette.BgSelect)
	form.SetButtonTextColor(a.palette.TextMain)
	form.SetButtonsAlign(tview.AlignRight)
}

func (a *App) ToolNames() []string {
	names := a.enabledToolList()
	sort.Strings(names)
	return names
}

func (a *App) scrollTranscript(delta int) {
	row, col := a.transcript.GetScrollOffset()
	row += delta
	if row < 0 {
		row = 0
	}
	a.transcript.ScrollTo(row, col)
}

func isReasoningRelated(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(lower, "think") ||
		strings.Contains(lower, "reasoning") ||
		strings.Contains(lower, "<think>") ||
		strings.Contains(lower, "model note")
}

var pathRefRe = regexp.MustCompile(`(?i)([a-z0-9_./~\-]+\.(?:md|markdown|txt|go|ts|tsx|js|jsx|py|json|ya?ml|toml|sh|sql|conf))`)
var codeSpanRe = regexp.MustCompile("`([^`]+)`")

func (a *App) addReferencesFromText(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	matches := pathRefRe.FindAllString(text, -1)
	for _, match := range matches {
		ref := strings.TrimSpace(strings.Trim(match, "[](){}<>\"'`.,;:!?"))
		if ref == "" {
			continue
		}
		if strings.Contains(ref, "://") {
			continue
		}
		ref = strings.TrimPrefix(ref, "./")
		if filepath.IsAbs(ref) {
			if rel, err := filepath.Rel(a.workspaceRoot, ref); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
				ref = rel
			}
		}
		ref = filepath.Clean(ref)
		if _, exists := a.refSet[ref]; exists {
			continue
		}
		a.refSet[ref] = struct{}{}
		a.refOrder = append(a.refOrder, ref)
	}
	a.refreshContextBar()
}

func (a *App) referenceSummary() string {
	if len(a.refOrder) == 0 {
		return "refs: -"
	}
	// Next to the context indicator we only have room for the file name
	// and extension. Full paths get clipped mid-name (src/config/agents/ergo.ace).
	base := func(ref string) string {
		name := filepath.Base(strings.TrimSpace(ref))
		if name == "." || name == "/" || name == "" {
			return ref
		}
		return name
	}
	mdRefs := make([]string, 0, len(a.refOrder))
	otherRefs := make([]string, 0, len(a.refOrder))
	for _, ref := range a.refOrder {
		name := base(ref)
		if strings.HasSuffix(strings.ToLower(name), ".md") || strings.HasSuffix(strings.ToLower(name), ".markdown") {
			mdRefs = append(mdRefs, name)
		} else {
			otherRefs = append(otherRefs, name)
		}
	}
	ordered := append(mdRefs, otherRefs...)
	maxShown := 5
	if len(ordered) <= maxShown {
		return "refs: " + strings.Join(ordered, ", ")
	}
	return fmt.Sprintf("refs: %s (+%d)", strings.Join(ordered[:maxShown], ", "), len(ordered)-maxShown)
}

func (a *App) handleMCPCommand(parts []string) {
	if len(parts) < 2 {
		a.appendActivity("Usage: /mcp [add|list|status|remove|tunnel] [args...]")
		return
	}

	action := strings.ToLower(parts[1])
	switch action {
	case "tunnel":
		a.handleMCPTunnel(parts[2:])
	case "add":
		args, global := cutGlobalFlag(parts[2:])
		if len(args) < 2 {
			a.appendActivity("Usage: /mcp add [--global] <name> <url|command> [args...]")
			return
		}
		name, target, rest := args[0], args[1], args[2:]
		sc := MCPServerConfig{Type: "stdio", Command: target, Args: append([]string(nil), rest...), Enabled: true}
		if strings.HasPrefix(strings.ToLower(target), "http://") || strings.HasPrefix(strings.ToLower(target), "https://") {
			sc = MCPServerConfig{Type: "sse", URL: target, Enabled: true}
			// HTTP servers take auth flags, not child argv: parse
			// --bearer <token> and --header <Key>: <Value> / Key=Value.
			rest, err := parseMCPAuthFlags(rest, &sc)
			if err != nil {
				a.appendActivity(fmt.Sprintf("[%s::b]✗ MCP add failed[-::B]: %v", a.palette.HexAlert, err))
				return
			}
			if len(rest) != 0 {
				a.appendActivity(fmt.Sprintf("[%s::b]✗ MCP add failed[-::B]: unrecognized HTTP argument %q (use --bearer <token> or --header Key=Value)", a.palette.HexAlert, rest[0]))
				return
			}
		}
		if global {
			if _, exists := a.globalMCP[name]; exists {
				a.appendActivity(fmt.Sprintf("[%s::b]✗ MCP add failed[-::B]: a global server named %q already exists; use /mcp remove --global %s first", a.palette.HexAlert, name, name))
				return
			}
			if _, local := a.config.MCPServers[name]; local {
				a.appendActivity(fmt.Sprintf("[%s::b]✗ MCP add failed[-::B]: this folder already has its own %q, which would hide the global one here; use /mcp remove %s first", a.palette.HexAlert, name, name))
				return
			}
		}
		// A folder entry takes over from a global one of the same name.
		replaced, overrides := a.globalMCP[name]
		overrides = overrides && a.mcpIsGlobal(name)
		if overrides {
			_ = a.disconnectMCPServer(name)
		}
		if err := a.connectMCPServer(name, sc); err != nil {
			if overrides && replaced.Enabled {
				_ = a.mcpClient.RemoveServer(name) // clear the failed attempt
				_ = a.connectMCPServer(name, replaced)
			}
			a.appendActivity(fmt.Sprintf("[%s::b]✗ MCP add failed[-::B]: %v", a.palette.HexAlert, err))
			return
		}
		// Persist so the integration survives restarts: for every folder in
		// the global file, or in this folder's config (shown by /config).
		var saveErr error
		scope := "in this folder"
		if global {
			scope = "in every folder"
			saveErr = a.updateGlobalMCP(func(m map[string]MCPServerConfig) { m[name] = sc })
		} else {
			if a.config.MCPServers == nil {
				a.config.MCPServers = make(map[string]MCPServerConfig)
			}
			a.config.MCPServers[name] = sc
			saveErr = a.saveConfig(a.config)
		}
		if saveErr != nil {
			a.appendActivity(fmt.Sprintf("[%s::b]✗ MCP %s added in-memory but config save failed[-::B]: %v",
				a.palette.HexAlert, name, saveErr))
			return
		}
		a.appendActivity(fmt.Sprintf("Successfully added MCP server [%s]%s[-] %s and registered tools", a.palette.HexLavender, name, scope))

	case "list", "status":
		if action == "status" {
			state := "not running"
			if a.mcpTunnel != nil {
				state = "connecting"
				if a.mcpTunnel.ready {
					state = "active (link is the credential; sudo is user-gated)"
				}
				if a.mcpTunnel.stopping {
					state = "stopping; revocation requested"
				}
			}
			a.appendActivity("MCP tunnel: " + state + ". /mcp tunnel [stop|save|show|hide|copy]")
		}
		statuses := a.mcpClient.Statuses()
		configured := a.mcpServers()
		for name, sc := range configured {
			if _, exists := statuses[name]; !exists {
				typ := sc.Type
				if typ == "" {
					typ = "sse"
				}
				statuses[name] = mcp.ServerStatus{Name: name, Type: typ, Target: sc.Target()}
			}
		}
		if len(statuses) == 0 {
			a.appendActivity("No MCP servers configured.")
			return
		}
		names := make([]string, 0, len(statuses))
		for name := range statuses {
			names = append(names, name)
		}
		sort.Strings(names)
		var b strings.Builder
		b.WriteString("MCP Servers (last observed status):\n")
		for _, name := range names {
			status := statuses[name]
			state := "disconnected"
			if status.Connected {
				state = "connected"
			}
			if sc, ok := configured[name]; ok && !sc.Enabled {
				state = "disconnected (disabled)"
			}
			label := name
			if a.mcpIsGlobal(name) {
				label += " (global)"
			}
			fmt.Fprintf(&b, "- %s | %s | %s | %s | %d tools\n", label, status.Type, status.Target, state, status.ToolCount)
			if status.LastError != "" {
				fmt.Fprintf(&b, "  Last error: %s\n", status.LastError)
			}
			if action == "list" {
				defs := a.mcpClient.GetToolsForServer(name)
				toolNames := make([]string, 0, len(defs))
				for toolName := range defs {
					toolNames = append(toolNames, toolName)
				}
				sort.Strings(toolNames)
				for _, toolName := range toolNames {
					description := strings.Join(strings.Fields(defs[toolName].Description), " ")
					if runes := []rune(description); len(runes) > 120 {
						description = string(runes[:117]) + "..."
					}
					fmt.Fprintf(&b, "  - %s", toolName)
					if description != "" {
						fmt.Fprintf(&b, ": %s", description)
					}
					b.WriteByte('\n')
				}
			}
		}
		a.appendActivity(tview.Escape(b.String()))

	case "remove", "rm":
		args, global := cutGlobalFlag(parts[2:])
		if len(args) < 1 {
			a.appendActivity("Usage: /mcp remove [--global] <name> (alias: rm)")
			return
		}
		name := args[0]
		if !global && a.mcpIsGlobal(name) {
			a.appendActivity(fmt.Sprintf("MCP server [%s]%s[-] is global, so every folder uses it. To remove it everywhere: /mcp remove --global %s", a.palette.HexLavender, name, name))
			return
		}
		if global {
			inEffect := a.mcpIsGlobal(name)
			found := false
			if err := a.updateGlobalMCP(func(m map[string]MCPServerConfig) {
				_, found = m[name]
				delete(m, name)
			}); err != nil {
				a.appendActivity(fmt.Sprintf("[%s::b]✗ MCP remove failed[-::B]: %v", a.palette.HexAlert, err))
				return
			}
			if !found && !inEffect {
				a.appendActivity(fmt.Sprintf("[%s::b]✗ MCP remove failed[-::B]: no global server named %q", a.palette.HexAlert, name))
				return
			}
			if inEffect {
				_ = a.disconnectMCPServer(name)
			}
			a.appendActivity(fmt.Sprintf("Removed global MCP server [%s]%s[-]", a.palette.HexLavender, name))
			return
		}
		_, configured := a.config.MCPServers[name]
		if err := a.disconnectMCPServer(name); err != nil && !configured {
			a.appendActivity(fmt.Sprintf("[%s::b]✗ MCP remove failed[-::B]: %v", a.palette.HexAlert, err))
			return
		}
		if configured {
			delete(a.config.MCPServers, name)
			if saveErr := a.saveConfig(a.config); saveErr != nil {
				a.appendActivity(fmt.Sprintf("[%s::b]✗ MCP %s removed in-memory but config save failed[-::B]: %v",
					a.palette.HexAlert, name, saveErr))
				return
			}
		}
		a.appendActivity(fmt.Sprintf("Removed MCP server [%s]%s[-]", a.palette.HexLavender, name))
		// With the folder's own entry gone, a global one is in effect again.
		if sc, ok := a.globalMCP[name]; ok && sc.Enabled {
			if err := a.connectMCPServer(name, sc); err != nil {
				a.appendActivity(fmt.Sprintf("[%s::b]✗ Global MCP %s failed[-::B]: %v", a.palette.HexAlert, name, err))
				return
			}
			a.appendActivity(fmt.Sprintf("Now using the global MCP server [%s]%s[-]", a.palette.HexLavender, name))
		}

	default:
		a.appendActivity("Unknown MCP action. Use add, list, status, remove, or tunnel.")
	}
}
