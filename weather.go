package main

// Weather-aware daylight. The sun's elevation says when it is night; the hourly forecast's
// solar radiation (Open-Meteo: free, no key, CC BY 4.0) says how gloomy the day is. On a dark,
// rainy afternoon the room needs light long before sunset.
//
// "Dark" means the estimated outdoor light is below what a clear sky gives at the sun
// position you chose (e.g. 2° below the horizon). Clouds, rain and fog dim the sky, so on a
// grey day that point comes earlier. With "auto on", the board switches the bulbs on when it gets dark while you're
// home and all bulbs are off. Bulbs it switched on follow the sky (brighter when gloomier,
// warm after sunset) until you touch them, and go off again if the clouds clear.

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"sort"
	"sync"
	"time"
)

type wxHour struct {
	T     int64   // end of the hour (unix)
	Temp  float64 // °C
	Cloud float64 // %
	Rain  float64 // mm in the hour
	Code  int     // WMO weather code
	Rad   float64 // W/m², mean over the hour before T
}

type wxStore struct {
	mu      sync.Mutex
	hours   []wxHour
	fetched time.Time
	err     string
}

var weather = &wxStore{}

func (w *wxStore) fetch(c Config) error {
	// Coordinates rounded to ~1 km: plenty for a forecast.
	url := fmt.Sprintf("https://api.open-meteo.com/v1/forecast?latitude=%.2f&longitude=%.2f"+
		"&hourly=temperature_2m,cloud_cover,precipitation,weather_code,shortwave_radiation"+
		"&past_days=1&forecast_days=2&timezone=UTC&timeformat=unixtime", c.Lat, c.Lon)
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("open-meteo: %s", resp.Status)
	}
	var d struct {
		Hourly struct {
			Time  []int64    `json:"time"`
			Temp  []*float64 `json:"temperature_2m"`
			Cloud []*float64 `json:"cloud_cover"`
			Rain  []*float64 `json:"precipitation"`
			Code  []*float64 `json:"weather_code"`
			Rad   []*float64 `json:"shortwave_radiation"`
		} `json:"hourly"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&d); err != nil {
		return err
	}
	h := d.Hourly
	v := func(a []*float64, i int) (float64, bool) {
		if i < len(a) && a[i] != nil {
			return *a[i], true
		}
		return 0, false
	}
	out := []wxHour{}
	for i, t := range h.Time {
		rad, ok := v(h.Rad, i)
		if !ok {
			continue
		}
		x := wxHour{T: t, Rad: rad}
		x.Temp, _ = v(h.Temp, i)
		x.Cloud, _ = v(h.Cloud, i)
		x.Rain, _ = v(h.Rain, i)
		code, _ := v(h.Code, i)
		x.Code = int(code)
		out = append(out, x)
	}
	if len(out) == 0 {
		return fmt.Errorf("open-meteo: empty forecast")
	}
	w.mu.Lock()
	w.hours, w.fetched, w.err = out, time.Now(), ""
	w.mu.Unlock()
	return nil
}

func (w *wxStore) snapshot() []wxHour {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.hours
}

// radiationAt interpolates the hourly means, each placed at the middle of its hour.
func radiationAt(hours []wxHour, t time.Time) (float64, bool) {
	x := float64(t.Unix())
	for i := 1; i < len(hours); i++ {
		a, b := float64(hours[i-1].T-1800), float64(hours[i].T-1800)
		if x >= a && x <= b {
			f := (x - a) / (b - a)
			return hours[i-1].Rad + (hours[i].Rad-hours[i-1].Rad)*f, true
		}
	}
	return 0, false
}

// hourAt returns the forecast hour containing t.
func hourAt(hours []wxHour, t time.Time) (wxHour, bool) {
	i := sort.Search(len(hours), func(i int) bool { return hours[i].T >= t.Unix() })
	if i == len(hours) {
		return wxHour{}, false
	}
	return hours[i], true
}

func wxDesc(code int) string {
	switch {
	case code <= 1:
		return "clear"
	case code == 2:
		return "partly cloudy"
	case code == 3:
		return "overcast"
	case code == 45 || code == 48:
		return "fog"
	case code >= 51 && code <= 57:
		return "drizzle"
	case code >= 61 && code <= 67, code >= 80 && code <= 82:
		return "rain"
	case code >= 71 && code <= 77, code == 85 || code == 86:
		return "snow"
	case code >= 95:
		return "thunderstorm"
	}
	return "cloudy"
}

// ---------- darkness ----------

type DaylightSettings struct {
	Weather  bool    `json:"weather"`   // clouds and rain make it count as dark earlier
	SunPoint float64 `json:"sun_point"` // sun elevation (°) at which a clear evening needs light
	AutoOn   bool    `json:"auto_on"`   // switch lights on when it gets dark while home
	// white light follows the time of day
	Biorhythm bool `json:"biorhythm"`
	ColdWarm  bool `json:"cold_warm"` // …and is warmer when it's cold outside
}

// Outdoor illuminance under a clear sky by sun elevation (log10 lux), from typical
// daylight and twilight measurements: ~500 lx at sunset, ~3 lx at the end of civil twilight.
var luxTable = [][2]float64{
	{-18, -3.5}, {-12, -2.0}, {-9, -0.7}, {-6, 0.6}, {-4, 1.5}, {-2, 2.2}, {0, 2.75}, {2, 3.25},
	{4, 3.6}, {6, 3.85}, {10, 4.15}, {15, 4.4}, {20, 4.55}, {30, 4.75}, {45, 4.95}, {60, 5.05}, {90, 5.1},
}

func clearLux(el float64) float64 {
	t := luxTable
	if el <= t[0][0] {
		return math.Pow(10, t[0][1])
	}
	for i := 1; i < len(t); i++ {
		if el <= t[i][0] {
			f := (el - t[i-1][0]) / (t[i][0] - t[i-1][0])
			return math.Pow(10, t[i-1][1]+f*(t[i][1]-t[i-1][1]))
		}
	}
	return math.Pow(10, t[len(t)-1][1])
}

// elevationForLux is the inverse: at what sun position a clear sky gives this much light.
func elevationForLux(lux float64) float64 {
	l := math.Log10(math.Max(lux, 1e-4))
	t := luxTable
	for i := 1; i < len(t); i++ {
		if l <= t[i][1] {
			f := (l - t[i-1][1]) / (t[i][1] - t[i-1][1])
			return t[i-1][0] + math.Max(0, f)*(t[i][0]-t[i-1][0])
		}
	}
	return 90
}

// clearGHI: Haurwitz clear-sky solar radiation (W/m²).
func clearGHI(el float64) float64 {
	if el <= 0 {
		return 0
	}
	s := math.Sin(el * math.Pi / 180)
	return 1098 * s * math.Exp(-0.057/s)
}

// skyFactor: how much of the clear-sky light gets through right now (0..1).
// By day it compares the forecast radiation with a clear sky over the same hour; around
// dusk (too little sun to compare) it uses cloud cover, rain and fog.
func skyFactor(hours []wxHour, t time.Time, lat, lon float64) (float64, bool) {
	h, ok := hourAt(hours, t)
	if !ok {
		return 1, false
	}
	clear := 0.0
	for m := 0; m < 12; m++ {
		clear += clearGHI(sunElevation(time.Unix(h.T-3600+int64(m)*300+150, 0), lat, lon)) / 12
	}
	if clear > 25 {
		return math.Max(0.03, math.Min(1, h.Rad/clear)), true
	}
	k := 1 - 0.75*math.Pow(h.Cloud/100, 3.4) // Kasten & Czeplak
	switch d := wxDesc(h.Code); d {
	case "rain", "snow", "thunderstorm", "fog":
		k *= 0.6
	case "drizzle":
		k *= 0.8
	}
	return k, true
}

// judgeDark: is the outdoor light below what a clear sky gives at the chosen sun point?
// wasDark adds hysteresis so a passing bright spell doesn't flip the lights.
func judgeDark(el, k float64, s DaylightSettings, wasDark bool, code int) (bool, string) {
	if !s.Weather {
		k = 1
	}
	thr := clearLux(s.SunPoint)
	if wasDark {
		thr *= 1.4
	}
	lux := clearLux(el) * k
	if lux >= thr {
		return false, ""
	}
	switch {
	case clearLux(el) >= thr: // only dark because of the weather
		return true, wxDesc(code)
	case el < -6:
		return true, "night"
	case el < 0:
		return true, "twilight"
	}
	return true, "dusk"
}

type lookWB struct{ CT, Bri int }

var daylight struct {
	mu     sync.Mutex
	ready  bool
	dark   bool
	reason string
	lux    float64
	auto   map[string]lookWB // bulbs the board switched on, and the look it last set
}

// darkNow is what arrival, album colours and the UI use.
func darkNow(c Config) (bool, string) {
	daylight.mu.Lock()
	defer daylight.mu.Unlock()
	if !daylight.ready {
		el := sunElevation(time.Now(), c.Lat, c.Lon)
		return el < settings.get().Daylight.SunPoint, "twilight"
	}
	return daylight.dark, daylight.reason
}

// dropAutoLight: you took the bulb over, so the board stops adjusting it.
func dropAutoLight(host string) {
	daylight.mu.Lock()
	delete(daylight.auto, host)
	daylight.mu.Unlock()
}

func dropAutoLights() {
	daylight.mu.Lock()
	daylight.auto = nil
	daylight.mu.Unlock()
}

// autoLook: on a gloomy day neutral white, brighter the darker it is; from sunset warm white.
func autoLook(el, lux, thr float64) lookWB {
	if el < 0 {
		return lookWB{2700, 70}
	}
	f := math.Max(0, math.Min(1, math.Log10(thr/math.Max(lux, 1e-3))/1.5))
	return lookWB{4000, int(math.Round(60 + 40*f))}
}

func stepToward(cur, target, maxStep int) int {
	switch {
	case target > cur+maxStep:
		return cur + maxStep
	case target < cur-maxStep:
		return cur - maxStep
	}
	return target
}

func runDaylight(c Config, pool *bulbPool) {
	var lastTry time.Time
	for first := true; ; first = false {
		if !first {
			time.Sleep(time.Minute)
		}
		weather.mu.Lock()
		stale := time.Since(weather.fetched) > time.Hour
		weather.mu.Unlock()
		if stale && time.Since(lastTry) > 10*time.Minute {
			lastTry = time.Now()
			if err := weather.fetch(c); err != nil {
				log.Printf("weather: %v", err)
				weather.mu.Lock()
				weather.err = err.Error()
				weather.mu.Unlock()
			}
		}

		now := time.Now()
		s := settings.get().Daylight
		hours := weather.snapshot()
		el := sunElevation(now, c.Lat, c.Lon)
		k, _ := skyFactor(hours, now, c.Lat, c.Lon)
		if !s.Weather {
			k = 1
		}
		lux := clearLux(el) * k
		h, _ := hourAt(hours, now)

		daylight.mu.Lock()
		was, ready := daylight.dark, daylight.ready
		dark, reason := judgeDark(el, k, s, was, h.Code)
		daylight.dark, daylight.reason, daylight.ready, daylight.lux = dark, reason, true, lux
		auto := map[string]lookWB{}
		for k, v := range daylight.auto {
			auto[k] = v
		}
		daylight.mu.Unlock()
		if !ready {
			continue // first reading after start: no "transition"
		}

		presence.mu.Lock()
		home := presence.present
		presence.mu.Unlock()
		effectName, _, _ := effects.active()
		album.mu.Lock()
		albumOn := album.active
		album.mu.Unlock()
		thr := clearLux(s.SunPoint)

		switch {
		case dark && !was:
			activity.logf("Getting dark outside (%s, ~%s outside)", reason, fmtLux(lux))
			if !s.AutoOn || !home || isQuiet() || effectName != "" || albumOn {
				break
			}
			anyOn := false
			for _, b := range c.Bulbs {
				if st := pool.state(b, "bulb"); st.Online && st.On {
					anyOn = true
				}
			}
			if anyOn {
				break // you already have light: leave it alone
			}
			look := bioLook(c, s, autoLook(el, lux, thr))
			set := map[string]lookWB{}
			for _, b := range c.Bulbs {
				forgetLook(b)
				set[b] = look
			}
			fadePower(pool, c, c.Bulbs, true, map[string]any{"color_temp": look.CT, "brightness": look.Bri})
			daylight.mu.Lock()
			daylight.auto = set
			daylight.mu.Unlock()
			activity.logf("Lights on: it got dark (%s)", reason)

		case !dark && was:
			activity.logf("Bright outside again (~%s)", fmtLux(lux))
			off := []string{}
			for b, l := range auto {
				st := pool.state(b, "bulb")
				if st.Online && st.On && st.ColorTemp == l.CT && st.Brightness == l.Bri {
					if _, err := pool.call(b, "set_device_info", map[string]any{"device_on": false}); err == nil {
						off = append(off, b)
					}
				}
			}
			dropAutoLights()
			if len(off) > 0 {
				activity.logf("Lights off: the sky brightened")
			}

		case dark && len(auto) > 0 && effectName == "":
			// Follow the sky slowly; stop as soon as someone changed the bulb.
			target := bioLook(c, s, autoLook(el, lux, thr))
			for b, l := range auto {
				st := pool.state(b, "bulb")
				if !st.Online {
					continue
				}
				if !st.On || st.ColorTemp != l.CT || st.Brightness != l.Bri {
					dropAutoLight(b)
					continue
				}
				next := lookWB{stepToward(l.CT, target.CT, 100), stepToward(l.Bri, target.Bri, 2)}
				if next == l {
					continue
				}
				if _, err := pool.call(b, "set_device_info", map[string]any{"color_temp": next.CT, "brightness": next.Bri}); err == nil {
					daylight.mu.Lock()
					if _, still := daylight.auto[b]; still {
						daylight.auto[b] = next
					}
					daylight.mu.Unlock()
				}
			}
		}
	}
}

func fmtLux(l float64) string {
	switch {
	case l >= 1000:
		return fmt.Sprintf("%.0f klx", l/1000)
	case l >= 10:
		return fmt.Sprintf("%.0f lx", l)
	}
	return fmt.Sprintf("%.1f lx", l)
}

// darkFrom finds when it next gets dark (5-minute steps, up to 18 h), using the forecast
// (weather) or a clear sky (clearSky).
func darkFrom(c Config, hours []wxHour, s DaylightSettings, from time.Time, clearSky bool) time.Time {
	for t := from.Truncate(5 * time.Minute).Add(5 * time.Minute); t.Before(from.Add(18 * time.Hour)); t = t.Add(5 * time.Minute) {
		k := 1.0
		if !clearSky && s.Weather {
			k, _ = skyFactor(hours, t, c.Lat, c.Lon)
		}
		code := 0
		if h, ok := hourAt(hours, t); ok {
			code = h.Code
		}
		if d, _ := judgeDark(sunElevation(t, c.Lat, c.Lon), k, s, false, code); d {
			return t
		}
	}
	return time.Time{}
}

// weatherInfo is the UI's view: now, the next hours, and when lights will be needed.
func weatherInfo(c Config) map[string]any {
	hours := weather.snapshot()
	weather.mu.Lock()
	errText, fetched := weather.err, weather.fetched
	weather.mu.Unlock()
	s := settings.get().Daylight
	now := time.Now()
	daylight.mu.Lock()
	lux := daylight.lux
	daylight.mu.Unlock()
	out := map[string]any{"settings": s, "error": errText, "fetched": unixOrZero(fetched), "lux": math.Round(lux*10) / 10,
		"bio_ct": bioCT(now, c.Lat, c.Lon), "bio_bri": bioBri(now, c.Lat, c.Lon)}
	if h, ok := hourAt(hours, now); ok {
		rad, _ := radiationAt(hours, now)
		out["now"] = map[string]any{"temp": h.Temp, "cloud": h.Cloud, "rain": h.Rain, "code": h.Code,
			"desc": wxDesc(h.Code), "rad": math.Round(rad), "day": sunElevation(now, c.Lat, c.Lon) > 0}
	}
	next := []map[string]any{}
	for _, h := range hours {
		if h.T <= now.Unix() || len(next) == 12 {
			continue
		}
		mid := time.Unix(h.T-1800, 0)
		el := sunElevation(mid, c.Lat, c.Lon)
		k, _ := skyFactor(hours, mid, c.Lat, c.Lon)
		d, _ := judgeDark(el, k, s, false, h.Code)
		next = append(next, map[string]any{"t": h.T - 3600, "temp": h.Temp, "code": h.Code, "rain": h.Rain,
			"day": el > 0, "dark": d})
	}
	out["hours"] = next
	dark, _ := darkNow(c)
	if !dark {
		out["dark_from"] = unixOrZero(darkFrom(c, hours, s, now, false))
	} else {
		out["dark_from"] = 0
	}
	// when a clear evening today reaches the chosen point (for the slider label)
	noon := localNow()
	noon = time.Date(noon.Year(), noon.Month(), noon.Day(), 12, 0, 0, 0, noon.Location())
	out["clear_at"] = unixOrZero(darkFrom(c, nil, s, noon, true))
	return out
}

// calibrateNow returns the sun point that matches the light outside right now.
func calibrateNow() float64 {
	daylight.mu.Lock()
	lux := daylight.lux
	daylight.mu.Unlock()
	return math.Round(math.Max(-8, math.Min(8, elevationForLux(lux)))*2) / 2
}

// bioLook: with biorhythm on, lights the board switches on use the time-of-day white.
func bioLook(c Config, s DaylightSettings, l lookWB) lookWB {
	if s.Biorhythm {
		l.CT = bioCT(time.Now(), c.Lat, c.Lon)
		if sunElevation(time.Now(), c.Lat, c.Lon) < 0 { // evening: the biorhythm brightness
			l.Bri = bioBri(time.Now(), c.Lat, c.Lon)
		}
	}
	l.Bri = capBri(l.Bri)
	return l
}
