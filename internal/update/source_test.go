package update

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestAndroidSourceInstallRebuilds(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	src := filepath.Join(home, "cli")
	if err := os.MkdirAll(filepath.Join(src, "cmd", "coder"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"go.mod": "module github.com/" + Repo + "\n", "package.json": `{"version":"9.9.9"}`} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	oldOS, oldExec := goos, execCommand
	t.Cleanup(func() { goos, execCommand = oldOS, oldExec })
	goos = "android"
	target := filepath.Join(home, "coder")
	fail := false
	execCommand = func(ctx context.Context, name string, args ...string) *exec.Cmd {
		if name == "go" && fail {
			return exec.CommandContext(ctx, "false")
		}
		if name == "go" {
			return exec.CommandContext(ctx, "sh", "-c", `printf new > "$1"`, "sh", target+".new")
		}
		return exec.CommandContext(ctx, "true")
	}
	c := NewChecker()
	p, err := c.Prepare(context.Background(), MethodSource, "1.0.0", "9.9.9", target)
	if err != nil || p.Source != src {
		t.Fatalf("plan %+v err %v", p, err)
	}
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	fail = true
	if err := c.Apply(context.Background(), p, io.Discard); err == nil {
		t.Fatal("a failed build should fail the update")
	}
	if got, _ := os.ReadFile(target); string(got) != "old" {
		t.Fatalf("failed build replaced the binary: %q", got)
	}
	fail = false
	if err := c.Apply(context.Background(), p, io.Discard); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(target); string(got) != "new" {
		t.Fatalf("binary = %q", got)
	}
}
