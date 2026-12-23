package main

import (
	"bufio"
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/tjcoder-labs/cli/internal/workspace"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rivo/tview"
	"github.com/tjcoder-labs/cli/internal/agent"
	"github.com/tjcoder-labs/cli/internal/auth"
	"github.com/tjcoder-labs/cli/internal/browser"
	"github.com/tjcoder-labs/cli/internal/client"
	ctxpkg "github.com/tjcoder-labs/cli/internal/context"
	"github.com/tjcoder-labs/cli/internal/convsync"
	"github.com/tjcoder-labs/cli/internal/nativehost"
	"github.com/tjcoder-labs/cli/internal/reminders"
	"github.com/tjcoder-labs/cli/internal/session"
	"github.com/tjcoder-labs/cli/internal/telemetry"
	"github.com/tjcoder-labs/cli/internal/theme"
	"github.com/tjcoder-labs/cli/internal/tooling"
	"github.com/tjcoder-labs/cli/internal/tools"
	"github.com/tjcoder-labs/cli/internal/tracking"
	"github.com/tjcoder-labs/cli/internal/tui"
)

const (
	defaultHost        = "http://localhost:11434"
	defaultGeminiModel = "gemini-2.5-flash"
)

// likeRe matches the "Like N" or "Like M-N posts" instruction at the
// start of a schedule prompt so cmdSchedule can re-emit it scaled to
// the remaining daily budget. Case-insensitive; tolerates optional
// "posts" and trailing punctuation.
var likeRe = regexp.MustCompile(`(?i)^\s*like\s+\d+(?:\s*[-–]\s*\d+)?\s*(?:posts?)?`)

// packageJSON is the package.json shipped with the binary, embedded at
// compile time. It backs the fallback values for version/productName/author
// when those have not been injected via -ldflags (e.g. plain `go run` or
// an ad-hoc `go build`).
//
//go:embed package.json
var packageJSON embed.FS

// packageMeta is a minimal view of package.json used to seed ldflag
// fallbacks.
type packageMeta struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Author  string `json:"author"`
}

func loadPackageMeta() packageMeta {
	data, err := packageJSON.ReadFile("package.json")
	if err != nil {
		return packageMeta{}
	}
	var m packageMeta
	_ = json.Unmarshal(data, &m) // best-effort: empty struct on failure
	return m
}

// These are injected at build time from package.json via -ldflags
// (see the Makefile). When unset, they fall back to the embedded copy of
// package.json so `go run` and ad-hoc builds still report a useful version.
var (
	version = func() string {
		if v := loadPackageMeta().Version; v != "" {
			return v
		}
		return "dev"
	}()

	// Plain string so the Makefile -X flag sticks. A function initializer
	// runs at init and overwrites the injected value.
	productName = "@tjcoder/cli"

	author = func() string {
		if a := loadPackageMeta().Author; a != "" {
			return a
		}
		return "TJ Coder AI Labs"
	}()
)

// startupTunnel is set when `coder mcp tunnel` hands off to the TUI.
var startupTunnel *mcpTUILaunch

