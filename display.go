package main

// The OLED's screens: a big clock (date + weather), the Pomodoro countdown, what's playing
// on Spotify with dancing equaliser bars, and a little face that blinks and looks around.
// Screens slide into each other. The display sleeps while you're away and dims at night;
// the clock drifts by a pixel or two every minute against burn-in.

import (
	"fmt"
	"log"
	"math"
	"os"
	"strings"
	"sync"
	"time"
)

type dispPomo struct {
	running       bool
	phase         string
	round, rounds int
	endsAt        time.Time
	total         time.Duration
	trees         int
}

type dispData struct {
	now       time.Time // local time
	temp      float64
	code      int
	wxOK      bool
	day       bool
	pomo      dispPomo
	np        nowPlaying
	npOK      bool
	bpm       float64
	npSince   time.Time // when this track's info was read (for the progress bar)
	mood      string    // happy, sad, sleep, wake ("" = idle)
	moodStart time.Time
	asleep    bool // night (or after the sleep timer) and every bulb is off
	boot      []bootItem
	booting   bool   // the checklist is still showing
	wifi      string // "connecting", "connected" or ""
	ip        string
	movie     bool    // screen sync is running: watching something
	vinyl     bool    // a record is playing
	persona   string  // the face's personality right now (weather, day, mood)
	liked     bool    // a liked song is playing
	disco     bool    // disco mode is dancing
	beats     float64 // song position in beats (for dancing in time)
}

// ---------- clock ----------

func drawClock(cv *canvas, d dispData) {
	// burn-in guard: shift by up to 2 px, changing once a minute
	m := d.now.Hour()*60 + d.now.Minute()
	dx, dy := []int{0, 1, 2, 1, 0, -1, -2, -1}[m%8], []int{0, 1, 0, -1}[(m/8)%4]
	hh, mm := fmt.Sprintf("%02d", d.now.Hour()), fmt.Sprintf("%02d", d.now.Minute())
	y := 2 + dy
	xs := []int{4, 31, 69, 96}
	for i, r := range hh + mm {
		cv.digit(xs[i]+dx, y, 24, 40, 5, r)
	}
	if d.now.Nanosecond() < 500e6 { // colon blinks every second
		cv.rrect(59+dx, y+11, 6, 6, 2, true)
		cv.rrect(59+dx, y+24, 6, 6, 2, true)
	}
	// seconds sweep
	sec := float64(d.now.Second()) + float64(d.now.Nanosecond())/1e9
	cv.fill(0, 47+dy, int(math.Round(sec/60*oledW)), 1, true)
	// date and weather
	cv.text(2+dx, 52+dy, d.now.Format("Mon 2 Jan"), 1)
	if d.wxOK {
		t := fmt.Sprintf("%.0f°", d.temp)
		x := oledW - 2 - textWidth(t, 1) + dx
		cv.text(x, 52+dy, t, 1)
		wxIcon(cv, x-12, 51+dy, d.code, d.day, d.now)
	}
}

// wxIcon draws a 10×9 weather symbol; rain and snow fall, the sun's rays turn.
func wxIcon(cv *canvas, x, y, code int, day bool, now time.Time) {
	f := int(now.UnixMilli() / 250 % 4)
	cloud := func(ox, oy int) {
		cv.rrect(ox+1, oy+3, 9, 4, 2, true)
		cv.rrect(ox+3, oy+1, 5, 4, 2, true)
	}
	desc := wxDesc(code)
	switch {
	case desc == "clear" && day:
		cv.rrect(x+3, y+2, 5, 5, 2, true)
		rays := [][2]int{{5, 0}, {5, 8}, {1, 4}, {9, 4}, {2, 1}, {8, 7}, {8, 1}, {2, 7}}
		for i, r := range rays {
			if (i+f)%2 == 0 {
				cv.set(x+r[0], y+r[1], true)
			}
		}
	case desc == "clear":
		cv.rrect(x+2, y+1, 7, 7, 3, true) // moon
		cv.rrect(x+5, y, 6, 6, 3, false)
	case desc == "rain" || desc == "drizzle" || desc == "thunderstorm":
		cloud(x, y-1)
		for i := 0; i < 3; i++ {
			cv.set(x+2+i*3, y+7+(f+i)%2, true)
		}
	case desc == "snow":
		cloud(x, y-1)
		for i := 0; i < 3; i++ {
			if (f+i)%2 == 0 {
				cv.set(x+2+i*3, y+8, true)
			}
		}
	case desc == "fog":
		for i := 0; i < 3; i++ {
			cv.fill(x+(i+f/2)%2, y+2+i*3, 9, 1, true)
		}
	case desc == "partly cloudy" && day:
		cv.rrect(x+5, y, 5, 5, 2, true)
		cloud(x-1, y+2)
	default:
		cloud(x, y+1)
	}
}

