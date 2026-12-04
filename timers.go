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

func startSleepTimer(pool *bulbPool, c Config, minutes int) {
	dur := time.Duration(minutes) * time.Minute
	fade := min(dur/2, 10*time.Minute) // dim over the last part (max 10 min)
	activity.logf("Sleep timer: lights off in %d min", minutes)
	effects.start(pool, c, "sleep", "Sleep timer", dur, func(ctx context.Context) bool {
		if !sleepCtx(ctx, dur-fade) {
			return false
		}
		start := map[string]bulbState{}
		for _, b := range c.Bulbs {
			if s := pool.state(b, "bulb"); s.Online && s.On {
				start[b] = s
			}
		}
		t0 := time.Now()
		for {
			t := math.Min(1, time.Since(t0).Seconds()/fade.Seconds())
			for b, s := range start {
				bri := int(math.Round(float64(s.Brightness) - t*float64(s.Brightness-1)))
				pool.call(b, "set_device_info", map[string]any{"brightness": max(1, bri)})
			}
			if t >= 1 || !sleepCtx(ctx, 15*time.Second) {
				break
			}
		}
		if ctx.Err() != nil {
			return false
		}
		for b, s := range start {
			pool.call(b, "set_device_info", map[string]any{"device_on": false})
			rememberLook(b, s)
		}
		quietUntil.Lock()
		quietUntil.t = time.Now().Add(8 * time.Hour)
		quietUntil.Unlock()
		activity.logf("Sleep timer: lights off, good night")
		return false // stay off
	})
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
