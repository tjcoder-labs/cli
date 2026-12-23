package tools

import (
	"context"
	"encoding/json"
	"testing"
)

type recordAnnouncer struct{ got []Announcement }

func (r *recordAnnouncer) Announce(a Announcement) error { r.got = append(r.got, a); return nil }

func TestAnnounceToolArguments(t *testing.T) {
	r := &recordAnnouncer{}
	for in, want := range map[string]Announcement{
		`{"cue_before":"success","say":" Done. ","cue_after":"done"}`: {CueBefore: "success", Say: "Done.", CueAfter: "done"},
		`{"cue_before":"Positive"}`:                                   {CueBefore: "success"},
		`{"cue_after":"negative"}`:                                    {CueAfter: "error"},
	} {
		r.got = nil
		if _, err := (AnnounceTool{r}).Execute(context.Background(), json.RawMessage(in), ExecEnv{}); err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if len(r.got) != 1 || r.got[0] != want {
			t.Errorf("%s: %+v", in, r.got)
		}
	}
	for _, in := range []string{`{}`, `{"say":"  "}`, `{"cue_before":"trumpet"}`} {
		if _, err := (AnnounceTool{r}).Execute(context.Background(), json.RawMessage(in), ExecEnv{}); err == nil {
			t.Errorf("%s: accepted", in)
		}
	}
	if _, err := (AnnounceTool{}).Execute(context.Background(), json.RawMessage(`{"say":"Hi."}`), ExecEnv{}); err == nil {
		t.Error("no announcer: accepted")
	}
}

func TestResumeGuards(t *testing.T) {
	h := &delegationHub{records: map[string]*delegationRecord{}}
	loaded := &delegationRecord{Status: "completed", Delivered: true}
	if !h.begin("x", loaded) {
		t.Fatal("a finished specialist can be resumed")
	}
	if h.begin("x", loaded) {
		t.Fatal("a running specialist was resumed again")
	}
	if h.get("x").Delivered {
		t.Fatal("the next result must be delivered again")
	}
	if (collectTool{hub: h}).lookup("../../session", ExecEnv{WorkspaceRoot: t.TempDir()}) != nil {
		t.Fatal("a path was accepted as an id")
	}
}
