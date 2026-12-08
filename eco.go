package main

// Away / asleep: plugs you mark get switched off when you leave or go to sleep (a speaker on
// standby uses several times what the whole board does), and the board itself idles: no
// Spotify polling while you sleep, display off (see display standby).
//
// "Asleep": sleep mode is on, or it's 01:00–06:00 with every bulb off.

import (
	"log"
	"sync"
	"time"
)

func asleepNow(c Config, pool *bulbPool) bool {
	if sleepModeOn() {
		return true
	}
	if h := localNow().Hour(); h >= 1 && h < 6 {
		for _, b := range c.Bulbs {
			if st := pool.view(b, "bulb", time.Minute); st.Online && st.On {
				return false
			}
		}
		return true
	}
	return false
}

var ecoState = struct {
	sync.Mutex
	asleep bool
}{}

func ecoAsleep() bool {
	ecoState.Lock()
	defer ecoState.Unlock()
	return ecoState.asleep
}

// plugsOff switches off the plugs whose rule says so for this occasion ("leave" or "sleep").
func plugsOff(pool *bulbPool, c Config, occasion string) {
	rules := settings.get().PlugRules
	names := []string{}
	for _, p := range c.Plugs {
		r := rules[p]
		if (occasion == "leave" && !r.LeaveOff) || (occasion == "sleep" && !r.SleepOff) {
			continue
		}
		st := pool.state(p, "plug")
		if !st.Online || !st.On {
			continue
		}
		if _, err := pool.call(p, "set_device_info", map[string]any{"device_on": false}); err == nil {
			names = append(names, st.Name)
		}
	}
	if len(names) > 0 {
		why := map[string]string{"leave": "you left", "sleep": "you're asleep"}[occasion]
		activity.logf("%s switched off: %s", joinNames(names), why)
	}
}

// runEco watches for going to sleep (and waking up).
func runEco(c Config, pool *bulbPool) {
	lastMode := ""
	for {
		time.Sleep(10 * time.Second)
		if m, why := powerMode(); m != lastMode {
			if lastMode != "" {
				log.Printf("power mode: %s (%s)", m, why)
			}
			lastMode = m
		}
		if time.Now().Year() < 2024 {
			continue
		}
		home := isHome()
		now := home && asleepNow(c, pool)
		ecoState.Lock()
		was := ecoState.asleep
		ecoState.asleep = now
		ecoState.Unlock()
		if now && !was {
			activity.logf("Good night: power saving on")
			// sleep mode switches its plugs off itself (at the end, so the last record
			// finishes); and a record playing in the dark isn't bedtime yet
			if !sleepModeOn() && !vinylOn() {
				plugsOff(pool, c, "sleep")
			}
		} else if !now && was {
			activity.logf("Awake: power saving off")
		}
	}
}

// ---------- power modes ----------
// low: away or asleep — display off, no Spotify checks, slow background adjustments.
// medium: home, lights not animating — normal display (capped frame rate), Spotify every 15 s.
// high: lights animating (album colours, disco, fireplace, screen sync, sunrise) — full speed.

func powerMode() (mode, why string) {
	if !settingsPeek(func(s *Settings) bool { return s.PowerModes }) {
		return "high", "power modes off"
	}
	home := isHome()
	if !home {
		return "low", "you're away"
	}
	if ecoAsleep() {
		return "low", "you're asleep"
	}
	if name, _, _ := effects.active(); effectKinds[name].fast {
		return "high", effectTitle(name)
	}
	album.mu.Lock()
	animating := album.active
	album.mu.Unlock()
	if animating {
		return "high", "album colours"
	}
	return "medium", "home"
}

func powerInfo() map[string]any {
	m, why := powerMode()
	return map[string]any{"mode": m, "why": why, "auto": settings.get().PowerModes}
}