func main() {
	// MCP stdout is a protocol; bypass telemetry, banners and provider startup.
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		launch, err := mcpCommand(os.Args[2:])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if launch == nil {
			return
		}
		// coder mcp tunnel on a terminal: start the interactive TUI in that
		// workspace and have it open the tunnel (signing in first if needed).
		startupTunnel = launch
		os.Args = []string{os.Args[0], "--workspace-root", launch.workspaceRoot}
	}
	// Native Messaging must run before flags, provider setup and telemetry: stdout
	// is a framed protocol, never a CLI banner. Validate even foreign origins.
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "chrome-extension://") {
		if err := nativehost.Serve(os.Args[1], os.Stdin, os.Stdout, ""); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "browser-host" {
		if err := browserHostCommand(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	// Hidden SSH_ASKPASS helper: relays an ssh prompt to the running TUI
	// over its private socket. Must run before flag parsing and
	// telemetry; it prints only the answer, for ssh.
	if len(os.Args) > 1 && os.Args[1] == workspace.AskpassSubcommand {
		os.Exit(workspace.AskpassMain(os.Args[2:], os.Stdout))
	}
	versionFlag := flag.Bool("version", false, "print version and exit")
	flag.BoolVar(versionFlag, "v", false, "print version and exit (shorthand)")
	host := flag.String("host", defaultHost, "Ollama base URL (used by ollama / ollama-cloud; ignored for ergo and gemini)")
	geminiKey := flag.String("gemini-api-key", os.Getenv("GEMINI_API_KEY"), "Gemini API key (or set GEMINI_API_KEY)")
	model := flag.String("model", "", "override the default model")
	timeout := flag.Duration("timeout", defaultTimeout(), "HTTP request timeout (e.g. 30s, 10m, 0 to disable)")
	workspaceRoot := flag.String("workspace-root", mustCWD(), "workspace root")
	providerName := flag.String("provider", "", "provider: ergo, tjcoder, ollama, ollama-cloud, gemini (ergo-gateway is accepted; default: ergo if signed in or in the TUI; headless falls back to ollama, then ollama-cloud)")

	// Headless (non-interactive) flags. Setting any of these — or providing a
	// positional "ask" subcommand — routes execution through cmdAsk instead of
	// the tview TUI, so the binary can be driven from scripts, CI, and shells
	// without a real terminal.
	prompt := flag.String("p", "", "one-shot prompt (headless; -p \"...\", or use `ask` subcommand, or pipe stdin)")
	flag.StringVar(prompt, "prompt", "", "one-shot prompt (alias for -p)")
	askAgent := flag.String("agent", "software-engineer", "agent name to use in headless ask mode")
	askNoTools := flag.Bool("no-tools", false, "headless ask mode: disable all tools (plain chat)")
	askAllTools := flag.Bool("all-tools", false, "headless ask mode: enable every tool in the registry (ignores agent default)")
	askShowReasoning := flag.Bool("show-reasoning", false, "headless ask mode: also print  thinking... response blocks to stderr")
	askQuiet := flag.Bool("quiet", false, "headless ask mode: suppress tool activity on stderr")
	askSystem := flag.String("system", "", "headless ask mode: extra text prepended to the system prompt")
	askSession := flag.Bool("session", true, "headless ask mode: load and save session history from/to the workspace session file")
	askSessionPath := flag.String("session-path", "", "headless ask mode: load/save history from this explicit session.json path instead (enables subsessions)")
	askToolMax := flag.Int("tool-max", 0, "headless ask mode: maximum number of tool calls (persisted in session)")
	askFormat := flag.String("format", "text", "headless ask mode: coerce model output — one of {text, json, xml}. For json/xml the response is extracted, validated, and pretty-printed; tool activity remains enabled unless --no-tools is also set.")
	flag.StringVar(askFormat, "output-format", "", "alias for --format (overrides --format when set)")
	askAllowSudo := flag.Bool("allow-sudo", false, "headless ask mode: let run_command use sudo non-interactively (sudo -n; never prompts for a password)")
	askUsage := flag.Bool("usage", false, "headless ask mode: write a token usage summary line to stderr (stdout stays clean). --format json always includes a usage object.")

	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: coder [flags] | coder ask [text] | coder browser-host register|unregister")
		fmt.Fprintln(flag.CommandLine.Output(), "Interactive coder automatically registers its executable and runs a private local browser relay; Chrome still needs the Coder Browser Bridge extension. CDP remains the default.")
		flag.PrintDefaults()
	}
	flag.Parse()

	var explicitAgent, explicitModel, explicitNoTools, explicitAllTools, explicitProvider bool
	flag.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "provider":
			explicitProvider = true
		case "agent":
			explicitAgent = true
		case "model":
			explicitModel = true
		case "no-tools":
			explicitNoTools = true
		case "all-tools":
			explicitAllTools = true
		}
	})

	if *versionFlag {
		fmt.Printf("%s %s\n", productName, version)
		fmt.Printf("Developed by %s\n", author)
		return
	}

	// Local, read-mostly subcommands: dispatched before provider
	// resolution and telemetry so they never touch the network, never
	// prompt and work in cron/ssh/CI.
	if flag.NArg() > 0 {
		switch flag.Arg(0) {
		case "reminders", "reminder":
			cmdReminders(flag.Args()[1:], *workspaceRoot)
			return
		case "tasks", "task":
			cmdTasks(flag.Args()[1:], *workspaceRoot)
			return
		}
	}

	// Resolve the provider (ergo first). Headless = anything that is not the
	// interactive TUI; there is nobody to show a /login prompt to.
	headless := flag.NArg() > 0 || *prompt != "" || isStdinPiped()
	savedProvider, _ := session.GetProvider()
	*providerName = resolveProvider(autoProviderInputs(*providerName, savedProvider, *host, !headless))

	tel := startTelemetry(headless)
	defer tel.Close()
	defer tel.Recover()

	if flag.NArg() > 0 {
		switch flag.Arg(0) {
		case "version", "-v", "--version":
			fmt.Printf("%s %s\n", productName, version)
			fmt.Printf("Developed by %s\n", author)
			return
		case "update":
			cmdUpdate(flag.Args()[1:])
			return
		case "telemetry":
			cmdTelemetry(flag.Args()[1:])
			return
		case "models":
			cmdModels(flag.Args()[1:], *providerName, *host, *geminiKey, *timeout)
			return
		case "agent":
			cmdAgent(flag.Args()[1:], *workspaceRoot)
			return
		case "schedule":
			cmdSchedule(flag.Args()[1:], *workspaceRoot, *providerName, *host, *geminiKey, *timeout)
			return
		case "ask":
			// `coder ask [text...]` — text after "ask" is the prompt.
			// If no text is given, read from stdin.
			text := strings.TrimSpace(strings.Join(flag.Args()[1:], " "))
			if text == "" {
				stdin, err := readStdin()
				if err != nil {
					fatal("read stdin: %v", err)
				}
				text = strings.TrimSpace(stdin)
			}
			if text == "" {
				fatal("ask: empty prompt (provide text after `ask` or pipe via stdin)")
			}
			cmdAsk(askOptions{
				Host:          *host,
				Provider:      *providerName,
				GeminiKey:     *geminiKey,
				WorkspaceRoot: *workspaceRoot,
				Model:         *model,
				Timeout:       *timeout,
				Agent:         *askAgent,
				NoTools:       *askNoTools,
				AllTools:      *askAllTools,
				ShowReasoning: *askShowReasoning,
				Quiet:         *askQuiet,
				System:        *askSystem,
				Prompt:        text,
				Session:       *askSession,
				SessionPath:   *askSessionPath,
				ToolMax:       askToolMax,
				Format:        resolveFormatFlag(*askFormat),
				AllowSudo:     *askAllowSudo,
				Usage:         *askUsage,
				ExplicitAgent: explicitAgent,
				ExplicitModel: explicitModel,
				ExplicitTools: explicitNoTools || explicitAllTools,
			})
			return
		default:
			fatal("unknown command %q", flag.Arg(0))
		}
	}

	// If a one-shot prompt was provided via -p/--prompt (or stdin is piped
	// and non-empty), run headless ask mode even with no subcommand. This
	// makes `echo hi | coder` and `coder -p "hi"` work as you'd expect.
	if *prompt != "" || isStdinPiped() {
		text := strings.TrimSpace(*prompt)
		if text == "" {
			stdin, err := readStdin()
			if err != nil {
				fatal("read stdin: %v", err)
			}
			text = strings.TrimSpace(stdin)
		}
		if text == "" {
			fatal("empty prompt (provide -p \"...\" or pipe via stdin)")
		}
		cmdAsk(askOptions{
			Host:          *host,
			Provider:      *providerName,
			GeminiKey:     *geminiKey,
			WorkspaceRoot: *workspaceRoot,
			Model:         *model,
			Timeout:       *timeout,
			Agent:         *askAgent,
			NoTools:       *askNoTools,
			AllTools:      *askAllTools,
			ShowReasoning: *askShowReasoning,
			Quiet:         *askQuiet,
			System:        *askSystem,
			Prompt:        text,
			Session:       *askSession,
			SessionPath:   *askSessionPath,
			ToolMax:       askToolMax,
			Format:        resolveFormatFlag(*askFormat),
			AllowSudo:     *askAllowSudo,
			Usage:         *askUsage,
			ExplicitAgent: explicitAgent,
			ExplicitModel: explicitModel,
			ExplicitTools: explicitNoTools || explicitAllTools,
		})
		return
	}

	provider, err := client.NewProvider(*providerName, *host, *geminiKey, *timeout)
	if err != nil {
		fatal("%v", err)
	}
	// Remember an explicit --provider so it keeps winning over the ergo-first
	// default on later launches.
	if explicitProvider {
		_ = session.SetProvider(*providerName)
	}

	// For Gemini, default to a sensible chat model when none is specified.
	modelOverride := *model
	if *providerName == "gemini" && modelOverride == "" {
		modelOverride = defaultGeminiModel
	}

	registry := tools.NewRegistry(provider)
	app := tui.New(provider, registry, filepath.Clean(*workspaceRoot), modelOverride, productName, author, version)
	app.SetObserver(telemetry.RunnerObserver{})
	if startupTunnel != nil {
		app.SetStartupMCPTunnel(startupTunnel.save)
	}
	telemetry.Track("session_started", map[string]any{"provider_type": tui.ProviderType(provider), "mode": "tui"})
	if err := runInteractiveBrowser(app.Run); err != nil {
		fatal("%v", err)
	}
}

