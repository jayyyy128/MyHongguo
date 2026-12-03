package app

import "testing"

// The box is free text until a download starts; this is the rule that turns it
// into the group size. A number below 2 is not a group size, so the saved
// setting decides; a non-number falls back the same way.
func TestMergePerFromField(t *testing.T) {
	cases := []struct {
		field    string
		fallback int
		want     int
	}{
		{"10", 8, 10},
		{"", 8, 8},
		{" 12 ", 8, 12},
		{"12 集", 8, 12},
		{"abc", 8, 8},
		{"1", 8, 8},
		{"0", 8, 8},
		{"-3", 8, 8},
		{"9999", 8, 999},
		{"3", 2, 3},
		{"", 1, 5},
		{"", 0, 5},
	}
	for _, c := range cases {
		if got := mergePerFromField(c.field, c.fallback); got != c.want {
			t.Fatalf("mergePerFromField(%q, %d) = %d, want %d", c.field, c.fallback, got, c.want)
		}
	}
}
