package tui

import "github.com/tjcoder-labs/cli/internal/auth"

// startupMCPTunnel is the tunnel that `coder mcp tunnel` asks the TUI to open
// as soon as it starts. When the user is not signed in yet, the sign-in form
// opens first and the tunnel follows once sign-in succeeds.
type startupMCPTunnel struct {
	save         bool // persist the link once it is ready (coder mcp tunnel --save)
	waitingLogin bool
}

// SetStartupMCPTunnel makes Run open an MCP tunnel right away, signing in
// first if needed. save persists the link once it is ready, like --save.
func (a *App) SetStartupMCPTunnel(save bool) {
	a.startupTunnel = &startupMCPTunnel{save: save}
}

// runStartupTunnel runs on the UI loop. It opens the tunnel, or the sign-in
// form when no TJ Coder key is stored yet.
func (a *App) runStartupTunnel() {
	st := a.startupTunnel
	if st == nil {
		return
	}
	if auth.ResolveErgoToken() == "" {
		if !st.waitingLogin {
			st.waitingLogin = true
			a.appendActivity("Sign in to open your MCP tunnel. It starts on its own as soon as you're signed in.")
		}
		a.openSignInForm("")
		return
	}
	a.startupTunnel = nil
	a.tunnelAutoSave = st.save
	a.handleMCPTunnel(nil)
}

// resumeStartupTunnelAfterLogin opens the startup tunnel once a sign-in that
// it was waiting on has succeeded.
func (a *App) resumeStartupTunnelAfterLogin() {
	if a.startupTunnel != nil && a.startupTunnel.waitingLogin {
		a.runStartupTunnel()
	}
}

// autoSaveStartupTunnel persists the link once the tunnel is ready when the
// launch asked for --save.
func (a *App) autoSaveStartupTunnel() {
	if !a.tunnelAutoSave {
		return
	}
	a.tunnelAutoSave = false
	a.handleMCPTunnelSave()
}
