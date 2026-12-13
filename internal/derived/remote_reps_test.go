package derived

import "testing"

// SpoolupScale is pyfa's stepped calculateSpoolup (SPOOL_SCALE): a Mutadaptive (max 1.5, +0.1 per cycle)
// at half scale has spooled ceil(7.5) = 8 cycles, i.e. +80 %, not +75 %.
func TestSpoolupScale(t *testing.T) {
	cases := []struct{ max, step, spool, want float64 }{
		{1.5, 0.1, 0, 0}, {1.5, 0.1, 1, 1.5}, {1.5, 0.1, 0.5, 0.8}, {1.5, 0.1, 0.37, 0.6},
		{1.5, 0.1, 0.4, 0.6}, {0, 0.1, 1, 0}, {1.5, 0, 1, 0},
	}
	for _, c := range cases {
		if got := SpoolupScale(c.max, c.step, c.spool); got < c.want-1e-12 || got > c.want+1e-12 {
			t.Errorf("SpoolupScale(%v, %v, %v) = %v, want %v", c.max, c.step, c.spool, got, c.want)
		}
	}
}
