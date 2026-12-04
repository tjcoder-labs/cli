package tui

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tjcoder-labs/cli/internal/agent"
	"github.com/tjcoder-labs/cli/internal/client"
	"github.com/tjcoder-labs/cli/internal/session"
	"github.com/tjcoder-labs/cli/internal/tools"
)

func isolateAppEnv(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ERGO_NO_KEYRING", "1")
	t.Setenv("ERGO_API_KEY", "")
	if err := session.MarkIntroSeen(); err != nil {
		t.Fatal(err)
	}
}

func TestNewUserStartsOnSoftwareEngineer(t *testing.T) {
	isolateAppEnv(t)
	root := t.TempDir()
	a := New(client.NewOllama("http://127.0.0.1:1"), tools.NewRegistry(nil), root, "m", "coder", "TJ", "0.0.0")
	if a.currentAgent.Name != agent.DefaultName {
		t.Fatalf("new user agent = %q, want %q", a.currentAgent.Name, agent.DefaultName)
	}
	if got, want := agent.Index(a.agents, "ergo"), len(a.agents)-1; got != want {
		t.Fatalf("ergo picker index = %d, want last (%d)", got, want)
	}
	if agent.Index(a.agents, agent.DefaultName) != 0 {
		t.Fatalf("software-engineer should be first in the picker")
	}
}

func TestSavedAgentIsPreserved(t *testing.T) {
	isolateAppEnv(t)
	root := t.TempDir()
	if err := session.Save(root, session.State{CurrentAgent: "ergo"}); err != nil {
		t.Fatal(err)
	}
	a := New(client.NewOllama("http://127.0.0.1:1"), tools.NewRegistry(nil), root, "m", "coder", "TJ", "0.0.0")
	if a.currentAgent.Name != "ergo" {
		t.Fatalf("saved agent = %q, want ergo", a.currentAgent.Name)
	}
}

func TestConfigAgentUsedWhenNoSession(t *testing.T) {
	isolateAppEnv(t)
	root := t.TempDir()
	cfgDir := filepath.Join(root, ".ergo-cli-go")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), []byte(`{"toolMax":8,"agent":"code-reviewer"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	a := New(client.NewOllama("http://127.0.0.1:1"), tools.NewRegistry(nil), root, "m", "coder", "TJ", "0.0.0")
	if a.currentAgent.Name != "code-reviewer" {
		t.Fatalf("config agent = %q, want code-reviewer", a.currentAgent.Name)
	}
}
