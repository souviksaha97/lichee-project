package main

// Shared plumbing: local time, persisted settings, the activity log, and the effect
// manager that makes sure only one light effect (fireplace, wake-up, sleep timer) runs.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"
	_ "time/tzdata" // the board has no zoneinfo files
)

// ---------- local time ----------

var localTZ = time.UTC

func initTimezone(name string) {
	if name == "" {
		name = "Europe/Berlin"
	}
	if loc, err := time.LoadLocation(name); err == nil {
		localTZ = loc
	} else {
		log.Printf("timezone %q: %v, using UTC", name, err)
	}
}

func localNow() time.Time { return time.Now().In(localTZ) }

// ---------- persisted settings (no secrets; safe to rewrite at runtime) ----------

type AlarmSettings struct {
	Enabled  bool   `json:"enabled"`
	Time     string `json:"time"`      // "07:00", local time
	Days     []int  `json:"days"`      // 0=Sunday … 6=Saturday
	Minutes  int    `json:"minutes"`   // sunrise length before the alarm time
	HomeOnly bool   `json:"home_only"` // skip when the phone isn't home
}

type PlugRule struct {
	MaxHours float64 `json:"max_hours"` // switch off this long after it was switched on (0 = never)
	OffAt    string  `json:"off_at"`    // daily "HH:MM" switch-off (empty = never)
	LeaveOff bool    `json:"leave_off"` // switch off when you leave
	SleepOff bool    `json:"sleep_off"` // switch off when you go to sleep
}

type Settings struct {
	Alarm     AlarmSettings       `json:"alarm"`
	PlugRules map[string]PlugRule `json:"plug_rules"`
	LeftAlert bool                `json:"left_alert"` // notify when leaving with plugs on
	Daylight  DaylightSettings    `json:"daylight"`
	Fade      FadeSettings        `json:"fade"`
	Display   DisplaySettings     `json:"display"`
	Water     WaterSettings       `json:"water"`
	AutoMax   int                 `json:"auto_max"` // max brightness (%) the automations use
	Habits    bool                `json:"habits"`   // record actions for habit learning
	// automatic low / medium / high power modes
	PowerModes bool          `json:"power_modes"`
	Vinyl      VinylSettings `json:"vinyl"`
}

// scaleBri maps an animation's 1–100% range onto 1–AutoMax%, keeping its ups and downs
// (fireplace, disco, sunrise, Pomodoro, screen sync).
func scaleBri(b int) int {
	m := settings.get().AutoMax
	if m <= 0 || m >= 100 {
		return max(1, b)
	}
	return max(1, (b*m+50)/100)
}

// capBri limits a steady level to AutoMax% (biorhythm, dusk lights, album colours' base).
func capBri(b int) int {
	m := settings.get().AutoMax
	if m <= 0 {
		m = 100
	}
	return max(1, min(b, m))
}

type settingsStore struct {
	mu   sync.Mutex
	path string
	s    Settings
}

var settings = &settingsStore{}

func (st *settingsStore) load(path string) {
	st.path = path
	st.s = Settings{
		Alarm:      AlarmSettings{Time: "07:00", Days: []int{1, 2, 3, 4, 5}, Minutes: 20, HomeOnly: true},
		PlugRules:  map[string]PlugRule{},
		LeftAlert:  true,
		Fade:       FadeSettings{Seconds: 2},
		AutoMax:    30,
		Habits:     true,
		PowerModes: true,
		Vinyl:      VinylSettings{Lounge: true},
		Water:      WaterSettings{Enabled: true, Every: 90, From: "09:00", To: "22:00"},
		Display:    DisplaySettings{On: true, Face: true, SleepMinutes: 5, WifiMinutes: 2},
		Daylight:   DaylightSettings{Weather: true, SunPoint: -2, AutoOn: true, Biorhythm: true, ColdWarm: true},
	}
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, &st.s); err != nil {
			log.Printf("settings %s: %v (using defaults)", path, err)
		}
	}
	if st.s.PlugRules == nil {
		st.s.PlugRules = map[string]PlugRule{}
	}
}

// settingsPeek reads one value without copying the whole settings (for hot paths).
func settingsPeek[T any](f func(*Settings) T) T {
	settings.mu.Lock()
	defer settings.mu.Unlock()
	return f(&settings.s)
}

func isHome() bool {
	presence.mu.Lock()
	defer presence.mu.Unlock()
	return presence.present
}

func (st *settingsStore) get() Settings {
	st.mu.Lock()
	defer st.mu.Unlock()
	s := st.s
	s.PlugRules = map[string]PlugRule{}
	for k, v := range st.s.PlugRules {
		s.PlugRules[k] = v
	}
	s.Alarm.Days = append([]int(nil), st.s.Alarm.Days...)
	return s
}

func (st *settingsStore) update(fn func(*Settings)) Settings {
	st.mu.Lock()
	fn(&st.s)
	b, _ := json.MarshalIndent(st.s, "", " ")
	st.mu.Unlock()
	if st.path != "" {
		tmp := st.path + ".new"
		if err := os.WriteFile(tmp, b, 0644); err == nil {
			os.Rename(tmp, st.path)
		} else {
			log.Printf("save settings: %v", err)
		}
	}
	return st.get()
}

// ---------- activity log: last entries, kept on the SD card across reboots ----------

type activityEntry struct {
	T   int64  `json:"t"`
	Msg string `json:"msg"`
}

type activityLog struct {
	mu      sync.Mutex
	path    string
	entries []activityEntry
}

var activity = &activityLog{}

const activityKeep = 200