// cmdSchedule runs a previously-scheduled self-reinvoking schedule entry.
//
//	Usage: coder schedule run <id> [flags]
//
// The entry is looked up in the workspace reminders file by ID. If the
// entry carries a daily_cap and platform, the interaction ledger is
// checked and the run is skipped (exit 0, logged) once the cap for the
// current calendar day is reached. Otherwise cmdAsk is invoked headlessly
// with the entry's prompt and agent.
const scheduleUsage = `usage: coder schedule run <id>

Runs one scheduled entry now (this is what installed crontab lines call).
To list, inspect or remove entries use ` + "`coder reminders list|show|rm`" + `.
`

func cmdSchedule(args []string, workspaceRoot, providerName, host, geminiKey string, timeout time.Duration) {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, scheduleUsage)
		os.Exit(2)
	}
	sub := args[0]
	if sub != "run" {
		fmt.Fprint(os.Stderr, scheduleUsage)
		os.Exit(2)
	}
	if len(args) != 2 {
		fmt.Fprint(os.Stderr, scheduleUsage)
		os.Exit(2)
	}
	id := strings.TrimSpace(args[1])
	if id == "" {
		fatal("schedule run: id is required")
	}

	store := reminders.NewStore()
	list, err := store.Load(workspaceRoot)
	if err != nil {
		fatal("schedule run: load reminders: %v", err)
	}
	entry, ok := list.Get(id)
	if !ok {
		fatal("schedule run: reminder %q not found", id)
	}
	now := time.Now()

	if entry.Prompt == "" {
		// Passive reminders only reach here when installed as a
		// one-shot ("once at …"): log the message like the legacy
		// echo line would, then retire the entry and its cron line.
		if !entry.OneShot {
			fatal("schedule run: reminder %q is a passive reminder, not a schedule", id)
		}
		dir := filepath.Join(workspaceRoot, ".ergo-cli-go")
		if f, err := os.OpenFile(filepath.Join(dir, "reminders.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			fmt.Fprintln(f, entry.Message)
			f.Close()
		}
		retireOneShot(store, workspaceRoot, entry)
		return
	}

	// Guardrail 0: tick dedup. The in-session TUI scheduler and this
	// headless entrypoint can both be alive for the same workspace;
	// LastRun marks a tick as consumed. A fire within the same UTC
	// minute means another runner already claimed this tick.
	if entry.LastRun != "" {
		if last, err := time.Parse(time.RFC3339, entry.LastRun); err == nil {
			if last.UTC().Truncate(time.Minute).Equal(now.UTC().Truncate(time.Minute)) {
				fmt.Printf("schedule %s: tick already claimed (last run %s), skipping\n", id, entry.LastRun)
				return
			}
		}
	}

	// Normalize to UTC before computing the calendar-day boundary. The
	// in-session scheduler evaluates against UTC (loop() feeds
	// time.Now().UTC()); using local time here would make the two
	// runners disagree on what "today" means and diverge on the cap
	// count. UTC everywhere keeps the day boundary consistent no
	// matter which runner fires.
	now = now.UTC()

	// Guardrail 1: per-day like cap. Check the interaction ledger for
	// today's like count on the schedule's platform; skip when capped.
	prompt := entry.Prompt
	if entry.DailyCap > 0 {
		log, err := browser.LoadInteractionLog(browser.DefaultInteractionLogPath())
		if err != nil {
			fatal("schedule run: load interaction log: %v", err)
		}
		startOfDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		done := log.CountSince(entry.Platform, browser.InteractionLike, startOfDay)
		if done >= entry.DailyCap {
			fmt.Printf("schedule %s: daily like cap reached (%d/%d), skipping\n", id, done, entry.DailyCap)
			return
		}
		fmt.Printf("schedule %s: %d/%d %s likes today, running\n", id, done, entry.DailyCap, entry.Platform)
		remaining := entry.DailyCap - done

		// Guardrail 2: budget-aware prompt. Scale the per-run floor to
		// the remaining headroom so a run can't exceed the cap even
		// when the model counts differently than the ledger.
		effCap := 4
		if remaining < effCap {
			effCap = remaining
		}
		if effCap < 1 {
			effCap = 1
		}
		// Parse "like N" / "like M-N" from the stored prompt so we can
		// re-emit the instruction with the effective target, keeping
		// the rest of the prompt (targeting rules, filters) verbatim.
		if likeRe.MatchString(prompt) {
			segment := fmt.Sprintf("Like %d-%d posts if you can find that many suitable candidates today (remaining daily budget: %d)", 1, effCap, remaining)
			if effCap == 1 {
				segment = fmt.Sprintf("Like 1 post if you can find a suitable candidate today (remaining daily budget: %d)", remaining)
			}
			prompt = likeRe.ReplaceAllString(prompt, segment)
		}
		prompt += fmt.Sprintf("\n\n[schedule: %d/%d %s likes used today; hard cap %d. Respect the remaining budget exactly.]",
			done, entry.DailyCap, entry.Platform, entry.DailyCap)
	}

	// Claim this tick before invoking the agent so a concurrent TUI
	// scheduler or a second cron tick observes the consumption. Best
	// effort: failure to persist only risks a rare double-fire.
	if err := store.MarkRun(workspaceRoot, id, now); err != nil {
		fmt.Fprintf(os.Stderr, "schedule %s: warning: could not persist last-run marker: %v\n", id, err)
	}
	// A one-shot runs exactly once: retire it before the run so a
	// failed/aborted run can't leave a line that refires next year.
	if entry.OneShot {
		retireOneShot(store, workspaceRoot, entry)
	}

	cmdAsk(askOptions{
		Host:          host,
		Provider:      providerName,
		GeminiKey:     geminiKey,
		WorkspaceRoot: workspaceRoot,
		Model:         "",
		Timeout:       timeout,
		Agent:         entry.Agent,
		NoTools:       false,
		AllTools:      false,
		ShowReasoning: false,
		Quiet:         false,
		System:        "",
		Prompt:        prompt,
		Session:       true,
		ToolMax:       nil,
		Format:        "text",
		ExplicitAgent: true,
		ExplicitModel: false,
		ExplicitTools: false,
	})
}

// retireOneShot removes a fired one-shot entry and its crontab line.
func retireOneShot(store *reminders.Store, workspaceRoot string, entry reminders.Entry) {
	res, _, err := store.Remove(workspaceRoot, entry.ID, reminders.SystemCrontab{})
	switch {
	case err != nil:
		fmt.Fprintf(os.Stderr, "schedule %s: warning: could not remove one-shot entry: %v\n", entry.ID, err)
	case res.CronErr != nil:
		fmt.Fprintf(os.Stderr, "schedule %s: one-shot removed; crontab line not removed: %v\n", entry.ID, res.CronErr)
	default:
		fmt.Printf("schedule %s: one-shot fired and removed\n", entry.ID)
	}
}

func cmdModels(args []string, providerName, host, geminiKey string, timeout time.Duration) {
	// Subcommand dispatch: `coder models` lists, `coder models info <name>`
	// prints provenance (modelfile, adapters, parameters, template, license)
	// for a single model. Default behavior is unchanged: a bare
	// `coder models` continues to print the list of available models.
	if len(args) == 0 {
		cmdModelsList(providerName, host, geminiKey, timeout)
		return
	}
	switch args[0] {
	case "list":
		cmdModelsList(providerName, host, geminiKey, timeout)
	case "info":
		cmdModelsInfo(args[1:], providerName, host, geminiKey, timeout)
	default:
		fmt.Fprintf(os.Stderr, "usage: coder models [list|info <name>]\n")
		os.Exit(2)
	}
}

