package session

// This file holds the merge helpers that let two writers (the interactive TUI
// and a tools-only MCP connector) share one session.json without clobbering
// each other. Every writer loads the document it is about to change, applies
// its edits by id, and writes the merged result, so the on-disk copy is always
// the source of truth for tasks and memories.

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
		if v > out[k] {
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
		if cur, ok := byID[t.ID]; !ok || t.UpdatedAt >= cur.UpdatedAt {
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
		if ts, ok := deleted[id]; ok && ts >= t.UpdatedAt {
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
		if cur, ok := byID[m.ID]; !ok || m.UpdatedAt >= cur.UpdatedAt {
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
		if ts, ok := deleted[id]; ok && ts >= m.UpdatedAt {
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
		if cur, ok := byID[a.ID]; !ok || a.UpdatedAt >= cur.UpdatedAt {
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

// MergeItemsSave reloads the session document at path and merges the tracked
// slices in state onto it by id: tasks, memories, articles and background
// jobs, plus the task and memory tombstones. Every other field (history,
// transcript, reasoning, activity, usage) is preserved from disk, so a
// tools-only writer never clobbers the conversation or another process's
// edits. It writes the merged document back atomically.
func MergeItemsSave(path string, state State) error {
	disk, exists, err := LoadFile(path)
	if err != nil {
		return err
	}
	base := State{}
	if exists {
		base = disk
	}
	deletedTasks := UnionTombstones(base.DeletedTasks, state.DeletedTasks)
	deletedMemories := UnionTombstones(base.DeletedMemories, state.DeletedMemories)
	base.Tasks = MergeTasks(base.Tasks, state.Tasks, deletedTasks)
	base.Memories = MergeMemories(base.Memories, state.Memories, deletedMemories)
	base.DeletedTasks = deletedTasks
	base.DeletedMemories = deletedMemories
	base.Articles = MergeArticles(base.Articles, state.Articles)
	base.BackgroundJobs = MergeBackgroundJobs(base.BackgroundJobs, state.BackgroundJobs)
	return SaveFile(path, base)
}
