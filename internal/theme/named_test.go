package theme

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBuiltinsIncludePurple(t *testing.T) {
	th, ok := ByName("purple")
	if !ok {
		t.Fatal("purple missing")
	}
	if th != Purple() {
		t.Fatal("purple builtin != Purple()")
	}
	if _, ok := ByName("nope"); ok {
		t.Error("unknown name accepted")
	}
}

func TestRedBlueErgoExplicit(t *testing.T) {
	for name, want := range map[string]Theme{
		"red":    Red(),
		"blue":   Blue(),
		"ergo":   Ergo(),
		"atom":   Atom(),
		"kawaii": Kawaii(),
	} {
		got, ok := ByName(name)
		if !ok {
			t.Fatalf("missing %s", name)
		}
		if got != want {
			t.Fatalf("%s builtin != constructor", name)
		}
		if got.Primary == "" || got.BgRoot == "" {
			t.Fatalf("%s incomplete", name)
		}
	}
	if Red().Primary == Purple().Primary || Blue().Primary == Purple().Primary {
		t.Fatal("red/blue primary collides with purple")
	}
	if Ergo().BgRoot == Purple().BgRoot && Ergo().Bright == Purple().Bright {
		t.Fatal("ergo is not distinct from purple")
	}
}

func TestKawaiiExplicit(t *testing.T) {
	want := Theme{
		Dark:        true,
		Primary:     "#F9A8D4",
		Bright:      "#FCD34D",
		Soft:        "#86EFAC",
		Deep:        "#C4B5FD",
		Muted:       "#FDA4AF",
		Text:        "#FDF2F8",
		Dim:         "#D8B4C8",
		Faint:       "#A78B9D",
		BgRoot:      "#1A1218",
		BgReasoning: "#22181F",
		BgActivity:  "#1F161C",
		BgInput:     "#2A1E26",
		BgModal:     "#33232C",
		BgSelect:    "#3D2A38",
	}
	if Kawaii() != want {
		t.Fatalf("Kawaii() markers mismatch\ngot  %+v\nwant %+v", Kawaii(), want)
	}
	got, ok := ByName("kawaii")
	if !ok {
		t.Fatal("kawaii not registered")
	}
	if got != want {
		t.Fatal("kawaii builtin != Kawaii()")
	}
	listed := false
	for _, name := range List() {
		if name == "kawaii" {
			listed = true
			break
		}
	}
	if !listed {
		t.Fatalf("List() missing kawaii: %v", List())
	}
}

func TestKawaiiPersists(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	prev := Current()
	t.Cleanup(func() { SetCurrent(prev) })

	th, err := SetActive("kawaii")
	if err != nil {
		t.Fatalf("SetActive: %v", err)
	}
	if th != Kawaii() {
		t.Fatal("SetActive did not install Kawaii()")
	}
	if ActiveName() != "kawaii" {
		t.Fatalf("ActiveName = %q", ActiveName())
	}
	if Current() != Kawaii() {
		t.Fatal("Current not set to Kawaii()")
	}

	dir, err := ThemesDir()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "kawaii.json")); err != nil {
		t.Fatalf("first-run theme file: %v", err)
	}

	SetCurrent(Purple())
	th, err = LoadActive()
	if err != nil {
		t.Fatalf("LoadActive: %v", err)
	}
	if th != Kawaii() || ActiveName() != "kawaii" || Current() != Kawaii() {
		t.Fatal("persisted kawaii was not restored")
	}
}