func cmdModelsList(providerName, host, geminiKey string, timeout time.Duration) {
	provider, err := client.NewProvider(providerName, host, geminiKey, timeout)
	if err != nil {
		fatal("%v", err)
	}
	var models []client.ModelInfo
	if e, ok := provider.(*client.Ergo); ok {
		// Full unified catalogue (ergo tiers + xai/, ollama/, google/, …).
		models, err = e.ListAllModels(context.Background())
	} else {
		models, err = provider.ListModels(nil)
	}
	if err != nil {
		fatal("list models: %v", err)
	}
	for _, m := range models {
		fmt.Println(m.Name)
		if m.Tier != "" {
			fmt.Printf("  tier: %s\n", m.Tier)
		}
		if m.Reasoning != "" {
			fmt.Printf("  reasoning: %s\n", m.Reasoning)
		}
		if m.Tier != "" || m.IdealFor != "" {
			fmt.Printf("  vision: %s\n", map[bool]string{true: "yes", false: "no"}[m.Vision])
		}
		if m.IdealFor != "" {
			fmt.Printf("  ideal for: %s\n", m.IdealFor)
		}
		if m.Tier == "" && m.IdealFor == "" {
			fmt.Printf("  %s\n", cmp.Or(m.ParameterSize, m.Family))
		}
		fmt.Println()
	}
}

// cmdModelsInfo prints the provenance / configuration of a single model
// so the user can identify its base architecture, any adapters applied,
// and the chat template / parameters it's running with. This is the
// command to run when the user wants to know "is this model a fine-tune
// of an open-source base, and if so which one?".
func cmdModelsInfo(args []string, providerName, host, geminiKey string, timeout time.Duration) {
	if len(args) != 1 {
		fmt.Fprintf(os.Stderr, "usage: coder models info <model-name>\n")
		os.Exit(2)
	}
	name := args[0]
	provider, err := client.NewProvider(providerName, host, geminiKey, timeout)
	if err != nil {
		fatal("%v", err)
	}
	// ShowModel is an optional capability — only some providers
	// (Ollama and most Ollama-compatible services) can report
	// modelfile provenance. Type-assert instead of requiring every
	// Provider to implement it.
	pv, ok := provider.(client.ProvenanceProvider)
	if !ok {
		fmt.Fprintf(os.Stderr, "%s: provider %q does not support model provenance lookup\n", productName, providerName)
		os.Exit(2)
	}
	details, err := pv.ShowModel(nil, name)
	if err != nil {
		fatal("show model %q: %v", name, err)
	}
	// Output is human-readable by default so the user can scan
	// modelfile lines quickly. We deliberately keep it plain text;
	// JSON / YAML can be added later if anyone needs to parse it.
	fmt.Printf("name:       %s\n", details.Name)
	if len(details.Adapters) > 0 {
		fmt.Printf("adapters:   %s\n", strings.Join(details.Adapters, ", "))
	}
	if v := details.Details["family"]; v != "" {
		fmt.Printf("family:     %s\n", v)
	}
	if v := details.Details["parent_model"]; v != "" {
		fmt.Printf("parent:     %s\n", v)
	}
	if v := details.Details["parameter_size"]; v != "" {
		fmt.Printf("size:       %s\n", v)
	}
	if v := details.Details["quantization_level"]; v != "" {
		fmt.Printf("quant:      %s\n", v)
	}
	if v := details.Details["context_window"]; v != "" {
		fmt.Printf("ctx_window: %s\n", v)
	}
	if details.License != "" {
		fmt.Printf("license:    %s\n", details.License)
	}
	if details.Modelfile != "" {
		fmt.Printf("\nmodelfile:\n%s\n", details.Modelfile)
	}
	if details.Parameters != "" {
		fmt.Printf("\nparameters:\n%s\n", details.Parameters)
	}
	if details.Template != "" {
		fmt.Printf("\ntemplate:\n%s\n", details.Template)
	}
}

func defaultTimeout() time.Duration {
	raw := os.Getenv("CODER_HTTP_TIMEOUT")
	name := "CODER_HTTP_TIMEOUT"
	if raw == "" {
		// Backward-compatible fallback for the pre-rebrand variable.
		if legacy := os.Getenv("ERGO_HTTP_TIMEOUT"); legacy != "" {
			raw, name = legacy, "ERGO_HTTP_TIMEOUT"
		}
	}
	if raw == "" {
		return client.DefaultRequestTimeout
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		fatal("invalid %s %q: %v", name, raw, err)
	}
	return d
}

func mustCWD() string {
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	return wd
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, productName+": "+format+"\n", args...)
	os.Exit(1)
}

// saveSessionState persists a session to either the explicit --session-path
// file or the workspace default, matching how cmdAsk loaded it.
func saveSessionState(opts askOptions, state session.State) error {
	if opts.SessionPath != "" {
		return session.SaveMerged(opts.SessionPath, &state)
	}
	return session.SaveMerged(session.Path(opts.WorkspaceRoot), &state)
}

// syncHeadlessTranscript mirrors the saved session to the signed-in
// gateway account's conversations (best-effort, bounded to a few seconds,
// never fatal). Opt out with CODER_TRANSCRIPT_SYNC=0.
func syncHeadlessTranscript(opts askOptions, state session.State, provider, model, agentName string) {
	if testing.Testing() || convsync.EnvDisabled() || !session.TranscriptSyncEnabled() {
		return
	}
	sessionPath := opts.SessionPath
	if sessionPath == "" {
		sessionPath = session.Path(opts.WorkspaceRoot)
	}
	s := convsync.New(convsync.Options{BaseURL: convsync.DefaultBaseURL, Token: auth.ResolveErgoToken, HTTP: &http.Client{Timeout: 5 * time.Second}})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.SyncNow(ctx, convsync.Snapshot{
		SessionID:  state.SessionID,
		CursorPath: convsync.CursorPathFor(sessionPath),
		History:    state.History,
		Meta: convsync.Meta{
			Provider:   provider,
			Model:      model,
			Agent:      agentName,
			Cwd:        opts.WorkspaceRoot,
			CLIVersion: version,
			Platform:   convsync.Platform(),
			Title:      convsync.TitleFrom(state.History),
		},
	})
}

