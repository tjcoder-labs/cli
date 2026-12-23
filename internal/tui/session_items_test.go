package tui

import (
	"testing"

	"github.com/tjcoder-labs/cli/internal/session"
	"github.com/tjcoder-labs/cli/internal/tasks"
)

// Task edits made by the MCP connector survive the TUI's own save, reach disk
// at once, and a delete stays deleted.
func TestConnectorTaskEditsSurviveATUISave(t *testing.T) {
	a, _ := startSimApp(t)
	onLoop(t, a, func() {
		a.workspaceRoot = t.TempDir()
		for _, title := range []string{"one", "two"} {
			r, err := tasks.NewStore().Create(a.sessionState, tasks.CreateInput{Title: title})
			if err != nil {
				t.Fatal(err)
			}
			a.sessionState = r.State
		}
		if err := a.saveSession(); err != nil {
			t.Fatal(err)
		}
		// Another process: its own copy of the state.
		other, _, _ := session.Load(a.workspaceRoot)
		tool := a.manageItemsFor(&other, a.workspaceRoot)
		if _, err := tool.Call(map[string]any{"action": "update", "type": "task", "title": "one", "data": map[string]any{"title": "renamed"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := tool.Call(map[string]any{"action": "delete", "type": "task", "title": "two"}); err != nil {
			t.Fatal(err)
		}
		if err := a.saveSession(); err != nil {
			t.Fatal(err)
		}
		disk, _, _ := session.Load(a.workspaceRoot)
		for _, got := range [][]session.Task{disk.Tasks, a.sessionState.Tasks} {
			if len(got) != 1 || got[0].Title != "renamed" {
				t.Fatalf("tasks: %+v", got)
			}
		}
	})
}
