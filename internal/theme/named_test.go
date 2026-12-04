package theme

import (
	"os"
	"path/filepath"
	"strings"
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
		Bright:      "#F28B9C",
		Soft:        "#86EFAC",
		Deep:        "#C4B5FD",
		Muted:       "#FDA4AF",
		Text:        "#FDF2F8",
		Dim:         "#D8B4C8",
		Faint:       "#A78B9D",
		BgRoot:      "#1A1218",
		BgReasoning: "#22181F",
		BgActivity:  "#1F161C",
		BgInput:     "#4A2838",
		BgModal:     "#5A3344",
		BgSelect:    "#6B3E52",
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
	// User bubbles fall back to BgInput when Primary is too light to
	// fill behind white text. These floors are WCAG AAA for body text
	// and AA for dim and the blush link colour.
	bg := want.BgInput
	if c := Contrast(want.Text, bg); c < 7 {
		t.Fatalf("text on bubble bg contrast %.2f, want >= 7", c)
	}
	if c := Contrast(want.Dim, bg); c < 4.5 {
		t.Fatalf("dim on bubble bg contrast %.2f, want >= 4.5", c)
	}
	if c := Contrast(want.Primary, bg); c < 4.5 {
		t.Fatalf("primary on bubble bg contrast %.2f, want >= 4.5", c)
	}
	if strings.EqualFold(want.Bright, "#FCD34D") {
		t.Fatal("bright is still the 0.9.299 gold")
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

func TestKawaiiUpgradesStockFile(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	prev := Current()
	t.Cleanup(func() { SetCurrent(prev) })

	dir, err := ThemesDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "kawaii.json")
	if err := writeThemeFile(path, "kawaii", kawaiiV0299()); err != nil {
		t.Fatal(err)
	}

	th, err := SetActive("kawaii")
	if err != nil {
		t.Fatalf("SetActive: %v", err)
	}
	if th != Kawaii() {
		t.Fatalf("stock 0.9.299 file was not upgraded\ngot  %+v\nwant %+v", th, Kawaii())
	}
	disk, err := loadFile("kawaii")
	if err != nil {
		t.Fatal(err)
	}
	if disk != Kawaii() {
		t.Fatalf("on-disk kawaii.json was not rewritten\ngot  %+v\nwant %+v", disk, Kawaii())
	}
}

func TestKawaiiPreservesEditedFile(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	prev := Current()
	t.Cleanup(func() { SetCurrent(prev) })

	edited := kawaiiV0299()
	edited.Bright = "#FF0000"
	dir, err := ThemesDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "kawaii.json")
	if err := writeThemeFile(path, "kawaii", edited); err != nil {
		t.Fatal(err)
	}

	th, err := SetActive("kawaii")
	if err != nil {
		t.Fatalf("SetActive: %v", err)
	}
	if th != edited {
		t.Fatalf("edited kawaii.json was clobbered\ngot  %+v\nwant %+v", th, edited)
	}
	disk, err := loadFile("kawaii")
	if err != nil {
		t.Fatal(err)
	}
	if disk != edited {
		t.Fatalf("on-disk edited file changed\ngot  %+v\nwant %+v", disk, edited)
	}
}