// askOptions bundles the headless ask-mode inputs so cmdAsk's signature
// stays readable as we add flags.
type askOptions struct {
	Host          string
	Provider      string
	GeminiKey     string
	WorkspaceRoot string
	Model         string
	Timeout       time.Duration
	Agent         string
	NoTools       bool
	AllTools      bool
	ShowReasoning bool
	Quiet         bool
	System        string
	Prompt        string
	Session       bool
	SessionPath   string
	ToolMax       *int
	ExplicitAgent bool
	ExplicitModel bool
	ExplicitTools bool
	// Format coerces model output to a specific representation. Valid
	// values are "text" (default, no coercion), "json" (extract the
	// first balanced JSON value, validate, and pretty-print), and
	// "xml" (extract the first balanced XML element, validate via
	// encoding/xml, and pretty-print). Coercion is achieved via
	// system-prompt instructions and post-processing rather than
	// per-provider "format" parameters so it works uniformly across
	// Ollama, Gemini, and any future provider.
	Format string
	// AllowSudo lets run_command use sudo non-interactively (sudo -n).
	// Without it, headless sudo commands are denied.
	AllowSudo bool
	// Usage writes a one-line token usage summary to stderr after the
	// reply (text mode); --format json embeds a usage object instead.
	Usage bool
}

// cmdAsk runs a single prompt end-to-end without launching the tview TUI.
// The final assistant reply is written to stdout. Tool activity (and
// optionally reasoning) is streamed to stderr so it doesn't pollute the
// response that scripts are trying to capture.
func isReasoningRelated(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(lower, "think") ||
		strings.Contains(lower, "reasoning") ||
		strings.Contains(lower, " thinking") ||
		strings.Contains(lower, "model note")
}

// ergoModelNotFoundMessage is the friendly text for an ergo model_not_found.
func ergoModelNotFoundMessage(e *client.ErgoModelNotFoundError, avail []string, explicit bool) string {
	if len(e.Available) > 0 {
		avail = e.Available
	}
	if len(avail) == 0 {
		avail = client.ErgoFallbackModels()
	}
	bad := e.Model
	if bad == "" {
		bad = "that model"
	}
	hint := "Retry to use the default (" + client.ErgoDefaultModel + ")."
	if explicit {
		hint = "Pick one with --model."
	}
	return fmt.Sprintf("ergo doesn't have a model called %q. Available: %s. %s", bad, strings.Join(avail, ", "), hint)
}

// modelFitsProvider reports whether a remembered model name can be sent to the
// active provider: ergo only serves the gateway's models, while every other
// provider must not receive a gateway agent name.
func modelFitsProvider(isErgo bool, model string, ergoAvail []string) bool {
	if isErgo {
		return client.ErgoModelAllowed(client.NormalizeErgoModel(model), ergoAvail)
	}
	return !client.IsErgoTier(model)
}

