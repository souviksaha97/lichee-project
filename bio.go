package main

// Biorhythm: white light follows the day like daylight does: neutral-cool around midday,
// warmer as the sun sets, warmest late at night. Only bulbs in white mode are touched; a
// bulb whose temperature you change yourself is left alone until it's switched off.

import (
	"math"
	"sync"
	"time"
)

var bio = struct {
	sync.Mutex
	white    map[string]bool // bulb was in white mode when last seen
	wasOn    map[string]bool
	lastSet  map[string][2]int // colour temperature, brightness
	override map[string]bool
}{white: map[string]bool{}, wasOn: map[string]bool{}, lastSet: map[string][2]int{}, override: map[string]bool{}}

// bioCT is the colour temperature for this moment (Kelvin, Tapo range 2500–6500), made
// warmer when it's cold outside (forecast temperature): cosy light on a cold day.
func bioCT(t time.Time, lat, lon float64) int {
	k := float64(bioCTBase(t, lat, lon))
	if settings.get().Daylight.ColdWarm {
		if h, ok := hourAt(weather.snapshot(), t); ok {
			k -= coldShift(h.Temp)
		}
	}
	return int(math.Max(2500, math.Round(k/50)*50))
}

// coldShift: 0 K at 15 °C and above, growing to 700 K warmer at -5 °C and below.
func coldShift(temp float64) float64 {
	return 700 * math.Max(0, math.Min(1, (15-temp)/20))
}

func bioCTBase(t time.Time, lat, lon float64) int {
	el := sunElevation(t, lat, lon)
	var k float64
	switch {
	case el >= 25:
		k = 5500
	case el >= 0:
		k = 3600 + 1900*smoothstep(el/25)
	case el >= -6:
		k = 2700 + 900*(el+6)/6
	default:
		k = 2700
	}
	// late evening: ease down to the warmest white from 21:00 to 22:00, until 05:00
	lt := t.In(localTZ)
	h := float64(lt.Hour()) + float64(lt.Minute())/60
	switch {
	case h >= 22 || h < 5:
		k = 2500
	case h >= 21:
		k = math.Min(k, k+(2500-k)*(h-21))
	}
	return int(math.Round(k/50) * 50)
}

// bioBri: the time-of-day brightness, capped to the automation maximum.
func bioBri(t time.Time, lat, lon float64) int { return capBri(bioBriRaw(t, lat, lon)) }

// bioBriRaw is the brightness for this moment: full by day, mellow (~18%) once the sun has
// set, 12% by 22:00 and 10% at night, so the room winds down with you.
func bioBriRaw(t time.Time, lat, lon float64) int {
	el := sunElevation(t, lat, lon)
	var b float64
	switch {
	case el >= 10:
		b = 100
	case el >= 0:
		b = 40 + 6*el // late afternoon: 40% at sunset → 100% with the sun 10° up
	case el >= -6:
		b = 18 + 22*(el+6)/6 // twilight: down to a mellow 18%
	default:
		b = 18
	}
	lt := t.In(localTZ)
	h := float64(lt.Hour()) + float64(lt.Minute())/60
	switch {
	case h >= 22 || h < 5:
		b = math.Min(b, 10) // night: just enough to see
	case h >= 19:
		b = math.Min(b, 18-6*(h-19)/3) // 18% at 19:00 → 12% at 22:00
	}
	return int(math.Round(b))
}

// bioOverride: you set a temperature or colour yourself; leave this bulb until it's off.
func bioOverride(host string) {
	bio.Lock()
	bio.override[host] = true
	bio.Unlock()
}

// bioOnLook makes a plain "switch on" come on at the right temperature straight away.
func bioOnLook(c Config, host string, p map[string]any) {
	if sleepModeOn() { // sleep mode: everything comes on dim and warm
		delete(p, "hue")
		delete(p, "saturation")
		p["color_temp"], p["brightness"] = sleepCT, sleepBri
		return
	}
	if !settings.get().Daylight.Biorhythm {
		return
	}
	if _, set := p["hue"]; set {
		return
	}
	if ct, set := p["color_temp"].(int); set && ct == 0 {
		return
	}
	bio.Lock()
	white := bio.white[host]
	bio.Unlock()
	if white {
		p["color_temp"] = bioCT(time.Now(), c.Lat, c.Lon)
		p["brightness"] = bioBri(time.Now(), c.Lat, c.Lon)
	}
}

