package scheduler

import (
	"testing"
	"time"
)

func TestIsInWindow(t *testing.T) {
	loc := time.FixedZone("Asia/Colombo", 5*3600+30*60)

	cases := []struct {
		name  string
		hour  int
		min   int
		start string
		end   string
		want  bool
	}{
		{"before start 00:04", 0, 4, "00:05", "06:55", false},
		{"exact start 00:05", 0, 5, "00:05", "06:55", true},
		{"middle 03:30", 3, 30, "00:05", "06:55", true},
		{"before end 06:54", 6, 54, "00:05", "06:55", true},
		{"exact end 06:55", 6, 55, "00:05", "06:55", false},
		{"daytime 14:00", 14, 0, "00:05", "06:55", false},
		{"wrap midnight 23:45", 23, 45, "23:30", "06:55", true},
		{"wrap early morning 02:00", 2, 0, "23:30", "06:55", true},
		{"wrap daytime 10:00", 10, 0, "23:30", "06:55", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Date(2026, 12, 5, tc.hour, tc.min, 0, 0, loc)
			got := IsInWindow(now, tc.start, tc.end)
			if got != tc.want {
				t.Fatalf("IsInWindow(%02d:%02d, %s, %s) = %v, want %v", tc.hour, tc.min, tc.start, tc.end, got, tc.want)
			}
		})
	}
}
