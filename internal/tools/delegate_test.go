package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tjcoder-labs/cli/internal/agent"
	"github.com/tjcoder-labs/cli/internal/client"
	"github.com/tjcoder-labs/cli/internal/session"
)

type delegationTestRunner struct {
	state         *session.State
	err           error
	sawHistory    int
	sawTranscript int
}

func (r *delegationTestRunner) RunDelegation(_ context.Context, state *session.State, _ string, specialist agent.Config, history []client.Message) ([]client.Message, error) {
	r.state = state
	// Capture the isolation at call time: the specialist must receive no
	// coordinator history or transcript, and no delegate/collect tools.
	r.sawHistory = len(history)
	r.sawTranscript = len(state.Transcript)
	state.Tasks = append(state.Tasks, session.Task{ID: "specialist-task", Title: "Report verified"})
	state.Memories = append(state.Memories, session.Memory{ID: "specialist-memory", Title: "Durable finding"})
	return []client.Message{{Role: "assistant", Content: "Outcome: completed\nArtifacts: report.go\nUnresolved: none"}}, r.err
}

func TestDelegationToolReturnsImmediatelyAndCollects(t *testing.T) {
	root := t.TempDir()
	state := session.State{History: []client.Message{{Role: "user", Content: "private coordinator context"}}}
	runner := &delegationTestRunner{}
	hub := &delegationHub{records: map[string]*delegationRecord{}}
	env := ExecEnv{WorkspaceRoot: root, SessionState: &state, PersistSession: func() error { return nil }}
	dt := delegationTool{factory: func(context.Context, ExecEnv, agent.Config) DelegationRunner { return runner }, hub: hub}

	result, err := dt.Execute(context.Background(), json.RawMessage(`{"agent":"code-reviewer","goal":"Review report","context":"Read only","deliverable":"Findings and verification"}`), env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Content, "running") {
		t.Errorf("delegate should return immediately in running state, got: %s", result.Content)
	}
	// Extract the ID from the result.
	var id string
	for _, line := range strings.Split(result.Content, "\n") {
		if strings.HasPrefix(line, "ID: ") {
			id = strings.TrimPrefix(line, "ID: ")
		}
	}
	if id == "" {
		t.Fatalf("no delegation ID in result: %s", result.Content)
	}

	// The coordinator history must never be touched by the specialist.
	if len(state.History) == 0 || state.History[0].Content != "private coordinator context" {
		t.Error("coordinator history was mutated")
	}
	// Specialist got isolated state. Wait for the background goroutine to
	// finish (poll the hub record status) before asserting on runner.state.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if rec := hub.get(id); rec != nil && rec.Status != "running" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if runner.state == nil || runner.sawHistory != 0 || runner.sawTranscript != 0 {
		t.Error("specialist inherited coordinator transcript or history")
	}
	for _, tool := range runner.state.EnabledTools {
		if tool == "delegate" || tool == "collect" {
			t.Fatalf("specialist can recursively delegate/collect: %s", tool)
		}
	}

	// collect should merge shared tasks and memories once.
	ct := collectTool{hub: hub, factory: func(context.Context, ExecEnv, agent.Config) DelegationRunner { return &delegationTestRunner{} }}
	res, err := ct.Execute(context.Background(), json.RawMessage(`{"id":"`+id+`"}`), env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, "Outcome: completed") || !strings.Contains(res.Content, ".ergo-cli-go/delegations") {
		t.Errorf("unexpected collect result: %s", res.Content)
	}
	if len(state.Tasks) != 1 || state.Tasks[0].ID != "specialist-task" {
		t.Error("shared task handoff was not merged")
	}
	if len(state.Memories) != 1 || state.Memories[0].ID != "specialist-memory" {
		t.Error("shared memory handoff was not merged")
	}
}

