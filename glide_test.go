package main

import "testing"

func TestGliderSmooth(t *testing.T) {
	var g glider
	g.toward(10, 100, 30, 0.5, 14, 12, 0.25)
	ph, ps, pb := 10, 100, 30
	for i := 0; i < 40; i++ { // a hard cut: red bright → blue dim
		h, s, b := g.toward(240, 60, 5, 0.5, 14, 12, 0.25)
		dh := ((h-ph)%360+540)%360 - 180
		if dh > 14 || dh < -14 || s-ps > 12 || ps-s > 12 || pb-b > 8 {
			t.Fatalf("step %d too big: %d→%d %d→%d %d→%d", i, ph, h, ps, s, pb, b)
		}
		ph, ps, pb = h, s, b
	}
	if ph != 240 || ps != 60 || pb != 5 {
		t.Fatalf("didn't arrive: %d %d %d", ph, ps, pb)
	}
}
