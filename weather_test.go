package main

import (
	"math"
	"testing"
	"time"
)

func TestRadiationInterp(t *testing.T) {
	h := []wxHour{{T: 3600, Rad: 0}, {T: 7200, Rad: 100}}
	if r, ok := radiationAt(h, time.Unix(3600, 0)); !ok || r != 50 {
		t.Fatalf("got %v %v, want 50", r, ok)
	}
	if _, ok := radiationAt(h, time.Unix(9000, 0)); ok {
		t.Fatal("outside forecast should be unknown")
	}
}

func TestLuxInverse(t *testing.T) {
	for _, el := range []float64{-6, -3, -2, 0, 1.5, 5} {
		if got := elevationForLux(clearLux(el)); math.Abs(got-el) > 0.01 {
			t.Fatalf("inverse of %v = %v", el, got)
		}
	}
}

func TestJudgeDark(t *testing.T) {
	s := DaylightSettings{Weather: true, SunPoint: -2}
	if d, _ := judgeDark(3, 1, s, false, 0); d {
		t.Fatal("clear sky, sun 3° up: not dark yet (this switched the lights on too early)")
	}
	if d, why := judgeDark(-3, 1, s, false, 0); !d || why != "twilight" {
		t.Fatalf("clear sky, sun 3° down: %v %q", d, why)
	}
	if d, why := judgeDark(1, 0.1, s, false, 63); !d || why != "rain" {
		t.Fatalf("heavy rain at sun 1°: %v %q", d, why)
	}
	if d, _ := judgeDark(20, 0.1, s, false, 63); d {
		t.Fatal("rainy midday is not twilight-dark")
	}
	if d, _ := judgeDark(-1.8, 1, s, true, 0); !d {
		t.Fatal("hysteresis: stays dark just above the point")
	}
	s.Weather = false
	if d, _ := judgeDark(1, 0.1, s, false, 63); d {
		t.Fatal("weather off: only the sun counts")
	}
}

func TestAutoLook(t *testing.T) {
	if l := autoLook(-2, 10, 150); l != (lookWB{2700, 70}) {
		t.Fatalf("evening look %v", l)
	}
	if l := autoLook(5, 1, 150); l.Bri != 100 || l.CT != 4000 {
		t.Fatalf("very gloomy look %v", l)
	}
}

func TestBioCT(t *testing.T) {
	initTimezone("Europe/Berlin")
	at := func(s string) int {
		tm, _ := time.ParseInLocation("2006-01-02 15:04", s, localTZ)
		return bioCT(tm, 49.0, 8.4)
	}
	noon, eve, late, night := at("2026-06-21 13:30"), at("2026-12-04 17:30"), at("2026-12-04 21:30"), at("2026-12-04 23:30")
	if noon != 5500 || eve != 2700 || night != 2500 || late <= 2500 || late >= 2700 {
		t.Fatalf("noon %d eve %d 21:30 %d night %d", noon, eve, late, night)
	}
}

func TestBioBri(t *testing.T) {
	initTimezone("Europe/Berlin")
	at := func(s string) int {
		tm, _ := time.ParseInLocation("2006-01-02 15:04", s, localTZ)
		return bioBriRaw(tm, 49.0, 8.4)
	}
	if v := at("2026-06-21 13:00"); v != 100 {
		t.Fatalf("summer noon %d", v)
	}
	if v := at("2026-12-04 17:30"); v < 10 || v > 20 {
		t.Fatalf("winter evening %d (want 10-20)", v)
	}
	if v := at("2026-12-04 21:00"); v != 14 {
		t.Fatalf("21:00 %d", v)
	}
	if v := at("2026-12-04 23:00"); v != 10 {
		t.Fatalf("23:00 %d", v)
	}
}

func TestColdShift(t *testing.T) {
	if coldShift(20) != 0 || coldShift(15) != 0 || coldShift(-5) != 700 || coldShift(-20) != 700 || coldShift(5) != 350 {
		t.Fatal("cold shift curve")
	}
}

func TestAutoMax(t *testing.T) {
	settings.s.AutoMax = 30
	defer func() { settings.s.AutoMax = 0 }()
	if scaleBri(100) != 30 || scaleBri(55) != 17 || scaleBri(1) != 1 {
		t.Fatalf("scale: %d %d %d", scaleBri(100), scaleBri(55), scaleBri(1))
	}
	if capBri(70) != 30 || capBri(16) != 16 {
		t.Fatalf("cap: %d %d", capBri(70), capBri(16))
	}
}
