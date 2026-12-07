package main

// Habit learning, phase 1: record every action you take, with its context (time, weekday,
// light outside, weather, home for how long, music, which lights were on). Nothing acts on it
// yet: after a couple of weeks the patterns in this log drive suggestions. Stored on the SD
// card only (/var/lib/presence-lights/habits.jsonl), last 5000 actions.

import (
	"bufio"
	"encoding/json"
	"log"
	"math"
	"os"
	"sync"
	"time"
)

const habitsKeep = 5000

type habitEvent struct {
	T        int64   `json:"t"`
	Action   string  `json:"action"`           // e.g. "bulb on", "fireplace start", "arrive"
	Detail   string  `json:"detail,omitempty"` // which bulb, which style, …
	Weekday  int     `json:"wd"`               // 0 = Sunday
	Minute   int     `json:"min"`              // minute of the day, local time
	Lux      float64 `json:"lux"`              // estimated light outside
	Dark     bool    `json:"dark"`
	Temp     float64 `json:"temp"`
	Weather  string  `json:"wx,omitempty"`
	Home     bool    `json:"home"`
	HomeMins int     `json:"home_min"` // minutes since you arrived (or since start)
	Music    bool    `json:"music"`
	LitBulbs int     `json:"lit"` // bulbs on (before the action)
	Bri      int     `json:"bri"` // their average brightness
	Effect   string  `json:"effect,omitempty"`
}

var habits = struct {
	sync.Mutex
	path  string
	count int
	since int64
	pool  *bulbPool
	c     Config
}{}

var arrivedAt = struct {
	sync.Mutex
	t time.Time
}{t: time.Now()}

func initHabits(path string, pool *bulbPool, c Config) {
	habits.Lock()
	defer habits.Unlock()
	habits.path, habits.pool, habits.c = path, pool, c
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e habitEvent
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			if habits.count == 0 {
				habits.since = e.T
			}
			habits.count++
		}
	}
}

// habitLog records one of your actions with its context (never blocks the caller).
func habitLog(action, detail string) {
	if !settings.get().Habits {
		return
	}
	go func() {
		habits.Lock()
		path, pool, c := habits.path, habits.pool, habits.c
		habits.Unlock()
		if path == "" || pool == nil || time.Now().Year() < 2024 {
			return
		}
		now := localNow()
		e := habitEvent{T: time.Now().Unix(), Action: action, Detail: detail, Weekday: int(now.Weekday()),
			Minute: now.Hour()*60 + now.Minute()}
		daylight.mu.Lock()
		e.Lux, e.Dark = math.Round(daylight.lux), daylight.dark
		daylight.mu.Unlock()
		if h, ok := hourAt(weather.snapshot(), time.Now()); ok {
			e.Temp, e.Weather = h.Temp, wxDesc(h.Code)
		}
		presence.mu.Lock()
		e.Home = presence.present
		presence.mu.Unlock()
		arrivedAt.Lock()
		e.HomeMins = int(time.Since(arrivedAt.t).Minutes())
		arrivedAt.Unlock()
		album.mu.Lock()
		e.Music = album.active
		album.mu.Unlock()
		if !e.Music {
			if np, ok := player.peek(time.Minute); ok {
				e.Music = np.Playing
			}
		}
		sum := 0
		for _, b := range c.Bulbs {
			if st := pool.view(b, "bulb", time.Minute); st.Online && st.On {
				e.LitBulbs++
				sum += st.Brightness
			}
		}
		if e.LitBulbs > 0 {
			e.Bri = sum / e.LitBulbs
		}
		e.Effect, _, _ = effects.active()
		line, _ := json.Marshal(e)

		habits.Lock()
		defer habits.Unlock()
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		if err != nil {
			log.Printf("habits: %v", err)
			return
		}
		f.Write(append(line, '\n'))
		f.Close()
		if habits.count == 0 {
			habits.since = e.T
		}
		habits.count++
		if habits.count > habitsKeep+500 { // trim to the last habitsKeep
			trimHabits(path)
		}
	}()
}

func trimHabits(path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := splitLines(b)
	if len(lines) <= habitsKeep {
		return
	}
	lines = lines[len(lines)-habitsKeep:]
	out := []byte{}
	for _, l := range lines {
		out = append(append(out, l...), '\n')
	}
	if os.WriteFile(path+".new", out, 0644) == nil {
		os.Rename(path+".new", path)
		habits.count = len(lines)
		var e habitEvent
		if json.Unmarshal(lines[0], &e) == nil {
			habits.since = e.T
		}
	}
}

func splitLines(b []byte) [][]byte {
	out := [][]byte{}
	start := 0
	for i, c := range b {
		if c == '\n' {
			if i > start {
				out = append(out, b[start:i])
			}
			start = i + 1
		}
	}
	return out
}

func habitsInfo() map[string]any {
	habits.Lock()
	defer habits.Unlock()
	return map[string]any{"on": settings.get().Habits, "count": habits.count, "since": habits.since}
}
