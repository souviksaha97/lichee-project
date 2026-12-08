package main

// "Album colours": while you're home and Spotify is playing (any device), tint the bulbs with
// the two strongest colours of the current album cover. Restores the bulbs afterwards.

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/crypto/x509roots/fallback" // the board has no CA bundle
)

const albumFlagFile = "/etc/album-colours.on"

type spotifyCreds struct {
	ClientID     string `json:"client_id"`
	RefreshToken string `json:"refresh_token"`
}

type spotifyClient struct {
	path    string
	creds   spotifyCreds
	access  string
	expires time.Time
	scope   string
	http    *http.Client
	mu      sync.Mutex // token refresh
}

func newSpotify(path string) (*spotifyClient, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s := &spotifyClient{path: path, http: &http.Client{Timeout: 10 * time.Second}}
	if err := json.Unmarshal(b, &s.creds); err != nil {
		return nil, err
	}
	if s.creds.ClientID == "" || s.creds.RefreshToken == "" {
		return nil, errors.New("spotify credentials incomplete")
	}
	return s, nil
}

func (s *spotifyClient) token() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.access != "" && time.Now().Before(s.expires) {
		return s.access, nil
	}
	form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {s.creds.RefreshToken}, "client_id": {s.creds.ClientID}}
	resp, err := s.http.PostForm("https://accounts.spotify.com/api/token", form)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var t struct {
		AccessToken  string `json:"access_token"`
		ExpiresIn    int    `json:"expires_in"`
		RefreshToken string `json:"refresh_token"`
		Scope        string `json:"scope"`
	}
	if resp.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return "", fmt.Errorf("token refresh: %d %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if err := json.NewDecoder(resp.Body).Decode(&t); err != nil {
		return "", err
	}
	s.access, s.scope = t.AccessToken, t.Scope
	s.expires = time.Now().Add(time.Duration(t.ExpiresIn-60) * time.Second)
	if t.RefreshToken != "" && t.RefreshToken != s.creds.RefreshToken {
		// PKCE refresh tokens rotate; persist the new one or the next boot can't log in.
		s.creds.RefreshToken = t.RefreshToken
		if b, err := json.Marshal(s.creds); err == nil {
			tmp := s.path + ".new"
			if os.WriteFile(tmp, b, 0600) == nil {
				os.Rename(tmp, s.path)
			}
		}
	}
	return s.access, nil
}

type nowPlaying struct {
	Active     bool // a Spotify device has a session (playing or paused)
	Playing    bool
	TrackID    string
	Title      string
	Artist     string
	Album      string
	ImageURL   string // smallest cover: for colour picking
	ArtURL     string // ~300 px cover: for the web page
	Link       string // open.spotify.com link
	ProgressMs int
	DurationMs int
	Device     string
	DeviceType string // Computer, Smartphone, Speaker, TV, …
	Volume     int    // -1 if the device has no volume control
	Shuffle    bool
	Repeat     string // off | context | track
	Fetched    time.Time
}

