package tui

import (
	"strings"
	"testing"

	"github.com/rivo/tview"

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
