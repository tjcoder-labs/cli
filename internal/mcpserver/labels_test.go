package mcpserver

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/tjcoder-labs/cli/internal/tools"
)

func TestEveryListedToolIsLabelled(t *testing.T) {
	r := tools.NewRegistry(nil)
	s := &Server{Registry: r}
	var out struct {
		Result struct {
			Tools []struct {
				Name        string         `json:"name"`
				Title       string         `json:"title"`
				Annotations map[string]any `json:"annotations"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(s.Handle(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Result.Tools) != len(r.Names()) {
		t.Fatalf("listed %d of %d tools", len(out.Result.Tools), len(r.Names()))
	}
	for _, tool := range out.Result.Tools {
		if _, ok := toolLabels[tool.Name]; !ok {
			t.Errorf("%s has no label; add it to toolLabels", tool.Name)
		}
		if tool.Title == "" || tool.Annotations["title"] != tool.Title {
			t.Errorf("%s: title %q, annotations %v", tool.Name, tool.Title, tool.Annotations)
		}
		for _, k := range []string{"readOnlyHint", "destructiveHint", "openWorldHint"} {
			if _, ok := tool.Annotations[k].(bool); !ok {
				t.Errorf("%s: %s missing", tool.Name, k)
			}
		}
	}
}

func TestLabelsNeverClaimAWriterIsReadOnly(t *testing.T) {
	for name, l := range toolLabels {
		if l.readOnly && l.destructive {
			t.Errorf("%s is both read only and destructive", name)
		}
	}
	for _, name := range []string{"run_command", "write_file", "edit_file", "delete_file", "move_file", "browser_bridge", "fetch", "mcp_other_get_thing"} {
		if l := labelFor(name); l.readOnly || !l.destructive {
			t.Errorf("%s must be marked as able to change things: %+v", name, l)
		}
	}
	if got := labelFor("mcp_other_get_thing").title; got != "Other get thing" {
		t.Errorf("title = %q", got)
	}
}