func (a *activityLog) load(path string) {
	a.path = path
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e activityEntry
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			a.entries = append(a.entries, e)
		}
	}
	if len(a.entries) > activityKeep {
		a.entries = a.entries[len(a.entries)-activityKeep:]
	}
}

// logf records a user-visible event (also written to the normal log).
// addAt adds an entry with its own time (notes from the watchdog scripts).
func (a *activityLog) addAt(t int64, msg string) {
	a.mu.Lock()
	a.entries = append(a.entries, activityEntry{T: t, Msg: msg})
	a.mu.Unlock()
	if a.path != "" {
		if f, err := os.OpenFile(a.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644); err == nil {
			b, _ := json.Marshal(activityEntry{T: t, Msg: msg})
			f.Write(append(b, '\n'))
			f.Close()
		}
	}
}

// importPendingNotes: notes the watchdogs wrote while this program wasn't running.
func importPendingNotes(path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	os.Remove(path)
	for _, l := range strings.Split(string(b), "\n") {
		var e activityEntry
		if json.Unmarshal([]byte(l), &e) == nil && e.Msg != "" {
			activity.addAt(e.T, e.Msg)
		}
	}
}

func (a *activityLog) logf(format string, args ...any) {
	log.Printf(format, args...)
	e := activityEntry{T: time.Now().Unix(), Msg: fmt.Sprintf(format, args...)}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entries = append(a.entries, e)
	if a.path == "" {
		return
	}
	if len(a.entries) > 2*activityKeep { // compact the file now and then
		a.entries = a.entries[len(a.entries)-activityKeep:]
		tmp := a.path + ".new"
		if f, err := os.Create(tmp); err == nil {
			for _, x := range a.entries {
				b, _ := json.Marshal(x)
				f.Write(append(b, '\n'))
			}
			f.Close()
			os.Rename(tmp, a.path)
		}
		return
	}
	if f, err := os.OpenFile(a.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644); err == nil {
		b, _ := json.Marshal(e)
		f.Write(append(b, '\n'))
		f.Close()
	}
}

func (a *activityLog) recent(n int) []activityEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []activityEntry{}
	for i := len(a.entries) - 1; i >= 0 && len(out) < n; i-- {
		out = append(out, a.entries[i])
	}
	return out
}

// ---------- effects: one at a time, with the bulbs restored afterwards ----------

type effectMgr struct {
	mu     sync.Mutex
	name   string
	label  string
	endsAt time.Time
	cancel context.CancelFunc
	done   chan struct{}
	saved  map[string]bulbState
}

var effects = &effectMgr{}

func (e *effectMgr) active() (name, label string, endsAt time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.name, e.label, e.endsAt
}

// start stops any running effect (without restoring: the new one inherits the original
// snapshot) and runs fn until it returns or is cancelled. If fn finishes on its own and
// returns true, the bulbs go back to how they were before the first effect started.
func (e *effectMgr) start(pool *bulbPool, c Config, name, label string, dur time.Duration, fn func(ctx context.Context) (restore bool)) {
	e.mu.Lock()
	saved := e.saved
	cancel, done := e.cancel, e.done
	e.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
	if saved == nil {
		saved = snapshotBulbs(pool, c)
	}
	ctx, cancelFn := context.WithCancel(context.Background())
	doneCh := make(chan struct{})
	e.mu.Lock()
	e.name, e.label, e.cancel, e.done, e.saved = name, label, cancelFn, doneCh, saved
	e.endsAt = time.Time{}
	if dur > 0 {
		e.endsAt = time.Now().Add(dur)
	}
	e.mu.Unlock()
	go func() {
		defer close(doneCh)
		restore := fn(ctx)
		e.mu.Lock()
		mine := e.done == doneCh // finished on its own, not replaced or stopped
		if mine {
			e.name, e.label, e.cancel, e.done, e.saved, e.endsAt = "", "", nil, nil, nil, time.Time{}
		}
		e.mu.Unlock()
		if mine && restore {
			restoreBulbs(pool, saved)
		}
	}()
}

// stop ends the running effect. restore=true puts the bulbs back as they were.
func (e *effectMgr) stop(pool *bulbPool, restore bool) {
	e.mu.Lock()
	cancel, done, saved := e.cancel, e.done, e.saved
	e.name, e.label, e.cancel, e.done, e.saved, e.endsAt = "", "", nil, nil, nil, time.Time{}
	e.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
	if restore {
		restoreBulbs(pool, saved)
	}
}

func snapshotBulbs(pool *bulbPool, c Config) map[string]bulbState {
	saved := map[string]bulbState{}
	for _, b := range c.Bulbs {
		saved[b] = pool.state(b, "bulb")
	}
	return saved
}

func restoreBulbs(pool *bulbPool, saved map[string]bulbState) {
	for b, s := range saved {
		if !s.Online {
			continue
		}
		// Colour first, while the bulb is still on (Tapo ignores colour sent with "off"),
		// then the power state.
		p := map[string]any{"brightness": max(1, s.Brightness)}
		if s.ColorTemp > 0 {
			p["color_temp"] = s.ColorTemp
		} else {
			p["color_temp"], p["hue"], p["saturation"] = 0, s.Hue, s.Saturation
		}
		if _, err := pool.call(b, "set_device_info", p); err != nil {
			log.Printf("restore %s: %v", b, err)
		}
		if _, err := pool.call(b, "set_device_info", map[string]any{"device_on": s.On}); err != nil {
			log.Printf("restore %s: %v", b, err)
		}
	}
}

// sleepCtx waits d or until ctx is cancelled; false means cancelled.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
