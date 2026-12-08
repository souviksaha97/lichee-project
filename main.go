// presence-lights: turn Tapo bulbs on when the phone joins WiFi after dark,
// and off once the phone has been gone for a while. Built for the Lichee Pi Nano
// (ARMv5, ~20 MB RAM): stdlib only, no external dependencies.
package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

type Config struct {
	PhoneIP       string   `json:"phone_ip"`
	Bulbs         []string `json:"bulbs"`
	Plugs         []string `json:"plugs"` // shown on the web UI only; never switched by presence
	Username      string   `json:"username"`
	Password      string   `json:"password"`
	Lat           float64  `json:"lat"`
	Lon           float64  `json:"lon"`
	AwayMinutes   int      `json:"away_minutes"`   // phone unseen this long => away
	CheckSeconds  int      `json:"check_seconds"`  // presence poll interval
	DarkElevation float64  `json:"dark_elevation"` // sun elevation (deg) below which it counts as dark
	NTPServer     string   `json:"ntp_server"`
	Iface         string   `json:"iface"`
	Gateway       string   `json:"gateway"`        // router IP; if unreachable, WiFi is down, not the phone
	WebAddr       string   `json:"web_addr"`       // e.g. ":80"; empty disables the web UI
	WebPassword   string   `json:"web_password"`   // optional HTTP basic-auth password
	SpotifyFile   string   `json:"spotify_file"`   // Spotify client id + refresh token (album colours)
	MusicPlug     string   `json:"music_plug"`     // unused since album colours follow Spotify directly (kept for old configs)
	Timezone      string   `json:"timezone"`       // for alarms and timers; default Europe/Berlin
	SettingsFile  string   `json:"settings_file"`  // alarm, plug rules… (written at runtime)
	ActivityFile  string   `json:"activity_file"`  // activity list shown on the website
	NtfyServer    string   `json:"ntfy_server"`    // default https://ntfy.sh
	NtfyTopic     string   `json:"ntfy_topic"`     // alerts to the phone
	NtfyCmdTopic  string   `json:"ntfy_cmd_topic"` // buttons in alerts publish commands here
	OLEDBus       string   `json:"oled_bus"`       // SSD1306 display, default /dev/i2c-0
	OLEDAddr      int      `json:"oled_addr"`      // default 0x3C (60)
}

func loadConfig(path string) Config {
	c := Config{AwayMinutes: 15, CheckSeconds: 30, DarkElevation: 3, NTPServer: "pool.ntp.org:123", Iface: "wlan0",
		SettingsFile: "/etc/presence-lights-settings.json", ActivityFile: "/var/lib/presence-lights/activity.jsonl",
		NtfyServer: "https://ntfy.sh"}
	b, err := os.ReadFile(path)
	if err != nil {
		log.Fatalf("read config: %v", err)
	}
	if err := json.Unmarshal(b, &c); err != nil {
		log.Fatalf("parse config: %v", err)
	}
	return c
}

// ---------- time sync (the board has no RTC) ----------

