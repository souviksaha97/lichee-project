package main

// Fade: switching bulbs on or off glides the brightness instead of snapping. Tapo bulbs have
// no transition setting, so the board steps the brightness itself (~4 steps a second).
// A bulb faded off is left at 1% (setting brightness on an off bulb would switch it on), so
// its real look is remembered and applied the next time it comes on.

import (
	"context"
	"math"
	"sync"
	"time"
)

type FadeSettings struct {
	Seconds float64 `json:"seconds"` // 0 = no fade
}

var fades = struct {
	sync.Mutex
	cancel map[string]context.CancelFunc
}{cancel: map[string]context.CancelFunc{}}

// stopFade ends a running fade on this bulb (a newer command wins).
func stopFade(host string) {
	fades.Lock()
	if cancel := fades.cancel[host]; cancel != nil {
		cancel()
		delete(fades.cancel, host)
	}
	fades.Unlock()
}

func fadeDuration() time.Duration {
	return time.Duration(settings.get().Fade.Seconds * float64(time.Second))
}

// fadePower switches bulbs on or off, fading if enabled. extra (optional) is the look to
// come on with (e.g. the evening white). It returns once the fades have started.
func fadePower(pool *bulbPool, c Config, hosts []string, on bool, extra map[string]any) {
	dur := fadeDuration()
	for _, h := range hosts {
		stopFade(h)
		if dur <= 0 {
			p := map[string]any{"device_on": on}
			if on {
				p = withLook(h, p)
				bioOnLook(c, h, p)
			}
			for k, v := range extra {
				p[k] = v
			}
			go pool.call(h, "set_device_info", p)
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		fades.Lock()
		fades.cancel[h] = cancel
		fades.Unlock()
		go func(h string) {
			fadeBulb(ctx, pool, c, h, on, extra, dur)
			fades.Lock()
			if fades.cancel[h] != nil && ctx.Err() == nil {
				delete(fades.cancel, h)
			}
			fades.Unlock()
			cancel()
		}(h)
	}
}

func fadeBulb(ctx context.Context, pool *bulbPool, c Config, host string, on bool, extra map[string]any, dur time.Duration) {
	st := pool.state(host, "bulb")
	if !st.Online {
		return
	}
	if on {
		if st.On && len(extra) == 0 {
			return
		}
		look := withLook(host, map[string]any{"device_on": true})
		bioOnLook(c, host, look)
		for k, v := range extra {
			look[k] = v
		}
		target := st.Brightness
		if b, ok := look["brightness"].(int); ok {
			target = b
		}
		if target < 5 { // left at 1% by an earlier fade without a remembered look
			target = 70
		}
		from := 1
		if st.On {
			from = st.Brightness
		}
		look["brightness"] = from // come on dark, in the right colour, then rise
		if _, err := pool.call(host, "set_device_info", look); err != nil {
			return
		}
		ramp(ctx, pool, host, from, target, dur, false)
		return
	}
	if !st.On {
		return
	}
	if !ramp(ctx, pool, host, st.Brightness, 1, dur, true) {
		return // interrupted: leave the bulb as the newer command set it
	}
	if _, err := pool.call(host, "set_device_info", map[string]any{"device_on": false}); err == nil {
		rememberLook(host, st) // next "on" comes back at the real brightness and colour
	}
}

// ramp steps the brightness from → to over dur. Eyes notice changes at low brightness
// most, so the curve spends longer there. Returns false if interrupted.
func ramp(ctx context.Context, pool *bulbPool, host string, from, to int, dur time.Duration, down bool) bool {
	steps := max(3, int(dur/(250*time.Millisecond)))
	start := time.Now()
	last := from
	for i := 1; i <= steps; i++ {
		at := start.Add(dur * time.Duration(i) / time.Duration(steps))
		if !sleepCtx(ctx, time.Until(at)) {
			return false
		}
		t := float64(i) / float64(steps)
		var f float64
		if down {
			f = 1 - math.Pow(1-t, 2) // drop quickly at first, linger near dark
		} else {
			f = t * t // rise slowly from dark
		}
		b := int(math.Round(float64(from) + float64(to-from)*f))
		if b == last && i < steps {
			continue
		}
		if _, err := pool.call(host, "set_device_info", map[string]any{"brightness": max(1, b)}); err != nil {
			return false
		}
		last = b
	}
	return true
}