func runBiorhythm(c Config, pool *bulbPool) {
	tick := 0
	for {
		time.Sleep(20 * time.Second)
		tick++
		if pm, _ := powerMode(); pm == "low" && tick%3 != 0 {
			continue // low power: every 60 s
		}
		on := settings.get().Daylight.Biorhythm
		effectName, _, _ := effects.active()
		album.mu.Lock()
		animated := map[string]bool{}
		for b := range album.animated {
			animated[b] = true
		}
		albumOn := album.active
		album.mu.Unlock()
		daylight.mu.Lock()
		auto := map[string]bool{}
		for b := range daylight.auto {
			auto[b] = true
		}
		daylight.mu.Unlock()
		if effectName != "" || albumOn {
			continue // a scene owns the bulbs; restoring them is its job
		}
		target, targetBri := bioCT(time.Now(), c.Lat, c.Lon), bioBri(time.Now(), c.Lat, c.Lon)
		for _, b := range c.Bulbs {
			st := pool.state(b, "bulb")
			if !st.Online {
				continue
			}
			bio.Lock()
			justOn := st.On && !bio.wasOn[b]
			bio.wasOn[b] = st.On
			if !st.On {
				delete(bio.override, b) // next time it's on, follow the day again
				delete(bio.lastSet, b)
				bio.Unlock()
				continue
			}
			bio.white[b] = st.ColorTemp > 0
			last, had := bio.lastSet[b]
			if had && !justOn && (abs(st.ColorTemp-last[0]) > 60 || abs(st.Brightness-last[1]) > 2) {
				bio.override[b] = true // changed in the Tapo app or elsewhere
			}
			skip := !on || bio.override[b] || st.ColorTemp == 0 || animated[b] || auto[b]
			bio.Unlock()
			if skip || (abs(target-st.ColorTemp) < 50 && st.Brightness == targetBri) {
				if !skip {
					bio.Lock()
					bio.lastSet[b] = [2]int{st.ColorTemp, st.Brightness}
					bio.Unlock()
				}
				continue
			}
			next, nextBri := target, targetBri
			if !justOn { // gently, a little every 20 s
				next, nextBri = stepToward(st.ColorTemp, target, 100), stepToward(st.Brightness, targetBri, 2)
			}
			if _, err := pool.call(b, "set_device_info", map[string]any{"color_temp": next, "brightness": nextBri}); err == nil {
				bio.Lock()
				bio.lastSet[b] = [2]int{next, nextBri}
				bio.Unlock()
			}
		}
	}
}

// bioReset is the "back to biorhythm" button: bulbs that are on (all of them if none
// is) go to the time-of-day white and follow the day again.
func bioReset(pool *bulbPool, c Config) { bioResetLit(pool, c, true) }

// bioResetLit: like bioReset; with switchOn false, bulbs that are off stay off.
func bioResetLit(pool *bulbPool, c Config, switchOn bool) {
	ct, bri := bioCT(time.Now(), c.Lat, c.Lon), bioBri(time.Now(), c.Lat, c.Lon)
	on := []string{}
	for _, b := range c.Bulbs {
		if st := pool.view(b, "bulb", 10*time.Second); st.Online && st.On {
			on = append(on, b)
		}
	}
	targets := on
	if len(on) == 0 {
		if !switchOn {
			return
		}
		targets = c.Bulbs
	}
	for _, b := range targets {
		stopFade(b)
		forgetLook(b)
		dropAutoLight(b)
		album.dropBulb(b)
		bio.Lock()
		delete(bio.override, b)
		bio.white[b] = true
		bio.lastSet[b] = [2]int{ct, bri}
		bio.Unlock()
	}
	if len(on) == 0 {
		fadePower(pool, c, targets, true, map[string]any{"color_temp": ct, "brightness": bri})
	} else {
		for _, b := range targets {
			go pool.call(b, "set_device_info", map[string]any{"color_temp": ct, "brightness": bri})
		}
	}
	activity.logf("Back to biorhythm: %d K, %d%%", ct, bri)
}
