package main

// Pomodoro: work / break rounds. After dark the bulbs show the phase (bright focus white
// while working, soft green on breaks); in daylight they're left alone. Every phase change
// flashes the bulbs red, day or night, then they go back to the phase look (dark) or to
// how they were (daylight).

import (
	"context"
	"fmt"
	"sync"
	"time"
)

var (
	pomoWork  = map[string]any{"color_temp": 5000, "brightness": 100}
	pomoBreak = map[string]any{"color_temp": 0, "hue": 120, "saturation": 80, "brightness": 55}
)

type pomoState struct {
	mu       sync.Mutex
	running  bool
	phase    string // "work" | "break" | "long break"
	round    int    // 1-based work round
	rounds   int    // 0 = until stopped
	work     time.Duration
	brk      time.Duration
	endsAt   time.Time
	notify   bool
	cancel   context.CancelFunc
	skip     chan struct{}
	lightsOn bool // the bulbs currently show the phase look
}

var pomo = &pomoState{}

func (p *pomoState) info() map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return map[string]any{"running": p.running, "phase": p.phase, "round": p.round, "rounds": p.rounds,
		"ends_at": unixOrZero(p.endsAt), "work": int(p.work.Minutes()), "break": int(p.brk.Minutes()),
		"notify": p.notify, "lights": p.lightsOn}
}

func (p *pomoState) start(pool *bulbPool, c Config, work, brk time.Duration, rounds int, notify bool) {
	p.stop(pool)
	ctx, cancel := context.WithCancel(context.Background())
	p.mu.Lock()
	p.running, p.work, p.brk, p.rounds, p.notify, p.cancel = true, work, brk, rounds, notify, cancel
	p.skip = make(chan struct{}, 1)
	p.mu.Unlock()
	activity.logf("Pomodoro started: %d min work, %d min breaks", int(work.Minutes()), int(brk.Minutes()))
	go p.run(ctx, pool, c)
}

func (p *pomoState) stop(pool *bulbPool) {
	p.mu.Lock()
	cancel, running := p.cancel, p.running
	p.running, p.cancel, p.phase, p.endsAt, p.lightsOn = false, nil, "", time.Time{}, false
	p.mu.Unlock()
	if !running {
		return
	}
	cancel()
	if name, _, _ := effects.active(); name == "pomodoro" {
		effects.stop(pool, true)
	}
}

func (p *pomoState) skipPhase() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.running {
		select {
		case p.skip <- struct{}{}:
		default:
		}
	}
}

func (p *pomoState) run(ctx context.Context, pool *bulbPool, c Config) {
	for round := 1; ; round++ {
		p.mu.Lock()
		rounds, work, brk, skip := p.rounds, p.work, p.brk, p.skip
		p.mu.Unlock()
		if !p.phaseRun(ctx, pool, c, "work", round, work, skip, round > 1) {
			return
		}
		if rounds > 0 && round >= rounds {
			break
		}
		name, d := "break", brk
		if round%4 == 0 {
			name, d = "long break", max(brk*3, 15*time.Minute)
		}
		if !p.phaseRun(ctx, pool, c, name, round, d, skip, true) {
			return
		}
	}
	// done: one last flash, then the lights go back to how they were
	p.mu.Lock()
	p.running, p.cancel, p.phase, p.endsAt, p.lightsOn = false, nil, "", time.Time{}, false
	notify := p.notify
	p.mu.Unlock()
	activity.logf("Pomodoro finished")
	if notify {
		notif.send("Pomodoro done", "All rounds finished. Nice work!", "tomato", nil)
	}
	pomoFlash(pool, c, nil)
}

