package main

// Wake-up light: a sunrise over the bulbs that ends at the alarm time.
// Deep red at 1% → orange → warm white → bright neutral white, with a curve that stays
// dim for longer (eyes are most sensitive at the start). The lights stay on afterwards.

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"
)

// sunriseAt returns the light settings at progress t (0..1).
func sunriseAt(t float64) map[string]any {
	t = math.Max(0, math.Min(1, t))
	bri := 1 + int(math.Round(99*math.Pow(t, 1.8)))
	switch {
	case t < 0.4: // deep red → orange
		u := t / 0.4
		return map[string]any{"color_temp": 0, "hue": int(math.Round(2 + 22*u)), "saturation": 100, "brightness": bri}
	case t < 0.7: // orange → pale amber
		u := (t - 0.4) / 0.3
		return map[string]any{"color_temp": 0, "hue": int(math.Round(24 + 14*u)), "saturation": int(math.Round(100 - 45*u)), "brightness": bri}
	default: // warm white 2500 K → 4000 K
		u := (t - 0.7) / 0.3
		return map[string]any{"color_temp": int(math.Round(2500+1500*u)/100) * 100, "brightness": bri}
	}
}

func runSunrise(ctx context.Context, pool *bulbPool, c Config, dur time.Duration) {
	start := time.Now()
	step := max(5*time.Second, dur/150)
	first := true
	for {
		t := time.Since(start).Seconds() / dur.Seconds()
		p := sunriseAt(t)
		p["brightness"] = scaleBri(p["brightness"].(int))
		if first {
			p["device_on"] = true
			first = false
		}
		for _, b := range c.Bulbs {
			pool.call(b, "set_device_info", p)
		}
		if t >= 1 || !sleepCtx(ctx, step) {
			return
		}
	}
}

func startWakeup(pool *bulbPool, c Config, dur time.Duration, why string) {
	activity.logf("Wake-up light started (%s)", why)
	setMood("wake", 5*time.Second)
	effects.start(pool, c, "wakeup", "Wake-up light", dur, func(ctx context.Context) bool {
		runSunrise(ctx, pool, c, dur)
		if ctx.Err() == nil {
			activity.logf("Wake-up light finished: good morning")
		}
		return false // keep the lights on
	})
}

func parseHHMM(s string) (int, int, bool) {
	h, m, ok := strings.Cut(s, ":")
	if !ok {
		return 0, 0, false
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, 0, false
	}
	return hh, mm, true
}

// nextAlarm returns the next alarm time after now (zero if disabled or no days).
func nextAlarm(a AlarmSettings, now time.Time) time.Time {
	hh, mm, ok := parseHHMM(a.Time)
	if !a.Enabled || !ok || len(a.Days) == 0 {
		return time.Time{}
	}
	for d := 0; d < 8; d++ {
		day := now.AddDate(0, 0, d)
		at := time.Date(day.Year(), day.Month(), day.Day(), hh, mm, 0, 0, now.Location())
		if !at.After(now) {
			continue
		}
		for _, wd := range a.Days {
			if int(at.Weekday()) == wd {
				return at
			}
		}
	}
	return time.Time{}
}

// runAlarmScheduler starts the sunrise so it ends exactly at the alarm time.
func runAlarmScheduler(pool *bulbPool, c Config) {
	var lastFired time.Time
	for {
		time.Sleep(10 * time.Second)
		if time.Now().Year() < 2024 {
			continue // clock not set yet
		}
		a := settings.get().Alarm
		now := localNow()
		at := nextAlarm(a, now)
		if at.IsZero() || at.Equal(lastFired) {
			continue
		}
		lead := time.Duration(max(1, a.Minutes)) * time.Minute
		if now.Before(at.Add(-lead)) {
			continue
		}
		lastFired = at
		if a.HomeOnly {
			presence.mu.Lock()
			home := presence.present
			presence.mu.Unlock()
			if !home {
				activity.logf("Wake-up light skipped: you're not home")
				continue
			}
		}
		startWakeup(pool, c, at.Sub(time.Now()), "alarm "+a.Time)
	}
}