func cmdAsk(opts askOptions) {
	// Load the shared session document. We always load it (even when
	// --session is off) so tools that mutate session state — tasks,
	// articles, memories — see and preserve what a previous TUI or ask
	// run wrote. sessionExists gates only whether we *restore* the saved
	// agent/model/tools/history as defaults for this invocation.
	sessionState, existsOnDisk, _ := session.Load(opts.WorkspaceRoot)
	if opts.SessionPath != "" {
		// Load from an explicit subsession file instead of the workspace
		// default, so separate conversations can target their own history.
		var err error
		sessionState, existsOnDisk, err = session.LoadFile(opts.SessionPath)
		if err != nil {
			fatal("session: %v", err)
		}
	}
	sessionExists := opts.Session && existsOnDisk

	agentName := opts.Agent
	if !opts.ExplicitAgent && sessionExists && sessionState.CurrentAgent != "" {
		agentName = sessionState.CurrentAgent
	}

	agentCfg, ok := agent.FindWithWorkspace(agentName, opts.WorkspaceRoot)
	if !ok {
		fatal("unknown agent %q (available: %s)", agentName, agentNameList(opts.WorkspaceRoot))
	}

	// Allow -system to override the agent's prompt entirely (useful for
	// ad-hoc system instructions in CI). Otherwise layer it on top.
	if strings.TrimSpace(opts.System) != "" {
		agentCfg.Prompt = opts.System
	} else if opts.System != "" {
		// Empty but non-blank override → no agent prompt at all.
		agentCfg.Prompt = ""
	}

	// --format injection. We append a short, model-agnostic instruction
	// to the system prompt asking for output in the requested shape.
	// Doing this in the prompt (rather than via per-provider "format"
	// fields) means the same flag works for any provider and any model
	// without us having to branch on Gemini's responseMimeType vs
	// Ollama's format field vs whatever comes next. Post-processing
	// below extracts and validates the payload before we hand it to
	// stdout, so a sloppy model that adds prose around the JSON/XML
	// doesn't break scripts that consume the output.
	formatInstruction := formatInstructionFor(opts.Format)
	if formatInstruction != "" {
		if agentCfg.Prompt != "" {
			agentCfg.Prompt = agentCfg.Prompt + "\n\n" + formatInstruction
		} else {
			agentCfg.Prompt = formatInstruction
		}
	}

	provider, err := client.NewProvider(opts.Provider, opts.Host, opts.GeminiKey, opts.Timeout)
	if err != nil {
		fatal("%v", err)
	}

	model := opts.Model
	provKey := client.ProviderKey(provider)
	ergoProv, isErgo := provider.(*client.Ergo)
	var ergoAvail []string
	if isErgo {
		// Gateway-published rates for cost estimates in the usage report.
		ergoProv.PrefetchPricing()
		// Full unified gateway catalogue (/v1/providers or /v1/models) once
		// signed in, else the hardcoded ergo/flash, ergo/pro, ergo/genius.
		fctx, fcancel := context.WithTimeout(context.Background(), 10*time.Second)
		ergoAvail = client.ErgoAvailableModels(fctx, provider)
		fcancel()
	}
	if !opts.ExplicitModel {
		// Resolution priority: explicit -model flag (handled above) >
		// this workspace's saved session model > the remembered model for
		// THIS provider > agent default. Values that don't belong to the
		// provider (an Ollama tag on ergo, an ergo agent on Ollama) are
		// ignored without being deleted.
		switch {
		case sessionExists && sessionState.CurrentModel != "" && modelFitsProvider(isErgo, sessionState.CurrentModel, ergoAvail):
			model = sessionState.CurrentModel
		default:
			if saved, ok := session.GetModelForProvider(provKey); ok && saved != "" && modelFitsProvider(isErgo, saved, ergoAvail) {
				model = saved
				if norm := client.NormalizeErgoModel(saved); isErgo && norm != saved {
					_ = session.SetModelForProvider(provKey, norm) // migrate legacy id
				}
			}
		}
		if isErgo {
			model = client.ResolveErgoModel("", model, ergoAvail)
		}
	}
	if model == "" {
		model = agentCfg.DefaultModel
	}
	if opts.Provider == "gemini" && model == agentCfg.DefaultModel && agentCfg.DefaultModel != defaultGeminiModel {
		// Only fall back to the Gemini default when the user didn't pick
		// something explicit and the agent's default isn't already a Gemini
		// model name. The reference agents all use Ollama-style names, so
		// this is the common case.
		model = defaultGeminiModel
	}
	if _, openAICompatible := provider.(*client.OpenAICompatible); openAICompatible && !opts.ExplicitModel {
		modelCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		available, listErr := provider.ListModels(modelCtx)
		cancel()
		if listErr != nil {
			fatal("list models for provider %q: %v", opts.Provider, listErr)
		}
		model = resolveAvailableModel(model, agentCfg.DefaultModel, available)
		if model == "" {
			fatal("provider %q returned no available models; specify one with --model", opts.Provider)
		}
	}

	// When the user explicitly selects a model on a headless run
	// (-model), remember it as the shared cross-mode choice so the next
	// TUI or headless launch — in any workspace — starts on it. This
	// mirrors the TUI, which persists an explicit model pick to the same
	// prefs slot.
	if opts.ExplicitModel && model != "" && (!isErgo || client.ErgoModelAllowed(model, ergoAvail)) {
		_ = session.SetModelForProvider(provKey, model)
	}

	// Inject the (interpolated) environment/context block ahead of the
	// agent's system prompt, using the user's /environment template when
	// present. Done after model resolution so {{model}} reflects the
	// actually selected model. Empty template => no injection.
	if agentCfg.Prompt != "" {
		envInfo := ctxpkg.Build(os.Args[0], version, opts.WorkspaceRoot)
		envInfo.Model = model
		envInfo.Agent = agentCfg.Name
		if env := strings.TrimSpace(envInfo.Render(ctxpkg.LoadTemplate(opts.WorkspaceRoot))); env != "" {
			agentCfg.Prompt = env + "\n\n" + agentCfg.Prompt
		}
	}

	registry := tools.NewRegistry(provider)

	// Register tracking-backed tools (task manager and memory manager)
	// with access to the shared session state so their mutations are
	// persisted with the rest of the session below.
	trackReg := tracking.NewRegistry()
	trackReg.Register(tracking.NewTaskTracker())
	trackReg.Register(tracking.NewMemoryTracker())
	trackReg.Register(tracking.NewReminderTracker(opts.WorkspaceRoot))
	manageItems := tools.NewManageItems(trackReg, &sessionState)
	registry.RegisterTool(tools.ManageItemsBridge{Impl: manageItems})

	enabled := agentCfg.ToolNames
	if !opts.ExplicitTools && sessionExists && len(sessionState.EnabledTools) > 0 {
		enabled = sessionState.EnabledTools
	} else {
		switch {
		case opts.NoTools:
			enabled = nil
		case opts.AllTools:
			enabled = registry.Names()
		}
	}

	runner := &tooling.Runner{
		Provider:      provider,
		Registry:      registry,
		WorkspaceRoot: filepath.Clean(opts.WorkspaceRoot),
		MaxSteps:      8,
		Sudo:          &tools.SudoPolicy{AllowNonInteractive: opts.AllowSudo},
		Observer:      telemetry.RunnerObserver{},
	}
	telemetry.Track("session_started", map[string]any{"provider_type": tui.ProviderType(provider), "mode": "headless"})

	// Override default MaxSteps if provided in session or via flag.
	maxSteps := 8
	if sessionExists && sessionState.ToolMax > 0 {
		maxSteps = sessionState.ToolMax
	}
	if opts.ToolMax != nil {
		maxSteps = *opts.ToolMax
	}
	runner.MaxSteps = maxSteps

	if !opts.Quiet {
		fmt.Fprintf(os.Stderr, "%s ask: agent=%s model=%s provider=%s workspace=%s tools=%d\n",
			productName, agentCfg.Name, model, opts.Provider, opts.WorkspaceRoot, len(enabled))
	}

	// Stream everything except the final assistant text to stderr. The
	// final answer is captured separately so we can write it as a single
	// block to stdout (no interleaving with tool noise).
	var (
		stdoutWriter  io.Writer = os.Stdout
		stderrWriter  io.Writer = os.Stderr
		commentaryBuf strings.Builder
		reasoningBuf  strings.Builder
		activityBuf   strings.Builder
	)
	_ = stdoutWriter

	// runUsage is this invocation's usage; sessionState.Usage keeps the
	// cumulative session total that survives --session resumes.
	runUsage := &session.UsageStats{}
	onEvent := func(ev tooling.Event) {
		switch ev.Type {
		case tooling.EventReasoning:
			if ev.Text != "" {
				reasoningBuf.WriteString(ev.Text)
				if opts.ShowReasoning {
					fmt.Fprint(stderrWriter, ev.Text)
				}
			}
		case tooling.EventCommentary:
			// Skip mid-stream commentary to keep stdout clean. The final
			// assistant message is appended to history by the runner and
			// emitted as the last "message" with no tool calls — we print
			// its content below from history.
			commentaryBuf.WriteString(ev.Text)
		case tooling.EventToolStart:
			th := theme.Current()
			line := fmt.Sprintf("[%s]→ %s[-] %s\n", th.Deep, tview.Escape(ev.ToolName), tview.Escape(ev.Text))
			activityBuf.WriteString(line)
			if !opts.Quiet {
				fmt.Fprintf(stderrWriter, "→ %s %s\n", ev.ToolName, strings.TrimSpace(ev.Text))
			}
		case tooling.EventToolResult:
			line := theme.Current().OK(ev.ToolName) + " " + tview.Escape(ev.Text) + "\n"
			activityBuf.WriteString(line)
			if !opts.Quiet {
				fmt.Fprintf(stderrWriter, "✓ %s %s\n", ev.ToolName, ev.Text)
			}
		case tooling.EventError:
			var line string
			if isReasoningRelated(ev.Text) {
				line = "\n" + theme.Current().Err(ev.ToolName) + " " + tview.Escape(ev.Text) + "\n"
				reasoningBuf.WriteString(line)
			} else {
				line = theme.Current().Err(ev.ToolName) + " " + tview.Escape(ev.Text) + "\n"
				activityBuf.WriteString(line)
			}
			if !opts.Quiet {
				fmt.Fprintf(stderrWriter, "✗ %s %s\n", ev.ToolName, ev.Text)
			}
		case tooling.EventContext:
			if !opts.Quiet {
				fmt.Fprintf(stderrWriter, "%s\n", ev.Text)
			}
		case tooling.EventUsage:
			if ev.Turn != nil {
				runUsage.Add(*ev.Turn)
				sessionState.EnsureUsage().Add(*ev.Turn)
			}
		}
	}

	var history []client.Message
	if sessionExists {
		history = sessionState.History
	}

	// Use a timeout context to prevent indefinite hangs on API calls or tool execution.
	// 15 minutes is a generous timeout for long-running operations while preventing hangs.
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	newHistory, err := runner.Run(ctx, history, opts.Prompt, agentCfg, model, enabled, onEvent)

	if opts.Session && len(newHistory) > 0 {
		sessionState.CurrentAgent = agentCfg.Name
		sessionState.CurrentModel = model
		sessionState.EnabledTools = enabled
		sessionState.History = newHistory

		if opts.ToolMax != nil {
			sessionState.ToolMax = *opts.ToolMax
		}

		stamp := time.Now().Format("3:04 PM")
		sessionState.Transcript = append(sessionState.Transcript,
			session.TranscriptEntry{Role: "user", Content: opts.Prompt, Timestamp: stamp},
			session.TranscriptEntry{Role: "assistant", Content: commentaryBuf.String(), Timestamp: stamp},
		)

		sessionState.Reasoning += reasoningBuf.String()
		sessionState.Activity += activityBuf.String()

		if sessionState.SessionID == "" {
			sessionState.SessionID = session.NewSessionID()
		}
		if err := saveSessionState(opts, sessionState); err != nil && !opts.Quiet {
			fmt.Fprintf(os.Stderr, "warning: failed to persist session: %v\n", err)
		}
		syncHeadlessTranscript(opts, sessionState, client.ProviderKey(provider), model, agentCfg.Name)
	}

	if err != nil {
		var mnf *client.ErgoModelNotFoundError
		if errors.As(err, &mnf) {
			// Friendly guidance instead of the raw 404 body. The saved
			// ergo pick is reset so the next run uses the default.
			if opts.ExplicitModel {
				fatal("ask: %s", ergoModelNotFoundMessage(mnf, ergoAvail, true))
			}
			_ = session.SetModelForProvider("ergo", client.ErgoDefaultModel)
			fatal("ask: %s", ergoModelNotFoundMessage(mnf, ergoAvail, false))
		}
		fatal("ask: %v", err)
	}

	// The last message in history is the final assistant reply (the runner
	// only returns when msg.ToolCalls is empty).
	final := lastAssistantMessage(newHistory)
	report := headlessUsageReport(runUsage, sessionState.Usage, opts.Session)
	if err := emitFinalReplyWithUsage(stdoutWriter, stderrWriter, opts.Format, final, opts.Quiet, &report); err != nil {
		// Exit non-zero so scripts and CI can tell "no answer" from a
		// real reply; fatal writes the reason to stderr even with --quiet.
		fatal("ask: %v", err)
	}
	if opts.Usage && opts.Format != "json" {
		fmt.Fprintln(stderrWriter, runUsage.SummaryLine())
	}
}