func sntpTime(server string) (time.Time, error) {
	conn, err := net.DialTimeout("udp", server, 5*time.Second)
	if err != nil {
		return time.Time{}, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	req := make([]byte, 48)
	req[0] = 0x1b // LI=0, VN=3, Mode=3 (client)
	if _, err := conn.Write(req); err != nil {
		return time.Time{}, err
	}
	resp := make([]byte, 48)
	if _, err := io.ReadFull(conn, resp); err != nil {
		return time.Time{}, err
	}
	secs := binary.BigEndian.Uint32(resp[40:44])
	frac := binary.BigEndian.Uint32(resp[44:48])
	const ntpEpochOffset = 2208988800
	ns := (int64(frac) * 1e9) >> 32
	return time.Unix(int64(secs)-ntpEpochOffset, ns), nil
}

func syncClock(server string) error {
	t, err := sntpTime(server)
	if err != nil {
		return err
	}
	tv := syscall.NsecToTimeval(t.UnixNano())
	if err := syscall.Settimeofday(&tv); err != nil {
		return err
	}
	log.Printf("clock set to %s", t.UTC().Format(time.RFC3339))
	return nil
}

// ---------- sun position (NOAA approximation, UTC only, no tzdata needed) ----------

func sunElevation(t time.Time, lat, lon float64) float64 {
	t = t.UTC()
	rad := math.Pi / 180
	doy := float64(t.YearDay())
	hour := float64(t.Hour()) + float64(t.Minute())/60 + float64(t.Second())/3600
	g := 2 * math.Pi / 365 * (doy - 1 + (hour-12)/24)
	eqtime := 229.18 * (0.000075 + 0.001868*math.Cos(g) - 0.032077*math.Sin(g) - 0.014615*math.Cos(2*g) - 0.040849*math.Sin(2*g))
	decl := 0.006918 - 0.399912*math.Cos(g) + 0.070257*math.Sin(g) - 0.006758*math.Cos(2*g) + 0.000907*math.Sin(2*g) - 0.002697*math.Cos(3*g) + 0.00148*math.Sin(3*g)
	tst := hour*60 + eqtime + 4*lon // true solar time, minutes
	ha := (tst/4 - 180) * rad
	cosZen := math.Sin(lat*rad)*math.Sin(decl) + math.Cos(lat*rad)*math.Cos(decl)*math.Cos(ha)
	return 90 - math.Acos(math.Max(-1, math.Min(1, cosZen)))/rad
}

// ---------- presence ----------

func phonePresent(c Config) bool {
	// Android answers ARP far more reliably than ICMP while dozing; try both.
	if exec.Command("arping", "-c", "2", "-w", "3", "-I", c.Iface, c.PhoneIP).Run() == nil {
		return true
	}
	return exec.Command("ping", "-c", "1", "-W", "2", c.PhoneIP).Run() == nil
}

func reachable(c Config) bool {
	return exec.Command("arping", "-c", "2", "-w", "3", "-I", c.Iface, c.Gateway).Run() == nil
}

// ---------- Tapo KLAP v2 ----------

type klap struct {
	host       string
	cookie     string
	key, iv12  []byte
	sig        []byte
	seq        int32
	httpClient *http.Client
}

func sha256b(parts ...[]byte) []byte {
	h := sha256.New()
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

func sha1b(b []byte) []byte { s := sha1.Sum(b); return s[:] }

func klapConnect(host, user, pass string) (*klap, error) {
	k := &klap{host: host, httpClient: &http.Client{Timeout: 8 * time.Second}}
	authHash := sha256b(sha1b([]byte(user)), sha1b([]byte(pass)))
	local := make([]byte, 16)
	rand.Read(local)

	resp, err := k.httpClient.Post("http://"+host+"/app/handshake1", "application/octet-stream", bytes.NewReader(local))
	if err != nil {
		return nil, err
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || len(body) < 48 {
		return nil, fmt.Errorf("handshake1: status %d, %d bytes", resp.StatusCode, len(body))
	}
	remote, serverHash := body[:16], body[16:48]
	if !bytes.Equal(serverHash, sha256b(local, remote, authHash)) {
		return nil, errors.New("handshake1: credentials rejected (hash mismatch)")
	}
	for _, c := range resp.Cookies() {
		if c.Name == "TP_SESSIONID" {
			k.cookie = c.Value
		}
	}

	req, _ := http.NewRequest("POST", "http://"+host+"/app/handshake2", bytes.NewReader(sha256b(remote, local, authHash)))
	req.Header.Set("Cookie", "TP_SESSIONID="+k.cookie)
	resp, err = k.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("handshake2: status %d", resp.StatusCode)
	}

	k.key = sha256b([]byte("lsk"), local, remote, authHash)[:16]
	fulliv := sha256b([]byte("iv"), local, remote, authHash)
	k.iv12 = fulliv[:12]
	k.seq = int32(binary.BigEndian.Uint32(fulliv[28:32]))
	k.sig = sha256b([]byte("ldk"), local, remote, authHash)[:28]
	return k, nil
}

func (k *klap) ivFor(seq int32) []byte {
	iv := make([]byte, 16)
	copy(iv, k.iv12)
	binary.BigEndian.PutUint32(iv[12:], uint32(seq))
	return iv
}

func (k *klap) request(method string, params any) (map[string]any, error) {
	msg := map[string]any{"method": method, "request_time_milis": time.Now().UnixMilli()}
	if params != nil {
		msg["params"] = params
	}
	plain, _ := json.Marshal(msg)
	k.seq++
	seqb := make([]byte, 4)
	binary.BigEndian.PutUint32(seqb, uint32(k.seq))

	pad := aes.BlockSize - len(plain)%aes.BlockSize
	plain = append(plain, bytes.Repeat([]byte{byte(pad)}, pad)...)
	block, _ := aes.NewCipher(k.key)
	ct := make([]byte, len(plain))
	cipher.NewCBCEncrypter(block, k.ivFor(k.seq)).CryptBlocks(ct, plain)
	payload := append(sha256b(k.sig, seqb, ct), ct...)

	url := fmt.Sprintf("http://%s/app/request?seq=%d", k.host, k.seq)
	req, _ := http.NewRequest("POST", url, bytes.NewReader(payload))
	req.Header.Set("Cookie", "TP_SESSIONID="+k.cookie)
	resp, err := k.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || len(body) < 48 || (len(body)-32)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("request %s: status %d, %d bytes", method, resp.StatusCode, len(body))
	}
	dec := make([]byte, len(body)-32)
	cipher.NewCBCDecrypter(block, k.ivFor(k.seq)).CryptBlocks(dec, body[32:])
	if p := int(dec[len(dec)-1]); p > 0 && p <= aes.BlockSize {
		dec = dec[:len(dec)-p]
	}
	var out map[string]any
	if err := json.Unmarshal(dec, &out); err != nil {
		return nil, fmt.Errorf("request %s: bad response: %v", method, err)
	}
	if code, _ := out["error_code"].(float64); code != 0 {
		return out, fmt.Errorf("request %s: error_code %v", method, code)
	}
	return out, nil
}

// setPower switches a bulb; turning on restores its last colour/brightness.
func setPower(c Config, host string, on bool) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		var k *klap
		if k, err = klapConnect(host, c.Username, c.Password); err == nil {
			p := withLook(host, map[string]any{"device_on": on})
			if on {
				bioOnLook(c, host, p)
			}
			if _, err = k.request("set_device_info", p); err == nil {
				return nil
			}
		}
		time.Sleep(2 * time.Second)
	}
	return err
}

