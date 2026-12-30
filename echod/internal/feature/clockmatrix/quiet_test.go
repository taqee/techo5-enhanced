//go:build cheesecake

package clockmatrix

import "testing"

func TestQuietLevel(t *testing.T) {
	for _, tt := range []struct {
		level float64
		quiet bool
		want  float64
	}{{120, true, 4}, {120, false, 120}, {2, true, 2}} {
		if got := quietLevel(tt.level, 4, tt.quiet); got != tt.want {
			t.Errorf("quietLevel(%v, 4, %v) = %v, want %v", tt.level, tt.quiet, got, tt.want)
		}
	}
}
