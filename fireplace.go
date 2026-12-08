package main

// Fireplace: a flame simulation across the bulbs.
//
// Improvements over the old fireplace.py:
//   - one shared "fire" (slow breathing + occasional gusts) with each bulb flickering on
//     top of it independently, so the lamps feel like parts of the same fire, not clones;
//   - colour follows heat like a real flame: brighter moments drift towards amber/yellow,
//     dim moments towards deep red;
//   - bulbs are driven in parallel and update on slightly random intervals, which hides
//     the ~0.1–0.3 s latency of each command instead of making it a visible rhythm;
//   - a gradual burn-down in the last part of the run, ending in embers, then the bulbs
//     go back to exactly how they were before (or off, if they were off);
//   - runs on the board, so it doesn't need the laptop.

import (
	"context"
	"math"
	"math/rand"
	"strconv"
	"sync"
	"time"
)

type fireStyle struct {
	name       string
	minB, maxB float64 // brightness range (%)
	flicker    float64 // per-bulb flicker strength
	gustChance float64 // per second
	interval   time.Duration
}

var fireStyles = map[string]fireStyle{
	"cosy":   {"cosy", 12, 70, 0.10, 0.05, 260 * time.Millisecond},
	"lively": {"lively", 15, 95, 0.20, 0.15, 200 * time.Millisecond},
	"embers": {"embers", 3, 22, 0.06, 0.02, 320 * time.Millisecond}, // falling asleep by the fire
}

// fire holds the shared state every bulb reads from.
type fire struct {
	mu    sync.Mutex
	heat  float64 // 0..1
	gust  float64 // decaying boost from a gust
	phase float64
}

func (f *fire) step(dt float64, style fireStyle, target float64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.phase += dt
	breathing := 0.08 * math.Sin(f.phase*2*math.Pi/7) // ~7 s slow swell
	f.heat += (target+breathing-f.heat)*0.15*dt*4 + rand.NormFloat64()*0.03*math.Sqrt(dt)
	if rand.Float64() < style.gustChance*dt {
		f.gust = 0.25 + rand.Float64()*0.25
	}
	f.gust *= math.Exp(-dt * 1.5)
	f.heat = math.Max(0, math.Min(1, f.heat))
}

func (f *fire) level() float64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return math.Min(1, f.heat+f.gust)
}

// flameColour maps heat (0..1) to a Tapo hue/saturation/brightness.
func flameColour(h float64, style fireStyle) (hue, sat, bri int) {
	hue = int(math.Round(4 + h*34))   // deep red 4° … amber 38°
	sat = int(math.Round(100 - h*18)) // hotter = a little less saturated
	bri = int(math.Round(style.minB + h*(style.maxB-style.minB)))
	return hue, sat, max(1, min(100, bri))
}

// runFireplace drives the bulbs until ctx ends or dur passes (dur 0 = until stopped).
// It returns true if the fire burned out on its own.
func runFireplace(ctx context.Context, pool *bulbPool, c Config, dur time.Duration, style fireStyle) bool {
	f := &fire{heat: 0.55}
	start := time.Now()
	burnDown := min(dur/5, 20*time.Minute) // last 20% (max 20 min) fades to embers
	target := func() float64 {
		left := dur - time.Since(start)
		if dur == 0 || left > burnDown {
			return 0.6
		}
		return 0.6 * math.Max(0, left.Seconds()/burnDown.Seconds())
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if dur > 0 {
		go func() {
			if sleepCtx(runCtx, dur) {
				cancel()
			}
		}()
	}

	go func() { // the shared fire, simulated at 10 Hz
		last := time.Now()
		for sleepCtx(runCtx, 100*time.Millisecond) {
			now := time.Now()
			f.step(now.Sub(last).Seconds(), style, target())
			last = now
		}
	}()

	var wg sync.WaitGroup
	for i, b := range c.Bulbs {
		wg.Add(1)
		go func(i int, host string) {
			defer wg.Done()
			// each bulb flickers on its own; later bulbs sit a little lower, like side flames
			offset := -0.08 * float64(i)
			local, flick := 0.0, 0.0
			var g glider
			last := [3]int{-1, -1, -1}
			pool.call(host, "set_device_info", map[string]any{"device_on": true, "color_temp": 0})
			for {
				jitter := time.Duration(rand.Int63n(int64(style.interval / 4)))
				if !sleepCtx(runCtx, style.interval+jitter) {
					return
				}
				// flicker: filtered noise, so the flame wavers instead of jumping
				flick = flick*0.7 + rand.NormFloat64()*style.flicker*0.3
				local = local*0.6 + flick*0.4
				h := math.Max(0, math.Min(1, f.level()+offset+local))
				th, ts, tb := flameColour(h, style)
				hue, sat, bri := g.toward(float64(th), float64(ts), float64(scaleBri(tb)), 0.45, 3, 4, 0.12)
				if [3]int{hue, sat, bri} == last {
					continue
				}
				if _, err := pool.call(host, "set_device_info", map[string]any{"hue": hue, "saturation": sat, "brightness": bri}); err == nil {
					last = [3]int{hue, sat, bri}
				}
			}
		}(i, b)
	}
	<-runCtx.Done()
	wg.Wait()
	return ctx.Err() == nil
}

func startFireplace(pool *bulbPool, c Config, minutes int, styleName string) {
	style, ok := fireStyles[styleName]
	if !ok {
		style = fireStyles["cosy"]
	}
	dur := time.Duration(max(0, minutes)) * time.Minute
	activity.logf("Fireplace started (%s, %s)", style.name, durText(minutes))
	effects.start(pool, c, "fireplace", "Fireplace · "+style.name, dur, func(ctx context.Context) bool {
		if runFireplace(ctx, pool, c, dur, style) {
			activity.logf("Fireplace burned out, lights restored")
			return true // restore the lights
		}
		return false
	})
}

func durText(minutes int) string {
	switch {
	case minutes <= 0:
		return "until stopped"
	case minutes%60 == 0:
		return strconv.Itoa(minutes/60) + " h"
	default:
		return strconv.Itoa(minutes) + " min"
	}
}