func (s *spotifyClient) current() (nowPlaying, error) {
	np := nowPlaying{Volume: -1}
	tok, err := s.token()
	if err != nil {
		return np, err
	}
	req, _ := http.NewRequest("GET", "https://api.spotify.com/v1/me/player", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := s.http.Do(req)
	if err != nil {
		return np, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 204 {
		return np, nil // no active device
	}
	if resp.StatusCode == 401 {
		s.mu.Lock()
		s.access = ""
		s.mu.Unlock()
	}
	if resp.StatusCode != 200 {
		return np, fmt.Errorf("player: %d", resp.StatusCode)
	}
	var j struct {
		IsPlaying    bool   `json:"is_playing"`
		ProgressMs   int    `json:"progress_ms"`
		ShuffleState bool   `json:"shuffle_state"`
		RepeatState  string `json:"repeat_state"`
		Device       struct {
			Name           string `json:"name"`
			Type           string `json:"type"`
			VolumePercent  *int   `json:"volume_percent"`
			SupportsVolume bool   `json:"supports_volume"`
		} `json:"device"`
		Item *struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			DurationMs   int    `json:"duration_ms"`
			ExternalURLs struct {
				Spotify string `json:"spotify"`
			} `json:"external_urls"`
			Artists []struct {
				Name string `json:"name"`
			} `json:"artists"`
			Album struct {
				Name   string `json:"name"`
				Images []struct {
					URL   string `json:"url"`
					Width int    `json:"width"`
				} `json:"images"`
			} `json:"album"`
		} `json:"item"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&j); err != nil {
		return np, err
	}
	np.Active, np.Playing, np.ProgressMs = true, j.IsPlaying, j.ProgressMs
	np.Shuffle, np.Repeat, np.Device, np.DeviceType = j.ShuffleState, j.RepeatState, j.Device.Name, j.Device.Type
	if j.Device.SupportsVolume && j.Device.VolumePercent != nil {
		np.Volume = *j.Device.VolumePercent
	}
	if j.Item == nil {
		np.Playing = false // podcast/ad: no album art, nothing for the lights
		return np, nil
	}
	np.TrackID, np.Title, np.DurationMs, np.Link = j.Item.ID, j.Item.Name, j.Item.DurationMs, j.Item.ExternalURLs.Spotify
	np.Album = j.Item.Album.Name
	names := []string{}
	for _, a := range j.Item.Artists {
		names = append(names, a.Name)
	}
	np.Artist = strings.Join(names, ", ")
	imgs := j.Item.Album.Images
	small, mid := -1, -1
	for i, im := range imgs {
		if small < 0 || im.Width < imgs[small].Width { // smallest cover is plenty for colour picking
			small = i
		}
		if im.Width >= 250 && (mid < 0 || im.Width < imgs[mid].Width) {
			mid = i
		}
	}
	if small >= 0 {
		np.ImageURL = imgs[small].URL
		np.ArtURL = imgs[small].URL
	}
	if mid >= 0 {
		np.ArtURL = imgs[mid].URL
	}
	return np, nil
}

// isLiked: is this track in your liked songs? Needs the user-library-read permission (a
// Spotify re-login with tools/spotify-auth.py); without it, always false.
func (s *spotifyClient) isLiked(id string) bool {
	tok, err := s.token()
	if err != nil {
		return false
	}
	s.mu.Lock()
	scope := s.scope
	s.mu.Unlock()
	if !strings.Contains(scope, "user-library-read") {
		return false
	}
	req, _ := http.NewRequest("GET", "https://api.spotify.com/v1/me/tracks/contains?ids="+url.QueryEscape(id), nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := s.http.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var out []bool
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&out) != nil || len(out) == 0 {
		return false
	}
	return out[0]
}

func (s *spotifyClient) fetchImage(u string) (image.Image, error) {
	resp, err := s.http.Get(u)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	img, _, err := image.Decode(io.LimitReader(resp.Body, 2<<20))
	return img, err
}

type hs struct{ H, S int }

// albumPalette returns up to n prominent, clearly different vivid hues of the cover.
// Pixels are binned by hue (24 bins of 15°), weighted by saturation and brightness so
// greys, black and white backgrounds don't win.
func albumPalette(img image.Image, n int) []hs {
	const bins = 24
	var weight [bins]float64
	var satSum [bins]float64
	b := img.Bounds()
	step := max(1, b.Dx()/64)
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			r, g, bl, _ := img.At(x, y).RGBA()
			h, s, v := rgbToHSV(float64(r)/65535, float64(g)/65535, float64(bl)/65535)
			if s < 0.2 || v < 0.15 {
				continue
			}
			w := s * s * v
			i := int(h/360*bins) % bins
			weight[i] += w
			satSum[i] += s * w
		}
	}
	order := make([]int, bins)
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool { return weight[order[a]] > weight[order[b]] })
	mk := func(i int) hs {
		sat := satSum[i] / weight[i]
		return hs{i*360/bins + 360/bins/2, int(math.Max(60, math.Min(100, sat*110)))}
	}
	if weight[order[0]] == 0 {
		return []hs{{30, 60}} // monochrome cover: warm amber
	}
	picked := []int{order[0]}
	for _, i := range order[1:] {
		if len(picked) == n || weight[i] < 0.15*weight[order[0]] {
			break
		}
		distinct := true
		for _, p := range picked {
			d := abs(i - p)
			if d > bins/2 {
				d = bins - d
			}
			distinct = distinct && d >= 3 // at least 45° apart
		}
		if distinct {
			picked = append(picked, i)
		}
	}
	out := []hs{}
	for _, i := range picked {
		out = append(out, mk(i))
	}
	return out
}

// albumColours returns the two strongest colours (the second equals the first if there is only one).
func albumColours(img image.Image) (hs, hs) {
	p := albumPalette(img, 2)
	if len(p) == 1 {
		return p[0], p[0]
	}
	return p[0], p[1]
}

// ---------- slow "living" colours ----------

const (
	colourHold    = 30.0 // seconds per palette step (with a slow ease in and out)
	breathPeriod  = 20.0 // seconds per brightness breath
	breathDepth   = 0.15 // brightness dips to 85% of the base
	animateEvery  = 1200 * time.Millisecond
	recheckEveryN = 8 // re-read bulb power state every N frames
)

func smoothstep(x float64) float64 { return x * x * (3 - 2*x) }

// lerpHue moves along the shorter way round the colour wheel.
func lerpHue(a, b int, t float64) int {
	d := math.Mod(float64(b-a)+540, 360) - 180
	return int(math.Round(math.Mod(float64(a)+d*t+360, 360)))
}

// albumFrame returns the colour of bulb i at time t (seconds since the track started).
// Bulbs run half a palette loop apart, so the room always shows a mix.
func albumFrame(pal []hs, base int, i int, t float64) (hue, sat, bri int) {
	return albumFrameR(pal, base, i, t, t, rhythm{0, breathPeriod, breathDepth, colourHold})
}

// albumFrameR: t drives the colour drift (since the track's colours were set), song the
// breathing (position in the song, so the swell follows the beat grid).
func albumFrameR(pal []hs, base int, i int, t, song float64, r rhythm) (hue, sat, bri int) {
	n := len(pal)
	if n == 1 { // single colour: a gentle hue wobble instead
		hue = int(math.Round(math.Mod(float64(pal[0].H)+12*math.Sin(2*math.Pi*t/40+float64(i)*math.Pi)+360, 360)))
		sat = pal[0].S
	} else {
		pos := t/r.hold + float64(i)*float64(n)/2
		idx := int(math.Floor(pos)) % n
		f := smoothstep(pos - math.Floor(pos))
		a, b := pal[idx], pal[(idx+1)%n]
		hue = lerpHue(a.H, b.H, f)
		sat = int(math.Round(float64(a.S) + float64(b.S-a.S)*f))
	}
	var breath float64
	if r.beat > 0 { // peak on the phrase start; the two bulbs swell in turn
		breath = 1 - r.depth*(0.5-0.5*math.Cos(2*math.Pi*(song/r.breath+0.5*float64(i))))
	} else {
		breath = 1 - r.depth*(0.5+0.5*math.Sin(2*math.Pi*t/r.breath+float64(i)*2.1))
	}
	bri = max(1, int(math.Round(float64(base)*breath)))
	return
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func rgbToHSV(r, g, b float64) (h, s, v float64) {
	mx, mn := math.Max(r, math.Max(g, b)), math.Min(r, math.Min(g, b))
	v = mx
	d := mx - mn
	if mx > 0 {
		s = d / mx
	}
	if d == 0 {
		return 0, s, v
	}
	switch mx {
	case r:
		h = math.Mod((g-b)/d, 6)
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	h *= 60
	if h < 0 {
		h += 360
	}
	return
}

// ---------- the mode ----------

type albumMode struct {
	mu      sync.Mutex
	enabled bool
	active  bool
	track   string
	artist  string
	colours []hs
	status  string
	saved   map[string]bulbState
	// animation
	animated map[string]int // bulbs being animated -> base brightness
	since    time.Time      // when the current palette started
	feat     trackFeatures
	liked    bool // the current track is in your liked songs
	clock    songClock
	disco    bool // user switched disco mode on (runs on danceable tracks)
}

func (a *albumMode) setDisco(on bool) {
	a.mu.Lock()
	a.disco = on
	a.mu.Unlock()
}

// dropBulb stops animating a bulb (switched off or set by hand), so the animation
// never switches it back on.
func (a *albumMode) dropBulb(host string) {
	a.mu.Lock()
	delete(a.animated, host)
	a.mu.Unlock()
}

func (a *albumMode) dropAll() {
	a.mu.Lock()
	a.animated = nil
	a.mu.Unlock()
}

// animate runs forever, nudging the animated bulbs a little every frame. In disco mode it
// fires on the beat grid instead, sending a little early to make up for the network.
func (a *albumMode) animate(pool *bulbPool) {
	last := map[string][3]int{}
	rtt := 0.15 // seconds a bulb takes to apply a command (learned)
	lastCheck := time.Now()
	lastDisco := -1
	var dFrames, dMissed int
	var dSince time.Time
	for {
		if name, _, _ := effects.active(); name != "" {
			time.Sleep(time.Second)
			continue
		}
		a.mu.Lock()
		active, pal, since, feat, clock, disco := a.active, append([]hs(nil), a.colours...), a.since, a.feat, a.clock, a.disco
		targets := map[string]int{}
		for k, v := range a.animated {
			targets[k] = v
		}
		a.mu.Unlock()
		if !active || len(pal) == 0 || len(targets) == 0 {
			lastDisco = -1
			time.Sleep(time.Second)
			continue
		}
		if time.Since(lastCheck) > 10*time.Second { // switched off elsewhere (Tapo app, wall switch)?
			lastCheck = time.Now()
			for b := range targets {
				if st := pool.state(b, "bulb"); !st.Online || !st.On {
					a.dropBulb(b)
					delete(targets, b)
				}
			}
		}
		r := rhythmFor(feat)
		frames := map[string][3]int{}
		if disco && feat.danceable() && clock.playing {
			// smallest beat multiple the bulbs can keep up with
			k := 1
			for float64(k)*r.beat < math.Max(0.45, 2*rtt) && k < 8 {
				k *= 2
			}
			stepLen := float64(k) * r.beat
			pos := clock.now() + rtt*0.6 // aim for the light to land on the beat
			step := int(pos / stepLen)
			if step == lastDisco {
				wait := (float64(step+1)*stepLen - pos)
				time.Sleep(time.Duration(math.Max(0.01, wait) * float64(time.Second)))
				continue
			}
			if lastDisco >= 0 && step > lastDisco+1 && step < lastDisco+8 { // big jumps = seek/new track
				dMissed += step - lastDisco - 1
			}
			dFrames++
			if dSince.IsZero() {
				dSince = time.Now()
			}
			if time.Since(dSince) > time.Minute {
				log.Printf("disco: %.0f BPM, every %d beats (%.2fs), bulb delay %.0f ms, %d frames, %d skipped",
					normTempo(feat.Tempo), k, stepLen, rtt*1000, dFrames, dMissed)
				dFrames, dMissed, dSince = 0, 0, time.Now()
			}
			lastDisco = step
			for i, b := range pool.c.Bulbs {
				if _, ok := targets[b]; ok {
					h, s, v := discoFrame(pal, step, k, i)
					frames[b] = [3]int{h, s, v}
				}
			}
		} else {
			lastDisco = -1
			t, song := time.Since(since).Seconds(), clock.now()
			for i, b := range pool.c.Bulbs {
				if base, ok := targets[b]; ok {
					h, s, v := albumFrameR(pal, base, i, t, song, r)
					frames[b] = [3]int{h, s, v}
				}
			}
		}
		start := time.Now()
		var wg sync.WaitGroup
		var mu sync.Mutex
		for b, f := range frames {
			if last[b] == f {
				continue
			}
			wg.Add(1)
			go func(b string, f [3]int) { // both bulbs at once: they change together
				defer wg.Done()
				t0 := time.Now()
				_, err := pool.call(b, "set_device_info", map[string]any{"hue": f[0], "saturation": f[1], "brightness": f[2]})
				mu.Lock()
				if err == nil {
					last[b] = f
					rtt = 0.8*rtt + 0.2*time.Since(t0).Seconds()
				}
				mu.Unlock()
			}(b, f)
		}
		wg.Wait()
		if lastDisco < 0 { // smooth mode: ~2-3 frames a second, as fast as the bulbs allow
			time.Sleep(max(50*time.Millisecond, 400*time.Millisecond-time.Since(start)))
		}
	}
}

var album albumMode

func (a *albumMode) snapshot() map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	cols := [][2]int{}
	for _, c := range a.colours {
		cols = append(cols, [2]int{c.H, c.S})
	}
	return map[string]any{"enabled": a.enabled, "active": a.active, "track": a.track, "artist": a.artist, "colours": cols, "status": a.status,
		"bpm": a.feat.label(), "danceable": a.feat.danceable(), "disco": a.disco, "rhythm_source": a.feat.Source}
}

func (a *albumMode) setEnabled(on bool) {
	a.mu.Lock()
	a.enabled = on
	a.mu.Unlock()
	if on {
		os.WriteFile(albumFlagFile, []byte("1\n"), 0644)
	} else {
		os.Remove(albumFlagFile)
	}
}

func (a *albumMode) setStatus(s string) {
	a.mu.Lock()
	a.status = s
	a.mu.Unlock()
}

func runAlbumMode(c Config, pool *bulbPool) {
	if c.SpotifyFile == "" {
		return
	}
	sp, err := newSpotify(c.SpotifyFile)
	if err != nil {
		log.Printf("album colours disabled: %v", err)
		album.setStatus("Spotify not set up")
		return
	}
	_, err = os.Stat(albumFlagFile)
	album.enabled = err == nil
	player.setClient(sp)
	go album.animate(pool)

	lastTrack := ""
	tick := 0
	for {
		time.Sleep(5 * time.Second)
		tick++
		album.mu.Lock()
		enabled, active := album.enabled, album.active
		album.mu.Unlock()
		if pm, _ := powerMode(); pm == "medium" && !active && tick%3 != 0 {
			continue // medium power: check Spotify every 15 s until music plays
		}

		want := false
		var np nowPlaying
		if name, _, _ := effects.active(); name != "" {
			album.setStatus("Paused while another effect runs")
			lastTrack = "" // re-apply the cover colours once the effect ends
			continue       // the fireplace / wake-up light owns the bulbs; resume afterwards
		}
		if enabled {
			presence.mu.Lock()
			home := presence.present
			presence.mu.Unlock()
			if home && ecoAsleep() {
				album.setStatus("Paused while you sleep")
			} else if home { // Spotify on your phone while you're out must not light up the flat
				var err error
				np, err = player.get(4 * time.Second)
				switch {
				case err != nil:
					album.setStatus("Spotify error: " + err.Error())
					log.Printf("album colours: %v", err)
					continue // keep current state on transient errors
				case np.Playing && np.ImageURL != "":
					want = true
				default:
					album.setStatus("Waiting for Spotify to play")
				}
			} else {
				album.setStatus("You're away")
			}
		} else {
			album.setStatus("Off")
		}

		if want && !active {
			saved := map[string]bulbState{}
			for _, b := range c.Bulbs {
				saved[b] = pool.state(b, "bulb")
			}
			album.mu.Lock()
			album.saved, album.active = saved, true
			album.mu.Unlock()
			lastTrack = ""
			log.Printf("album colours: started")
		}
		if want {
			// Spotify's position wobbles by a few hundred ms per reading (network). Keep the
			// running clock steady; jump only on a real seek or a new track.
			album.mu.Lock()
			fresh := songClock{np.ProgressMs, np.Fetched, np.Playing}
			if old := album.clock; np.TrackID == lastTrack && old.playing && np.Playing {
				if d := fresh.now() - old.now(); math.Abs(d) < 1.5 {
					fresh = songClock{int(old.now()*1000 + d*100), time.Now(), true} // drift 10% toward it
				}
			}
			album.clock = fresh
			album.mu.Unlock()
		}
		if want && np.TrackID != lastTrack {
			feat := getFeatures(sp, np.TrackID)
			liked := sp.isLiked(np.TrackID)
			touchInteraction() // music changing counts as something happening
			album.mu.Lock()
			album.feat, album.liked = feat, liked
			album.mu.Unlock()
			img, err := sp.fetchImage(np.ImageURL)
			if err != nil {
				log.Printf("album colours: cover: %v", err)
				continue
			}
			pal := albumPalette(img, 3)
			// After dark the mode switches the bulbs on; in daylight it only recolours bulbs already on.
			// …and not right after a sleep timer switched them off for the night.
			dark, _ := darkNow(c)
			dark = dark && !isQuiet()
			album.mu.Lock()
			saved := album.saved
			album.mu.Unlock()
			animated := map[string]int{}
			for i, b := range c.Bulbs {
				if !dark {
					if st := pool.state(b, "bulb"); !st.Online || !st.On {
						continue
					}
				}
				base := 70 // brightness the colours breathe around
				if s, ok := saved[b]; ok && s.On && s.Brightness >= 20 {
					base = s.Brightness
				}
				base = capBri(base)
				hue, sat, bri := albumFrame(pal, base, i, 0)
				p := map[string]any{"color_temp": 0, "hue": hue, "saturation": sat, "brightness": bri}
				if dark {
					p["device_on"] = true
				}
				if _, err := pool.call(b, "set_device_info", p); err != nil {
					log.Printf("album colours: bulb %s: %v", b, err)
					continue
				}
				animated[b] = base
			}
			cols := pal
			lastTrack = np.TrackID
			album.mu.Lock()
			album.track, album.artist, album.colours = np.Title, np.Artist, cols
			album.animated, album.since = animated, time.Now()
			album.status = "Playing"
			if !dark {
				album.status = "Daylight: only recolouring lights that are on"
			}
			album.mu.Unlock()
			activity.logf("Album colours: %s – %s", np.Artist, np.Title)
		}
		if !want && active {
			album.mu.Lock()
			saved := album.saved
			album.active, album.saved, album.track, album.artist, album.colours = false, nil, "", "", nil
			album.animated, album.feat = nil, trackFeatures{}
			album.mu.Unlock()
			restoreBulbs(pool, saved)
			lastTrack = ""
			log.Printf("album colours: stopped, bulbs restored")
		}
	}
}
