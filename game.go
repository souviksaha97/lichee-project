package main

// Lumi's game: points and streaks for good habits, and a forest of Pomodoro trees.
//
//   glass of water  +5 (up to 8 a day), water goal (6 glasses) +10 bonus
//   tree grown (a finished Pomodoro work phase)  +10
//   sleep mode started 21:00–00:30  +10 (once a night)
//
// Streaks: Hydrated (6+ glasses a day), Focused (1+ tree a day; weekends don't break it),
// Good night (sleep mode 21:00–00:30). Best Pomodoro session (most trees) is the record.
// Stored on the board in /var/lib/presence-lights/game.json.

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"
)

const (
	waterGoal = 6
	gamePath  = "/var/lib/presence-lights/game.json"
)

type gameDay struct {
	Glasses int    `json:"glasses"`
	Trees   int    `json:"trees"`
	Bed     string `json:"bed,omitempty"` // HH:MM sleep mode started (for the night starting this day)
	Points  int    `json:"points"`
	Record  bool   `json:"record,omitempty"` // "new best day" already announced
}

type gameState struct {
	Points      int                 `json:"points"`
	TotalTrees  int                 `json:"total_trees"`
	BestSession int                 `json:"best_session"`
	BestAt      int64               `json:"best_at"`
	BestStreaks map[string]int      `json:"best_streaks"`    // record streak per habit
	BestDay     int                 `json:"best_day_points"` // most points in a day
	Days        map[string]*gameDay `json:"days"`
}

var game = struct {
	sync.Mutex
	s gameState
	// streaks change only on game events or a new day: cached for /api/state polls
	ver, cachedVer int
	cachedDay      string
	cachedStreaks  map[string]int
}{s: gameState{Days: map[string]*gameDay{}}}

func loadGame() {
	game.Lock()
	defer game.Unlock()
	if b, err := os.ReadFile(gamePath); err == nil {
		json.Unmarshal(b, &game.s)
	}
	if game.s.Days == nil {
		game.s.Days = map[string]*gameDay{}
	}
	if game.s.BestStreaks == nil {
		game.s.BestStreaks = map[string]int{}
	}
}

// saveGame: called with game locked.
func saveGame() {
	// keep 120 days of history
	if len(game.s.Days) > 120 {
		cut := localNow().AddDate(0, 0, -120).Format("2006-01-02")
		for d := range game.s.Days {
			if d < cut {
				delete(game.s.Days, d)
			}
		}
	}
	game.ver++
	b, _ := json.Marshal(game.s)
	if os.WriteFile(gamePath+".new", b, 0644) == nil {
		os.Rename(gamePath+".new", gamePath)
	}
}

func dayKey(t time.Time) string { return t.Format("2006-01-02") }

// dayAt returns (creating) the record for t's date; game locked.
func dayAt(t time.Time) *gameDay {
	k := dayKey(t)
	d := game.s.Days[k]
	if d == nil {
		d = &gameDay{}
		game.s.Days[k] = d
	}
	return d
}

func today() *gameDay { return dayAt(localNow()) }

func addPoints(d *gameDay, n int) {
	d.Points += n
	game.s.Points += n
	if d.Points > game.s.BestDay {
		if game.s.BestDay > 0 && !d.Record { // announce a new best day once
			d.Record = true
			go activity.logf("⭐ New record: %d points in a day", d.Points)
		}
		game.s.BestDay = d.Points
	}
}

// noteStreaks keeps the record for each streak (game locked).
func noteStreaks(cur map[string]int) {
	if game.s.BestStreaks == nil {
		game.s.BestStreaks = map[string]int{}
	}
	changed := false
	names := map[string]string{"water": "Hydrated", "focus": "Focused", "bed": "Good night"}
	for k, v := range cur {
		if v > game.s.BestStreaks[k] {
			if game.s.BestStreaks[k] > 0 {
				go activity.logf("🔥 New streak record: %s, %d days", names[k], v)
			}
			game.s.BestStreaks[k] = v
			changed = true
		}
	}
	if changed {
		saveGame()
	}
}

