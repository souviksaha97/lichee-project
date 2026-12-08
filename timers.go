package main

// Timers: a sleep timer that slowly dims the lights and switches them off, and per-plug
// auto-off rules ("off after N hours" and/or "off every day at HH:MM").

import (
	"context"
	"math"
	"strconv"
	"sync"
	"time"
)

// ---------- remembered "on" state ----------
// A fade-to-off leaves the bulb at 1% (Tapo turns a bulb on if you set brightness while
// it is off, so it can't be fixed afterwards). Remember the real look and apply it the
// next time the board switches that bulb on.

var pendingLook = struct {
	sync.Mutex
	m map[string]map[string]any
}{m: map[string]map[string]any{}}

func rememberLook(host string, s bulbState) {
	p := map[string]any{"brightness": max(1, s.Brightness)}
	if s.ColorTemp > 0 {
		p["color_temp"] = s.ColorTemp
	} else {
		p["color_temp"], p["hue"], p["saturation"] = 0, s.Hue, s.Saturation
	}
	pendingLook.Lock()
	pendingLook.m[host] = p
	pendingLook.Unlock()
}

// withLook adds a remembered look to an "on" request and forgets it.
func withLook(host string, params map[string]any) map[string]any {
	if on, _ := params["device_on"].(bool); !on {
		return params
	}
	pendingLook.Lock()
	look := pendingLook.m[host]
	delete(pendingLook.m, host)
	pendingLook.Unlock()
	for k, v := range look {
		if _, set := params[k]; !set {
			params[k] = v
		}
	}
	return params
}

// forgetLook drops the remembered look once the bulb was set explicitly.
func forgetLook(host string) {
	pendingLook.Lock()
	delete(pendingLook.m, host)
	pendingLook.Unlock()
}

// ---------- sleep timer ----------

// quietUntil stops album colours from switching bulbs back on after a sleep timer.
var quietUntil struct {
	sync.Mutex
	t time.Time
}

func isQuiet() bool {
	quietUntil.Lock()
	defer quietUntil.Unlock()
	return time.Now().Before(quietUntil.t)
}

// Sleep mode: the bulbs that are on fade down to a very low warm white; bulbs switched on
// meanwhile come on that way too. With a timer they fade out and switch off at the end (and
// album colours / dusk lights stay off for the night); without one it ends at 07:00, when
// the wake-up light starts, or by hand (lights back to the time-of-day look).
const (
	sleepCT  = 2500
	sleepBri = 5
)

func sleepModeOn() bool {
	name, _, _ := effects.active()
	return name == "sleep"
}

func startSleepMode(pool *bulbPool, c Config, minutes int) {
	if name, _, _ := effects.active(); name == "fireplace" {
		startSleepByFire(pool, c, minutes)
		return
	}
	dur := time.Duration(minutes) * time.Minute
	if minutes > 0 {
		activity.logf("Sleep mode: dim warm light, off in %d min", minutes)
	} else {
		activity.logf("Sleep mode: dim warm light until 07:00")
	}
	gameBedtime()
	effects.start(pool, c, "sleep", "Sleep mode", dur, func(ctx context.Context) bool {
		// dim the bulbs that are on (colour first, then glide the brightness down)
		on := map[string]bulbState{}
		for _, b := range c.Bulbs {
			if s := pool.state(b, "bulb"); s.Online && s.On {
				on[b] = s
				pool.call(b, "set_device_info", map[string]any{"color_temp": sleepCT})
			}
		}
		var wg sync.WaitGroup
		for b, s := range on {
			wg.Add(1)
			go func(b string, from int) {
				defer wg.Done()
				ramp(ctx, pool, b, from, sleepBri, 5*time.Second, true)
			}(b, s.Brightness)
		}
		wg.Wait()
		if minutes <= 0 { // until 07:00 (or stopped / replaced by the wake-up light)
			plugsDone := false
			started := time.Now()
			for ctx.Err() == nil {
				// "off when I sleep" plugs (the record player…) after 45 min: the last record finishes
				if !plugsDone && time.Since(started) > 45*time.Minute {
					plugsOff(pool, c, "sleep")
					plugsDone = true
				}
				if h := localNow().Hour(); h == 7 {
					activity.logf("Sleep mode ended: good morning")
					setMood("wake", 5*time.Second)
					go bioResetLit(pool, c, false)
					return false
				}
				sleepCtx(ctx, 30*time.Second)
			}
			return false
		}
		fade := min(dur/2, 5*time.Minute)
		if !sleepCtx(ctx, dur-fade) {
			return false
		}
		lit := []string{}
		for _, b := range c.Bulbs {
			if s := pool.state(b, "bulb"); s.Online && s.On {
				lit = append(lit, b)
			}
		}
		t0 := time.Now()
		for ctx.Err() == nil {
			t := math.Min(1, time.Since(t0).Seconds()/fade.Seconds())
			for _, b := range lit {
				pool.call(b, "set_device_info", map[string]any{"brightness": max(1, int(math.Round(sleepBri*(1-t))))})
			}
			if t >= 1 || !sleepCtx(ctx, 20*time.Second) {
				break
			}
		}
		if ctx.Err() != nil {
			return false
		}
		for _, b := range lit {
			pool.call(b, "set_device_info", map[string]any{"device_on": false})
		}
		plugsOff(pool, c, "sleep") // the record player etc. go off with the lights
		quietUntil.Lock()
		quietUntil.t = time.Now().Add(8 * time.Hour)
		quietUntil.Unlock()
		activity.logf("Sleep mode: lights off, good night")
		return false // stay off
	})
}