// headlessUsageReport is the `usage` object for --format json: this
// run's totals, plus the cumulative session total when persisted.
func headlessUsageReport(run, sess *session.UsageStats, persisted bool) session.UsageReport {
	r := run.Report()
	if persisted && !sess.Empty() {
		s := sess.Report()
		s.ByModel = nil
		r.Session = &s
		r.WalletSpentCents, s.WalletSpentCents = s.WalletSpentCents, nil
	}
	return r
}

// errEmptyReply is returned by emitFinalReply when the model's final
// message has no visible text.
var errEmptyReply = errors.New("the model returned an empty reply (nothing written to stdout); retry, or try another --model")

// emitFinalReply prints the final assistant reply in the requested
// format, or returns errEmptyReply (printing nothing) when the reply is
// empty or whitespace only.
func emitFinalReply(stdoutWriter, stderrWriter io.Writer, format, final string, quiet bool) error {
	return emitFinalReplyWithUsage(stdoutWriter, stderrWriter, format, final, quiet, nil)
}

// emitFinalReplyWithUsage is emitFinalReply that, for --format json,
// adds usage as a top-level "usage" key of the reply object. When the
// reply is not a JSON object (or already has "usage"), stdout is left
// exactly as the model produced it and the usage object is written to
// stderr as `usage: {...}` instead, so scripts never get a reshaped value.
func emitFinalReplyWithUsage(stdoutWriter, stderrWriter io.Writer, format, final string, quiet bool, usage *session.UsageReport) error {
	if strings.TrimSpace(final) == "" {
		return errEmptyReply
	}
	if usage != nil && strings.EqualFold(strings.TrimSpace(format), "json") {
		if pretty, ok := extractAndPrettyJSONWithUsage(final, usage); ok {
			fmt.Fprintln(stdoutWriter, pretty)
			return nil
		}
		emitFormatted(stdoutWriter, stderrWriter, format, final, quiet)
		if b, err := json.Marshal(usage); err == nil {
			fmt.Fprintf(stderrWriter, "usage: %s\n", b)
		}
		return nil
	}
	emitFormatted(stdoutWriter, stderrWriter, format, final, quiet)
	return nil
}

func resolveAvailableModel(preferred, fallback string, available []client.ModelInfo) string {
	contains := func(name string) bool {
		for _, model := range available {
			if model.Name == name {
				return true
			}
		}
		return false
	}
	if preferred != "" && contains(preferred) {
		return preferred
	}
	if fallback != "" && contains(fallback) {
		return fallback
	}
	for _, model := range available {
		if name := strings.TrimSpace(model.Name); name != "" {
			return name
		}
	}
	return ""
}

// emitFormatted writes the model's final assistant message to stdout
// in the shape the user requested. For "text" (the default) it just
// prints the raw reply. For "json" or "xml" it tries to extract the
// first balanced value, validates it, pretty-prints it, and warns on
// stderr if extraction failed (so the user knows the model didn't
// comply strictly — but the raw text is still surfaced for debugging).
func emitFormatted(stdoutWriter, stderrWriter io.Writer, format, text string, quiet bool) {
	format = strings.ToLower(strings.TrimSpace(format))
	switch format {
	case "", "text":
		fmt.Fprintln(stdoutWriter, strings.TrimRight(text, "\n"))
	case "json":
		pretty, ok := extractAndPrettyJSON(text)
		if !ok {
			if !quiet {
				fmt.Fprintf(stderrWriter, "warning: --format json requested but no valid JSON value was found in the model output; emitting raw text\n")
			}
			fmt.Fprintln(stdoutWriter, strings.TrimRight(text, "\n"))
			return
		}
		fmt.Fprintln(stdoutWriter, pretty)
	case "xml":
		pretty, ok := extractAndPrettyXML(text)
		if !ok {
			if !quiet {
				fmt.Fprintf(stderrWriter, "warning: --format xml requested but no well-formed XML element was found in the model output; emitting raw text\n")
			}
			fmt.Fprintln(stdoutWriter, strings.TrimRight(text, "\n"))
			return
		}
		fmt.Fprintln(stdoutWriter, pretty)
	default:
		// Should be impossible: resolveFormatFlag rejects unknowns.
		fmt.Fprintln(stdoutWriter, strings.TrimRight(text, "\n"))
	}
}

func lastAssistantMessage(history []client.Message) string {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == "assistant" {
			return history[i].Content
		}
	}
	return ""
}

// resolveFormatFlag normalises the user-supplied --format value to one
// of the canonical lower-case tokens we recognise. Empty input
// defaults to "text". An unknown value is a fatal error so a typo
// doesn't silently fall through to plain-text output (which would
// defeat the entire point of --format for a script consumer).
func resolveFormatFlag(raw string) string {
	v := strings.ToLower(strings.TrimSpace(raw))
	switch v {
	case "", "text", "plain":
		return "text"
	case "json":
		return "json"
	case "xml":
		return "xml"
	default:
		fatal("invalid --format %q (expected one of: text, json, xml)", raw)
		return ""
	}
}

