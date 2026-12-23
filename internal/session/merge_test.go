package session

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/tjcoder-labs/cli/internal/client"
)

func ts(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t.UTC().Format(time.RFC3339)
}

func TestMergeTasksKeepsConcurrentEdit(t *testing.T) {
	base := []Task{{ID: "a", Title: "old a", UpdatedAt: ts("2026-01-01T00:00:00Z")}}
	// The connector edited task "a" with a newer UpdatedAt and added "b".
	ours := []Task{
		{ID: "a", Title: "new a", UpdatedAt: ts("2026-01-01T00:01:00Z")},
		{ID: "b", Title: "b", UpdatedAt: ts("2026-01-01T00:02:00Z")},
	}
	got := MergeTasks(base, ours, nil)
	if len(got) != 2 {
		t.Fatalf("got %d tasks, want 2", len(got))
	}
	byID := map[string]Task{}
	for _, x := range got {
		byID[x.ID] = x
	}
	if byID["a"].Title != "new a" {
		t.Errorf("task a = %q, want the newer edit", byID["a"].Title)
	}
	if _, ok := byID["b"]; !ok {
		t.Error("task b was dropped")
	}
}

func TestMergeTasksDeleteStaysDeleted(t *testing.T) {
	// A stale in-memory copy still lists "a"; the tombstone must drop it.
	base := []Task{{ID: "a", Title: "a", UpdatedAt: ts("2026-01-01T00:00:00Z")}}
	deleted := map[string]string{"a": ts("2026-01-01T00:03:00Z")}
	got := MergeTasks(base, base, deleted)
	if len(got) != 0 {
		t.Fatalf("deleted task resurrected: %v", got)
	}
}

func TestMergeTasksDoesNotDropOldTombstone(t *testing.T) {
	// A tombstone older than the item's UpdatedAt means the item was re-created
	// after the delete, so it must survive.
	base := []Task{{ID: "a", Title: "recreated", UpdatedAt: ts("2026-01-01T00:05:00Z")}}
	deleted := map[string]string{"a": ts("2026-01-01T00:03:00Z")}
	got := MergeTasks(base, base, deleted)
	if len(got) != 1 || got[0].ID != "a" {
		t.Fatalf("recreated task dropped: %v", got)
	}
}

func TestMergeMemoriesConcurrentDifferentIDs(t *testing.T) {
	base := []Memory{{ID: "m1", Title: "one", UpdatedAt: ts("2026-01-01T00:00:00Z")}}
	ours := []Memory{{ID: "m2", Title: "two", UpdatedAt: ts("2026-01-01T00:01:00Z")}}
	got := MergeMemories(base, ours, nil)
	if len(got) != 2 {
		t.Fatalf("got %d memories, want 2", len(got))
	}
}

func TestMergeItemsSaveKeepsEditAndHistory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.json")

	// Initial on-disk state: one task and some history (a running TUI's doc).
	initial := State{
		Tasks:   []Task{{ID: "a", Title: "a", UpdatedAt: ts("2026-01-01T00:00:00Z")}},
		History: []client.Message{{Role: "user", Content: "hello"}},
	}
	if err := SaveFile(path, initial); err != nil {
		t.Fatal(err)
	}

	// A connector edits task "a" and adds "b" via its own in-memory state.
	connector := State{
		Tasks: []Task{
			{ID: "a", Title: "a edited", UpdatedAt: ts("2026-01-01T00:02:00Z")},
			{ID: "b", Title: "b", UpdatedAt: ts("2026-01-01T00:03:00Z")},
		},
	}
	if err := MergeItemsSave(path, connector); err != nil {
		t.Fatal(err)
	}

	reloaded, exists, err := LoadFile(path)
	if err != nil || !exists {
		t.Fatalf("load: %v exists=%v", err, exists)
	}
	if len(reloaded.Tasks) != 2 {
		t.Fatalf("got %d tasks, want 2", len(reloaded.Tasks))
	}
	// The connector did not carry history, but the merged save must preserve
	// what was already on disk.
	if len(reloaded.History) != 1 || reloaded.History[0].Content != "hello" {
		t.Fatalf("history lost: %v", reloaded.History)
	}
}

func TestMergeItemsSaveDeleteStaysDeleted(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.json")

	initial := State{Tasks: []Task{{ID: "a", Title: "a", UpdatedAt: ts("2026-01-01T00:00:00Z")}}}
	if err := SaveFile(path, initial); err != nil {
		t.Fatal(err)
	}

	// Connector deletes "a" and records a tombstone.
	connector := State{
		Tasks:        nil,
		DeletedTasks: map[string]string{"a": ts("2026-01-01T00:04:00Z")},
	}
	if err := MergeItemsSave(path, connector); err != nil {
		t.Fatal(err)
	}

	reloaded, _, _ := LoadFile(path)
	if len(reloaded.Tasks) != 0 {
		t.Fatalf("deleted task resurrected: %v", reloaded.Tasks)
	}
}

func TestUnionTombstonesKeepsLater(t *testing.T) {
	a := map[string]string{"x": "2026-01-01T00:00:00Z"}
	b := map[string]string{"x": "2026-01-01T00:01:00Z", "y": "2026-01-01T00:02:00Z"}
	got := UnionTombstones(a, b)
	if got["x"] != "2026-01-01T00:01:00Z" {
		t.Errorf("x = %q, want later time", got["x"])
	}
	if got["y"] == "" {
		t.Error("y missing")
	}
}

func TestSaveMergedKeepsOtherWritersEdits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.json")
	old := ts("2026-01-01T00:00:00Z")
	start := State{Tasks: []Task{{ID: "a", Title: "a", UpdatedAt: old}, {ID: "b", Title: "b", UpdatedAt: old}, {ID: "c", Title: "c", UpdatedAt: old}}}
	if err := SaveFile(path, start); err != nil {
		t.Fatal(err)
	}
	// The connector renames a and deletes c.
	edit := State{Tasks: []Task{{ID: "a", Title: "a2", UpdatedAt: ts("2026-01-02T00:00:00Z")}}, DeletedTasks: MarkDeleted(nil, "c")}
	if err := MergeItemsSave(path, edit); err != nil {
		t.Fatal(err)
	}
	// The TUI, still holding the old list, renames b and saves everything.
	mine := start
	mine.Tasks = []Task{start.Tasks[0], {ID: "b", Title: "b2", UpdatedAt: ts("2026-01-03T00:00:00Z")}, start.Tasks[2]}
	if err := SaveMerged(path, &mine); err != nil {
		t.Fatal(err)
	}
	disk, _, _ := LoadFile(path)
	for _, got := range [][]Task{disk.Tasks, mine.Tasks} {
		if len(got) != 2 || got[0].Title != "a2" || got[1].Title != "b2" {
			t.Fatalf("tasks: %+v", got)
		}
	}
}

func TestMarkDeletedLeavesOlderCopiesAlone(t *testing.T) {
	first := MarkDeleted(nil, "a")
	second := MarkDeleted(first, "b")
	if len(first) != 1 || len(second) != 2 {
		t.Fatalf("%v, %v", first, second)
	}
}
