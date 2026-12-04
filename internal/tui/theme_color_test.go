package tui

import (
	"strings"
	"testing"

	"github.com/rivo/tview"

	"github.com/tjcoder-labs/cli/internal/client"
	"github.com/tjcoder-labs/cli/internal/render"
	"github.com/tjcoder-labs/cli/internal/theme"
)

// TestPurpleTranscriptUsesBaselinePrimary locks the user bubble and
// assistant label to the typed purple primary so a theme change cannot
// silently alter the default look.
func TestPurpleTranscriptUsesBaselinePrimary(t *testing.T) {
	theme.SetCurrent(theme.Purple())
	app := &App{
		transcript: tview.NewTextView(),
		palette:    darkPalette(),
	}
	if app.palette.HexPurple != theme.DefaultPrimary {
		t.Fatalf("purple primary = %s, want %s", app.palette.HexPurple, theme.DefaultPrimary)
	}
	app.appendUserMessage("hello")
	got := app.transcript.GetText(false)
	if !strings.Contains(got, "["+theme.DefaultPrimary+":"+theme.DefaultPrimary) &&
		!strings.Contains(strings.ToUpper(got), "["+theme.DefaultPrimary) {
		// renderUserMessage uses HexPurple which is Primary; accept either case.
		if !strings.Contains(strings.ToUpper(got), strings.ToUpper(theme.DefaultPrimary)) {
			t.Fatalf("user bubble missing baseline primary %s:\n%s", theme.DefaultPrimary, got)
		}
	}
}

// TestPurpleMarkdownUsesThemeRoles ensures markdown colorization is
// driven by the theme, and purple headings use the baseline Bright.
func TestPurpleMarkdownUsesThemeRoles(t *testing.T) {
	th := theme.Purple()
	out := render.Markdown("# Title\n\n`code`", th, render.Options{})
	if !strings.Contains(strings.ToUpper(out), strings.ToUpper(th.Bright)) {
		t.Fatalf("heading missing Bright %s:\n%s", th.Bright, out)
	}
	if !strings.Contains(strings.ToUpper(out), strings.ToUpper(th.Soft)) {
		t.Fatalf("code span missing Soft %s:\n%s", th.Soft, out)
	}
}

// TestThemeSwitchRestylesExistingTranscript is the regression test for
// stale bubble and label colours after /themes: switching the theme
// must redraw already-rendered turns from stored entry data using the
// new palette, without a new message or a restart.
func TestThemeSwitchRestylesExistingTranscript(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	prev := theme.Current()
	t.Cleanup(func() { theme.SetCurrent(prev) })

	theme.SetCurrent(theme.Purple())
	app := &App{
		transcript:     tview.NewTextView(),
		reasoning:      tview.NewTextView(),
		activity:       tview.NewTextView(),
		header:         tview.NewTextView(),
		footer:         tview.NewTextView(),
		palette:        darkPalette(),
		assistantState: "replied",
		history: []client.Message{
			{Role: "user", Content: "hello kawaii"},
			{Role: "assistant", Content: "hi there, a `code` span"},
		},
	}
	app.renderTranscriptFromEntries(app.transcriptEntries())
	before := app.transcript.GetText(false)
	purple := theme.Purple().Primary
	if !strings.Contains(strings.ToUpper(before), strings.ToUpper(purple)) {
		t.Fatalf("precondition: purple primary %s missing:\n%s", purple, before)
	}
	if !strings.Contains(before, "hello kawaii") {
		t.Fatalf("precondition: user text missing:\n%s", before)
	}

	app.applyTheme("kawaii")
	after := app.transcript.GetText(false)
	kaw := theme.Kawaii()
	if strings.Contains(strings.ToUpper(after), strings.ToUpper(purple)) {
		t.Fatalf("stale purple primary still in transcript:\n%s", after)
	}
	if !strings.Contains(strings.ToUpper(after), strings.ToUpper(kaw.Primary)) {
		t.Fatalf("kawaii primary %s missing after switch:\n%s", kaw.Primary, after)
	}
	if !strings.Contains(after, "hello kawaii") || !strings.Contains(after, "hi there") {
		t.Fatalf("message text lost after theme switch:\n%s", after)
	}
	if !strings.Contains(strings.ToUpper(after), strings.ToUpper(kaw.Soft)) {
		t.Fatalf("kawaii soft (code span) %s missing after switch:\n%s", kaw.Soft, after)
	}
	if theme.ActiveName() != "kawaii" {
		t.Fatalf("theme name not persisted: %q", theme.ActiveName())
	}
}

// TestKawaiiUserBubbleUsesReadableFill locks the kawaii user bubble to
// a dark BgInput fill so body text is not painted on the light blush
// primary.
func TestKawaiiUserBubbleUsesReadableFill(t *testing.T) {
	prev := theme.Current()
	t.Cleanup(func() { theme.SetCurrent(prev) })
	theme.SetCurrent(theme.Kawaii())

	kaw := theme.Kawaii()
	app := &App{
		transcript: tview.NewTextView(),
		palette:    paletteFromTheme(kaw),
	}
	got := app.renderUserMessage("hello kawaii")
	fill := kaw.BgInput
	fg := kaw.Text
	if !strings.Contains(got, "["+fg+":"+fill+":b]") {
		t.Fatalf("kawaii bubble should be text on BgInput, got:\n%s", got)
	}
	if strings.Contains(got, ":"+kaw.Primary+":b]") || strings.Contains(got, ":"+kaw.Primary+":-]") {
		t.Fatalf("kawaii bubble still uses Primary as fill:\n%s", got)
	}
	if !strings.Contains(got, "hello kawaii") {
		t.Fatalf("message text missing:\n%s", got)
	}
}

// TestPurpleUserBubbleKeepsPrimaryFill is the counterpart: a theme
// whose primary is dark enough still gets the historic accent fill.
func TestPurpleUserBubbleKeepsPrimaryFill(t *testing.T) {
	prev := theme.Current()
	t.Cleanup(func() { theme.SetCurrent(prev) })
	theme.SetCurrent(theme.Purple())

	app := &App{
		transcript: tview.NewTextView(),
		palette:    darkPalette(),
	}
	got := app.renderUserMessage("hello purple")
	if !strings.Contains(got, "["+app.palette.HexWhite+":"+app.palette.HexPurple+":b]") {
		t.Fatalf("purple bubble should keep white on Primary, got:\n%s", got)
	}
}
