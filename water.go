package main

// Drink-water reminder: while you're home (09:00–22:00, not in sleep mode), every so often
// the display shows a thirsty face with a glass of water and your phone gets a notification
// with a "Done" button. Tapping it (or "I drank some" on the web page) resets the timer and
// the face says "Ahh!". During a Pomodoro work phase the reminder waits for the break.

import (
	"fmt"
	"math"
	"sync"
	"time"
)

type WaterSettings struct {
	Enabled bool   `json:"enabled"`
	Every   int    `json:"every"` // minutes
	From    string `json:"from"`  // "09:00"
	To      string `json:"to"`    // "22:00"
}

var water = struct {
	sync.Mutex
	last  time.Time // last drink (or arrival)
	day   string
	count int // glasses today
}{last: time.Now()}

func waterInfo() map[string]any {
	s := settings.get().Water
	water.Lock()
	defer water.Unlock()
	today := 0
	if water.day == localNow().Format("2006-01-02") {
		today = water.count
	}
	next := water.last.Add(time.Duration(s.Every) * time.Minute)
	return map[string]any{"settings": s, "next_at": next.Unix(), "today": today}
}

// drankWater: the "Done" button or the web page.
func drankWater(source string) {
	water.Lock()
	water.last = time.Now()
	d := localNow().Format("2006-01-02")
	if water.day != d {
		water.day, water.count = d, 0
	}
	water.count++
	n := water.count
	water.Unlock()
	setMood("drank", 5*time.Second)
	gameWater()
	habitLog("drank water", source)
	activity.logf("Drank some water (%s) · %d today", source, n)
}

func inWindow(now time.Time, from, to string) bool {
	fh, fm, ok1 := parseHHMM(from)
	th, tm, ok2 := parseHHMM(to)
	if !ok1 || !ok2 {
		return true
	}
	m := now.Hour()*60 + now.Minute()
	return m >= fh*60+fm && m < th*60+tm
}

func runWater(c Config) {
	for {
		time.Sleep(30 * time.Second)
		s := settings.get().Water
		presence.mu.Lock()
		home := presence.present
		presence.mu.Unlock()
		now := localNow()
		if !s.Enabled || !home || sleepModeOn() || !inWindow(now, s.From, s.To) || time.Now().Year() < 2024 {
			if !home { // timer starts again when you're back
				water.Lock()
				water.last = time.Now()
				water.Unlock()
			}
			continue
		}
		water.Lock()
		due := time.Since(water.last) >= time.Duration(max(15, s.Every))*time.Minute
		water.Unlock()
		if !due {
			continue
		}
		pomo.mu.Lock()
		working := pomo.running && pomo.phase == "work"
		pomo.mu.Unlock()
		if working {
			continue // remind on the break
		}
		remindWater()
	}
}

func remindWater() {
	water.Lock()
	water.last = time.Now() // next reminder one interval from now, drunk or not
	water.Unlock()
	setMood("water", time.Minute)
	activity.logf("Water reminder")
	if notif != nil {
		go notif.send("Time for some water 💧", "Have a glass of water. Tap Done when you have.", "droplet",
			[]ntfyAction{{"Done ✓", "water done"}})
	}
}

// ---------- faces ----------

// drawThirsty: tired eyes glancing at a glass of water whose surface sloshes, a drop falling
// in, and "Drink water!" now and then.
func drawThirsty(cv *canvas, t float64) {
	look := 6 * smoothstep(math.Min(1, math.Mod(t, 4)/0.5)) // glance towards the glass
	if math.Mod(t, 4) > 3 {
		look = 6 * (1 - smoothstep((math.Mod(t, 4)-3)/0.5))
	}
	for i, cx := range []float64{34, 72} {
		x, y := int(cx+look)-14, 16
		cv.rrect(x, y, 28, 22, 7, true)
		for k := 0; k < 28; k++ { // droopy, thirsty lids
			cv.fill(x+k, y, 1, 7, false)
		}
		_ = i
	}
	// the glass
	gx, gy := 100, 26
	for y := 0; y < 32; y++ {
		inset := y / 10
		cv.set(gx+inset, gy+y, true)
		cv.set(gx+22-inset, gy+y, true)
	}
	cv.fill(gx+3, gy+31, 17, 1, true)
	level := gy + 12
	for x := 2; x < 21; x++ {
		wave := int(math.Round(1.5 * math.Sin(t*4+float64(x)/2.5)))
		for y := level + wave; y < gy+31; y++ {
			if (x+y)%2 == 0 || y > level+wave+1 {
				cv.set(gx+x, y, true)
			}
		}
	}
	if p := math.Mod(t, 1.6) / 1.6; p < 0.7 { // a drop falls in
		cv.rrect(gx+10, gy-14+int(p*24), 3, 4, 1, true)
	}
	if math.Mod(t, 6) > 3.5 {
		cv.text(4, 50, "Drink water!", 1)
	}
}

func drawDrank(cv *canvas, el float64) {
	for i, cx := range []float64{44, 84} {
		eyeShape(cv, cx, 22-2*math.Abs(math.Sin(el*5)), 28, 26, i*2-1, "happy")
	}
	msg := "Ahh!"
	water.Lock()
	if water.count > 1 {
		msg = fmt.Sprintf("Ahh! %d today", water.count)
	}
	water.Unlock()
	cv.text((oledW-textWidth(msg, 1))/2, 48, msg, 1)
}
