package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tjcoder-labs/cli/internal/appdir"
)

func fakeCLISource(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "cmd", "coder"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"go.mod": "module github.com/tjcoder-labs/cli\n\ngo 1.25\n", "Makefile": "install:\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func reinvokeEnv(t *testing.T) (home string) {
	t.Helper()
	home = t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("PATH", filepath.Join(home, "path"))
	return home
}

func TestReinvokeSourceOrder(t *testing.T) {
	home := reinvokeEnv(t)
	remembered := fakeCLISource(t, filepath.Join(home, "remembered"))
	typed := fakeCLISource(t, filepath.Join(home, "my cli"))
	workspace := fakeCLISource(t, filepath.Join(home, "work"))
	other := t.TempDir()
	// Another project's Makefile that mentions coder is not the CLI.
	os.WriteFile(filepath.Join(other, "Makefile"), []byte("run: ; coder -p hi\n"), 0o644)

	a := &App{workspaceRoot: other}
	if got, err := a.reinvokeSource("", filepath.Join(other, "coder")); got != "" || err == nil || !strings.Contains(err.Error(), "/reinvoke build ~/cli") {
		t.Fatalf("no source: got %q, %v", got, err)
	}
	if _, err := appdir.Update(func(s *appdir.Settings) { s.CLISource = remembered }); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct{ workspace, typed, exe, want string }{
		"remembered":             {other, "", "", remembered},
		"workspace first":        {workspace, "", "", workspace},
		"below the workspace":    {filepath.Join(workspace, "cmd"), "", "", workspace},
		"built in a checkout":    {other, "", filepath.Join(workspace, "bin", "coder"), workspace},
		"typed wins":             {workspace, "~/my cli", "", typed},
		"typed, from the folder": {home, "remembered", "", remembered},
	} {
		a := &App{workspaceRoot: tc.workspace}
		if got, err := a.reinvokeSource(tc.typed, tc.exe); err != nil || got != tc.want {
			t.Errorf("%s: got %q, %v; want %q", name, got, err, tc.want)
		}
	}
	// A wrong path is an error, never a silent fall back to another source.
	if got, err := (&App{workspaceRoot: workspace}).reinvokeSource("~/nope", ""); err == nil {
		t.Fatalf("wrong path: got %q", got)
	}
}

func TestParseReinvokeArgs(t *testing.T) {
	for in, want := range map[string]reinvokeOptions{
		"":                          {},
		"build":                     {build: true},
		"build --no-exec":           {build: true, noExec: true},
		`build "/Volumes/a b/cli"`:  {build: true, source: "/Volumes/a b/cli"},
		"build ~/cli --no-relaunch": {build: true, source: "~/cli", noExec: true},
	} {
		if got, err := parseReinvokeArgs(strings.Fields(in)); err != nil || got != want {
			t.Errorf("%q: %+v, %v", in, got, err)
		}
	}
	for _, in := range []string{"~/cli", "--no-exec", "build --fast"} {
		if _, err := parseReinvokeArgs(strings.Fields(in)); err == nil || !strings.Contains(err.Error(), "/reinvoke build") {
			t.Errorf("%q: want a usage error, got %v", in, err)
		}
	}
}

func TestNewestBinary(t *testing.T) {
	home := reinvokeEnv(t)
	put := func(p string, at time.Time) string {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o755)
		os.Chtimes(p, at, at)
		return p
	}
	old, later := processStart.Add(-time.Hour), processStart.Add(time.Hour)
	exe := put(filepath.Join(home, "repo", "bin", "coder"), old)
	installed := put(filepath.Join(home, ".local", "bin", "coder"), processStart.Add(-time.Minute))
	if got := newestBinary(exe); got != exe {
		t.Fatalf("an older separate install must not take over: %s", got)
	}
	put(installed, later)
	if got := newestBinary(exe); got != installed {
		t.Fatalf("a build installed since start should be used: %s", got)
	}
	put(exe, later.Add(time.Minute))
	if got := newestBinary(exe); got != exe {
		t.Fatalf("a replaced running binary should be used: %s", got)
	}
	os.Remove(exe)
	if got := newestBinary(exe); got != installed {
		t.Fatalf("a removed binary should give way: %s", got)
	}
}

