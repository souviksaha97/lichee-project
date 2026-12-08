package main

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestDisplayPreview renders each screen to PNG when PREVIEW_DIR is set (for eyeballing).
func TestDisplayPreview(t *testing.T) {
	dir := os.Getenv("PREVIEW_DIR")
	initTimezone("Europe/Berlin")
	now := time.Date(2026, 12, 4, 21, 47, 12, 200e6, localTZ)
	d := dispData{now: now, temp: 2.2, code: 3, wxOK: true}
	shots := map[string]func(*canvas){}
	shots["clock"] = func(cv *canvas) { drawClock(cv, d) }
	dr := d
	dr.code, dr.day = 63, true
	shots["clock-rain"] = func(cv *canvas) { drawClock(cv, dr) }
	dp := d
	dp.pomo = dispPomo{running: true, phase: "work", round: 2, rounds: 4, endsAt: time.Now().Add(14*time.Minute + 32*time.Second), total: 25 * time.Minute, trees: 1}
	shots["pomo"] = func(cv *canvas) { drawPomo(cv, dp) }
	db := dp
	db.pomo.phase, db.pomo.endsAt, db.pomo.total = "break", time.Now().Add(3*time.Minute+5*time.Second), 5*time.Minute
	shots["pomo-break"] = func(cv *canvas) { drawPomo(cv, db) }
	dn := d
	dn.np = nowPlaying{Playing: true, Title: "Get Lucky", Artist: "Daft Punk, Pharrell Williams", ProgressMs: 130000, DurationMs: 248000}
	dn.npOK, dn.npSince, dn.bpm = true, time.Now(), 116
	shots["playing"] = func(cv *canvas) { drawPlaying(cv, dn) }
	for i, ms := range []int64{0, 1300, 4300*3 + 80, 9*1000 + 6000} {
		de := d
		de.now = time.UnixMilli(now.UnixMilli() + ms)
		name := "eyes" + string(rune('a'+i))
		shots[name] = func(cv *canvas) { drawEyes(cv, de) }
	}
	for _, m := range []struct {
		mood string
		el   time.Duration
	}{{"happy", 400 * time.Millisecond}, {"happy", 5 * time.Second}, {"sad", 1500 * time.Millisecond}, {"sleep", time.Second},
		{"wake", 1300 * time.Millisecond}, {"wake", 2500 * time.Millisecond}, {"wake", 4 * time.Second}} {
		dm := d
		dm.mood, dm.moodStart = m.mood, now.Add(-m.el)
		shots[fmt.Sprintf("mood-%s-%d", m.mood, m.el.Milliseconds())] = func(cv *canvas) { drawEyes(cv, dm) }
	}
	for _, b := range []float64{0.05, 7.2, 8.05, 9.6} {
		bb := b
		shots[fmt.Sprintf("dance-%.0f", b*10)] = func(cv *canvas) { drawDisco(cv, bb) }
	}
	for _, tt := range []float64{3.1, 7.9, 9.5, 29.5} {
		ts := tt
		shots[fmt.Sprintf("coding-%.0f", tt*10)] = func(cv *canvas) { drawCoding(cv, ts) }
	}
	shots["break-face"] = func(cv *canvas) { drawBreak(cv, 1.2) }
	shots["thirsty"] = func(cv *canvas) { drawThirsty(cv, 4.3) }
	shots["turntable"] = func(cv *canvas) { drawTurntable(cv, 1.3) }
	for _, f := range []float64{0.04, 0.18, 0.5, 0.95} {
		ff := f
		shots[fmt.Sprintf("tree-%02.0f", f*100)] = func(cv *canvas) { drawGrowingTree(cv, ff, 2, 1) }
	}
	shots["forest-record"] = func(cv *canvas) { drawForest(cv, 4, true, 4, 3) }
	shots["forest-1"] = func(cv *canvas) { drawForest(cv, 1, false, 5, 3) }
	for _, a := range activities {
		for _, el := range []float64{0.8, 2.0, 3.4, 5.5} {
			aa, ee := a, el
			shots[fmt.Sprintf("act-%s-%02.0f", a, el*10)] = func(cv *canvas) { drawActivity(cv, aa, ee) }
		}
	}
	shots["vinyl-lumi"] = func(cv *canvas) { drawVinylLumi(cv, 0.4) }
	for _, p := range []string{"shiver", "scared", "sweat", "party", "bored", "love"} {
		pp := p
		shots["persona-"+p] = func(cv *canvas) { drawPersona(cv, pp, 4.1) }
	}
	shots["persona-grumpy"] = func(cv *canvas) { drawGrumpy(cv, 1.2, "Globe was on!") }
	shots["welcome-dance"] = func(cv *canvas) { drawWelcome(cv, 2.3) }
	shots["welcome-text"] = func(cv *canvas) { drawWelcome(cv, 7.5) }
	for _, tt := range []float64{0.4, 6*2 + 1, 6*7 + 1.5, 6*9 + 2.6*0 + 0.45} {
		ts := tt
		shots[fmt.Sprintf("movie-%.0f", tt*10)] = func(cv *canvas) { drawMovie(cv, ts) }
	}
	items := []bootItem{{"WiFi", bootOK, "192.168.178.110"}, {"Clock", bootOK, "21:47"}, {"Bulbs", bootOK, "2/2"},
		{"Plugs", bootFail, "1/2"}, {"Weather", bootPending, ""}, {"Spotify", bootPending, ""}}
	shots["boot"] = func(cv *canvas) { drawBootLog(cv, items, 1.3, 9) }
	done := append([]bootItem(nil), items...)
	done[4], done[5] = bootItem{"Weather", bootOK, "2°"}, bootItem{"Spotify", bootOK, "ready"}
	shots["boot-done"] = func(cv *canvas) { drawBootLog(cv, done, 2.2, 20) }
	shots["wifi-connecting"] = func(cv *canvas) { drawWifi(cv, 0.7, false, "") }
	shots["wifi-connected"] = func(cv *canvas) { drawWifi(cv, 0, true, "192.168.178.110") }
	shots["ready"] = func(cv *canvas) { drawReady(cv, dispData{boot: items[:3]}) }
	for name, f := range shots {
		var cv canvas
		f(&cv)
		lit := 0
		for _, b := range cv.px {
			for ; b != 0; b &= b - 1 {
				lit++
			}
		}
		if lit == 0 {
			t.Errorf("%s: blank screen", name)
		}
		if dir == "" {
			continue
		}
		img := image.NewGray(image.Rect(0, 0, oledW*4+8, oledH*4+8))
		for y := 0; y < oledH; y++ {
			for x := 0; x < oledW; x++ {
				c := color.Gray{18}
				if cv.get(x, y) {
					c = color.Gray{235}
				}
				for j := 0; j < 3; j++ {
					for i := 0; i < 3; i++ {
						img.SetGray(4+x*4+i, 4+y*4+j, c)
					}
				}
			}
		}
		fh, _ := os.Create(filepath.Join(dir, name+".png"))
		png.Encode(fh, img)
		fh.Close()
	}
}

// TestAnimations32bit renders every screen at real (large) Unix times: on the 32-bit board,
// int(t*rate) overflows, which once crashed the display with a negative index.
func TestAnimations32bit(t *testing.T) {
	for _, n := range []int{0, 7, 13} {
		if c := cycle(1.796e9+float64(n)*0.37, 10, 8); c < 0 || c >= 8 {
			t.Fatalf("cycle out of range: %d", c)
		}
	}
	now := time.Unix(1796400000, 123e6)
	tt := float64(now.UnixMilli()) / 1000
	items := []bootItem{{"WiFi", bootPending, ""}, {"Clock", bootFail, "x"}}
	var cv canvas
	drawWifi(&cv, tt, false, "")
	drawBootLog(&cv, items, tt, 5)
	drawBreak(&cv, tt)
	drawCoding(&cv, tt)
	drawDisco(&cv, tt)
	drawPomo(&cv, dispData{now: now, pomo: dispPomo{running: true, phase: "work", round: 1, rounds: 4, endsAt: now.Add(time.Minute), total: 25 * time.Minute}})
	drawClock(&cv, dispData{now: now, wxOK: true, code: 63, day: true})
}
