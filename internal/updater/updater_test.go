package updater

import "testing"

func TestIsNewer(t *testing.T) {
	cases := []struct {
		remote  string
		current string
		want    bool
	}{
		{"2.0", "1.2", true},
		{"2.1", "2.0", true},
		{"2.0", "2.0", false},
		{"1.2", "2.0", false},
		{"v2.1.0", "2.0", true},
	}
	for _, tc := range cases {
		if got := IsNewer(tc.remote, tc.current); got != tc.want {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", tc.remote, tc.current, got, tc.want)
		}
	}
}