// stubReinvoke records relaunches and builds instead of doing them.
func stubReinvoke(t *testing.T, buildErr error) (relaunched chan []string, builds *[]string) {
	t.Helper()
	relaunched, builds = make(chan []string, 1), &[]string{}
	oldReplace, oldBuild := replaceProcess, buildAndInstall
	replaceProcess = func(exe string, args, env []string) {
		relaunched <- append([]string{exe, strings.Join(args, "\x00")}, env...)
	}
	buildAndInstall = func(source, _ string) (string, string, error) {
		*builds = append(*builds, source)
		return "/new/coder", "undefined: oops", buildErr
	}
	reinvoking.Store(false)
	t.Cleanup(func() { replaceProcess, buildAndInstall = oldReplace, oldBuild; reinvoking.Store(false) })
	return relaunched, builds
}

func reinvokeActivity(t *testing.T, a *App) (s string) {
	t.Helper()
	onLoop(t, a, func() { s = a.capturedActivity() })
	return s
}

func TestReinvokeRelaunchesWithoutBuilding(t *testing.T) {
	a, _ := startSimApp(t)
	fakeCLISource(t, a.workspaceRoot) // even inside the CLI's own source
	relaunched, builds := stubReinvoke(t, nil)
	onLoop(t, a, func() { a.runReinvoke([]string{"reinvoke"}) })
	if s := reinvokeActivity(t, a); !strings.Contains(s, "Relaunching") || strings.Contains(s, "Building") {
		t.Fatalf("activity: %s", s)
	}
	select {
	case got := <-relaunched:
		env := strings.Join(got[2:], "\n")
		if got[1] != strings.Join(os.Args, "\x00") || !strings.Contains(env, reinvokePromptEnv+"="+relaunchContinuePrompt) {
			t.Fatalf("relaunched with %q", got[:2])
		}
		if strings.Contains(env, reinvokeTunnelEnv+"=1") {
			t.Fatal("no tunnel was running")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("did not relaunch")
	}
	if len(*builds) != 0 {
		t.Fatalf("built %v", *builds)
	}
}

func TestReinvokeBuildWithoutSourceStays(t *testing.T) {
	a, _ := startSimApp(t)
	relaunched, builds := stubReinvoke(t, nil)
	onLoop(t, a, func() { a.runReinvoke([]string{"reinvoke", "build", "~/nowhere"}) })
	if s := reinvokeActivity(t, a); !strings.Contains(s, "is not the CLI source") {
		t.Fatalf("activity: %s", s)
	}
	select {
	case <-relaunched:
		t.Fatal("relaunched without a build")
	case <-time.After(600 * time.Millisecond):
	}
	if len(*builds) != 0 || reinvoking.Load() {
		t.Fatalf("builds %v, still running %v", *builds, reinvoking.Load())
	}
}

func TestReinvokeFailedBuildStays(t *testing.T) {
	a, _ := startSimApp(t)
	src := fakeCLISource(t, filepath.Join(t.TempDir(), "cli"))
	relaunched, _ := stubReinvoke(t, errors.New("exit status 2"))
	onLoop(t, a, func() { a.runReinvoke([]string{"reinvoke", "build", src}) })
	waitFor(t, a, "build failure", func() bool { return strings.Contains(a.capturedActivity(), "Still running the current version") })
	if s := reinvokeActivity(t, a); !strings.Contains(s, "Building from "+src+", then relaunching") {
		t.Fatalf("activity: %s", s)
	}
	if len(relaunched) != 0 || reinvoking.Load() || appdir.Load().CLISource != "" {
		t.Fatal("a failed build must change nothing")
	}
}

func TestReinvokeBuildRemembersSource(t *testing.T) {
	a, _ := startSimApp(t)
	src := fakeCLISource(t, filepath.Join(t.TempDir(), "cli"))
	relaunched, builds := stubReinvoke(t, nil)
	onLoop(t, a, func() { a.runReinvoke([]string{"reinvoke", "build", src}) })
	select {
	case got := <-relaunched:
		if got[0] != "/new/coder" || !strings.Contains(strings.Join(got, "\n"), reinvokeContinuePrompt) {
			t.Fatalf("relaunched %s", got[0])
		}
	case <-time.After(5 * time.Second):
		t.Fatal("did not relaunch")
	}
	if len(*builds) != 1 || (*builds)[0] != src || appdir.Load().CLISource != src {
		t.Fatalf("builds %v, remembered %q", *builds, appdir.Load().CLISource)
	}
}
