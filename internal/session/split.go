// Package session owns the on-disk schema for a coder-cli workspace
// session. This file implements the version-2 "split" layout that moves
// high-churn append-only data (transcript, history) and durable memories
// out of session.json into git-merge-friendly files:
//
//	.ergo-cli-go/transcript.jsonl   (one JSON object per line)
//	.ergo-cli-go/history.jsonl      (one JSON object per line)
//	.ergo-cli-go/memories/<id>.json (one durable memory per file)
//
// session.json shrinks to a small index (session id, model/agent, tasks,
// reminders-adjacent scalars, usage, etc.).
//
// Backward compatibility is preserved by dual-writing: session.json still
// carries the inline transcript/history/memories arrays so an OLDER binary
// that predates this schema continues to load them without error or data
// loss. A NEWER binary, on load, prefers the split files when they are
// present and falls back to the inline arrays otherwise. The on-disk
// format_version field lets a future cutover drop the dual-write and stop
// churning session.json on every turn.
package session

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/tjcoder-labs/cli/internal/client"
)

// Format versions for the on-disk session layout.
const (
	// FormatV1 is the legacy single-file layout: transcript, history, and
	// memories are all inline arrays in session.json.
	FormatV1 = 1
	// FormatV2 splits transcript/history into JSONL files and memories into
	// per-ID files, while still mirroring them inline for old binaries.
	FormatV2 = 2
	// CurrentFormat is what Save writes.
	CurrentFormat = FormatV2
)

const (
	transcriptFileName = "transcript.jsonl"
	historyFileName    = "history.jsonl"
	memoriesDirName    = "memories"
)

// splitPaths returns the absolute paths of the split artifacts for a
// workspace root (the directory that contains .ergo-cli-go/).
func splitPaths(root string) (transcript, history, memories string) {
	base := filepath.Join(root, DirName)
	return filepath.Join(base, transcriptFileName),
		filepath.Join(base, historyFileName),
		filepath.Join(base, memoriesDirName)
}

// rootFromSessionPath recovers the workspace root from a session.json path
// (<root>/.ergo-cli-go/session.json) so split files can be co-located even
// when Save is called through SaveFile. It also handles nested paths such as
// <root>/.ergo-cli-go/delegations/<id>.json by walking up to the directory
// whose child is .ergo-cli-go and returning that directory's parent.
func rootFromSessionPath(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	dir := filepath.Dir(abs)
	for {
		if filepath.Base(dir) == DirName {
			return filepath.Dir(dir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			// No .ergo-cli-go segment found; fall back to two levels up
			// (matches the historical session.json layout).
			return filepath.Dir(filepath.Dir(abs))
		}
		dir = parent
	}
}

// writeSplitFiles writes the split artifacts for the given state. It is
// called by Save after the inline session.json is written. It never fails
// the overall save: split artifacts are an optimization, and a failure to
// write them leaves session.json (and its inline arrays) intact, so the
// next load still reads a coherent store.
func writeSplitFiles(root string, state State) {
	transcriptPath, historyPath, memoriesDir := splitPaths(root)

	if err := writeJSONL(transcriptPath, entriesToLines(state.Transcript)); err != nil {
		// Non-fatal: inline arrays remain authoritative.
		_ = err
	}
	if err := writeJSONL(historyPath, messagesToLines(state.History)); err != nil {
		_ = err
	}
	writeMemoryFiles(memoriesDir, state.Memories)
}

// entriesToLines serialises transcript entries into JSONL lines.
func entriesToLines(entries []TranscriptEntry) [][]byte {
	lines := make([][]byte, 0, len(entries))
	for _, e := range entries {
		b, err := json.Marshal(e)
		if err != nil {
			continue
		}
		lines = append(lines, b)
	}
	return lines
}

// messagesToLines serialises history messages into JSONL lines.
func messagesToLines(msgs []client.Message) [][]byte {
	lines := make([][]byte, 0, len(msgs))
	for _, m := range msgs {
		b, err := json.Marshal(m)
		if err != nil {
			continue
		}
		lines = append(lines, b)
	}
	return lines
}

// writeJSONL atomically writes a slice of already-serialised JSON lines to
// path (temp + rename), one object per line. A nil/empty slice writes an
// empty file so a cleared transcript is still represented.
func writeJSONL(path string, lines [][]byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".split-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	w := bufio.NewWriter(tmp)
	for _, line := range lines {
		if _, err := w.Write(line); err != nil {
			w.Flush()
			tmp.Close()
			os.Remove(tmpName)
			return err
		}
		if err := w.WriteByte('\n'); err != nil {
			w.Flush()
			tmp.Close()
			os.Remove(tmpName)
			return err
		}
	}
	if err := w.Flush(); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, path)
}

