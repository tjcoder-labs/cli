package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/tjcoder-labs/cli/internal/appdir"
)

// No release binaries are published for Android, so Termux installs are built
// from a checkout and updated by pulling and building it again.

var goos = runtime.GOOS

// sourceCheckout returns the CLI checkout an Android install can rebuild from.
func sourceCheckout() string {
	if goos != "android" {
		return ""
	}
	dirs := []string{appdir.Load().CLISource}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "cli"))
	}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err != nil {
			continue
		}
		first, _, _ := strings.Cut(string(data), "\n")
		if strings.TrimSpace(first) == "module github.com/"+Repo {
			return dir
		}
	}
	return ""
}

// applySource pulls the checkout and replaces the running binary with a fresh
// build. The old binary stays in place unless the build succeeds.
func (c *Checker) applySource(ctx context.Context, p Plan, out io.Writer) error {
	run := func(env []string, name string, args ...string) error {
		cmd := execCommand(ctx, name, args...)
		cmd.Dir = p.Source
		cmd.Env = append(os.Environ(), env...)
		cmd.Stdout, cmd.Stderr = out, out
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s %s: %w", name, args[0], err)
		}
		return nil
	}
	if err := run(nil, "git", "pull", "--ff-only"); err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(p.Source, "package.json"))
	if err != nil {
		return err
	}
	var pkg struct {
		Version     string `json:"version"`
		ProductName string `json:"productName"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return fmt.Errorf("package.json: %w", err)
	}
	// cmd/coder embeds a copy of package.json.
	embedded := filepath.Join(p.Source, "cmd", "coder", "package.json")
	if _, err := os.Stat(embedded); os.IsNotExist(err) {
		defer os.Remove(embedded)
	}
	if err := os.WriteFile(embedded, data, 0o644); err != nil {
		return err
	}
	ldflags := "-X 'main.version=" + pkg.Version + "'"
	if pkg.ProductName != "" {
		ldflags += " -X 'main.productName=" + pkg.ProductName + "'"
	}
	// Built beside the target so the final rename is atomic.
	next := p.Target + ".new"
	defer os.Remove(next)
	if err := run([]string{"CGO_ENABLED=0"}, "go", "build", "-trimpath", "-ldflags", ldflags, "-o", next, "./cmd/coder"); err != nil {
		return err
	}
	return os.Rename(next, p.Target)
}