func TestCollectBeforeFinishReturnsRunning(t *testing.T) {
	hub := &delegationHub{records: map[string]*delegationRecord{"x": {Agent: "code-reviewer", Status: "running"}}}
	ct := collectTool{hub: hub, factory: func(context.Context, ExecEnv, agent.Config) DelegationRunner { return &delegationTestRunner{} }}
	res, err := ct.Execute(context.Background(), json.RawMessage(`{"id":"x"}`), ExecEnv{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Preview != "running" {
		t.Errorf("expected running, got %q", res.Preview)
	}
}

func TestDelegationToolRejectsRecursionAndUnknownTask(t *testing.T) {
	hub := &delegationHub{records: map[string]*delegationRecord{}}
	dt := delegationTool{
		factory: func(context.Context, ExecEnv, agent.Config) DelegationRunner { return &delegationTestRunner{} },
		hub:     hub,
	}
	for _, raw := range []string{
		`{"agent":"ergo","goal":"recurse","deliverable":"none"}`,
		`{"agent":"code-reviewer","goal":"review","deliverable":"report","task_id":"missing"}`,
	} {
		if _, err := dt.Execute(context.Background(), json.RawMessage(raw), ExecEnv{SessionState: &session.State{}}); err == nil {
			t.Errorf("expected rejection for %s", raw)
		}
	}
}

func TestDelegationToolReportsSpecialistFailure(t *testing.T) {
	hub := &delegationHub{records: map[string]*delegationRecord{}}
	dt := delegationTool{
		factory: func(context.Context, ExecEnv, agent.Config) DelegationRunner {
			return &delegationTestRunner{err: fmt.Errorf("provider failed")}
		},
		hub: hub,
	}
	state := session.State{}
	env := ExecEnv{WorkspaceRoot: t.TempDir(), SessionState: &state, PersistSession: func() error { return nil }}
	res, err := dt.Execute(context.Background(), json.RawMessage(`{"agent":"code-reviewer","goal":"Review","deliverable":"Report"}`), env)
	if err != nil {
		t.Fatalf("delegate must not block/error synchronously; got %v", err)
	}
	var id string
	for _, line := range strings.Split(res.Content, "\n") {
		if strings.HasPrefix(line, "ID: ") {
			id = strings.TrimPrefix(line, "ID: ")
		}
	}
	// Wait for the goroutine to finish writing the transcript file so
	// TempDir cleanup doesn't race it.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if rec := hub.get(id); rec != nil && rec.Status != "running" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if rec := hub.get(id); rec == nil || rec.Status != "failed" {
		t.Errorf("expected failed status, got %+v", rec)
	}
}

// resumeTestRunner captures the history handed to a resume turn.
type resumeTestRunner struct {
	history []client.Message
	state   *session.State
}

func (r *resumeTestRunner) RunDelegation(_ context.Context, state *session.State, _ string, specialist agent.Config, history []client.Message) ([]client.Message, error) {
	r.state = state
	r.history = append([]client.Message(nil), history...)
	return []client.Message{{Role: "assistant", Content: "Outcome: completed\nFindings: resumed"}}, nil
}

// A resume must return at once in running state, then complete later, with
// the follow-up note appearing exactly once in the specialist history.
func TestCollectResumeReturnsImmediatelyAndCompletes(t *testing.T) {
	root := t.TempDir()
	runner := &resumeTestRunner{}
	hub := &delegationHub{records: map[string]*delegationRecord{}}
	state := session.State{}
	env := ExecEnv{WorkspaceRoot: root, SessionState: &state, PersistSession: func() error { return nil }}
	factory := func(context.Context, ExecEnv, agent.Config) DelegationRunner { return runner }

	// Seed a completed delegation record so resume has something to continue.
	id := "code-reviewer-1"
	rec := &delegationRecord{
		Agent: "code-reviewer", Goal: "Review", Deliverable: "Report",
		Path:   filepath.Join(root, session.DirName, "delegations", id+".json"),
		Status: "completed", SessionID: id,
		History: []client.Message{{Role: "user", Content: "initial goal"}, {Role: "assistant", Content: "Outcome: completed"}},
	}
	hub.create(id, rec)

	ct := collectTool{hub: hub, factory: factory}
	res, err := ct.Execute(context.Background(), json.RawMessage(`{"id":"`+id+`","resume":"the user has now signed in, continue"}`), env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, "running") {
		t.Fatalf("resume should return immediately in running state, got: %s", res.Content)
	}
	// The resume must not block: the hub record is running, and the runner's
	// history is captured asynchronously. Wait for completion.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if r := hub.get(id); r != nil && r.Status != "running" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if r := hub.get(id); r == nil || r.Status != "completed" {
		t.Fatalf("expected completed after resume, got %+v", r)
	}
	// The follow-up note appears exactly once in the history handed to the
	// specialist, as the next user turn, and not duplicated in the prompt.
	if runner.history == nil {
		t.Fatal("resume did not pass history")
	}
	count := 0
	for _, m := range runner.history {
		if strings.Contains(m.Content, "the user has now signed in") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("follow-up note appears %d times, want exactly 1", count)
	}
}

