package tui

import (
	"reflect"
	"strings"
	"testing"
)

func TestInvokeCLICommandReturnsOutput(t *testing.T) {
	a, _ := startSimApp(t)
	out, err := a.InvokeCLICommand("help")
	if err != nil || !strings.Contains(out, "this reference") {
		t.Fatalf("help: err=%v out=%q", err, out)
	}
	if _, err := a.InvokeCLICommand("nosuchthing"); err == nil {
		t.Fatal("unknown command should fail")
	}
}

func TestRemoteCommandSinkRefuses(t *testing.T) {
	a, _ := startSimApp(t)
	sink := remoteCommandSink{a}
	for _, cmd := range []string{"quit", "/logout", "clear", "compact", "update", "reinvoke build /tmp", "watch echo hi", "add ssh host", "mcp tunnel stop", "ask @x hi"} {
		if _, err := sink.InvokeCLICommand(cmd); err == nil {
			t.Errorf("%q should be refused", cmd)
		}
	}
	if _, err := sink.InvokeCLICommand("help"); err != nil {
		t.Errorf("help: %v", err)
	}
}

func TestSpecialistsSkipSwitchedOffTools(t *testing.T) {
	a := newTestApp(t)
	a.setToolOn("run_command", false)
	got := a.withoutSwitchedOff([]string{"read_file", "run_command"})
	if !reflect.DeepEqual(got, []string{"read_file"}) {
		t.Fatalf("got %v", got)
	}
}
