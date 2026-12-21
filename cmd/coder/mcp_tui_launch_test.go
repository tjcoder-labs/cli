package main

import "testing"

func TestMCPWantsTUI(t *testing.T) {
	for _, tc := range []struct {
		name                              string
		tunnel, local, headless, stderrTT bool
		want                              bool
	}{
		{"tunnel on a terminal opens the TUI", true, false, false, true, true},
		{"--headless keeps the stderr tunnel", true, false, true, true, false},
		{"no terminal on stderr stays headless", true, false, false, false, false},
		{"piped stdio is a local server", true, true, false, true, false},
		{"bare mcp never opens the TUI", false, false, false, true, false},
	} {
		if got := mcpWantsTUI(tc.tunnel, tc.local, tc.headless, tc.stderrTT); got != tc.want {
			t.Errorf("%s: got %v", tc.name, got)
		}
	}
}
