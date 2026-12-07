package main

// Rhythm: tempo, danceability and energy per track, so the breathing follows the song's
// beat and fast dance tracks can switch on disco mode.
//
// Spotify's own audio-features endpoint is closed to apps created after Nov 2024; it is
// tried first anyway, then ReccoBeats (free, keyless, takes Spotify track IDs).

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"sync"
	"time"
)

type trackFeatures struct {
	OK     bool
	Tempo  float64 // BPM as reported
	Dance  float64 // 0..1
	Energy float64 // 0..1
	Source string
}

var featCache = struct {
	sync.Mutex
	m              map[string]trackFeatures
	spotifyBlocked bool
}{m: map[string]trackFeatures{}}

func getFeatures(sp *spotifyClient, id string) trackFeatures {
	featCache.Lock()
	f, ok := featCache.m[id]
	blocked := featCache.spotifyBlocked
	featCache.Unlock()
	if ok {
		return f
	}
	var j struct {
		Tempo        float64 `json:"tempo"`
		Danceability float64 `json:"danceability"`
		Energy       float64 `json:"energy"`
	}
	if !blocked {
		if tok, err := sp.token(); err == nil {
			req, _ := http.NewRequest("GET", "https://api.spotify.com/v1/audio-features/"+id, nil)
			req.Header.Set("Authorization", "Bearer "+tok)
			if resp, err := sp.http.Do(req); err == nil {
				if resp.StatusCode == 200 && json.NewDecoder(resp.Body).Decode(&j) == nil && j.Tempo > 0 {
					f = trackFeatures{true, j.Tempo, j.Danceability, j.Energy, "Spotify"}
				} else if resp.StatusCode == 403 || resp.StatusCode == 404 {
					log.Printf("rhythm: Spotify audio-features refused (%d), using ReccoBeats", resp.StatusCode)
					featCache.Lock()
					featCache.spotifyBlocked = true
					featCache.Unlock()
				}
				resp.Body.Close()
			}
		}
	}
	if !f.OK {
		if resp, err := sp.http.Get("https://api.reccobeats.com/v1/audio-features?ids=" + id); err == nil {
			var r struct {
				Content []struct {
					Tempo        float64 `json:"tempo"`
					Danceability float64 `json:"danceability"`
					Energy       float64 `json:"energy"`
				} `json:"content"`
			}
			if resp.StatusCode == 200 && json.NewDecoder(resp.Body).Decode(&r) == nil && len(r.Content) > 0 && r.Content[0].Tempo > 0 {
				c := r.Content[0]
				f = trackFeatures{true, c.Tempo, c.Danceability, c.Energy, "ReccoBeats"}
			}
			resp.Body.Close()
		} else {
			log.Printf("rhythm: %v", err)
			return f // network trouble: don't cache, try again next track
		}
	}
	featCache.Lock()
	if len(featCache.m) > 200 {
		featCache.m = map[string]trackFeatures{}
	}
	featCache.m[id] = f
	featCache.Unlock()
	return f
}

// normTempo folds half/double-time detections into 70..140 BPM.
func normTempo(t float64) float64 {
	for t > 0 && t < 70 {
		t *= 2
	}
	for t > 140 {
		t /= 2
	}
	return t
}

// danceable: fast, energetic and made to dance to.
func (f trackFeatures) danceable() bool {
	if !f.OK {
		return false
	}
	t := f.Tempo
	for t > 0 && t < 90 {
		t *= 2
	}
	for t > 200 {
		t /= 2
	}
	return f.Dance >= 0.6 && f.Energy >= 0.5 && t >= 100
}

type rhythm struct {
	beat   float64 // seconds per beat, 0 = unknown
	breath float64 // seconds per breath (a whole number of beats)
	depth  float64 // how far the brightness dips (0..1)
	hold   float64 // seconds per palette step
}

// rhythmFor: calm songs breathe slowly and gently, energetic ones faster and deeper,
// always over a power-of-two number of beats so the swell lands on the music's phrases.
func rhythmFor(f trackFeatures) rhythm {
	if !f.OK {
		return rhythm{0, breathPeriod, breathDepth, colourHold}
	}
	beat := 60 / normTempo(f.Tempo)
	pick := func(target float64) float64 {
		best := 4.0
		for n := 4.0; n <= 64; n *= 2 {
			if math.Abs(math.Log(n*beat/target)) < math.Abs(math.Log(best*beat/target)) {
				best = n
			}
		}
		return best * beat
	}
	e := math.Max(0, math.Min(1, f.Energy))
	return rhythm{beat, pick(16 - 10*e), 0.12 + 0.28*e, pick(32 - 16*e)}
}

func (f trackFeatures) label() string {
	if !f.OK {
		return ""
	}
	return fmt.Sprintf("%.0f BPM", normTempo(f.Tempo))
}

// songClock: position in the song, extrapolated from the last player reading.
type songClock struct {
	posMs   int
	at      time.Time
	playing bool
}

func (s songClock) now() float64 {
	t := float64(s.posMs) / 1000
	if s.playing && !s.at.IsZero() {
		t += time.Since(s.at).Seconds()
	}
	return t
}

// discoFrame: vivid jumps on the beat grid; the first beat of each bar hits harder.
// Bulbs take different colours from the cover palette plus its complements.
func discoFrame(pal []hs, step int, beatsPerStep int, i int) (hue, sat, bri int) {
	hues := []int{}
	for _, p := range pal {
		hues = append(hues, p.H, (p.H+180)%360)
	}
	if len(pal) == 1 {
		h := pal[0].H
		hues = []int{h, (h + 180) % 360, (h + 120) % 360, (h + 240) % 360}
	}
	hue = hues[(step+i*(len(hues)/2+1))%len(hues)]
	bri = 55
	if (step*beatsPerStep)%4 == 0 {
		bri = 100
	}
	return hue, 100, scaleBri(bri)
}
