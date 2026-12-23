package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tjcoder-labs/cli/internal/appdir"
)

func globalMCPApp(t *testing.T) *App {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	app := newTestApp(t)
	t.Cleanup(func() { app.mcpClient.Close() })
	return app
}

func addStdio(app *App, flags ...string) {
	sc := tuiStdioConfig()
	args := append([]string{"mcp", "add"}, flags...)
	// /mcp add has no environment flag, so env(1) sets the helper's variable.
	args = append(args, "demo", "env", "GO_WANT_TUI_MCP_HELPER=1", sc.Command)
	app.handleMCPCommand(append(args, sc.Args...))
}

func TestGlobalMCPServerLoadsInEveryFolder(t *testing.T) {
	app := globalMCPApp(t)
	if err := app.updateGlobalMCP(func(m map[string]MCPServerConfig) { m["demo"] = tuiStdioConfig() }); err != nil {
		t.Fatal(err)
	}
	other := newTestApp(t)
	defer other.mcpClient.Close()
	other.loadMCPServers()
	if !other.mcpClient.Statuses()["demo"].Connected {
		t.Fatalf("global server not connected in another folder: %+v", other.mcpClient.Statuses())
	}
	if err := other.saveConfig(other.config); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(other.configPath())
	if strings.Contains(string(data), "demo") {
		t.Fatalf("global server leaked into the folder config: %s", data)
	}
	other.handleMCPCommand([]string{"mcp", "remove", "demo"})
	if g, _ := readGlobalMCP(); len(g) != 1 {
		t.Fatal("plain remove must not delete a global server")
	}
	other.handleMCPCommand([]string{"mcp", "remove", "--global", "demo"})
	if g, _ := readGlobalMCP(); len(g) != 0 {
		t.Fatalf("global server still saved: %+v", g)
	}
	if _, ok := other.mcpClient.Statuses()["demo"]; ok {
		t.Fatal("removed global server is still connected")
	}
}

func TestFolderMCPServerWinsOverGlobal(t *testing.T) {
	app := globalMCPApp(t)
	global, local := tuiStdioConfig(), tuiStdioConfig()
	local.Enabled = false
	if err := app.updateGlobalMCP(func(m map[string]MCPServerConfig) { m["demo"] = global }); err != nil {
		t.Fatal(err)
	}
	app.config.MCPServers = map[string]MCPServerConfig{"demo": local}
	app.loadMCPServers()
	if app.mcpServers()["demo"].Enabled || app.mcpIsGlobal("demo") {
		t.Fatal("folder entry should win")
	}
	if app.mcpClient.Statuses()["demo"].Connected {
		t.Fatal("a server disabled in the folder must not connect")
	}
	app.handleMCPCommand([]string{"mcp", "remove", "demo"})
	if !app.mcpIsGlobal("demo") || !app.mcpClient.Statuses()["demo"].Connected {
		t.Fatal("global server should be back once the folder entry is removed")
	}
}

func TestMCPAddGlobalPersistsUserLevel(t *testing.T) {
	app := globalMCPApp(t)
	app.handleMCPCommand([]string{"mcp", "add", "--global"})
	if out := app.activity.GetText(true); !strings.Contains(out, "Usage: /mcp add [--global]") {
		t.Fatalf("no usage shown: %q", out)
	}
	addStdio(app, "--global")
	g, err := readGlobalMCP()
	if err != nil || g["demo"].Command != "env" {
		t.Fatalf("not saved globally: %+v, %v; %s", g, err, app.activity.GetText(true))
	}
	if len(app.config.MCPServers) != 0 {
		t.Fatal("global add must not touch the folder config")
	}
	// The folder's own server takes over from the global one.
	addStdio(app)
	if app.mcpIsGlobal("demo") || !app.mcpClient.Statuses()["demo"].Connected {
		t.Fatalf("folder server should replace the global one: %s", app.activity.GetText(true))
	}
}

func TestBrokenGlobalMCPFileIsReportedAndKept(t *testing.T) {
	app := globalMCPApp(t)
	dir, err := appdir.Dir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, globalMCPFile)
	if err := os.WriteFile(file, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.loadMCPServers()
	if !strings.Contains(app.activity.GetText(true), "Global MCP servers not loaded") {
		t.Fatal("broken file not reported")
	}
	if err := app.updateGlobalMCP(func(map[string]MCPServerConfig) {}); err == nil {
		t.Fatal("a broken file must not be overwritten")
	}
	if b, _ := os.ReadFile(file); string(b) != "{broken" {
		t.Fatalf("file changed: %s", b)
	}
}