// writeMemoryFiles writes one durable memory per file under memoriesDir,
// keyed by the memory's ID. It removes stale files for memories that no
// longer exist so a deleted memory does not resurrect on the next load.
func writeMemoryFiles(memoriesDir string, memories []Memory) {
	if err := os.MkdirAll(memoriesDir, 0o700); err != nil {
		return
	}
	live := make(map[string]bool, len(memories))
	for _, m := range memories {
		if m.ID == "" {
			continue
		}
		live[m.ID] = true
		data, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			continue
		}
		path := filepath.Join(memoriesDir, m.ID+".json")
		writeFileAtomic(path, data)
	}
	// Prune orphaned files.
	entries, err := os.ReadDir(memoriesDir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		id := e.Name()
		if len(id) > 5 && filepath.Ext(id) == ".json" {
			id = id[:len(id)-5]
		}
		if !live[id] {
			_ = os.Remove(filepath.Join(memoriesDir, e.Name()))
		}
	}
}

func writeFileAtomic(path string, data []byte) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".mem-*.tmp")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		os.Remove(tmpName)
		return
	}
	_ = os.Rename(tmpName, path)
}

// readSplitFiles merges split artifacts into state when they are present.
// Split files are preferred over the inline arrays (they are newer), but
// their absence is not an error: the inline arrays remain authoritative for
// stores written by old binaries. Called by Load after the inline decode.
func readSplitFiles(root string, state *State) {
	transcriptPath, historyPath, memoriesDir := splitPaths(root)

	if entries, ok := readTranscriptJSONL(transcriptPath); ok {
		state.Transcript = entries
	}
	if msgs, ok := readHistoryJSONL(historyPath); ok {
		state.History = msgs
	}
	if mems, ok := readMemoryFiles(memoriesDir); ok {
		state.Memories = mems
	}
}

// readTranscriptJSONL reads transcript.jsonl; ok is false when the file is
// absent (caller keeps the inline array).
func readTranscriptJSONL(path string) ([]TranscriptEntry, bool) {
	lines, ok := readJSONLLines(path)
	if !ok {
		return nil, false
	}
	entries := make([]TranscriptEntry, 0, len(lines))
	for _, line := range lines {
		var e TranscriptEntry
		if err := json.Unmarshal(line, &e); err != nil {
			continue
		}
		entries = append(entries, e)
	}
	return entries, true
}

// readHistoryJSONL reads history.jsonl; ok is false when absent.
func readHistoryJSONL(path string) ([]client.Message, bool) {
	lines, ok := readJSONLLines(path)
	if !ok {
		return nil, false
	}
	msgs := make([]client.Message, 0, len(lines))
	for _, line := range lines {
		var m client.Message
		if err := json.Unmarshal(line, &m); err != nil {
			continue
		}
		msgs = append(msgs, m)
	}
	return msgs, true
}

// readJSONLLines returns the non-empty lines of a JSONL file; ok is false
// when the file does not exist.
func readJSONLLines(path string) ([][]byte, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	var lines [][]byte
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		lines = append(lines, append([]byte(nil), line...))
	}
	return lines, true
}

// readMemoryFiles reads all memories/<id>.json files; ok is false when the
// directory is missing or empty (caller keeps the inline array). A present
// but unreadable directory is treated as absent so a partial write cannot
// silently drop memories.
func readMemoryFiles(memoriesDir string) ([]Memory, bool) {
	entries, err := os.ReadDir(memoriesDir)
	if err != nil {
		return nil, false
	}
	var mems []Memory
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(memoriesDir, e.Name()))
		if err != nil {
			continue
		}
		var m Memory
		if err := json.Unmarshal(data, &m); err != nil {
			continue
		}
		mems = append(mems, m)
	}
	if len(mems) == 0 {
		return nil, false
	}
	return mems, true
}

// ensureFormatVersion reports the format version of a decoded state,
// defaulting to FormatV1 for stores that predate the field.
func ensureFormatVersion(v int) int {
	if v <= 0 {
		return FormatV1
	}
	return v
}

var _ = fmt.Sprintf // keep fmt imported while split helpers evolve
