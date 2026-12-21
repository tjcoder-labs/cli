package tui

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/tjcoder-labs/cli/internal/releasenotes"
	"github.com/tjcoder-labs/cli/internal/session"
)

// whatsNewMaxReleases caps how many releases the pane lists after a big jump.
const whatsNewMaxReleases = 5

// whatsNewSections is the order change groups appear in, matching CHANGELOG.md.
var whatsNewSections = []struct{ key, label string }{
	{"added", "Added"},
	{"changed", "Changed"},
	{"fixed", "Fixed"},
	{"deprecated", "Deprecated"},
	{"removed", "Removed"},
	{"security", "Security"},
}

// maybeShowWhatsNew opens the What's New pane once after an upgrade: when the
// running version is newer than the last one this user saw. A first install
// only records the version, and a dev build shows nothing.
func (a *App) maybeShowWhatsNew() {
	v := strings.TrimPrefix(strings.TrimSpace(a.appVersion), "v")
	if v == "" || v == "dev" {
		return
	}
	last, ok := session.GetLastSeenVersion()
	if !ok {
		_ = session.SetLastSeenVersion(v)
		return
	}
	if releasenotes.Compare(v, last) <= 0 {
		return
	}
	// Don't cover the sign-in form that `coder mcp tunnel` opened; the pane
	// shows on the next launch instead.
	if a.startupTunnel != nil && a.startupTunnel.waitingLogin {
		return
	}
	_ = session.SetLastSeenVersion(v)
	notes, err := releasenotes.Embedded()
	if err != nil {
		return
	}
	rels := notes.Between(last, v)
	if len(rels) == 0 {
		return
	}
	a.showWhatsNew(rels, fmt.Sprintf("Updated from %s to %s", last, v))
}

// handleWhatsNewCommand is /whatsnew [version]: the release history up to
// and including the given version, newest first. With no version it shows
// everything up to the running version, so it reaches back past the most
// recent release rather than stopping at it.
func (a *App) handleWhatsNewCommand(parts []string) {
	v := strings.TrimPrefix(strings.TrimSpace(a.appVersion), "v")
	if len(parts) > 1 {
		v = strings.TrimPrefix(strings.TrimSpace(parts[1]), "v")
	}
	notes, err := releasenotes.Embedded()
	if err != nil {
		a.appendActivity("No release notes are bundled with this build.")
		return
	}
	rels := notes.Between("", v)
	if len(rels) == 0 {
		// An unknown or older-than-anything version yields nothing; fall back
		// to the running version's history so the pane is still useful.
		rels = notes.Between("", strings.TrimPrefix(strings.TrimSpace(a.appVersion), "v"))
	}
	if len(rels) == 0 {
		a.appendActivity("No release notes are bundled with this build.")
		return
	}
	a.showWhatsNew(rels, "")
}

// showWhatsNew opens the dismissible release-notes pane. Arrow keys and
// PgUp/PgDn scroll; Enter, Esc or q close it.
func (a *App) showWhatsNew(rels []releasenotes.Release, lead string) {
	view := tview.NewTextView().SetDynamicColors(true).SetWrap(true).SetWordWrap(true)
	view.SetBackgroundColor(a.palette.BgInput)
	view.SetTextColor(a.palette.TextMain)
	view.SetText(whatsNewText(a.palette, rels, lead))
	view.ScrollToBeginning()
	view.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyEscape || ev.Key() == tcell.KeyEnter || (ev.Key() == tcell.KeyRune && ev.Rune() == 'q') {
			a.closeModal()
			return nil
		}
		return ev
	})
	hint := tview.NewTextView().SetDynamicColors(true)
	hint.SetBackgroundColor(a.palette.BgInput)
	hint.SetText(fmt.Sprintf("[%s]↑↓ scroll  ·  Enter or Esc close  ·  /whatsnew shows this again[-]", a.palette.HexDim))
	panel := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(view, 0, 1, true).
		AddItem(hint, 1, 0, false)
	panel.SetBackgroundColor(a.palette.BgInput)
	a.showModal("What's new", panel)
}

// whatsNewText renders releases (newest first) from releases.json.
func whatsNewText(pal Palette, rels []releasenotes.Release, lead string) string {
	var b strings.Builder
	if lead != "" {
		fmt.Fprintf(&b, "[%s]%s[-]\n\n", pal.HexDim, tview.Escape(lead))
	}
	shown := rels
	if len(shown) > whatsNewMaxReleases {
		shown = shown[:whatsNewMaxReleases]
	}
	for i, r := range shown {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "[%s::b]%s[-:-:-]  [%s]%s[-]\n", pal.HexPurple, tview.Escape(r.Version), pal.HexDim, tview.Escape(r.Date))
		if r.Title != "" {
			fmt.Fprintf(&b, "[::b]%s[::-]\n", tview.Escape(r.Title))
		}
		if r.Summary != "" {
			fmt.Fprintf(&b, "%s\n", tview.Escape(r.Summary))
		}
		if r.RequiresRestart {
			fmt.Fprintf(&b, "[%s]Restart running sessions to pick this up.[-]\n", pal.HexAlert)
		}
		for _, sec := range whatsNewSections {
			items := r.Changes[sec.key]
			if len(items) == 0 {
				continue
			}
			fmt.Fprintf(&b, "\n[%s]%s[-]\n", pal.HexLavender, sec.label)
			for _, it := range items {
				mark := "•"
				if it.Breaking {
					mark = fmt.Sprintf("[%s]breaking[-]", pal.HexAlert)
				}
				fmt.Fprintf(&b, "  %s %s\n", mark, tview.Escape(it.Text))
				for _, c := range it.Commands {
					fmt.Fprintf(&b, "      [%s]%s[-]\n", pal.HexPurple, tview.Escape(c))
				}
			}
		}
		for _, n := range r.Notes {
			fmt.Fprintf(&b, "\n[%s]%s[-]\n", pal.HexDim, tview.Escape(n))
		}
	}
	if extra := len(rels) - len(shown); extra > 0 {
		fmt.Fprintf(&b, "\n[%s]…and %d earlier release(s). Full history: CHANGELOG.md[-]\n", pal.HexDim, extra)
	}
	return b.String()
}