// formatInstructionFor returns the system-prompt snippet that
// instructs the model to respond in the requested shape. Returning
// "" for "text" preserves existing behavior exactly. The instructions
// are deliberately short and explicit so a small local model (the
// common case for this CLI) can follow them reliably.
func formatInstructionFor(format string) string {
	switch format {
	case "json":
		return "Output format: Respond with a single, valid JSON value (object or array) and nothing else. No prose, no markdown fences, no commentary before or after the JSON. If you must explain, embed the explanation as a string field inside the JSON."
	case "xml":
		return "Output format: Respond with a single, well-formed XML element (with an explicit root tag) and nothing else. No prose, no markdown fences, no commentary before or after the XML. If you must explain, embed it as a child element or text node inside the root element."
	default:
		return ""
	}
}

func agentNameList(workspaceRoot string) string {
	all := agent.AllWithWorkspace(workspaceRoot)
	names := make([]string, 0, len(all))
	for _, cfg := range all {
		names = append(names, cfg.Name)
	}
	return strings.Join(names, ", ")
}

func cmdAgent(args []string, workspaceRoot string) {
	if len(args) == 0 {
		fmt.Fprintf(os.Stderr, "usage: coder agent <list|show|add|remove> [options]\n")
		os.Exit(2)
	}

	switch args[0] {
	case "list":
		cmdAgentList(workspaceRoot)
	case "show":
		cmdAgentShow(args[1:], workspaceRoot)
	case "add":
		cmdAgentAdd(args[1:], workspaceRoot)
	case "remove":
		cmdAgentRemove(args[1:], workspaceRoot)
	default:
		fatal("unknown agent subcommand %q", args[0])
	}
}

func cmdAgentList(workspaceRoot string) {
	all := agent.AllWithWorkspace(workspaceRoot)
	for _, cfg := range all {
		fmt.Printf("%s\t%s\n", cfg.Name, cfg.DisplayName)
	}
}

func cmdAgentShow(args []string, workspaceRoot string) {
	fs := flag.NewFlagSet("coder agent show", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: coder agent show <name>\n")
	}
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	if fs.NArg() != 1 {
		fs.Usage()
		os.Exit(2)
	}
	name := fs.Arg(0)
	cfg, ok := agent.FindWithWorkspace(name, workspaceRoot)
	if !ok {
		fatal("unknown agent %q", name)
	}
	fmt.Printf("Name: %s\n", cfg.Name)
	fmt.Printf("DisplayName: %s\n", cfg.DisplayName)
	fmt.Printf("Title: %s\n", cfg.Title)
	fmt.Printf("DefaultModel: %s\n", cfg.DefaultModel)
	fmt.Printf("ToolNames: %s\n", strings.Join(cfg.ToolNames, ","))
	fmt.Printf("Prompt:\n%s\n", cfg.Prompt)
}

func cmdAgentAdd(args []string, workspaceRoot string) {
	fs := flag.NewFlagSet("coder agent add", flag.ExitOnError)
	name := fs.String("name", "", "agent name (required)")
	displayName := fs.String("display-name", "", "agent display name")
	title := fs.String("title", "", "agent title")
	defaultModel := fs.String("default-model", "", "agent default model")
	toolNames := fs.String("tools", "", "comma-separated tool names")
	promptText := fs.String("prompt", "", "agent prompt text")
	promptFile := fs.String("prompt-file", "", "path to file containing agent prompt")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	if *name == "" {
		fs.Usage()
		os.Exit(2)
	}
	if *promptText == "" && *promptFile == "" {
		fatal("either --prompt or --prompt-file is required")
	}
	prompt := *promptText
	if prompt == "" {
		data, err := os.ReadFile(*promptFile)
		if err != nil {
			fatal("read prompt file: %v", err)
		}
		prompt = string(data)
	}
	custom, err := agent.LoadWorkspaceAgents(workspaceRoot)
	if err != nil {
		fatal("load agents: %v", err)
	}
	if custom == nil {
		custom = []agent.Config{}
	}
	for i, cfg := range custom {
		if cfg.Name == *name {
			custom[i].DisplayName = coalesce(*displayName, cfg.DisplayName)
			custom[i].Title = coalesce(*title, cfg.Title)
			custom[i].DefaultModel = coalesce(*defaultModel, cfg.DefaultModel)
			custom[i].Prompt = prompt
			if *toolNames != "" {
				custom[i].ToolNames = splitTools(*toolNames)
			}
			if err := agent.SaveWorkspaceAgents(workspaceRoot, custom); err != nil {
				fatal("save agents: %v", err)
			}
			return
		}
	}
	cfg := agent.Config{
		Name:         *name,
		DisplayName:  coalesce(*displayName, *name),
		Title:        coalesce(*title, *name),
		DefaultModel: *defaultModel,
		ToolNames:    splitTools(*toolNames),
		Prompt:       prompt,
	}
	custom = append(custom, cfg)
	if err := agent.SaveWorkspaceAgents(workspaceRoot, custom); err != nil {
		fatal("save agents: %v", err)
	}
}

func cmdAgentRemove(args []string, workspaceRoot string) {
	fs := flag.NewFlagSet("coder agent remove", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: coder agent remove <name>\n")
	}
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	if fs.NArg() != 1 {
		fs.Usage()
		os.Exit(2)
	}
	name := fs.Arg(0)
	custom, err := agent.LoadWorkspaceAgents(workspaceRoot)
	if err != nil {
		fatal("load agents: %v", err)
	}
	if len(custom) == 0 {
		fatal("agent %q not found", name)
	}
	found := false
	out := make([]agent.Config, 0, len(custom))
	for _, cfg := range custom {
		if cfg.Name == name {
			found = true
			continue
		}
		out = append(out, cfg)
	}
	if !found {
		fatal("agent %q not found", name)
	}
	if err := agent.SaveWorkspaceAgents(workspaceRoot, out); err != nil {
		fatal("save agents: %v", err)
	}
}

func splitTools(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func coalesce(first, second string) string {
	if first != "" {
		return first
	}
	return second
}

// isStdinPiped reports whether stdin is connected to something other than a
// terminal (a pipe or a redirect). When true, the CLI will read the prompt
// from stdin if -p wasn't provided.
func isStdinPiped() bool {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) == 0
}

// readStdin drains stdin until EOF and returns its contents. It returns an
// empty string (not an error) for an immediate EOF, so callers can treat
// "empty pipe" and "no pipe" the same.
func readStdin() (string, error) {
	if !isStdinPiped() {
		return "", nil
	}
	var b strings.Builder
	scanner := bufio.NewScanner(os.Stdin)
	// Allow long inputs (e.g. pasted file contents).
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		b.WriteString(scanner.Text())
		b.WriteByte('\n')
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}
	return b.String(), nil
}
