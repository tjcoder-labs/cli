package theme

import "testing"

func TestPurpleMatchesPriorDerivation(t *testing.T) {
	got := Purple()
	want := MustNew(DefaultPrimary, true)
	if got != want {
		t.Fatalf("Purple() != MustNew(DefaultPrimary, true)\ngot  %+v\nwant %+v", got, want)
	}
}
