package tui

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/tjcoder-labs/cli/internal/mcpserver"
	"github.com/tjcoder-labs/cli/internal/releasenotes"
	"github.com/tjcoder-labs/cli/internal/session"
)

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
	fresh := len(notes.Between(last, v))
	if fresh == 0 {
		return
	}
	// The new releases come first; the full history follows, so the user can
	// keep scrolling back through earlier work.
	a.showWhatsNew(notes.Between("", v), fresh, fmt.Sprintf("Updated from %s to %s", last, v))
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
	a.showWhatsNew(rels, 0, "")
}

// showWhatsNew opens the dismissible release-notes pane. Arrow keys and
// PgUp/PgDn scroll; Enter, Esc or q close it. fresh is how many of the
// leading releases are new to this user (0 when the pane is a plain history).
func (a *App) showWhatsNew(rels []releasenotes.Release, fresh int, lead string) {
	view := tview.NewTextView().SetDynamicColors(true).SetWrap(true).SetWordWrap(true)
	view.SetBackgroundColor(a.palette.BgInput)
	view.SetTextColor(a.palette.TextMain)
	fill := func() { view.SetText(a.whatsNewTunnelLine() + whatsNewText(a.palette, rels, fresh, lead)) }
	fill()
	// The tunnel may still be opening behind this pane; it updates in place.
	a.whatsNewRefresh = fill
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
	hint.SetText(fmt.Sprintf("[%s]↑↓ PgUp/PgDn scroll  ·  Enter or Esc close  ·  /whatsnew shows this again[-]", a.palette.HexDim))
	panel := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(view, 0, 1, true).
		AddItem(hint, 1, 0, false)
	panel.SetBackgroundColor(a.palette.BgInput)
	a.showModal("What's new", panel)
}

// whatsNewTunnelLine tops the pane when a tunnel was asked for, so the notes
// do not hide whether this computer is reachable.
func (a *App) whatsNewTunnelLine() string {
	if a.hasMCPTunnelBar() {
		name := mcpserver.SharedComputerName()
		if name == "" {
			return fmt.Sprintf("[%s::b]● MCP tunnel is live[-:-:-]\n\n", a.palette.HexPurple)
		}
		n := tview.Escape(name)
		return fmt.Sprintf("[%s::b]● MCP tunnel is live[-:-:-]  This computer is “%s”. Ask your AI app to work on “%s”.\n\n", a.palette.HexPurple, n, n)
	}
	if a.mcpTunnel != nil || a.startupTunnel != nil {
		return fmt.Sprintf("[%s]○ Opening your MCP tunnel…[-]\n\n", a.palette.HexDim)
	}
	return ""
}

// whatsNewText renders every given release (newest first) from releases.json,
// with a divider between the fresh ones and the earlier history.
func whatsNewText(pal Palette, rels []releasenotes.Release, fresh int, lead string) string {
	var b strings.Builder
	if lead != "" {
		fmt.Fprintf(&b, "[%s]%s[-]\n\n", pal.HexDim, tview.Escape(lead))
	}
	for i, r := range rels {
		if i > 0 {
			b.WriteString("\n")
		}
		if fresh > 0 && i == fresh {
			fmt.Fprintf(&b, "[%s]──── Earlier releases ────[-]\n\n", pal.HexDim)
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
	return b.String()
}