// ---------- Pomodoro ----------

func drawPomo(cv *canvas, d dispData) {
	p := d.pomo
	label := map[string]string{"work": "FOCUS", "break": "BREAK", "long break": "LONG BREAK"}[p.phase]
	cv.text(2, 1, label, 1)
	if p.rounds > 0 {
		r := fmt.Sprintf("%d/%d", p.round, p.rounds)
		cv.text(oledW-2-textWidth(r, 1), 1, r, 1)
	} else {
		r := fmt.Sprintf("#%d", p.round)
		cv.text(oledW-2-textWidth(r, 1), 1, r, 1)
	}
	left := max(0, time.Until(p.endsAt))
	mins, secs := int(left/time.Minute), int(left%time.Minute/time.Second)
	if mins > 99 {
		mins = 99
	}
	s := fmt.Sprintf("%02d%02d", mins, secs)
	xs := []int{11, 36, 69, 94}
	for i, r := range s {
		cv.digit(xs[i], 12, 21, 32, 4, r)
	}
	cv.rrect(60, 19, 5, 5, 2, true)
	cv.rrect(60, 32, 5, 5, 2, true)
	// progress bar with moving stripes while working, a slow wave while on a break
	frac := 1.0
	if p.total > 0 {
		frac = 1 - left.Seconds()/p.total.Seconds()
	}
	cv.rrect(2, 50, 124, 12, 3, true)
	cv.rrect(3, 51, 122, 10, 3, false)
	w := int(math.Round(frac * 118))
	off := int(d.now.UnixMilli() / 120 % 1000000) // int is 32-bit on the board
	for x := 0; x < w; x++ {
		for y := 0; y < 6; y++ {
			on := true
			if p.phase == "work" {
				on = (x+y+off)%8 < 5
			} else {
				on = y >= 2+int(math.Round(1.5*math.Sin(float64(x+off)/4)))
			}
			cv.set(5+x, 53+y, on)
		}
	}
}

// ---------- now playing ----------

func drawPlaying(cv *canvas, d dispData) {
	np := d.np
	t := float64(d.now.UnixMilli()) / 1000
	marquee := func(s string, y, scale int, speed float64) {
		w := textWidth(s, scale)
		if w <= oledW-4 {
			cv.text((oledW-w)/2, y, s, scale)
			return
		}
		gap := 30
		loop := w + gap
		off := int(math.Mod(t*speed, float64(loop)))
		// pause at the start of each loop
		if math.Mod(t*speed, float64(loop)*1.6) > float64(loop) {
			off = 0
		}
		cv.text(2-off, y, s, scale)
		cv.text(2-off+loop, y, s, scale)
	}
	marquee(np.Title, 2, 2, 22)
	marquee(np.Artist, 20, 1, 18)
	// equaliser: bars bounce with the song's tempo (or 110 BPM if unknown)
	bpm := d.bpm
	if bpm <= 0 {
		bpm = 110
	}
	beat := t * bpm / 60
	pulse := math.Pow(1-math.Mod(beat, 1), 3) // kick on each beat
	for i := 0; i < 15; i++ {
		fi := float64(i)
		h := 3 + 8*(0.5+0.5*math.Sin(t*(2.1+fi*0.37)+fi*1.7))
		h += 7 * pulse * (0.6 + 0.4*math.Sin(fi*2.3))
		if !np.Playing {
			h = 2
		}
		hi := int(math.Round(h))
		cv.rrect(4+i*8, 52-hi, 6, hi, 1, true)
	}
	// progress
	if np.DurationMs > 0 {
		pos := float64(np.ProgressMs)
		if np.Playing {
			pos += float64(time.Since(d.npSince).Milliseconds())
		}
		frac := math.Min(1, pos/float64(np.DurationMs))
		cv.fill(2, 58, 124, 1, true)
		cv.fill(2, 57, int(frac*124), 3, true)
		cv.rrect(2+int(frac*120), 56, 4, 5, 1, true)
	}
}

