package main

// Screen sync: the browser captures the screen (getDisplayMedia), works out a colour per
// bulb from a tiny downscaled frame, and posts it here; the board only applies the colours.
// Browsers allow screen capture only on secure pages, so the board also serves HTTPS with a
// self-signed certificate it makes on first start (one "not secure" warning to accept).

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	_ "embed"
	"encoding/json"
	"encoding/pem"
	"log"
	"math"
	"math/big"
	"net"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"
)

//go:embed screen.html
var screenHTML []byte

const tlsFile = "/etc/presence-lights-tls.pem"

type screenColour struct {
	H int `json:"h"`
	S int `json:"s"`
	B int `json:"b"`
}

var screen struct {
	mu      sync.Mutex
	colours []screenColour // per bulb, in config order
	at      time.Time
	speed   float64 // the page's Calm / Normal / Fast setting (its smoothing factor)
	// debug counters since the last report
	posts, applied, errors int
	callTime, maxCall      time.Duration
	statsSince             time.Time
	last                   map[string]any
}

// screenStats closes the current measuring window (and logs it).
func screenStats() map[string]any {
	screen.mu.Lock()
	defer screen.mu.Unlock()
	secs := time.Since(screen.statsSince).Seconds()
	if secs < 5 || screen.statsSince.IsZero() {
		return screen.last
	}
	avg := 0.0
	if screen.applied > 0 {
		avg = screen.callTime.Seconds() * 1000 / float64(screen.applied)
	}
	st := map[string]any{"seconds": math.Round(secs), "posts_per_s": round1(float64(screen.posts) / secs),
		"bulb_updates_per_s": round1(float64(screen.applied) / secs), "bulb_ms_avg": math.Round(avg),
		"bulb_ms_max": screen.maxCall.Milliseconds(), "errors": screen.errors}
	log.Printf("screen sync: %v", st)
	screen.posts, screen.applied, screen.errors, screen.callTime, screen.maxCall = 0, 0, 0, 0, 0
	screen.statsSince, screen.last = time.Now(), st
	return st
}

func round1(x float64) float64 { return math.Round(x*10) / 10 }

func registerScreen(mux *http.ServeMux, c Config, pool *bulbPool, auth func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("/screen", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil { // screen capture needs a secure page
			host, _, err := net.SplitHostPort(r.Host)
			if err != nil {
				host = r.Host
			}
			http.Redirect(w, r, "https://"+host+"/screen", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(screenHTML)
	}))

	// POST /api/screen {"bulbs":[{"h":0-360,"s":0-100,"b":1-100}, ...]} or {"stop":true}
	mux.HandleFunc("/api/screen", auth(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Bulbs []screenColour `json:"bulbs"`
			Stop  bool           `json:"stop"`
			Speed float64        `json:"speed"`
		}
		if r.Method == http.MethodGet { // debug numbers for the page
			writeJSON(w, map[string]any{"stats": screenStats()})
			return
		}
		if r.Method != http.MethodPost || json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		name, _, _ := effects.active()
		if req.Stop {
			if name == "screen" {
				effects.stop(pool, true)
				habitLog("screen sync stop", "")
				activity.logf("Screen sync stopped")
			}
			writeJSON(w, map[string]any{"running": false})
			return
		}
		for i := range req.Bulbs {
			b := &req.Bulbs[i]
			b.H, b.S, b.B = ((b.H%360)+360)%360, clampInt(b.S, 0, 100), clampInt(b.B, 1, 100)
		}
		screen.mu.Lock()
		screen.colours, screen.at, screen.speed = req.Bulbs, time.Now(), req.Speed
		screen.posts++
		if screen.statsSince.IsZero() {
			screen.statsSince = time.Now()
		}
		screen.mu.Unlock()
		if name != "screen" {
			startScreenSync(pool, c)
			habitLog("screen sync start", "")
		}
		writeJSON(w, map[string]any{"running": true})
	}))
}

