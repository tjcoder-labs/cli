package mcpserver

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/tjcoder-labs/cli/internal/auth"
)

// The computer name is how a person tells their connected computers apart
// ("work on my moto g"), so it defaults to the name the system shows its
// owner, not the network host name, which is "localhost" on every phone.

func computerNamePath() string {
	p := auth.ErgoIdentityPath()
	if p == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(p), "computer-name")
}

// SetComputerName saves the name chosen with --name; empty restores the default.
func SetComputerName(name string) error {
	path := computerNamePath()
	if path == "" {
		return nil
	}
	name = cleanComputerName(name)
	if name == "" {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(name+"\n"), 0o600)
}

// ComputerName is the saved name, or the system's own name for this device.
func ComputerName() string {
	if path := computerNamePath(); path != "" {
		if data, err := os.ReadFile(path); err == nil {
			if name := cleanComputerName(string(data)); name != "" {
				return name
			}
		}
	}
	return systemComputerName()
}

func systemComputerName() string {
	ask := func(name string, args ...string) string {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, name, args...).Output()
		if err != nil {
			return ""
		}
		return cleanComputerName(string(out))
	}
	switch runtime.GOOS {
	case "darwin":
		if n := ask("scutil", "--get", "ComputerName"); n != "" {
			return n
		}
	case "android":
		if n := ask("getprop", "ro.product.model"); n != "" {
			return n
		}
	}
	host, err := os.Hostname()
	if err != nil || strings.EqualFold(host, "localhost") {
		return ""
	}
	return cleanComputerName(strings.TrimSuffix(host, ".local"))
}

// cleanComputerName keeps one short printable line.
func cleanComputerName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || (r >= 0x7f && r < 0xa0) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > 64 {
		s = string(r[:64])
	}
	return strings.TrimSpace(s)
}

// SharedComputerName is the name sent with a tunnel, empty when the owner
// turned host details off.
func SharedComputerName() string {
	if hostHidden() {
		return ""
	}
	return ComputerName()
}

func hostHidden() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("CODER_MCP_HIDE_HOST"))) {
	case "1", "true", "yes":
		return true
	}
	return false
}