// ---------- the face ----------

// hash01 gives a repeatable pseudo-random number in [0,1) for an integer.
func hash01(n int64) float64 {
	x := uint64(n)*0x9E3779B97F4A7C15 + 0x632BE59BD9B4E019
	x ^= x >> 31
	x *= 0xBF58476D1CE4E5B9
	x ^= x >> 29
	return float64(x%10000) / 10000
}

func drawEyes(cv *canvas, d dispData) {
	if drawMood(cv, d) {
		return
	}
	if drawPersona(cv, d.persona, float64(d.now.UnixMilli())/1000) {
		return
	}
	ms := d.now.UnixMilli()
	t := float64(ms) / 1000
	// where to look: a new target every 2.5 s, eased
	slot := ms / 2500
	ease := smoothstep(math.Min(1, float64(ms%2500)/350))
	look := func(s int64) (float64, float64) {
		if hash01(s*7) < 0.35 {
			return 0, 0 // straight ahead
		}
		return (hash01(s*13) - 0.5) * 22, (hash01(s*17) - 0.5) * 10
	}
	x0, y0 := look(slot - 1)
	x1, y1 := look(slot)
	lx, ly := x0+(x1-x0)*ease, y0+(y1-y0)*ease
	// blink every ~4 s (sometimes twice)
	open := 1.0
	bp := math.Mod(t, 4.3)
	if bp < 0.16 {
		open = math.Abs(bp-0.08) / 0.08
	} else if hash01(int64(t/4.3)) < 0.3 && bp > 0.3 && bp < 0.46 {
		open = math.Abs(bp-0.38) / 0.08
	}
	happy := hash01(int64(t/9)*3) < 0.25 && math.Mod(t, 9) > 5 // a smile now and then
	for i, cx := range []float64{38, 90} {
		w, h := 34.0, 36.0*math.Max(0.08, open)
		if lx < 0 && i == 0 || lx > 0 && i == 1 {
			h *= 1.08 // the eye on the side it looks at grows a bit
		}
		x := int(math.Round(cx + lx - w/2))
		y := int(math.Round(32 + ly - h/2))
		cv.rrect(x, y, int(w), max(2, int(h)), 9, true)
		if happy && open > 0.5 { // cheeks push the eyes into arcs
			cv.rrect(x-4, y+int(h*0.55), int(w)+8, int(h), 14, false)
		}
	}
}

// ---------- the loop ----------

type dispScreen string