func startScreenSync(pool *bulbPool, c Config) {
	activity.logf("Screen sync started")
	effects.start(pool, c, "screen", "Screen sync", 0, func(ctx context.Context) bool {
		last := map[string]screenColour{}
		glide := map[string]*glider{}
		first := true
		lastLog := time.Now()
		for ctx.Err() == nil {
			if time.Since(lastLog) > 30*time.Second {
				lastLog = time.Now()
				screenStats()
			}
			screen.mu.Lock()
			cols, at, speed := slices.Clone(screen.colours), screen.at, screen.speed
			screen.mu.Unlock()
			if time.Since(at) > 10*time.Second { // tab closed or laptop asleep
				activity.logf("Screen sync ended (no updates from the browser)")
				return true
			}
			start := time.Now()
			var wg sync.WaitGroup
			var mu sync.Mutex
			for i, b := range c.Bulbs {
				if i >= len(cols) {
					continue
				}
				g := glide[b]
				if g == nil {
					g = &glider{}
					glide[b] = g
				}
				// glide toward the screen's colour: a scene cut sweeps over ~0.5 s instead of snapping
				// glide speed follows the page: Calm (films) sweeps slowly, Fast (games, music videos) ~1 s
				share, mh, ms, mb := 0.4, 10.0, 10.0, 0.16
				switch {
				case speed > 0 && speed < 0.2:
					share, mh, ms, mb = 0.3, 7, 7, 0.11
				case speed >= 0.5:
					share, mh, ms, mb = 0.8, 40, 28, 0.6
				}
				h, s, v := g.toward(float64(cols[i].H), float64(cols[i].S), float64(scaleBri(cols[i].B)), share, mh, ms, mb)
				col := screenColour{h, s, v}
				if last[b] == col {
					continue
				}
				p := map[string]any{"color_temp": 0, "hue": col.H, "saturation": col.S, "brightness": col.B}
				if first {
					p["device_on"] = true
				}
				wg.Add(1)
				go func(b string) {
					defer wg.Done()
					t0 := time.Now()
					_, err := pool.call(b, "set_device_info", p)
					d := time.Since(t0)
					screen.mu.Lock()
					if err == nil {
						screen.applied++
						screen.callTime += d
						screen.maxCall = max(screen.maxCall, d)
					} else {
						screen.errors++
					}
					screen.mu.Unlock()
					if err == nil {
						mu.Lock()
						last[b] = col
						mu.Unlock()
					}
				}(b)
			}
			wg.Wait()
			first = false
			if !sleepCtx(ctx, max(30*time.Millisecond, 150*time.Millisecond-time.Since(start))) {
				break
			}
		}
		return false // stopped by hand: stop() decides about restoring
	})
}

// ---------- HTTPS with a self-made certificate ----------

func localIPs() []net.IP {
	ips := []net.IP{}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && n.IP.To4() != nil {
			ips = append(ips, n.IP.To4())
		}
	}
	return ips
}

// loadOrMakeCert reuses the stored certificate while it still covers the board's address
// (a new one would mean accepting the browser warning again).
func loadOrMakeCert() (tls.Certificate, error) {
	ips := localIPs()
	if b, err := os.ReadFile(tlsFile); err == nil {
		if cert, err := tls.X509KeyPair(b, b); err == nil {
			if leaf, err := x509.ParseCertificate(cert.Certificate[0]); err == nil {
				covers := len(ips) > 0
				for _, ip := range ips {
					covers = covers && slices.ContainsFunc(leaf.IPAddresses, ip.Equal)
				}
				if covers && time.Now().Before(leaf.NotAfter) {
					return cert, nil
				}
			}
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, _ := rand.Int(rand.Reader, big.NewInt(1<<62))
	tpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Lichee lights"},
		NotBefore:    time.Now().Add(-24 * time.Hour),
		NotAfter:     time.Now().AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  ips,
		DNSNames:     []string{"lichee", "lichee.local"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	kb, _ := x509.MarshalECPrivateKey(key)
	out := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	out = append(out, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})...)
	if err := os.WriteFile(tlsFile, out, 0600); err != nil {
		log.Printf("tls: saving certificate: %v", err)
	}
	log.Printf("tls: made a new certificate for %v", ips)
	return tls.X509KeyPair(out, out)
}

func serveTLS(h http.Handler) {
	for len(localIPs()) == 0 { // wait for WiFi so the certificate names the right address
		time.Sleep(5 * time.Second)
	}
	cert, err := loadOrMakeCert()
	if err != nil {
		log.Printf("https disabled: %v", err)
		return
	}
	srv := &http.Server{Addr: ":443", Handler: h, ReadHeaderTimeout: 10 * time.Second,
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}}
	log.Printf("web UI also on https :443")
	if err := srv.ListenAndServeTLS("", ""); err != nil {
		log.Printf("https stopped: %v", err)
	}
}
