package main

import "testing"

func TestLerpHueShortArc(t *testing.T) {
	if h := lerpHue(350, 10, 0.5); h != 0 {
		t.Fatalf("350→10 midpoint = %d, want 0", h)
	}
	if h := lerpHue(10, 350, 0.5); h != 0 {
		t.Fatalf("10→350 midpoint = %d, want 0", h)
	}
}

func TestAlbumFrameSmooth(t *testing.T) {
	pal := []hs{{0, 100}, {120, 80}, {240, 90}}
	ph, _, pb := albumFrame(pal, 70, 0, 0)
	for ts := 1.2; ts < 300; ts += 1.2 {
		h, s, b := albumFrame(pal, 70, 0, ts)
		d := (h-ph+540)%360 - 180
		if d < -12 || d > 12 || b-pb > 3 || pb-b > 3 || s < 60 {
			t.Fatalf("t=%.1f jump hue %d→%d bri %d→%d", ts, ph, h, pb, b)
		}
		if b < 55 || b > 70 {
			t.Fatalf("bri %d out of breathing range", b)
		}
		ph, pb = h, b
	}
	h0, _, _ := albumFrame(pal, 70, 0, 0)
	h1, _, _ := albumFrame(pal, 70, 1, 0)
	if h0 == h1 {
		t.Fatal("bulbs should start on different colours")
	}
}