func gameWater() {
	game.Lock()
	defer game.Unlock()
	d := today()
	d.Glasses++
	if d.Glasses <= 8 {
		addPoints(d, 5)
	}
	if d.Glasses == waterGoal {
		addPoints(d, 10)
		go activity.logf("💧 Water goal reached: +10 points")
	}
	saveGame()
}

func gameTree() {
	game.Lock()
	defer game.Unlock()
	d := today()
	d.Trees++
	game.s.TotalTrees++
	addPoints(d, 10)
	saveGame()
}

// gameSession records a finished Pomodoro session's trees; true = a new record.
func gameSession(trees int) bool {
	game.Lock()
	defer game.Unlock()
	if trees > game.s.BestSession {
		game.s.BestSession, game.s.BestAt = trees, time.Now().Unix()
		saveGame()
		return true
	}
	return false
}

func gameBestSession() int {
	game.Lock()
	defer game.Unlock()
	return game.s.BestSession
}

// gameBedtime: sleep mode started. The night belongs to the evening's date.
func gameBedtime() {
	now := localNow()
	if h := now.Hour(); h >= 6 && h < 18 {
		return // a nap, not bedtime
	}
	night := now
	if now.Hour() < 6 {
		night = now.AddDate(0, 0, -1)
	}
	game.Lock()
	defer game.Unlock()
	d := dayAt(night)
	if d.Bed != "" {
		return // the first one each night counts
	}
	d.Bed = now.Format("15:04")
	if goodBedtime(d.Bed) {
		addPoints(d, 10)
		go activity.logf("🌙 Good night bonus: +10 points")
	}
	saveGame()
}

func goodBedtime(hhmm string) bool {
	h, m, ok := parseHHMM(hhmm)
	if !ok {
		return false
	}
	mins := h*60 + m
	return mins >= 21*60 || mins <= 30 // 21:00 … 00:30
}

// streak counts consecutive days back from start (start only counts once it's done, so an
// unfinished day doesn't break it).
func streak(start time.Time, ok func(d *gameDay, day time.Time) (done, skip bool)) int {
	n := 0
	day := start
	for i := 0; i < 400; i++ {
		d := game.s.Days[dayKey(day)]
		if d == nil {
			d = &gameDay{}
		}
		done, skip := ok(d, day)
		switch {
		case done:
			n++
		case skip || i == 0: // a skippable day, or today not done yet
		default:
			return n
		}
		day = day.AddDate(0, 0, -1)
	}
	return n
}

func gameInfo() map[string]any {
	game.Lock()
	defer game.Unlock()
	t := today()
	now := localNow()
	if game.cachedStreaks != nil && game.cachedVer == game.ver && game.cachedDay == dayKey(now) {
		return gameInfoMap(t, game.cachedStreaks)
	}
	water := streak(now, func(d *gameDay, _ time.Time) (bool, bool) { return d.Glasses >= waterGoal, false })
	focus := streak(now, func(d *gameDay, day time.Time) (bool, bool) {
		wd := day.Weekday()
		return d.Trees >= 1, wd == time.Saturday || wd == time.Sunday
	})
	// bedtime: from last night back
	bed := streak(now.AddDate(0, 0, -1), func(d *gameDay, _ time.Time) (bool, bool) { return goodBedtime(d.Bed), false })
	cur := map[string]int{"water": water, "focus": focus, "bed": bed}
	noteStreaks(cur)
	game.cachedStreaks, game.cachedVer, game.cachedDay = cur, game.ver, dayKey(now)
	return gameInfoMap(t, cur)
}

// gameInfoMap: the /api/state view (game locked).
func gameInfoMap(t *gameDay, cur map[string]int) map[string]any {
	lastNight := ""
	if d := game.s.Days[dayKey(localNow().AddDate(0, 0, -1))]; d != nil {
		lastNight = d.Bed
	}
	return map[string]any{
		"points": game.s.Points, "today_points": t.Points, "glasses": t.Glasses, "water_goal": waterGoal,
		"trees_today": t.Trees, "total_trees": game.s.TotalTrees, "best_session": game.s.BestSession,
		"streaks":      cur,
		"best_streaks": game.s.BestStreaks, "best_day_points": game.s.BestDay,
		"last_night": lastNight,
	}
}

func treesText(n int) string {
	if n == 1 {
		return "1 tree"
	}
	return fmt.Sprintf("%d trees", n)
}
