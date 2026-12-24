package mcpserver

import (
	"strings"
	"testing"
)

func TestHeadlessRename(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	out, err := headlessCommands{}.InvokeCLICommand("rename Spare phone")
	if err != nil || !strings.Contains(out, "Spare phone") || ComputerName() != "Spare phone" {
		t.Fatalf("rename: err=%v out=%q name=%q", err, out, ComputerName())
	}
	if _, err := (headlessCommands{}).InvokeCLICommand("quit"); err == nil {
		t.Fatal("other commands should be refused")
	}
}