func displayData(c Config, pool *bulbPool) dispData {
	now := localNow()
	d := dispData{now: now, day: sunElevation(time.Now(), c.Lat, c.Lon) > 0}
	d.mood, d.moodStart = currentMood()
	items, doneAt := bootSnapshot()
	d.boot, d.booting = items, doneAt.IsZero() || time.Since(doneAt) < 3*time.Second
	netState.Lock()
	switch {
	case !netState.everUp || netState.down:
		d.wifi = "connecting"
	case time.Since(netState.upSince) < 4*time.Second:
		d.wifi = "connected"
	}
	netState.Unlock()
	if d.wifi == "connected" {
		d.ip = ifaceIP(c.Iface)
	}
	// "asleep": every bulb off while it's dark, at night or after the sleep timer
	dark, _ := darkNow(c)
	if h := now.Hour(); h >= 22 || h < 7 || isQuiet() || dark {
		anyOn := false
		for _, b := range c.Bulbs {
			if st := pool.view(b, "bulb", 30*time.Second); st.Online && st.On {
				anyOn = true
			}
		}
		d.asleep = !anyOn
	}
	if sleepModeOn() {
		d.asleep = true
	}
	if h, ok := hourAt(weather.snapshot(), time.Now()); ok {
		d.temp, d.code, d.wxOK = h.Temp, h.Code, true
	}
	pomo.mu.Lock()
	d.pomo = dispPomo{running: pomo.running, phase: pomo.phase, round: pomo.round, rounds: pomo.rounds,
		endsAt: pomo.endsAt, trees: pomo.trees}
	switch pomo.phase {
	case "work":
		d.pomo.total = pomo.work
	case "break":
		d.pomo.total = pomo.brk
	case "long break":
		d.pomo.total = max(pomo.brk*3, 15*time.Minute)
	}
	pomo.mu.Unlock()
	if name, _, _ := effects.active(); name == "screen" {
		d.movie = true
	}
	d.vinyl = vinylOn()
	album.mu.Lock()
	if album.active && album.disco && album.feat.danceable() && album.clock.playing {
		d.disco, d.beats = true, album.clock.now()*normTempo(album.feat.Tempo)/60
	}
	album.mu.Unlock()
	d.persona = persona(d)
	album.mu.Lock()
	d.liked = album.active && album.liked
	album.mu.Unlock()
	if np, ok := player.peek(20 * time.Second); ok && np.Active && np.Title != "" {
		d.np, d.npOK, d.npSince = np, true, np.Fetched
		album.mu.Lock()
		if album.feat.OK {
			d.bpm = normTempo(album.feat.Tempo)
		}
		album.mu.Unlock()
	}
	return d
}

func renderScreen(cv *canvas, s dispScreen, d dispData) {
	cv.clear()
	switch s {
	case "clock":
		drawClock(cv, d)
	case "pomo":
		drawPomo(cv, d)
	case "playing":
		drawPlaying(cv, d)
	case "eyes":
		drawEyes(cv, d)
	case "sleep":
		drawAsleep(cv, float64(d.now.UnixMilli())/1000, true)
	case "dance":
		drawDisco(cv, d.beats)
	case "movie":
		drawMovie(cv, float64(d.now.UnixMilli())/1000)
	case "love":
		drawLove(cv, float64(d.now.UnixMilli())/1000)
	case "activity":
		minute := d.now.Unix() / 60
		name := activities[int(hash01(minute*7919)*float64(len(activities)))%len(activities)]
		el := float64(d.now.Unix()%60-52) + float64(d.now.Nanosecond())/1e9
		drawActivity(cv, name, math.Min(el, activityLen))
	case "turntable":
		drawTurntable(cv, float64(d.now.UnixMilli())/1000)
	case "vinyl-lumi":
		drawVinylLumi(cv, float64(d.now.UnixMilli())/1000)
	case "boot":
		drawBootLog(cv, d.boot, float64(time.Now().UnixMilli())/1000, time.Since(bootStart).Seconds())
	case "ready":
		drawReady(cv, d)
	case "wifi-connecting":
		drawWifi(cv, float64(time.Now().UnixMilli())/1000, false, "")
	case "wifi-connected":
		drawWifi(cv, 0, true, d.ip)
	case "coding":
		drawCoding(cv, float64(d.now.UnixMilli())/1000)
	case "tree":
		frac := 0.0
		if d.pomo.total > 0 {
			frac = clampF(1-time.Until(d.pomo.endsAt).Seconds()/d.pomo.total.Seconds(), 0, 1)
		}
		drawGrowingTree(cv, frac, d.pomo.trees, float64(d.now.UnixMilli())/1000)
	case "break":
		drawBreak(cv, float64(d.now.UnixMilli())/1000)
	}
}

