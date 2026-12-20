package tui

import (
	"reflect"
	"testing"

	"github.com/tjcoder-labs/cli/internal/client"
)

func TestGroupErgoModels(t *testing.T) {
	// The picker lists only TJ Coder's own models, as one "tjcoder" group,
	// in ErgoAgents order; other providers' entries are left out.
	in := []client.ModelInfo{
		{Name: "xai/grok-4.3"}, {Name: "tjcoder/ergo-genius:cloud"}, {Name: "zeta/m"},
		{Name: "ollama/qwen3:8b"}, {Name: "tjcoder/ergo-flash:cloud"}, {Name: "tjcoder/ergo-pro:cloud"}, {Name: "google/gemini-3"},
	}
	var names, groups []string
	for _, g := range groupErgoModels(in) {
		groups = append(groups, g.Name)
		for _, m := range g.Models {
			names = append(names, m.Name)
		}
	}
	if !reflect.DeepEqual(groups, []string{"tjcoder"}) {
		t.Fatalf("groups %v", groups)
	}
	if !reflect.DeepEqual(names, []string{"tjcoder/ergo-flash:cloud", "tjcoder/ergo-pro:cloud", "tjcoder/ergo-genius:cloud"}) {
		t.Fatalf("tiers in order: %v", names)
	}
	if groupErgoModels([]client.ModelInfo{{Name: "xai/grok-4.3"}}) != nil {
		t.Fatal("no tjcoder models should give no groups")
	}
}
