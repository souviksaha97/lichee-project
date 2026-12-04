package main

import (
	"testing"
	"time"
)

func TestNextAlarm(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Berlin")
	// Friday 2026-12-04 22:00 → weekdays alarm at 07:00 is Monday 12-07
	now := time.Date(2026, 12, 4, 22, 0, 0, 0, loc)
	a := AlarmSettings{Enabled: true, Time: "07:00", Days: []int{1, 2, 3, 4, 5}, Minutes: 20}
	if got := nextAlarm(a, now); got != time.Date(2026, 12, 7, 7, 0, 0, 0, loc) {
		t.Fatalf("got %v", got)
	}
	// same day, before the alarm
	now = time.Date(2026, 12, 7, 6, 30, 0, 0, loc)
	if got := nextAlarm(a, now); got != time.Date(2026, 12, 7, 7, 0, 0, 0, loc) {
		t.Fatalf("got %v", got)
	}
	a.Enabled = false
	if !nextAlarm(a, now).IsZero() {
		t.Fatal("disabled alarm should be zero")
	}
}

func TestSunriseCurve(t *testing.T) {
	s0, s1 := sunriseAt(0), sunriseAt(1)
	if s0["brightness"] != 1 || s0["hue"].(int) > 5 {
		t.Fatalf("start %v", s0)
	}
	if s1["brightness"] != 100 || s1["color_temp"] != 4000 {
		t.Fatalf("end %v", s1)
	}
	prev := 0
	for i := 0; i <= 100; i++ {
		b := sunriseAt(float64(i) / 100)["brightness"].(int)
		if b < prev {
			t.Fatalf("brightness went down at %d", i)
		}
		prev = b
	}
}
