package tui

import (
	"strings"
	"testing"

	"github.com/rivo/tview"
	"github.com/tjcoder-labs/cli/internal/releasenotes"
	"github.com/tjcoder-labs/cli/internal/session"
)

func TestWhatsNewShowsOnceAfterUpgrade(t *testing.T) {
	mcpNoLogin(t)
	a, _ := startSimApp(t)
	latest, ok := releasenotes.Latest()
	if !ok {
		t.Skip("no bundled release notes")
	}
	onLoop(t, a, func() {
		a.appVersion = latest.Version
		if a.leftPane != nil {
			a.closeModal()
		}
		// Upgrade from an older version: the pane opens once.
		_ = session.SetLastSeenVersion("0.0.1")
		a.maybeShowWhatsNew()
		if a.leftPane == nil {
			t.Fatal("upgrade should open the pane")
		}
		if v, _ := session.GetLastSeenVersion(); v != latest.Version {
			t.Fatalf("seen version not updated: %q", v)
		}
		a.closeModal()
		a.maybeShowWhatsNew()
		if a.leftPane != nil {
			t.Fatal("pane should not open twice for the same version")
		}

		// /whatsnew reopens it on demand.
		a.handleWhatsNewCommand([]string{"/whatsnew"})
		if a.leftPane == nil {
			t.Fatal("/whatsnew should open the pane")
		}
		a.closeModal()
	})
}

func TestWhatsNewTextListsReleaseNotes(t *testing.T) {
	a := newTestApp(t)
	rels := []releasenotes.Release{{
		Version: "9.9.9", Date: "2026-12-20", Title: "A [title]", Summary: "Summary text.",
		Changes: map[string][]releasenotes.Item{
			"added": {{Text: "New thing", Commands: []string{"coder mcp tunnel"}}},
			"fixed": {{Text: "Old bug", Breaking: true}},
		},
	}}
	got := whatsNewText(a.palette, rels, 1, "Updated from 9.9.8 to 9.9.9")
	for _, want := range []string{"9.9.9", "A [title[]", "Summary text.", "Added", "New thing", "coder mcp tunnel", "Fixed", "Old bug", "breaking", "Updated from 9.9.8"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Index(got, "Added") > strings.Index(got, "Fixed") {
		t.Error("sections out of order")
	}
}

func TestWhatsNewFirstInstallOnlyRecords(t *testing.T) {
	mcpNoLogin(t)
	if _, ok := session.GetLastSeenVersion(); ok {
		t.Skip("prefs not isolated")
	}
	a := newTestApp(t)
	a.appVersion = "1.2.3"
	a.maybeShowWhatsNew()
	if a.leftPane != nil {
		t.Fatal("first install should not open the pane")
	}
	if v, _ := session.GetLastSeenVersion(); v != "1.2.3" {
		t.Fatalf("first install not recorded: %q", v)
	}
}

func TestWhatsNewCommandShowsHistory(t *testing.T) {
	mcpNoLogin(t)
	notes, err := releasenotes.Embedded()
	if err != nil || len(notes.Releases) < 2 {
		t.Skip("need at least two bundled releases")
	}
	a := newTestApp(t)
	latest := notes.Releases[0]
	prev := notes.Releases[1].Version
	a.appVersion = latest.Version
	a.handleWhatsNewCommand([]string{"/whatsnew"})
	if a.leftPane == nil {
		t.Fatal("/whatsnew should open the pane")
	}
	// The pane text must mention the previous release too, not just the latest.
	if flex, ok := a.leftPane.(*tview.Flex); ok && flex.GetItemCount() > 0 {
		if view, ok2 := flex.GetItem(0).(*tview.TextView); ok2 && !strings.Contains(view.GetText(false), prev) {
			t.Fatalf("history pane missing previous release %q", prev)
		}
	}
}

// After an upgrade the pane leads with the new releases and then keeps going
// through every earlier one, newest first, each with its date.
func TestWhatsNewTextShowsFullHistoryNewestFirst(t *testing.T) {
	notes, err := releasenotes.Embedded()
	if err != nil || len(notes.Releases) < 7 {
		t.Skip("need several bundled releases")
	}
	a := newTestApp(t)
	rels := notes.Between("", notes.Releases[0].Version)
	got := whatsNewText(a.palette, rels, 2, "")
	last := -1
	for _, r := range rels {
		at := strings.Index(got, "::b]"+r.Version+"[-:-:-]")
		if at <= last {
			t.Fatalf("release %s missing or out of order", r.Version)
		}
		if !strings.Contains(got[at:min(at+120, len(got))], r.Date) {
			t.Errorf("release %s has no date beside it", r.Version)
		}
		last = at
	}
	div := strings.Index(got, "Earlier releases")
	if div < strings.Index(got, rels[1].Version) || div > strings.Index(got, "::b]"+rels[2].Version) {
		t.Error("divider should sit between the new and the earlier releases")
	}
	if strings.Contains(whatsNewText(a.palette, rels, 0, ""), "Earlier releases") {
		t.Error("plain history should have no divider")
	}
}
