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
	for _, name := range []string{"red", "blue", "ergo"} {
		if _, ok := ByName(name); !ok {
			t.Errorf("missing %s", name)
		}
	}
	if _, ok := ByName("nope"); ok {
		t.Error("unknown name accepted")
	}
}
