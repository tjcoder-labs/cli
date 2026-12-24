package tui

import (
	"reflect"
	"testing"
)

func TestRelaunchArgsDropsOneUseFlags(t *testing.T) {
	got := relaunchArgs([]string{"coder", "mcp", "tunnel", "--code", "ABCD", "--save", "--name=Old", "-workspace-root", "/w"})
	want := []string{"coder", "mcp", "tunnel", "--save", "-workspace-root", "/w"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}