// phaseRun shows one phase and waits for it to end. false = stopped.
func (p *pomoState) phaseRun(ctx context.Context, pool *bulbPool, c Config, phase string, round int, d time.Duration, skip chan struct{}, flash bool) bool {
	p.mu.Lock()
	p.phase, p.round, p.endsAt = phase, round, time.Now().Add(d)
	notify := p.notify
	p.mu.Unlock()
	if flash {
		if notify {
			title := map[string]string{"work": "Back to work", "break": "Break time", "long break": "Long break"}[phase]
			notif.send(title, fmt.Sprintf("%s for %d min", title, int(d.Minutes())), "tomato", nil)
		}
	}
	p.applyLights(pool, c, flash)
	end := time.Now().Add(d)
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-skip:
			return true
		case <-tick.C:
			p.applyLights(pool, c, false) // it may have got dark (or light) meanwhile
		case <-time.After(time.Until(end)):
			return true
		}
	}
}

// applyLights shows the phase look while it's dark; flash adds the red phase-change flash.
func (p *pomoState) applyLights(pool *bulbPool, c Config, flash bool) {
	p.mu.Lock()
	phase, endsAt, showing := p.phase, p.endsAt, p.lightsOn
	p.mu.Unlock()
	dark, _ := darkNow(c)
	other, _, _ := effects.active()
	if other != "" && other != "pomodoro" {
		return // another scene (fireplace, screen sync…) has the bulbs: leave it
	}
	look := map[string]any{}
	src := pomoWork
	if phase != "work" {
		src = pomoBreak
	}
	for k, v := range src {
		look[k] = v
	}
	look["brightness"] = scaleBri(src["brightness"].(int))
	label := map[string]string{"work": "Pomodoro · work", "break": "Pomodoro · break", "long break": "Pomodoro · long break"}[phase]
	if !flash && dark == showing {
		return // nothing changed
	}
	p.mu.Lock()
	p.lightsOn = dark
	p.mu.Unlock()
	if !dark {
		if flash {
			pomoFlash(pool, c, nil)
		} else if other == "pomodoro" {
			effects.stop(pool, true) // daylight: give the bulbs back
		}
		return
	}
	effects.start(pool, c, "pomodoro", label, time.Until(endsAt), func(ctx context.Context) bool {
		if flash {
			pomoFlashSteps(ctx, pool, c)
		}
		for _, b := range c.Bulbs {
			pp := map[string]any{"device_on": true}
			for k, v := range look {
				pp[k] = v
			}
			pool.call(b, "set_device_info", pp)
		}
		<-ctx.Done() // hold the look until the next phase or stop
		return false
	})
}

// pomoFlash flashes red and then puts the bulbs back as they were (used in daylight and at
// the end). It runs as a short effect so album colours etc. pause and resume around it.
func pomoFlash(pool *bulbPool, c Config, _ map[string]any) {
	if other, _, _ := effects.active(); other != "" && other != "pomodoro" {
		return
	}
	done := make(chan struct{})
	effects.start(pool, c, "pomodoro", "Pomodoro", 5*time.Second, func(ctx context.Context) bool {
		defer close(done)
		pomoFlashSteps(ctx, pool, c)
		return true // restore the bulbs
	})
	select {
	case <-done:
	case <-time.After(15 * time.Second):
	}
}

func pomoFlashSteps(ctx context.Context, pool *bulbPool, c Config) {
	all := func(p map[string]any) {
		var wg sync.WaitGroup
		for _, b := range c.Bulbs {
			wg.Add(1)
			go func(b string) { defer wg.Done(); pool.call(b, "set_device_info", p) }(b)
		}
		wg.Wait()
	}
	all(map[string]any{"device_on": true, "color_temp": 0, "hue": 0, "saturation": 100, "brightness": scaleBri(100)})
	for i := 0; i < 3; i++ {
		if !sleepCtx(ctx, 450*time.Millisecond) {
			return
		}
		all(map[string]any{"brightness": scaleBri(8)})
		if !sleepCtx(ctx, 350*time.Millisecond) {
			return
		}
		all(map[string]any{"brightness": scaleBri(100)})
	}
	sleepCtx(ctx, 500*time.Millisecond)
}
