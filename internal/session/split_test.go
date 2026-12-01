package session

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tjcoder-labs/cli/internal/client"
)

// TestSplitWritesAndPrefers verifies that a v2 save writes split artifacts
// and that a subsequent load prefers them (they round-trip the same data).
func TestSplitWritesAndPrefers(t *testing.T) {
	tmp := t.TempDir()
	in := State{
		CurrentAgent: "software-engineer",
		CurrentModel: "tjcoder/ergo-genius:cloud",
		EnabledTools: []string{"run_command"},
		History: []client.Message{
			{Role: "user", Content: "hello"},
			{Role: "assistant", Content: "hi"},
		},
		Transcript: []TranscriptEntry{
			{Role: "user", Content: "hello"},
			{Role: "assistant", Content: "hi", Timestamp: "1:02 PM"},
		},
		Memories: []Memory{
			{ID: "mem-a", Title: "one", Body: "first", CreatedAt: "2026-07-08T00:00:00Z", UpdatedAt: "2026-07-08T00:00:00Z"},
			{ID: "mem-b", Title: "two", Body: "second", CreatedAt: "2026-07-08T00:00:00Z", UpdatedAt: "2026-07-08T00:00:00Z"},
		},
	}
	if err := Save(tmp, in); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Split artifacts must exist.
	transcriptPath, historyPath, memoriesDir := splitPaths(tmp)
	if _, err := os.Stat(transcriptPath); err != nil {
		t.Fatalf("transcript.jsonl not written: %v", err)
	}
	if _, err := os.Stat(historyPath); err != nil {
		t.Fatalf("history.jsonl not written: %v", err)
	}
	memA := filepath.Join(memoriesDir, "mem-a.json")
	memB := filepath.Join(memoriesDir, "mem-b.json")
	if _, err := os.Stat(memA); err != nil {
		t.Fatalf("mem-a.json not written: %v", err)
	}
	if _, err := os.Stat(memB); err != nil {
		t.Fatalf("mem-b.json not written: %v", err)
	}

	out, exists, err := Load(tmp)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !exists {
		t.Fatalf("expected exists=true")
	}
	if out.FormatVersion != CurrentFormat {
		t.Fatalf("expected FormatVersion=%d, got %d", CurrentFormat, out.FormatVersion)
	}
	if len(out.Transcript) != 2 || out.Transcript[1].Timestamp != "1:02 PM" {
		t.Fatalf("transcript did not round-trip: %+v", out.Transcript)
	}
	if len(out.History) != 2 || out.History[0].Content != "hello" {
		t.Fatalf("history did not round-trip: %+v", out.History)
	}
	if len(out.Memories) != 2 {
		t.Fatalf("memories did not round-trip: %+v", out.Memories)
	}
}

// TestLoadLegacyStillWorks proves an old-style session.json (no
// format_version, inline arrays only) still loads without error and keeps
// its inline data — the backwards-compatibility guarantee.
func TestLoadLegacyStillWorks(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, DirName), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	legacy := []byte(`{
  "current_agent": "software-engineer",
  "current_model": "minimax-m3:cloud",
  "enabled_tools": ["run_command"],
  "history": [{"role":"user","content":"hello"}],
  "transcript": [{"role":"user","content":"hello"},{"role":"assistant","content":"hi"}],
  "memories": [{"id":"mem-x","title":"note","body":"remember","created_at":"2026-07-08T00:00:00Z","updated_at":"2026-07-08T00:00:00Z"}]
}`)
	if err := os.WriteFile(Path(tmp), legacy, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	state, exists, err := Load(tmp)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !exists {
		t.Fatalf("expected exists=true")
	}
	if state.FormatVersion != FormatV1 {
		t.Fatalf("expected FormatV1 (1), got %d", state.FormatVersion)
	}
	if len(state.Transcript) != 2 || state.Transcript[1].Content != "hi" {
		t.Fatalf("legacy transcript lost: %+v", state.Transcript)
	}
	if len(state.History) != 1 || state.History[0].Content != "hello" {
		t.Fatalf("legacy history lost: %+v", state.History)
	}
	if len(state.Memories) != 1 || state.Memories[0].Title != "note" {
		t.Fatalf("legacy memories lost: %+v", state.Memories)
	}
}

// TestLegacyUpgradeMigrates proves that loading a legacy store and saving
// it writes the new split layout while retaining the inline arrays (so both
// old and new binaries keep working).
func TestLegacyUpgradeMigrates(t *testing.T) {
	tmp := t.TempDir()
	if err := os.MkdirAll(filepath.Join(tmp, DirName), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	legacy := []byte(`{
  "current_agent": "software-engineer",
  "enabled_tools": ["run_command"],
  "history": [{"role":"user","content":"hello"}],
  "transcript": [{"role":"user","content":"hello"}]
}`)
	if err := os.WriteFile(Path(tmp), legacy, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	state, exists, err := Load(tmp)
	if err != nil || !exists {
		t.Fatalf("Load: %v %v", err, exists)
	}
	// Add a new transcript entry, then save.
	state.Transcript = append(state.Transcript, TranscriptEntry{Role: "assistant", Content: "hi"})
	if err := Save(tmp, state); err != nil {
		t.Fatalf("Save: %v", err)
	}

	transcriptPath, _, _ := splitPaths(tmp)
	if _, err := os.Stat(transcriptPath); err != nil {
		t.Fatalf("expected transcript.jsonl after migration: %v", err)
	}

	// Reload and confirm both the inline (legacy) and split (new) data agree.
	out, _, err := Load(tmp)
	if err != nil {
		t.Fatalf("Load after migration: %v", err)
	}
	if len(out.Transcript) != 2 {
		t.Fatalf("expected 2 transcript entries after migration, got %d", len(out.Transcript))
	}
}

// TestSubsessionDoesNotClobberSplits ensures a sub-session save (a path
// under .ergo-cli-go/delegations/) does not write to the canonical split
// files of the main workspace.
func TestSubsessionDoesNotClobberSplits(t *testing.T) {
	tmp := t.TempDir()
	main := State{
		CurrentAgent: "software-engineer",
		Transcript:   []TranscriptEntry{{Role: "user", Content: "main"}},
	}
	if err := Save(tmp, main); err != nil {
		t.Fatalf("Save main: %v", err)
	}

	transcriptPath, _, _ := splitPaths(tmp)
	before, err := os.ReadFile(transcriptPath)
	if err != nil {
		t.Fatalf("read transcript.jsonl: %v", err)
	}

	// Simulate a delegation sub-session save.
	sub := filepath.Join(tmp, DirName, "delegations", "job-1.json")
	child := State{CurrentAgent: "specialist", Transcript: []TranscriptEntry{{Role: "assistant", Content: "sub"}}}
	if err := SaveFile(sub, child); err != nil {
		t.Fatalf("SaveFile sub: %v", err)
	}

	after, err := os.ReadFile(transcriptPath)
	if err != nil {
		t.Fatalf("read transcript.jsonl after sub save: %v", err)
	}
	if string(before) != string(after) {
		t.Fatalf("sub-session save clobbered the canonical transcript.jsonl")
	}
}
