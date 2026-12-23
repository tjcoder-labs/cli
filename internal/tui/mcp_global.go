package tui

import (
	"errors"
	"fmt"
	"os"

	"github.com/tjcoder-labs/cli/internal/appdir"
	"github.com/tjcoder-labs/cli/internal/tools"
)

// globalMCPFile holds the MCP servers that every folder loads. It sits next to
// settings.json in the user-level config directory, mode 0600.
const globalMCPFile = "mcp.json"

type globalMCPConfig struct {
	MCPServers map[string]MCPServerConfig `json:"mcp_servers"`
}

// readGlobalMCP returns the user-level servers. A missing file is an empty set;
// an unreadable one is an error, so it is never overwritten by a later save.
func readGlobalMCP() (map[string]MCPServerConfig, error) {
	var g globalMCPConfig
	if err := appdir.ReadJSON(globalMCPFile, &g); err != nil && !errors.Is(err, os.ErrNotExist) {
		return map[string]MCPServerConfig{}, fmt.Errorf("read global %s: %w", globalMCPFile, err)
	}
	if g.MCPServers == nil {
		g.MCPServers = map[string]MCPServerConfig{}
	}
	return g.MCPServers, nil
}

// updateGlobalMCP rereads the file first, so an entry added by another session
// since this one started is kept.
func (a *App) updateGlobalMCP(fn func(map[string]MCPServerConfig)) error {
	servers, err := readGlobalMCP()
	if err != nil {
		return err
	}
	fn(servers)
	if err := appdir.WriteJSON(globalMCPFile, globalMCPConfig{MCPServers: servers}); err != nil {
		return err
	}
	a.globalMCP = servers
	return nil
}

// mcpServers is the effective set: the global servers with this folder's on
// top. A folder entry wins on a name clash, including one that is disabled.
// Global entries never go into a.config, so saving it cannot copy them into
// the folder.
func (a *App) mcpServers() map[string]MCPServerConfig {
	merged := make(map[string]MCPServerConfig, len(a.globalMCP)+len(a.config.MCPServers))
	for name, sc := range a.globalMCP {
		merged[name] = sc
	}
	for name, sc := range a.config.MCPServers {
		merged[name] = sc
	}
	return merged
}

// mcpIsGlobal reports whether the entry in effect for name is the global one.
func (a *App) mcpIsGlobal(name string) bool {
	if _, local := a.config.MCPServers[name]; local {
		return false
	}
	_, global := a.globalMCP[name]
	return global
}

func (a *App) connectMCPServer(name string, sc MCPServerConfig) error {
	if err := a.mcpClient.AddServerConfig(name, sc); err != nil {
		return err
	}
	tools.RegisterMCPClient(a.registry, a.mcpClient)
	a.enableMCPTools()
	return nil
}

func (a *App) disconnectMCPServer(name string) error {
	err := a.mcpClient.RemoveServer(name)
	tools.UnregisterMCPServer(a.registry, name)
	return err
}

// cutGlobalFlag takes a leading --global (or -g) off the arguments. Only the
// leading position counts: later words may belong to a server's own command.
func cutGlobalFlag(args []string) ([]string, bool) {
	if len(args) > 0 && (args[0] == "--global" || args[0] == "-g") {
		return args[1:], true
	}
	return args, false
}