// pickScreen: Pomodoro wins, then music (with the clock now and then), else the clock
// with the face dropping by during the day.
func pickScreen(d dispData) dispScreen {
	if d.wifi != "" {
		return dispScreen("wifi-" + d.wifi)
	}
	if d.booting {
		if !d.bootAllDone() {
			return "boot"
		}
		return "ready"
	}
	if d.mood != "" {
		return "eyes"
	}
	if d.pomo.running {
		// mostly the countdown, with the study (or break) face for 8 s of every 32;
		// always the countdown in the last minute
		if time.Until(d.pomo.endsAt) > time.Minute && d.now.Unix()%32 >= 24 {
			if d.pomo.phase == "work" { // the growing tree, and Lumi coding, in turns
				if (d.now.Unix()/32)%2 == 0 {
					return "tree"
				}
				return "coding"
			}
			return "break"
		}
		return "pomo"
	}
	if d.movie {
		return "movie"
	}
	if d.vinyl { // the record spinning, with Lumi nodding along now and then
		if d.now.Unix()%24 < 18 {
			return "turntable"
		}
		return "vinyl-lumi"
	}
	if d.disco {
		return "dance"
	}
	if d.asleep {
		return "sleep"
	}
	sec := d.now.Unix()
	if d.npOK && d.np.Playing {
		switch {
		case sec%30 < 15:
			return "playing"
		case sec%30 < 22 && d.liked:
			return "love" // heart eyes for a liked song
		case sec%30 < 22:
			return "playing"
		}
		return "clock"
	}
	// mostly the clock (52 s a minute); the last 8 s are Lumi's: an activity one minute,
	// the eyes (or a personality) the next
	h := d.now.Hour()
	if h >= 7 && h < 22 && sec%60 >= 52 {
		if (sec/60)%2 == 0 && d.persona == "" {
			return "activity"
		}
		return "eyes"
	}
	return "clock"
}

func runDisplay(c Config, pool *bulbPool) {
	bus := c.OLEDBus
	if bus == "" {
		bus = "/dev/i2c-0"
	}
	addr := c.OLEDAddr
	if addr == 0 {
		addr = 0x3C
	}
	var o *oled
	logged := false
	var cur, prev dispScreen
	var switchedAt time.Time
	var lastPhase string
	var flashUntil time.Time
	wasAsleep := false
	standbyReason, standbySince := "", time.Now()
	a, b := &canvas{}, &canvas{}
	for {
		if o == nil {
			if _, err := os.Stat(bus); err != nil {
				time.Sleep(time.Minute)
				continue
			}
			var err error
			if o, err = openOLED(bus, addr); err != nil {
				if !logged {
					log.Printf("display: none found on %s at 0x%02X (%v); checking again every minute", bus, addr, err)
					logged = true
				}
				o = nil
				time.Sleep(time.Minute)
				continue
			}
			log.Printf("display: SSD1306 found on %s at 0x%02X", bus, addr)
			activity.logf("Display connected")
			logged = false
		}
		s := settingsPeek(func(s *Settings) DisplaySettings { return s.Display })
		presence.mu.Lock()
		home := presence.present
		presence.mu.Unlock()
		d := displayData(c, pool)
		if wasAsleep && !d.asleep && d.mood == "" {
			setMood("wake", 5*time.Second) // lights on after the night: stretch and wake up
			d.mood, d.moodStart = currentMood()
		}
		wasAsleep = d.asleep
		// standby: away (right after the goodbye face), asleep or no WiFi (after a while);
		// an expression or a running Pomodoro keeps it awake
		reason := ""
		switch {
		case !home:
			reason = "away"
		case d.wifi == "connecting":
			reason = "wifi"
		case d.asleep:
			reason = "asleep"
		}
		pm, _ := powerMode()
		if pm == "low" && reason == "" {
			reason = "low power"
		}
		if reason != standbyReason {
			standbyReason, standbySince = reason, time.Now()
		}
		limit := map[string]time.Duration{"away": 0, "asleep": time.Duration(s.SleepMinutes) * time.Minute,
			"wifi": time.Duration(s.WifiMinutes) * time.Minute}[reason]
		if reason == "asleep" && sleepModeOn() {
			limit = 45 * time.Second // sleep mode: a short goodnight, then dark
		}
		standby := reason != "" && d.mood == "" && !d.pomo.running &&
			(reason == "away" || reason == "low power" || (limit > 0 && time.Since(standbySince) > limit))
		if !s.On {
			standby, reason = true, "off"
		}
		dispStatus.Lock()
		dispStatus.on, dispStatus.reason = !standby, ""
		if standby {
			dispStatus.reason = reason
		}
		dispStatus.Unlock()
		if standby {
			o.power(false)
			cur = "" // slide back in when it wakes
			time.Sleep(time.Second)
			continue
		}
		h := d.now.Hour()
		if h >= 22 || h < 7 || d.movie || sleepModeOn() { // dark room: keep it faint
			o.contrast(0x01)
		} else {
			o.contrast(0x8F)
		}
		next := pickScreen(d)
		if !s.Face && (next == "eyes" || next == "activity") {
			next = "clock"
		}
		if next != cur {
			prev, cur, switchedAt = cur, next, time.Now()
		}
		if d.pomo.running && d.pomo.phase != lastPhase && lastPhase != "" {
			flashUntil = time.Now().Add(2400 * time.Millisecond) // matches the bulbs' red flash
		}
		lastPhase = d.pomo.phase
		if !d.pomo.running {
			lastPhase = ""
		}

		// slide transition: old screen out to the left, new one in from the right
		since := time.Since(switchedAt)
		renderScreen(a, cur, d)
		if prev != "" && since < 450*time.Millisecond {
			renderScreen(b, prev, d)
			off := int(smoothstep(since.Seconds()/0.45) * oledW)
			var out canvas
			for x := 0; x < oledW; x++ {
				for y := 0; y < oledH; y++ {
					if x+off < oledW {
						out.set(x, y, b.get(x+off, y))
					} else {
						out.set(x, y, a.get(x+off-oledW, y))
					}
				}
			}
			*a = out
		}
		if time.Now().Before(flashUntil) && (time.Until(flashUntil)/(400*time.Millisecond))%2 == 0 {
			a.invert()
		}
		if err := o.show(a); err != nil {
			log.Printf("display: %v (reconnecting)", err)
			o.f.Close()
			o = nil
			continue
		}
		o.power(true)
		// fast while something moves, slow for the plain clock
		wait := 100 * time.Millisecond
		if cur == "dance" {
			wait = 60 * time.Millisecond // smoother bops
		} else if pm == "medium" && cur != "movie" {
			wait = 200 * time.Millisecond // medium power: 5 frames a second is plenty
		}
		if cur == "clock" && since > time.Second && time.Now().After(flashUntil) {
			wait = 250 * time.Millisecond
		}
		time.Sleep(wait)
	}
}