// A completed delegation can be resumed with a follow-up note.
func TestCollectResumeAfterCompleted(t *testing.T) {
	root := t.TempDir()
	runner := &resumeTestRunner{}
	hub := &delegationHub{records: map[string]*delegationRecord{}}
	state := session.State{}
	env := ExecEnv{WorkspaceRoot: root, SessionState: &state, PersistSession: func() error { return nil }}
	id := "social-researcher-2"
	rec := &delegationRecord{
		Agent: "social-researcher", Status: "completed", SessionID: id,
		Path:    filepath.Join(root, session.DirName, "delegations", id+".json"),
		History: []client.Message{{Role: "user", Content: "scrape thread"}, {Role: "assistant", Content: "Outcome: completed"}},
	}
	hub.create(id, rec)
	ct := collectTool{hub: hub, factory: func(context.Context, ExecEnv, agent.Config) DelegationRunner { return runner }}
	res, err := ct.Execute(context.Background(), json.RawMessage(`{"id":"`+id+`","resume":"continue"}`), env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, "running") {
		t.Fatalf("expected running, got %s", res.Content)
	}
}

// needs-user must be detected from the structured flag, not the report text.
func TestCollectSurfacesNeedsUserFromFlag(t *testing.T) {
	hub := &delegationHub{records: map[string]*delegationRecord{
		"x": {
			Agent: "social-researcher", Status: "needs-user",
			NeedsUser: "NEEDS-USER: Header: Login\nQuestion: sign in?",
			Report:    "Some unrelated report text with no NEEDS-USER marker",
		},
	}}
	ct := collectTool{hub: hub, factory: func(context.Context, ExecEnv, agent.Config) DelegationRunner { return &resumeTestRunner{} }}
	res, err := ct.Execute(context.Background(), json.RawMessage(`{"id":"x"}`), ExecEnv{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Preview != "needs-user" {
		t.Fatalf("expected needs-user, got %q", res.Preview)
	}
	if !strings.Contains(res.Content, "sign in?") {
		t.Fatalf("deferred question not surfaced: %s", res.Content)
	}
}

// A resume reloads the specialist transcript from disk when the hub has no
// in-memory record (TUI restart).
func TestCollectResumeRehydratesFromTranscript(t *testing.T) {
	root := t.TempDir()
	id := "code-reviewer-3"
	path := filepath.Join(root, session.DirName, "delegations", id+".json")
	state := session.State{
		CurrentAgent: "code-reviewer",
		NeedsUser:    "NEEDS-USER: Question: which account?",
		History:      []client.Message{{Role: "user", Content: "original"}, {Role: "assistant", Content: "Outcome: needs-user"}},
	}
	if err := session.SaveFile(path, state); err != nil {
		t.Fatal(err)
	}
	runner := &resumeTestRunner{}
	hub := &delegationHub{records: map[string]*delegationRecord{}}
	env := ExecEnv{WorkspaceRoot: root, SessionState: &session.State{}, PersistSession: func() error { return nil }}
	ct := collectTool{hub: hub, factory: func(context.Context, ExecEnv, agent.Config) DelegationRunner { return runner }}

	res, err := ct.Execute(context.Background(), json.RawMessage(`{"id":"`+id+`","resume":"account A"}`), env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, "running") {
		t.Fatalf("expected running after rehydrated resume, got %s", res.Content)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if r := hub.get(id); r != nil && r.Status != "running" {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	// The rehydrated history must carry the original conversation and the new
	// answer once.
	if runner.history == nil {
		t.Fatal("resume did not pass rehydrated history")
	}
	sawOriginal := false
	sawAnswer := 0
	for _, m := range runner.history {
		if m.Content == "original" {
			sawOriginal = true
		}
		if m.Content == "account A" {
			sawAnswer++
		}
	}
	if !sawOriginal {
		t.Error("original specialist conversation lost on rehydrate")
	}
	if sawAnswer != 1 {
		t.Errorf("answer appears %d times, want 1", sawAnswer)
	}
}
