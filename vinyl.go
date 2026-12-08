package main

// Vinyl: the record player is on the Music plug. While that plug is on and Spotify isn't
// playing, it's a vinyl session:
//   - after dark the lamps glow a slow warm amber (or, if you said what's on the platter,
//     that album's cover colours, slower and calmer than for streaming);
//   - Lumi shows a spinning record on the display;
//   - Spotify counts as "not a record": playing, or active (e.g. paused, on the player's
//     Bluetooth) in the last 10 minutes. Other Bluetooth audio can't be told apart.
// Sleep mode switches the record player off at the end of its timer, not the start, so the
// last record can finish (the player stops by itself; this just cuts its standby power).

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"sync"
	"time"
)

type VinylSettings struct {
	Lounge bool `json:"lounge"` // warm glow after dark while a record plays
}

type platterAlbum struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Artist string `json:"artist"`
	Art    string `json:"art"`
	pal    []hs
}

var vinyl = struct {
	sync.Mutex
	active      bool
	since       time.Time
	spotifySeen time.Time // Spotify last playing or paused on any device
	loungeDone  bool      // the glow already started this session (stopping it sticks)
	album       *platterAlbum
}{}

func vinylOn() bool {
	vinyl.Lock()
	defer vinyl.Unlock()
	return vinyl.active
}

func vinylInfo() map[string]any {
	vinyl.Lock()
	defer vinyl.Unlock()
	out := map[string]any{"active": vinyl.active, "since": unixOrZero(vinyl.since), "settings": settings.get().Vinyl}
	if vinyl.album != nil {
		out["album"] = vinyl.album
	}
	return out
}

func runVinyl(c Config, pool *bulbPool) {
	if c.MusicPlug == "" {
		return
	}
	for {
		time.Sleep(5 * time.Second)
		st := pool.view(c.MusicPlug, "plug", 20*time.Second)
		plugOn := st.Online && st.On
		album.mu.Lock()
		streaming := album.active
		album.mu.Unlock()
		if np, ok := player.peek(time.Minute); ok && (np.Playing || np.Active) {
			streaming = true
		}
		vinyl.Lock()
		if streaming {
			vinyl.spotifySeen = time.Now()
		}
		spotify := time.Since(vinyl.spotifySeen) < 10*time.Minute
		vinyl.Unlock()
		home := isHome()
		vinyl.Lock()
		want := plugOn && !spotify && home
		was := vinyl.active
		if want && !was {
			vinyl.active, vinyl.since = true, time.Now()
		}
		if !want && was {
			vinyl.active, vinyl.loungeDone = false, false
		}
		vinyl.Unlock()
		switch {
		case want && !was:
			activity.logf("Vinyl: a record is playing")
			habitLog("vinyl start", "")
		case !want && was:
			if name, _, _ := effects.active(); name == "vinyl" {
				effects.stop(pool, true)
			}
			activity.logf("Vinyl session ended")
			habitLog("vinyl stop", "")
		}
		// the lounge light: after dark, if nothing else has the lights
		dark, _ := darkNow(c)
		name, _, _ := effects.active()
		if name == "vinyl" && (!dark || isQuiet()) { // morning came, or the night is over
			effects.stop(pool, true)
		}
		vinyl.Lock()
		done := vinyl.loungeDone
		vinyl.Unlock()
		if want && !done && settingsPeek(func(s *Settings) bool { return s.Vinyl.Lounge }) && dark && !isQuiet() && name == "" {
			vinyl.Lock()
			vinyl.loungeDone = true
			vinyl.Unlock()
			startVinylLounge(pool, c)
		}
	}
}

// startVinylLounge: a slow warm amber glow (or the platter album's colours), gliding gently.
func startVinylLounge(pool *bulbPool, c Config) {
	effects.start(pool, c, "vinyl", "Vinyl lounge", 0, func(ctx context.Context) bool {
		glide := map[string]*glider{}
		last := map[string][3]int{}
		t0 := time.Now()
		first := true
		for ctx.Err() == nil {
			t := time.Since(t0).Seconds()
			vinyl.Lock()
			var pal []hs
			if vinyl.album != nil {
				pal = vinyl.album.pal
			}
			vinyl.Unlock()
			base := capBri(22)
			for i, b := range c.Bulbs {
				var h, s, v float64
				if len(pal) > 0 { // the record's colours, drifting slowly
					hh, ss, vv := albumFrameR(pal, base, i, t, t, rhythm{0, 18, 0.12, 75})
					h, s, v = float64(hh), float64(ss), float64(vv)
				} else { // warm amber, like valves glowing
					h = 28 + 5*math.Sin(t/23+float64(i)*1.7)
					s = 78
					v = float64(base) * (1 - 0.12*(0.5+0.5*math.Sin(2*math.Pi*t/14+float64(i)*math.Pi)))
				}
				g := glide[b]
				if g == nil {
					g = &glider{}
					glide[b] = g
				}
				hi, si, vi := g.toward(h, s, v, 0.35, 4, 5, 0.1)
				f := [3]int{hi, si, vi}
				if f == last[b] {
					continue
				}
				p := map[string]any{"color_temp": 0, "hue": hi, "saturation": si, "brightness": vi}
				if first {
					p["device_on"] = true
				}
				if _, err := pool.call(b, "set_device_info", p); err == nil {
					last[b] = f
				}
			}
			first = false
			sleepCtx(ctx, 400*time.Millisecond)
		}
		return false
	})
}

// ---------- "What's on the platter?" ----------

func (s *spotifyClient) searchAlbums(q string) ([]platterAlbum, error) {
	tok, err := s.token()
	if err != nil {
		return nil, err
	}
	req, _ := http.NewRequest("GET", "https://api.spotify.com/v1/search?type=album&limit=6&q="+url.QueryEscape(q), nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var r struct {
		Albums struct {
			Items []struct {
				ID      string `json:"id"`
				Name    string `json:"name"`
				Artists []struct {
					Name string `json:"name"`
				} `json:"artists"`
				Images []struct {
					URL   string `json:"url"`
					Width int    `json:"width"`
				} `json:"images"`
			} `json:"items"`
		} `json:"albums"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, err
	}
	out := []platterAlbum{}
	for _, it := range r.Albums.Items {
		a := platterAlbum{ID: it.ID, Name: it.Name}
		if len(it.Artists) > 0 {
			a.Artist = it.Artists[0].Name
		}
		best := -1
		for i, im := range it.Images { // ~300 px for the page
			if best < 0 || abs(im.Width-300) < abs(it.Images[best].Width-300) {
				best = i
			}
		}
		if best >= 0 {
			a.Art = it.Images[best].URL
		}
		out = append(out, a)
	}
	return out, nil
}

// setPlatter: the album on the turntable (nil = none). Its cover gives the lounge colours.
func setPlatter(sp *spotifyClient, a *platterAlbum) error {
	if a != nil && a.Art != "" {
		img, err := sp.fetchImage(a.Art)
		if err != nil {
			return err
		}
		a.pal = albumPalette(img, 3)
		activity.logf("On the platter: %s – %s", a.Artist, a.Name)
		habitLog("vinyl album", a.Artist+" – "+a.Name)
	}
	vinyl.Lock()
	vinyl.album = a
	vinyl.Unlock()
	return nil
}