// DisplaySettings: the display can be switched off, and the face left out.
type DisplaySettings struct {
	On   bool `json:"on"`
	Face bool `json:"face"`
	// standby: minutes the sleeping face / WiFi animation stay up before the display turns
	// off (0 = stay on). Away: off right after the goodbye face.
	SleepMinutes int `json:"sleep_minutes"`
	WifiMinutes  int `json:"wifi_minutes"`
}

var dispStatus = struct {
	sync.Mutex
	on     bool
	reason string // why it's in standby: away, asleep, wifi, off
}{}

func displayInfo(c Config) map[string]any {
	dispStatus.Lock()
	defer dispStatus.Unlock()
	return map[string]any{"settings": settings.get().Display, "on": dispStatus.on, "reason": dispStatus.reason,
		"bus": strings.TrimSpace(c.OLEDBus)}
}

func (d dispData) bootAllDone() bool {
	for _, it := range d.boot {
		if it.state == bootPending {
			return false
		}
	}
	return true
}

// drawReady: the finished checklist's verdict, with a smile.
func drawReady(cv *canvas, d dispData) {
	fails := 0
	for _, it := range d.boot {
		if it.state == bootFail {
			fails++
		}
	}
	for i, cx := range []float64{44, 84} {
		expr := "happy"
		if fails > 0 {
			expr = ""
		}
		eyeShape(cv, cx, 22, 26, 24, i*2-1, expr)
	}
	msg := lumi + " is ready!"
	if fails > 0 {
		msg = fmt.Sprintf("%d check(s) failed", fails)
	}
	cv.text((oledW-textWidth(msg, 1))/2, 46, msg, 1)
}
