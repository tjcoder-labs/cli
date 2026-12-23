package session

import (
	"sync"
	"time"
)

// This file holds the merge helpers that let two writers (the interactive TUI
// and a tools-only MCP connector) share one session.json without clobbering
// each other. Every writer loads the document it is about to change, applies
// its edits by id, and writes the merged result, so the on-disk copy is always
// the source of truth for tasks and memories.

// Stamp formats t for UpdatedAt and tombstones. Whole seconds are too coarse:
// two writers can change the same task within one.
func Stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000000000Z07:00") }

// before compares two stamps, with or without fractions of a second.
func before(a, b string) bool {
	ta, errA := time.Parse(time.RFC3339, a)
	tb, errB := time.Parse(time.RFC3339, b)
	if errA != nil || errB != nil {
		return a < b
	}
	return ta.Before(tb)
}

// UnionTombstones merges two id -> deletion-time maps, keeping the later time
// for any id present in both.
func UnionTombstones(a, b map[string]string) map[string]string {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	out := make(map[string]string, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		if !before(v, out[k]) {
			out[k] = v
		}
	}
	return out
}

// MergeTasks merges ours onto base by id. For a given id the entry with the
// later UpdatedAt wins, so a concurrent edit made by the other writer is kept.
// An id whose tombstone time is not before its UpdatedAt is dropped, so a
// delete is never resurrected by a stale copy. Order is base order first, then
// ids that only exist in ours.
func MergeTasks(base, ours []Task, deleted map[string]string) []Task {
	byID := map[string]Task{}
	order := []string{}
	seen := map[string]bool{}
	add := func(t Task) {
		if !seen[t.ID] {
			seen[t.ID] = true
			order = append(order, t.ID)
		}
		if cur, ok := byID[t.ID]; !ok || !before(t.UpdatedAt, cur.UpdatedAt) {
			byID[t.ID] = t
		}
	}
	for _, t := range base {
		add(t)
	}
	for _, t := range ours {
		add(t)
	}
	out := make([]Task, 0, len(order))
	for _, id := range order {
		t := byID[id]
		if ts, ok := deleted[id]; ok && !before(ts, t.UpdatedAt) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// MergeMemories is MergeTasks for memories.
func MergeMemories(base, ours []Memory, deleted map[string]string) []Memory {
	byID := map[string]Memory{}
	order := []string{}
	seen := map[string]bool{}
	add := func(m Memory) {
		if !seen[m.ID] {
			seen[m.ID] = true
			order = append(order, m.ID)
		}
		if cur, ok := byID[m.ID]; !ok || !before(m.UpdatedAt, cur.UpdatedAt) {
			byID[m.ID] = m
		}
	}
	for _, m := range base {
		add(m)
	}
	for _, m := range ours {
		add(m)
	}
	out := make([]Memory, 0, len(order))
	for _, id := range order {
		m := byID[id]
		if ts, ok := deleted[id]; ok && !before(ts, m.UpdatedAt) {
			continue
		}
		out = append(out, m)
	}
	return out
}

// MergeArticles is MergeTasks for articles (no tombstones).
func MergeArticles(base, ours []Article) []Article {
	byID := map[string]Article{}
	order := []string{}
	seen := map[string]bool{}
	add := func(a Article) {
		if !seen[a.ID] {
			seen[a.ID] = true
			order = append(order, a.ID)
		}
		if cur, ok := byID[a.ID]; !ok || !before(a.UpdatedAt, cur.UpdatedAt) {
			byID[a.ID] = a
		}
	}
	for _, a := range base {
		add(a)
	}
	for _, a := range ours {
		add(a)
	}
	out := make([]Article, 0, len(order))
	for _, id := range order {
		out = append(out, byID[id])
	}
	return out
}

// MergeBackgroundJobs merges ours onto base by id, preferring the entry in
// ours (the fresher job record) and appending ids that only exist in ours.
func MergeBackgroundJobs(base, ours []BackgroundJob) []BackgroundJob {
	byID := map[string]BackgroundJob{}
	order := []string{}
	seen := map[string]bool{}
	for _, j := range append(append([]BackgroundJob(nil), base...), ours...) {
		if !seen[j.ID] {
			seen[j.ID] = true
			order = append(order, j.ID)
		}
	}
	for _, j := range base {
		byID[j.ID] = j
	}
	for _, j := range ours {
		byID[j.ID] = j
	}
	out := make([]BackgroundJob, 0, len(order))
	for _, id := range order {
		out = append(out, byID[id])
	}
	return out
}

// MarkDeleted returns tombstones with id deleted now. The map is copied: State
// is passed by value, and older copies must not change.
func MarkDeleted(tombstones map[string]string, id string) map[string]string {
	return UnionTombstones(tombstones, map[string]string{id: Stamp(time.Now())})
}

// MergeItems folds the tasks, memories and articles of disk into dst by id,
// with their tombstones. Nothing else in dst changes.
func MergeItems(dst *State, disk State) {
	dst.DeletedTasks = UnionTombstones(disk.DeletedTasks, dst.DeletedTasks)
	dst.DeletedMemories = UnionTombstones(disk.DeletedMemories, dst.DeletedMemories)
	dst.Tasks = MergeTasks(disk.Tasks, dst.Tasks, dst.DeletedTasks)
	dst.Memories = MergeMemories(disk.Memories, dst.Memories, dst.DeletedMemories)
	dst.Articles = MergeArticles(disk.Articles, dst.Articles)
}

// fileMu keeps one load, merge and save from landing inside another in this
// process: a tool call and the TUI's own save run on different goroutines.
var fileMu sync.Mutex

// MergeItemsSave merges the items and background jobs in state into the
// document at path and saves it. Every other field (history, transcript,
// usage) keeps what is on disk, so a tool never overwrites the conversation.
func MergeItemsSave(path string, state State) error {
	fileMu.Lock()
	defer fileMu.Unlock()
	disk, _, err := LoadFile(path)
	if err != nil {
		return err
	}
	jobs := MergeBackgroundJobs(disk.BackgroundJobs, state.BackgroundJobs)
	merged := disk
	merged.Tasks, merged.Memories, merged.Articles = state.Tasks, state.Memories, state.Articles
	merged.DeletedTasks, merged.DeletedMemories = state.DeletedTasks, state.DeletedMemories
	MergeItems(&merged, disk)
	merged.BackgroundJobs = jobs
	return SaveFile(path, merged)
}

// SaveMerged saves the whole of state to path, after merging in items another
// process has changed there. state keeps the merged result. An unreadable file
// is replaced.
func SaveMerged(path string, state *State) error {
	fileMu.Lock()
	defer fileMu.Unlock()
	if disk, exists, err := LoadFile(path); err == nil && exists {
		MergeItems(state, disk)
	}
	return SaveFile(path, *state)
}
