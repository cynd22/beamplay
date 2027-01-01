package present

import "testing"

// A 4K monitor at 1.45 with a 1080p one directly below: KWin gives the
// fullscreen window 1490 rows, the lower monitor starts at 1490, and SDL
// named the lower one. The player then closed: "window on different display".
func TestWindowTouchingTheNextMonitorStaysPut(t *testing.T) {
	home := [6]int{0, 0, 2648, 1490, 3840, 2160}
	below := [6]int{516, 1490, 1670, 939, 1920, 1080}
	beside := [6]int{2649, 0, 1200, 2133, 1440, 2560}
	for _, tc := range []struct {
		name  string
		other [6]int
		w, h  int
		want  bool
	}{
		{"touches the one below", below, 3840, 2160, true},
		{"touches the one beside", beside, 3840, 2160, true},
		{"really on the one below", below, 1920, 1080, false},
		{"far away", [6]int{9000, 0, 1920, 1080, 1920, 1080}, 3840, 2160, false},
		{"twin monitor: cannot tell, so believe SDL", [6]int{2649, 0, 2648, 1490, 3840, 2160}, 3840, 2160, false},
		{"neither size", below, 2560, 1440, false},
	} {
		if got := testOnlyTouches(home, tc.other, tc.w, tc.h); got != tc.want {
			t.Errorf("%s: %t", tc.name, got)
		}
	}
}
