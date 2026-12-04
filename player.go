package main

// Spotify "now playing" for the web page: cover, track, progress and playback controls.
// One cached player state serves both the page and album colours, so the board never asks
// Spotify more than about once every 4 seconds.

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type playerCache struct {
	mu  sync.Mutex
	sp  *spotifyClient
	st  nowPlaying
	at  time.Time
	err error
}

var player = &playerCache{}

func (p *playerCache) setClient(sp *spotifyClient) {
	p.mu.Lock()
	p.sp = sp
	p.mu.Unlock()
}

// get returns the player state, asking Spotify if the cached one is older than maxAge.
func (p *playerCache) get(maxAge time.Duration) (nowPlaying, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sp == nil {
		return nowPlaying{}, errors.New("Spotify not set up")
	}
	if time.Since(p.at) > maxAge {
		t0 := time.Now()
		p.st, p.err = p.sp.current()
		p.at = time.Now()
		p.st.Fetched = t0.Add(p.at.Sub(t0) / 2) // progress was read about halfway through
	}
	return p.st, p.err
}

// peek returns the cached state without asking Spotify (for the display).
func (p *playerCache) peek(maxAge time.Duration) (nowPlaying, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sp == nil || p.err != nil || time.Since(p.at) > maxAge {
		return nowPlaying{}, false
	}
	return p.st, true
}

func (p *playerCache) canControl() bool {
	p.mu.Lock()
	sp := p.sp
	p.mu.Unlock()
	if sp == nil {
		return false
	}
	sp.token() // make sure the scope is known
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return strings.Contains(sp.scope, "user-modify-playback-state")
}

// control sends one playback command. Spotify needs Premium and the modify scope.
func (p *playerCache) control(action string, value int) error {
	p.mu.Lock()
	sp := p.sp
	p.at = time.Time{} // next get() asks Spotify again
	p.mu.Unlock()
	if sp == nil {
		return errors.New("Spotify not set up")
	}
	method, path, q := "PUT", "", url.Values{}
	switch action {
	case "play":
		path = "play"
	case "pause":
		path = "pause"
	case "next":
		method, path = "POST", "next"
	case "previous":
		method, path = "POST", "previous"
	case "seek":
		path = "seek"
		q.Set("position_ms", fmt.Sprint(max(0, value)))
	case "volume":
		path = "volume"
		q.Set("volume_percent", fmt.Sprint(max(0, min(100, value))))
	case "shuffle":
		path = "shuffle"
		q.Set("state", fmt.Sprint(value != 0))
	case "repeat":
		path = "repeat"
		q.Set("state", map[int]string{0: "off", 1: "context", 2: "track"}[max(0, min(2, value))])
	default:
		return errors.New("unknown action")
	}
	tok, err := sp.token()
	if err != nil {
		return err
	}
	u := "https://api.spotify.com/v1/me/player/" + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, _ := http.NewRequest(method, u, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := sp.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode < 300:
		return nil
	case resp.StatusCode == 401 || resp.StatusCode == 403:
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		if strings.Contains(string(b), "scope") || resp.StatusCode == 401 {
			return errors.New("Spotify needs a new login to allow controls")
		}
		return errors.New("Spotify refused (Premium needed, or this device can't do that)")
	case resp.StatusCode == 404:
		return errors.New("no active Spotify device")
	}
	return fmt.Errorf("Spotify: %s", resp.Status)
}

func playerInfo() map[string]any {
	np, err := player.get(4 * time.Second)
	out := map[string]any{"active": np.Active, "playing": np.Playing, "title": np.Title, "artist": np.Artist,
		"album": np.Album, "art": np.ArtURL, "link": np.Link, "progress_ms": np.ProgressMs, "duration_ms": np.DurationMs,
		"device": np.Device, "volume": np.Volume, "shuffle": np.Shuffle, "repeat": np.Repeat,
		"can_control": player.canControl(), "at": time.Now().UnixMilli()}
	if err != nil {
		out["error"] = err.Error()
	}
	return out
}

// pauseHomeMusic runs when you leave: music still playing on a home device (speaker,
// computer, TV…) is paused. Your phone is left alone: that's you listening on the way.
func pauseHomeMusic() {
	np, err := player.get(0)
	if err != nil || !np.Playing {
		return
	}
	if strings.EqualFold(np.DeviceType, "Smartphone") || strings.EqualFold(np.DeviceType, "Tablet") {
		return
	}
	if err := player.control("pause", 0); err != nil {
		log.Printf("pause on leaving: %v", err)
		return
	}
	activity.logf("You left: paused Spotify on %s", np.Device)
}
