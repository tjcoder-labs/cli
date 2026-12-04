package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceAgentPersistence(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "ergo-agent-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	cfgs := []Config{
		{
			Name:         "custom-agent",
			DisplayName:  "Custom Agent",
			Title:        "Custom Title",
			DefaultModel: "test-model",
			ToolNames:    []string{"read_file", "run_command"},
			Prompt:       "You are a test agent.",
		},
	}
	if err := SaveWorkspaceAgents(tmpDir, cfgs); err != nil {
		t.Fatalf("failed to save workspace agents: %v", err)
	}

	loaded, err := LoadWorkspaceAgents(tmpDir)
	if err != nil {
		t.Fatalf("failed to load workspace agents: %v", err)
	}
	if len(loaded) != 1 {
		t.Fatalf("expected 1 loaded agent, got %d", len(loaded))
	}
	if loaded[0].Name != "custom-agent" {
		t.Fatalf("expected saved agent name 'custom-agent', got %q", loaded[0].Name)
	}
}

func TestWorkspaceAgentsPath(t *testing.T) {
	path := WorkspaceAgentsPath("/tmp/workspace")
	expected := filepath.Join("/tmp/workspace", ".ergo-cli-go", "agents.json")
	if path != expected {
		t.Fatalf("expected path %q, got %q", expected, path)
	}
}

func TestSoftwareEngineerPromptPresentationGuidance(t *testing.T) {
	prompt := MustFind("software-engineer").Prompt
	for _, want := range []string{
		"canvas_width_cols", "canvas_visible_lines", "wrap",
		"YAML, JSON, TOML", "ui_control contextually", "re-evaluate every turn",
		"invoke_cli_command", "there is no invoke_ui_command", `"config"`, `"model"`, `"usage"`, `"balance"`,
		"Never invoke destructive",
		"Watch vs run_command", `action "stop"`, "50 KB",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("software-engineer prompt missing %q", want)
		}
	}
}

func TestDefaultAgentAndBuiltInOrder(t *testing.T) {
	names := make([]string, 0)
	for _, cfg := range All() {
		names = append(names, cfg.Name)
	}
	if len(names) == 0 {
		t.Fatal("no built-in agents")
	}
	if names[0] != DefaultName || DefaultName != "software-engineer" {
		t.Fatalf("first built-in agent = %q, want %q", names[0], DefaultName)
	}
	if names[len(names)-1] != "ergo" {
		t.Fatalf("last built-in agent = %q, want ergo", names[len(names)-1])
	}
	if got := Default().Name; got != DefaultName {
		t.Fatalf("Default().Name = %q, want %q", got, DefaultName)
	}
	if i := Index(All(), "ergo"); i != len(names)-1 {
		t.Fatalf("Index(ergo) = %d, want %d", i, len(names)-1)
	}
	if i := Index(All(), DefaultName); i != 0 {
		t.Fatalf("Index(%s) = %d, want 0", DefaultName, i)
	}
}

func TestResolvePrefersSavedNameThenDefault(t *testing.T) {
	agents := All()
	if got := Resolve(agents, "").Name; got != DefaultName {
		t.Fatalf("empty name: got %q, want %q", got, DefaultName)
	}
	if got := Resolve(agents, "ergo").Name; got != "ergo" {
		t.Fatalf("saved ergo: got %q", got)
	}
	if got := Resolve(agents, "no-such-agent").Name; got != DefaultName {
		t.Fatalf("unknown name: got %q, want default %q", got, DefaultName)
	}
}
