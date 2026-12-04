package theme

import "testing"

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
		"red":     Red(),
		"blue":    Blue(),
		"ergo":    Ergo(),
		"rainbow": Rainbow(),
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
