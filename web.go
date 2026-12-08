package main

// Small web UI for the Tapo bulbs, served by the board itself.

import (
	"embed"
	"encoding/base64"
	"encoding/json"
	"log"
	"math"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed index.html
var indexHTML []byte

//go:embed manifest.webmanifest icon-180.png icon-192.png icon-512.png
var staticFiles embed.FS

// bulbPool keeps one KLAP session per device so actions don't redo the handshake.
// Each device has its own lock, so effects can drive several bulbs in parallel.
type bulbPool struct {
	c        Config
	mu       sync.Mutex // guards the maps
	sessions map[string]*klap
	locks    map[string]*sync.Mutex
	// last known state per device: from the last query, updated with every successful
	// change the board sends, so the web page doesn't have to ask busy bulbs
	cache      map[string]bulbState
	cacheAt    map[string]time.Time
	refreshing map[string]bool
}

func newPool(c Config) *bulbPool {
	return &bulbPool{c: c, sessions: map[string]*klap{}, locks: map[string]*sync.Mutex{},
		cache: map[string]bulbState{}, cacheAt: map[string]time.Time{}, refreshing: map[string]bool{}}
}

// remember folds a successful set_device_info into the cached state.
func (p *bulbPool) remember(host string, params any) {
	m, ok := params.(map[string]any)
	if !ok {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	s, ok := p.cache[host]
	if !ok {
		return
	}
	n := func(v any) (int, bool) {
		switch x := v.(type) {
		case int:
			return x, true
		case float64:
			return int(x), true
		}
		return 0, false
	}
	if v, ok := m["device_on"].(bool); ok {
		s.On = v
	}
	if v, ok := n(m["brightness"]); ok {
		s.Brightness = v
	}
	if v, ok := n(m["hue"]); ok {
		s.Hue = v
	}
	if v, ok := n(m["saturation"]); ok {
		s.Saturation = v
	}
	if v, ok := n(m["color_temp"]); ok {
		s.ColorTemp = v
	}
	p.cache[host] = s
}

// view returns the cached state right away; if it's older than maxAge a fresh query runs
// in the background for next time. Only the very first look waits for the device.
func (p *bulbPool) view(host, kind string, maxAge time.Duration) bulbState {
	p.mu.Lock()
	s, ok := p.cache[host]
	stale := time.Since(p.cacheAt[host]) > maxAge
	busy := p.refreshing[host]
	if ok && stale && !busy {
		p.refreshing[host] = true
	}
	p.mu.Unlock()
	if !ok {
		return p.state(host, kind)
	}
	if stale && !busy {
		go func() {
			p.state(host, kind)
			p.mu.Lock()
			p.refreshing[host] = false
			p.mu.Unlock()
		}()
	}
	return s
}

func (p *bulbPool) lock(host string) *sync.Mutex {
	p.mu.Lock()
	defer p.mu.Unlock()
	l := p.locks[host]
	if l == nil {
		l = &sync.Mutex{}
		p.locks[host] = l
	}
	return l
}

func (p *bulbPool) call(host, method string, params any) (map[string]any, error) {
	l := p.lock(host)
	l.Lock()
	defer l.Unlock()
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		p.mu.Lock()
		k := p.sessions[host]
		p.mu.Unlock()
		if k == nil {
			var err error
			if k, err = klapConnect(host, p.c.Username, p.c.Password); err != nil {
				lastErr = err
				continue
			}
			p.mu.Lock()
			p.sessions[host] = k
			p.mu.Unlock()
		}
		out, err := k.request(method, params)
		if err == nil {
			if method == "set_device_info" {
				p.remember(host, params)
			}
			return out, nil
		}
		lastErr = err
		p.mu.Lock()
		delete(p.sessions, host) // session expired or bulb restarted: reconnect once
		p.mu.Unlock()
	}
	return nil, lastErr
}

type bulbState struct {
	Host       string `json:"host"`
	Kind       string `json:"kind"` // "bulb" or "plug"
	Name       string `json:"name"`
	Online     bool   `json:"online"`
	On         bool   `json:"on"`
	Brightness int    `json:"brightness"`
	Hue        int    `json:"hue"`
	Saturation int    `json:"saturation"`
	ColorTemp  int    `json:"color_temp"`
	Error      string `json:"error,omitempty"`
}

func num(m map[string]any, k string) int {
	if v, ok := m[k].(float64); ok {
		return int(v)
	}
	return 0
}

func (p *bulbPool) state(host, kind string) bulbState {
	s := bulbState{Host: host, Kind: kind, Name: host}
	out, err := p.call(host, "get_device_info", nil)
	defer func() {
		p.mu.Lock()
		if old, ok := p.cache[host]; ok && !s.Online && old.Name != "" {
			s.Name = old.Name // keep the nice name while it's unreachable
		}
		p.cache[host], p.cacheAt[host] = s, time.Now()
		p.mu.Unlock()
	}()
	if err != nil {
		s.Error = err.Error()
		return s
	}
	r, _ := out["result"].(map[string]any)
	if nick, ok := r["nickname"].(string); ok {
		if b, err := base64.StdEncoding.DecodeString(nick); err == nil && len(b) > 0 {
			s.Name = string(b)
		}
	}
	s.Online = true
	s.On, _ = r["device_on"].(bool)
	s.Brightness, s.Hue, s.Saturation, s.ColorTemp = num(r, "brightness"), num(r, "hue"), num(r, "saturation"), num(r, "color_temp")
	return s
}

type presenceInfo struct {
	mu       sync.Mutex
	present  bool
	lastSeen time.Time
}

var presence presenceInfo

func (pi *presenceInfo) set(present bool, lastSeen time.Time) {
	pi.mu.Lock()
	pi.present, pi.lastSeen = present, lastSeen
	pi.mu.Unlock()
}

func startWeb(c Config, pool *bulbPool) {
	if c.WebAddr == "" {
		return
	}
	mux := http.NewServeMux()

	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if c.WebPassword != "" {
				_, pw, ok := r.BasicAuth()
				if !ok || pw != c.WebPassword {
					w.Header().Set("WWW-Authenticate", `Basic realm="lights"`)
					http.Error(w, "unauthorized", http.StatusUnauthorized)
					return
				}
			}
			if r.Method == http.MethodPost {
				touchInteraction()
			}
			h(w, r)
		}
	}

	mux.HandleFunc("/", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(indexHTML)
	}))

	for _, f := range []string{"manifest.webmanifest", "icon-180.png", "icon-192.png", "icon-512.png"} {
		mux.HandleFunc("/"+f, func(w http.ResponseWriter, r *http.Request) {
			b, _ := staticFiles.ReadFile(f)
			if strings.HasSuffix(f, ".png") {
				w.Header().Set("Content-Type", "image/png")
			} else {
				w.Header().Set("Content-Type", "application/manifest+json")
			}
			w.Header().Set("Cache-Control", "max-age=86400")
			w.Write(b)
		})
	}

	mux.HandleFunc("/api/activity", auth(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, activity.recent(100))
	}))

	mux.HandleFunc("/api/state", auth(func(w http.ResponseWriter, r *http.Request) {
		bulbs := []bulbState{}
		for _, b := range c.Bulbs {
			bulbs = append(bulbs, pool.view(b, "bulb", 15*time.Second))
		}
		for _, pl := range c.Plugs {
			bulbs = append(bulbs, pool.view(pl, "plug", 15*time.Second))
		}
		el := sunElevation(time.Now(), c.Lat, c.Lon)
		dark, darkWhy := darkNow(c)
		presence.mu.Lock()
		home, last := presence.present, presence.lastSeen
		presence.mu.Unlock()
		writeJSON(w, map[string]any{
			"bulbs":       bulbs,
			"home":        home,
			"last_seen":   last.Unix(),
			"sun":         math.Round(el*10) / 10,
			"dark":        dark,
			"dark_reason": darkWhy,
			"weather":     weatherInfo(c),
			"album":       album.snapshot(),
			"effect":      effectInfo(),
			"alarm":       settings.get().Alarm,
			"next_alarm":  unixOrZero(nextAlarm(settings.get().Alarm, localNow())),
			"plug_rules":  settings.get().PlugRules,
			"fade":        settings.get().Fade.Seconds,
			"auto_max":    settings.get().AutoMax,
			"pomodoro":    pomo.info(),
			"display":     displayInfo(c),
			"water":       waterInfo(),
			"habits":      habitsInfo(),
			"power":       powerInfo(),
			"vinyl":       vinylInfo(),
			"game":        gameInfo(),
			"ntfy": map[string]any{"configured": notif != nil, "server": c.NtfyServer, "topic": c.NtfyTopic,
				"left_alert": settings.get().LeftAlert},
			"plug_on_since":   plugOnSince(c),
			"album_available": c.SpotifyFile != "",
		})
	}))

	// POST /api/set {"host": "...", or "all": true, "on": bool, "brightness": 1-100,
	//                "hue": 0-360, "saturation": 0-100, "color_temp": 2500-6500}
	mux.HandleFunc("/api/album", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Enabled *bool `json:"enabled"`
			Disco   *bool `json:"disco"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if req.Enabled != nil {
			album.setEnabled(*req.Enabled)
			habitLog(map[bool]string{true: "album colours on", false: "album colours off"}[*req.Enabled], "")
		}
		if req.Disco != nil {
			album.setDisco(*req.Disco)
			habitLog(map[bool]string{true: "disco on", false: "disco off"}[*req.Disco], "")
			activity.logf("Disco mode %s", map[bool]string{true: "on", false: "off"}[*req.Disco])
		}
		writeJSON(w, album.snapshot())
	}))

	// POST /api/fireplace {"action":"start","minutes":120,"style":"cosy"|"lively"} or {"action":"stop"}
	mux.HandleFunc("/api/fireplace", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Action  string `json:"action"`
			Minutes int    `json:"minutes"`
			Style   string `json:"style"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		switch req.Action {
		case "start":
			startFireplace(pool, c, clampInt(req.Minutes, 0, 600), req.Style)
			habitLog("fireplace start", req.Style)
		case "stop":
			stopEffect(pool, "fireplace")
			habitLog("fireplace stop", "")
		default:
			http.Error(w, "bad action", http.StatusBadRequest)
			return
		}
		writeJSON(w, effectInfo())
	}))

	// POST /api/alarm {"enabled":true,"time":"07:00","days":[1,2,3,4,5],"minutes":20,"home_only":true}
	mux.HandleFunc("/api/alarm", auth(func(w http.ResponseWriter, r *http.Request) {
		var a AlarmSettings
		if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&a) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if _, _, ok := parseHHMM(a.Time); !ok {
			http.Error(w, "bad time", http.StatusBadRequest)
			return
		}
		days := []int{}
		for _, d := range a.Days {
			if d >= 0 && d <= 6 {
				days = append(days, d)
			}
		}
		a.Days, a.Minutes = days, clampInt(a.Minutes, 5, 60)
		s := settings.update(func(s *Settings) { s.Alarm = a })
		next := nextAlarm(s.Alarm, localNow())
		if s.Alarm.Enabled && !next.IsZero() {
			activity.logf("Wake-up light set for %s", next.Format("Mon 15:04"))
		} else if !s.Alarm.Enabled {
			activity.logf("Wake-up light turned off")
		}
		writeJSON(w, map[string]any{"alarm": s.Alarm, "next_alarm": unixOrZero(next)})
	}))

	// POST /api/wakeup {"action":"preview"|"stop"}
	mux.HandleFunc("/api/wakeup", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Action string `json:"action"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		switch req.Action {
		case "preview":
			startWakeup(pool, c, time.Minute, "1-minute preview")
		case "stop":
			stopEffect(pool, "wakeup")
		default:
			http.Error(w, "bad action", http.StatusBadRequest)
			return
		}
		writeJSON(w, effectInfo())
	}))

	// POST /api/sleep {"minutes":30} (0 = until 07:00) or {"action":"cancel"}: sleep mode
	mux.HandleFunc("/api/sleep", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Minutes int    `json:"minutes"`
			Action  string `json:"action"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if req.Action == "cancel" {
			stopSleepMode(pool, c)
			habitLog("sleep mode stop", "")
		} else {
			startSleepMode(pool, c, clampInt(req.Minutes, 0, 240))
			habitLog("sleep mode start", strconv.Itoa(req.Minutes)+" min")
		}
		writeJSON(w, effectInfo())
	}))

	// POST /api/plugrule {"host":"…","max_hours":3,"off_at":"01:00"}  (0 / "" = no rule)
	mux.HandleFunc("/api/plugrule", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Host string `json:"host"`
			PlugRule
		}
		if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		known := false
		for _, p := range c.Plugs {
			known = known || p == req.Host
		}
		if _, _, ok := parseHHMM(req.OffAt); !known || (req.OffAt != "" && !ok) || req.MaxHours < 0 || req.MaxHours > 24 {
			http.Error(w, "bad rule", http.StatusBadRequest)
			return
		}
		s := settings.update(func(s *Settings) {
			if req.MaxHours == 0 && req.OffAt == "" && !req.LeaveOff && !req.SleepOff {
				delete(s.PlugRules, req.Host)
			} else {
				s.PlugRules[req.Host] = req.PlugRule
			}
		})
		writeJSON(w, s.PlugRules)
	}))

	// POST /api/daylight {"weather":bool, "auto_on":bool, "sun_point":deg, "calibrate":true} (any subset)
	mux.HandleFunc("/api/daylight", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Weather   *bool    `json:"weather"`
			AutoOn    *bool    `json:"auto_on"`
			SunPoint  *float64 `json:"sun_point"`
			Calibrate bool     `json:"calibrate"` // "now is when I want light"
			Biorhythm *bool    `json:"biorhythm"`
			ColdWarm  *bool    `json:"cold_warm"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req) != nil ||
			(req.SunPoint != nil && (*req.SunPoint < -8 || *req.SunPoint > 8)) {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		s := settings.update(func(s *Settings) {
			if req.Weather != nil {
				s.Daylight.Weather = *req.Weather
			}
			if req.AutoOn != nil {
				s.Daylight.AutoOn = *req.AutoOn
			}
			if req.SunPoint != nil {
				s.Daylight.SunPoint = *req.SunPoint
			}
			if req.Biorhythm != nil {
				s.Daylight.Biorhythm = *req.Biorhythm
			}
			if req.ColdWarm != nil {
				s.Daylight.ColdWarm = *req.ColdWarm
			}
			if req.Calibrate {
				s.Daylight.SunPoint = calibrateNow()
			}
		})
		writeJSON(w, s.Daylight)
	}))

	// GET /api/player: now playing. POST {"action":"play|pause|next|previous|seek|volume|shuffle|repeat","value":n}
	mux.HandleFunc("/api/player", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var req struct {
				Action string `json:"action"`
				Value  int    `json:"value"`
			}
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req) != nil {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			if err := player.control(req.Action, req.Value); err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			time.Sleep(350 * time.Millisecond) // let Spotify apply it before reading back
		}
		writeJSON(w, playerInfo())
	}))

	// POST /api/notify {"left_alert":true} or {"action":"test"}
	mux.HandleFunc("/api/notify", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			LeftAlert *bool  `json:"left_alert"`
			Action    string `json:"action"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req) != nil || notif == nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if req.LeftAlert != nil {
			settings.update(func(s *Settings) { s.LeftAlert = *req.LeftAlert })
		}
		if req.Action == "test" {
			actions := []ntfyAction{}
			for _, p := range c.Plugs {
				if st := pool.state(p, "plug"); st.Online {
					actions = append(actions, ntfyAction{"Switch off " + st.Name, "off " + p})
				}
			}
			if err := notif.send("Test from your Lichee board", "This is what the 'you left' alert looks like. The buttons really switch the plugs off.", "test_tube", actions); err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
		}
		writeJSON(w, map[string]any{"left_alert": settings.get().LeftAlert})
	}))

	mux.HandleFunc("/api/set", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Host       string `json:"host"`
			All        bool   `json:"all"`
			On         *bool  `json:"on"`
			Brightness *int   `json:"brightness"`
			Hue        *int   `json:"hue"`
			Saturation *int   `json:"saturation"`
			ColorTemp  *int   `json:"color_temp"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		params := map[string]any{}
		if req.On != nil {
			params["device_on"] = *req.On
		}
		if req.Brightness != nil {
			params["brightness"] = clampInt(*req.Brightness, 1, 100)
		}
		if req.ColorTemp != nil {
			params["color_temp"] = clampInt(*req.ColorTemp, 2500, 6500)
		} else if req.Hue != nil && req.Saturation != nil {
			params["color_temp"] = 0 // colour mode: color_temp would otherwise win
			params["hue"] = clampInt(*req.Hue, 0, 360)
			params["saturation"] = clampInt(*req.Saturation, 0, 100)
		}
		if len(params) == 0 {
			http.Error(w, "nothing to set", http.StatusBadRequest)
			return
		}
		// "all" means all bulbs; plugs are only switched individually and only take on/off.
		onOnly := len(params) == 1 && params["device_on"] != nil
		targets := []string{}
		for _, b := range c.Bulbs {
			if req.All || b == req.Host {
				targets = append(targets, b)
			}
		}
		for _, pl := range c.Plugs {
			if pl == req.Host && !onOnly {
				http.Error(w, "plugs only support on/off", http.StatusBadRequest)
				return
			}
			if !req.All && pl == req.Host {
				targets = append(targets, pl)
			}
		}
		if len(targets) == 0 {
			http.Error(w, "unknown bulb", http.StatusBadRequest)
			return
		}
		errs := map[string]string{}
		fadeHosts := []string{}
		isBulb := map[string]bool{}
		for _, b := range c.Bulbs {
			isBulb[b] = true
		}
		if req.All || isBulb[req.Host] {
			pomoTakenOver(pool) // changing the lights during a Pomodoro: they stay yours
		}
		for _, b := range targets {
			stopFade(b) // a newer command wins over a running fade
			if onOnly && isBulb[b] && fadeDuration() > 0 {
				dropAutoLight(b)
				album.dropBulb(b)
				fadeHosts = append(fadeHosts, b)
				continue
			}
			p := map[string]any{}
			for k, v := range params {
				p[k] = v
			}
			if len(p) > 1 || p["device_on"] == nil {
				forgetLook(b) // set explicitly: no need to bring the old look back
				_, ct := p["color_temp"]
				_, hue := p["hue"]
				_, bri := p["brightness"]
				if ct || hue || bri {
					bioOverride(b)
				}
			} else {
				p = withLook(b, p)
				if on, _ := p["device_on"].(bool); on {
					bioOnLook(c, b, p)
				}
			}
			dropAutoLight(b)
			album.dropBulb(b) // you took over this bulb: the album animation leaves it alone
			if _, err := pool.call(b, "set_device_info", p); err != nil {
				errs[b] = err.Error()
				log.Printf("web: bulb %s: %v", b, err)
			}
		}
		// habit log: what you changed, on which lights
		{
			what := "adjust"
			switch {
			case params["device_on"] == true:
				what = "on"
			case params["device_on"] == false:
				what = "off"
			case params["hue"] != nil:
				what = "colour"
			case params["color_temp"] != nil:
				what = "white"
			case params["brightness"] != nil:
				what = "brightness"
			}
			kind, who := "bulb", req.Host
			if req.All {
				kind, who = "all bulbs", ""
			} else if !isBulb[req.Host] {
				kind = "plug"
			}
			if st := pool.view(req.Host, kind, time.Hour); st.Name != "" && who != "" {
				who = st.Name
			}
			if b, ok := params["brightness"].(int); ok {
				who += " " + strconv.Itoa(b) + "%"
			}
			habitLog(kind+" "+what, strings.TrimSpace(who))
		}
		if on, ok := params["device_on"].(bool); ok && !on {
			for _, b := range targets {
				if isBulb[b] {
					setMood("sad", 6*time.Second) // lights off: the display looks sad for a moment
					break
				}
			}
		}
		if len(fadeHosts) > 0 {
			fadePower(pool, c, fadeHosts, params["device_on"].(bool), nil)
		}
		writeJSON(w, map[string]any{"ok": len(errs) == 0, "errors": errs})
	}))

	// POST /api/pomodoro {"action":"start","work":25,"break":5,"rounds":4,"notify":false} | {"action":"stop"|"skip"}
	mux.HandleFunc("/api/pomodoro", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Action string `json:"action"`
			Work   int    `json:"work"`
			Break  int    `json:"break"`
			Rounds int    `json:"rounds"`
			Notify bool   `json:"notify"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		switch req.Action {
		case "start":
			if req.Work < 1 || req.Work > 120 || req.Break < 1 || req.Break > 60 || req.Rounds < 0 || req.Rounds > 12 {
				http.Error(w, "bad durations", http.StatusBadRequest)
				return
			}
			pomo.start(pool, c, time.Duration(req.Work)*time.Minute, time.Duration(req.Break)*time.Minute, req.Rounds, req.Notify)
			habitLog("pomodoro start", strconv.Itoa(req.Work)+" min")
		case "stop":
			pomo.stop(pool)
			habitLog("pomodoro stop", "")
			activity.logf("Pomodoro stopped")
		case "skip":
			pomo.skipPhase()
		default:
			http.Error(w, "unknown action", http.StatusBadRequest)
			return
		}
		time.Sleep(200 * time.Millisecond)
		writeJSON(w, pomo.info())
	}))

	// POST /api/biorhythm: back to the time-of-day white
	mux.HandleFunc("/api/biorhythm", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		if name, _, _ := effects.active(); name != "" {
			effects.stop(pool, false) // a scene had the bulbs: end it, don't restore
		}
		pomoTakenOver(pool)
		bioReset(pool, c)
		writeJSON(w, map[string]any{"ok": true})
	}))

	// POST /api/display {"on":bool,"face":bool,"sleep_minutes":n,"wifi_minutes":n} (any subset)
	mux.HandleFunc("/api/display", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			On           *bool `json:"on"`
			Face         *bool `json:"face"`
			PowerModes   *bool `json:"power_modes"`
			SleepMinutes *int  `json:"sleep_minutes"`
			WifiMinutes  *int  `json:"wifi_minutes"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&req) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		s := settings.update(func(s *Settings) {
			if req.On != nil {
				s.Display.On = *req.On
			}
			if req.Face != nil {
				s.Display.Face = *req.Face
			}
			if req.PowerModes != nil {
				s.PowerModes = *req.PowerModes
			}
			if req.SleepMinutes != nil {
				s.Display.SleepMinutes = clampInt(*req.SleepMinutes, 0, 240)
			}
			if req.WifiMinutes != nil {
				s.Display.WifiMinutes = clampInt(*req.WifiMinutes, 0, 240)
			}
		})
		writeJSON(w, s.Display)
	}))

	// POST /api/water {"action":"drank"} or settings {"enabled":bool,"every":min,"from":"HH:MM","to":"HH:MM"}
	mux.HandleFunc("/api/water", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Action  string  `json:"action"`
			Enabled *bool   `json:"enabled"`
			Every   *int    `json:"every"`
			From    *string `json:"from"`
			To      *string `json:"to"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&req) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		switch req.Action {
		case "drank":
			drankWater("web")
		case "test":
			remindWater()
		}
		settings.update(func(s *Settings) {
			if req.Enabled != nil {
				s.Water.Enabled = *req.Enabled
			}
			if req.Every != nil {
				s.Water.Every = clampInt(*req.Every, 15, 480)
			}
			if req.From != nil {
				if _, _, ok := parseHHMM(*req.From); ok {
					s.Water.From = *req.From
				}
			}
			if req.To != nil {
				if _, _, ok := parseHHMM(*req.To); ok {
					s.Water.To = *req.To
				}
			}
		})
		writeJSON(w, waterInfo())
	}))

	// POST /api/habits {"on":bool}: habit recording on/off
	mux.HandleFunc("/api/habits", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			On bool `json:"on"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 128)).Decode(&req) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		settings.update(func(s *Settings) { s.Habits = req.On })
		writeJSON(w, habitsInfo())
	}))

	// POST /api/vinyl {"search":"…"} → albums | {"album":{id,name,artist,art}} | {"clear":true} | {"lounge":bool}
	mux.HandleFunc("/api/vinyl", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Search string        `json:"search"`
			Album  *platterAlbum `json:"album"`
			Clear  bool          `json:"clear"`
			Lounge *bool         `json:"lounge"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&req) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		player.mu.Lock()
		sp := player.sp
		player.mu.Unlock()
		switch {
		case req.Search != "":
			if sp == nil {
				http.Error(w, "Spotify not set up", http.StatusServiceUnavailable)
				return
			}
			res, err := sp.searchAlbums(req.Search)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			writeJSON(w, res)
			return
		case req.Album != nil:
			if sp == nil {
				http.Error(w, "Spotify not set up", http.StatusServiceUnavailable)
				return
			}
			if !strings.HasPrefix(req.Album.Art, "https://i.scdn.co/") {
				http.Error(w, "cover must come from Spotify", http.StatusBadRequest)
				return
			}
			if err := setPlatter(sp, req.Album); err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
		case req.Clear:
			setPlatter(sp, nil)
		case req.Lounge != nil:
			settings.update(func(s *Settings) { s.Vinyl.Lounge = *req.Lounge })
			if !*req.Lounge {
				if name, _, _ := effects.active(); name == "vinyl" {
					effects.stop(pool, true)
				}
			}
		}
		writeJSON(w, vinylInfo())
	}))

	// POST /api/note {"msg":"…"}: from the watchdog scripts on the board itself (loopback only)
	mux.HandleFunc("/api/note", func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		var req struct {
			Msg string `json:"msg"`
		}
		if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() || r.Method != http.MethodPost ||
			json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&req) != nil || req.Msg == "" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		activity.logf("%s", req.Msg)
		writeJSON(w, map[string]any{"ok": true})
	})

	// POST /api/mood {"mood":"happy|sad|sleep|wake"}: preview an expression on the display
	mux.HandleFunc("/api/mood", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Mood string `json:"mood"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 256)).Decode(&req) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		d := map[string]time.Duration{"happy": 8 * time.Second, "sad": 8 * time.Second, "sleep": 8 * time.Second, "wake": 6 * time.Second,
			"welcome": 20 * time.Second, "water": 15 * time.Second, "drank": 5 * time.Second,
			"grumpy": 8 * time.Second, "shiver": 10 * time.Second, "scared": 10 * time.Second, "sweat": 10 * time.Second,
			"party": 10 * time.Second, "bored": 10 * time.Second, "love": 10 * time.Second, "coding": 22 * time.Second, "vinyl": 12 * time.Second, "forest": 8 * time.Second}[req.Mood]
		if slices.Contains(activities, req.Mood) {
			d = 8 * time.Second
		}
		if d == 0 {
			http.Error(w, "unknown mood", http.StatusBadRequest)
			return
		}
		setMood(req.Mood, d)
		writeJSON(w, map[string]any{"ok": true})
	}))

	// POST /api/automax {"value": 5-100}: the brightest the automations go
	mux.HandleFunc("/api/automax", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Value int `json:"value"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 256)).Decode(&req) != nil || req.Value < 5 || req.Value > 100 {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]any{"auto_max": settings.update(func(s *Settings) { s.AutoMax = req.Value }).AutoMax})
	}))

	// POST /api/fade {"seconds": 0-30}
	mux.HandleFunc("/api/fade", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Seconds float64 `json:"seconds"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req) != nil || req.Seconds < 0 || req.Seconds > 30 {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		writeJSON(w, settings.update(func(s *Settings) { s.Fade.Seconds = req.Seconds }).Fade)
	}))

	registerScreen(mux, c, pool, auth)
	go serveTLS(mux)

	go func() {
		log.Printf("web UI on %s", c.WebAddr)
		srv := &http.Server{Addr: c.WebAddr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
		if err := srv.ListenAndServe(); err != nil {
			log.Printf("web UI stopped: %v", err)
		}
	}()
}

func clampInt(v, lo, hi int) int { return max(lo, min(hi, v)) }

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func effectInfo() map[string]any {
	name, label, ends := effects.active()
	out := map[string]any{"name": name, "label": label, "ends_at": int64(0)}
	if !ends.IsZero() {
		out["ends_at"] = ends.Unix()
	}
	return out
}

// stopEffect stops the running effect if it is the named one, restoring the lights.
func stopEffect(pool *bulbPool, name string) {
	if cur, _, _ := effects.active(); cur == name {
		effects.stop(pool, true)
		activity.logf("%s stopped, lights restored", effectTitle(name))
	}
}

// effectKinds describes each scene once: its name for the user, and whether it animates
// the lights quickly (that's what needs the "high" power mode).
var effectKinds = map[string]struct {
	title string
	fast  bool
}{
	"fireplace": {"Fireplace", true},
	"wakeup":    {"Wake-up light", true},
	"screen":    {"Screen sync", true},
	"sleep":     {"Sleep mode", false},
	"vinyl":     {"Vinyl lounge", false},
	"pomodoro":  {"Pomodoro", false},
}

func effectTitle(name string) string {
	if k, ok := effectKinds[name]; ok {
		return k.title
	}
	return name
}

func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func plugOnSince(c Config) map[string]int64 {
	out := map[string]int64{}
	for _, p := range c.Plugs {
		if t := plugs.since(p); !t.IsZero() {
			out[p] = t.Unix()
		}
	}
	return out
}