func setAll(c Config, on bool) {
	for _, b := range c.Bulbs {
		if err := setPower(c, b, on); err != nil {
			log.Printf("bulb %s: %v", b, err)
		} else {
			log.Printf("bulb %s: turned %s", b, map[bool]string{true: "on", false: "off"}[on])
		}
	}
}

// ---------- main loop ----------

func main() {
	cfgPath := flag.String("config", "/etc/presence-lights.json", "config file")
	test := flag.String("test", "", "one-shot test: on | off | status")
	flag.Parse()
	log.SetFlags(log.Ldate | log.Ltime)
	c := loadConfig(*cfgPath)

	// The display starts first so it can show the boot checklist (only for the real service).
	var pool *bulbPool
	if *test == "" {
		initTimezone(c.Timezone)
		settings.load(c.SettingsFile)
		presence.set(true, time.Now())
		pool = newPool(c)
		go runDisplay(c, pool)
		go runBootChecks(c, pool)
	}

	// The board boots at 1970: get real time before trusting sun calculations.
	for time.Now().Year() < 2024 {
		if err := syncClock(c.NTPServer); err != nil {
			log.Printf("time sync failed (%v), retrying", err)
			time.Sleep(10 * time.Second)
		}
	}

	switch *test {
	case "on", "off":
		setAll(c, *test == "on")
		return
	case "status":
		el := sunElevation(time.Now(), c.Lat, c.Lon)
		fmt.Printf("time %s UTC, sun elevation %.1f°, dark=%v, phone present=%v\n",
			time.Now().UTC().Format("2006-01-02 15:04"), el, el < c.DarkElevation, phonePresent(c))
		return
	}

	away := time.Duration(c.AwayMinutes) * time.Minute
	// Assume home at startup: a dozing phone that answers late must not look like an arrival.
	// If actually away, the lights get a harmless "off" after the away timeout.
	present := true
	lastSeen := time.Now()
	log.Printf("started; phone %s, assuming present", c.PhoneIP)
	presence.set(present, lastSeen)
	if c.ActivityFile != "" {
		os.MkdirAll(filepath.Dir(c.ActivityFile), 0755)
		activity.load(c.ActivityFile)
	}
	notif = newNotifier(c)
	importPendingNotes("/var/lib/presence-lights/notes.pending")
	initHabits("/var/lib/presence-lights/habits.jsonl", pool, c)
	loadGame()
	go notif.listen(pool)
	startWeb(c, pool)
	go runAlbumMode(c, pool)
	go runAlarmScheduler(pool, c)
	go runPlugRules(pool, c)
	go runDaylight(c, pool)
	go runBiorhythm(c, pool)
	go runWater(c)
	go runEco(c, pool)
	go runVinyl(c, pool)
	activity.logf("Board started")
	lastSync := time.Now()
	linkDown := 0

	for {
		time.Sleep(time.Duration(c.CheckSeconds) * time.Second)
		if time.Since(lastSync) > 6*time.Hour {
			if syncClock(c.NTPServer) == nil {
				lastSync = time.Now()
			}
		}
		if c.Gateway != "" && !reachable(c) {
			setNetUp(false)
			linkDown++
			log.Printf("router %s unreachable (%d), skipping check", c.Gateway, linkDown)
			// restarting WiFi / the board is the wifi-watchdog script's job (S45wifi-watchdog):
			// it also works when this program isn't running or WiFi never came up at boot
			continue
		}
		linkDown = 0
		setNetUp(true)
		seen := phonePresent(c)
		if seen {
			lastSeen = time.Now()
		}
		switch {
		case seen && !present:
			present = true
			if dark, why := darkNow(c); dark {
				touchInteraction()
				go greetOnArrival(pool, c) // you're still on the street: it's still dancing when you're in
				arrivedAt.Lock()
				arrivedAt.t = time.Now()
				arrivedAt.Unlock()
				habitLog("arrive", "dark")
				activity.logf("You arrived, it's dark (%s): lights on", why)
				if fadeDuration() > 0 {
					fadePower(pool, c, c.Bulbs, true, nil)
				} else {
					setAll(c, true)
				}
			} else {
				touchInteraction()
				go greetOnArrival(pool, c)
				arrivedAt.Lock()
				arrivedAt.t = time.Now()
				arrivedAt.Unlock()
				habitLog("arrive", "daylight")
				activity.logf("You arrived (daylight, lights unchanged)")
			}
		case !seen && present && time.Since(lastSeen) > away:
			present = false
			habitLog("leave", "")
			activity.logf("You left: lights off")
			setMood("sad", 8*time.Second)
			effects.stop(pool, false)
			album.dropAll()
			dropAutoLights()
			if fadeDuration() > 0 {
				fadePower(pool, c, c.Bulbs, false, nil)
			} else {
				setAll(c, false)
			}
			go notif.leftAlert(pool)
			go func() {
				rememberLeftOn(pool, c) // for Lumi's grumble: before the leave-off plugs go off
				plugsOff(pool, c, "leave")
			}()
			go pauseHomeMusic()
		}
		presence.set(present, lastSeen)
	}
}