// startSleepByFire: sleep mode while the fireplace burns. The fire settles into low embers
// and burns down over the sleep timer (45 min without one), then the lights go off for the
// night — the fire tells you it's bedtime instead of being replaced by plain dim light.
func startSleepByFire(pool *bulbPool, c Config, minutes int) {
	dur := time.Duration(minutes) * time.Minute
	if minutes <= 0 {
		dur = 45 * time.Minute
	}
	activity.logf("Sleep mode by the fire: embers, out in %d min", int(dur.Minutes()))
	gameBedtime()
	effects.start(pool, c, "sleep", "Sleep mode · by the fire", dur, func(ctx context.Context) bool {
		if !runFireplace(ctx, pool, c, dur, fireStyles["embers"]) {
			return false // stopped by hand
		}
		for _, b := range c.Bulbs {
			pool.call(b, "set_device_info", map[string]any{"device_on": false})
		}
		plugsOff(pool, c, "sleep")
		quietUntil.Lock()
		quietUntil.t = time.Now().Add(8 * time.Hour)
		quietUntil.Unlock()
		activity.logf("The fire is out: good night")
		return false // stay off
	})
}

// stopSleepMode: by hand — back to the normal time-of-day light.
func stopSleepMode(pool *bulbPool, c Config) {
	if !sleepModeOn() {
		return
	}
	effects.stop(pool, false)
	activity.logf("Sleep mode stopped")
	setMood("wake", 5*time.Second) // the face wakes up (and the display with it)
	bioResetLit(pool, c, false)
}

// ---------- plug auto-off ----------

type plugWatch struct {
	mu       sync.Mutex
	onSince  map[string]time.Time
	offAtDay map[string]string // date the daily off-at last fired
	names    map[string]string
}

var plugs = &plugWatch{onSince: map[string]time.Time{}, offAtDay: map[string]string{}, names: map[string]string{}}

func (p *plugWatch) since(host string) time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.onSince[host]
}

func runPlugRules(pool *bulbPool, c Config) {
	for {
		time.Sleep(30 * time.Second)
		if time.Now().Year() < 2024 {
			continue
		}
		rules := settings.get().PlugRules
		now := localNow()
		for _, host := range c.Plugs {
			st := pool.state(host, "plug")
			if !st.Online {
				continue
			}
			plugs.mu.Lock()
			plugs.names[host] = st.Name
			if !st.On {
				delete(plugs.onSince, host)
				plugs.mu.Unlock()
				continue
			}
			if plugs.onSince[host].IsZero() {
				plugs.onSince[host] = time.Now()
			}
			since := plugs.onSince[host]
			plugs.mu.Unlock()

			r := rules[host]
			reason := ""
			if r.MaxHours > 0 && time.Since(since) >= time.Duration(r.MaxHours*float64(time.Hour)) {
				reason = "on for " + fmtHours(r.MaxHours)
			}
			if hh, mm, ok := parseHHMM(r.OffAt); ok {
				at := time.Date(now.Year(), now.Month(), now.Day(), hh, mm, 0, 0, now.Location())
				today := now.Format("2006-01-02")
				plugs.mu.Lock()
				fired := plugs.offAtDay[host] == today
				plugs.mu.Unlock()
				// fire once per day, within an hour after the set time
				if !fired && !now.Before(at) && now.Sub(at) < time.Hour {
					plugs.mu.Lock()
					plugs.offAtDay[host] = today
					plugs.mu.Unlock()
					reason = "it's " + r.OffAt
				}
			}
			if reason == "" {
				continue
			}
			if _, err := pool.call(host, "set_device_info", map[string]any{"device_on": false}); err == nil {
				plugs.mu.Lock()
				delete(plugs.onSince, host)
				plugs.mu.Unlock()
				activity.logf("%s switched off automatically (%s)", st.Name, reason)
			}
		}
	}
}

func fmtHours(h float64) string {
	if h == math.Trunc(h) {
		return strconv.Itoa(int(h)) + " h"
	}
	return strconv.Itoa(int(math.Round(h*60))) + " min"
}
