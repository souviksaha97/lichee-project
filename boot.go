package main

// Boot checklist and WiFi status for the display. At start the display shows each part
// coming up (WiFi, clock, bulbs, plugs, weather, Spotify) with a spinner, then ✓ or ✗.
// While WiFi isn't connected — at boot or when it drops later — a WiFi animation shows.

import (
	"fmt"
	"math"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	bootPending = iota
	bootOK
	bootFail
)

type bootItem struct {
	name   string
	state  int
	detail string
}

var boot = struct {
	sync.Mutex
	items  []bootItem
	doneAt time.Time // when every check had finished
}{items: []bootItem{{name: "WiFi"}, {name: "Clock"}, {name: "Bulbs"}, {name: "Plugs"}, {name: "Weather"}, {name: "Spotify"}}}

func bootSet(name string, state int, detail string) {
	boot.Lock()
	defer boot.Unlock()
	done := true
	for i := range boot.items {
		if boot.items[i].name == name {
			boot.items[i].state, boot.items[i].detail = state, detail
		}
		done = done && boot.items[i].state != bootPending
	}
	if done && boot.doneAt.IsZero() {
		boot.doneAt = time.Now()
	}
}

func bootSnapshot() ([]bootItem, time.Time) {
	boot.Lock()
	defer boot.Unlock()
	return append([]bootItem(nil), boot.items...), boot.doneAt
}

// network state for the display
var netState = struct {
	sync.Mutex
	down       bool      // the router can't be reached
	upSince    time.Time // when it came back (for a short "Connected" screen)
	everUp     bool
	lastChange time.Time
}{}

func setNetUp(up bool) {
	netState.Lock()
	defer netState.Unlock()
	if up && (netState.down || !netState.everUp) {
		netState.upSince = time.Now()
	}
	netState.down, netState.everUp = !up, netState.everUp || up
}

func ifaceIP(name string) string {
	ifc, err := net.InterfaceByName(name)
	if err != nil {
		return ""
	}
	addrs, _ := ifc.Addrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
			return n.IP.String()
		}
	}
	return ""
}

// runBootChecks fills in the checklist as things come up.
func runBootChecks(c Config, pool *bulbPool) {
	// WiFi: an address and the router answering
	start := time.Now()
	for {
		if ifaceIP(c.Iface) != "" && (c.Gateway == "" || reachable(c)) {
			bootSet("WiFi", bootOK, "online")
			setNetUp(true)
			break
		}
		if time.Since(start) > 3*time.Minute {
			bootSet("WiFi", bootFail, "no network")
			break
		}
		time.Sleep(2 * time.Second)
	}
	// Clock: main syncs it; wait for a real date
	for i := 0; i < 90 && time.Now().Year() < 2024; i++ {
		time.Sleep(time.Second)
	}
	if time.Now().Year() >= 2024 {
		bootSet("Clock", bootOK, localNow().Format("15:04"))
	} else {
		bootSet("Clock", bootFail, "no time")
	}
	check := func(name string, hosts []string, kind string) {
		ok := 0
		for _, h := range hosts {
			if st := pool.state(h, kind); st.Online {
				ok++
			}
		}
		state := bootOK
		if ok < len(hosts) {
			state = bootFail
		}
		bootSet(name, state, fmt.Sprintf("%d/%d", ok, len(hosts)))
	}
	check("Bulbs", pool.c.Bulbs, "bulb")
	check("Plugs", pool.c.Plugs, "plug")
	for i := 0; i < 60; i++ {
		weather.mu.Lock()
		fetched, failed := !weather.fetched.IsZero(), weather.err != ""
		weather.mu.Unlock()
		if fetched {
			if h, ok := hourAt(weather.snapshot(), time.Now()); ok {
				bootSet("Weather", bootOK, fmt.Sprintf("%.0f°", h.Temp))
			} else {
				bootSet("Weather", bootOK, "")
			}
			break
		}
		if failed && i > 20 {
			bootSet("Weather", bootFail, "offline")
			break
		}
		time.Sleep(time.Second)
	}
	if items, _ := bootSnapshot(); items[4].state == bootPending {
		bootSet("Weather", bootFail, "slow")
	}
	if c.SpotifyFile == "" {
		bootSet("Spotify", bootOK, "off")
		return
	}
	for i := 0; i < 30; i++ {
		player.mu.Lock()
		ready := player.sp != nil
		player.mu.Unlock()
		if ready {
			if np, err := player.get(0); err != nil {
				bootSet("Spotify", bootFail, "error")
			} else if np.Playing {
				bootSet("Spotify", bootOK, "playing")
			} else {
				bootSet("Spotify", bootOK, "ready")
			}
			return
		}
		time.Sleep(time.Second)
	}
	bootSet("Spotify", bootFail, "no login")
}

// ---------- drawing ----------

// glyphs: spinner, tick and cross, 7×7
func drawSpinner(cv *canvas, x, y int, t float64) {
	for k := 0; k < 8; k++ {
		a := float64(k) * math.Pi / 4
		p := (cycle(t, 10, 8) - k + 8) % 8
		lit := p < 3
		if lit {
			cv.set(x+3+int(math.Round(3*math.Cos(a))), y+3+int(math.Round(3*math.Sin(a))), true)
		}
	}
}

func drawTick(cv *canvas, x, y int) {
	pts := [][2]int{{0, 4}, {1, 5}, {2, 6}, {3, 5}, {4, 4}, {5, 3}, {6, 2}, {6, 1}}
	for _, p := range pts {
		cv.set(x+p[0], y+p[1], true)
		cv.set(x+p[0], y+p[1]-1, true)
	}
}

func drawCross(cv *canvas, x, y int) {
	for i := 0; i < 6; i++ {
		cv.set(x+i, y+i, true)
		cv.set(x+5-i, y+i, true)
	}
}

func drawBoot(cv *canvas, items []bootItem, t float64) {
	title := "Starting up" + []string{"", ".", "..", "..."}[cycle(t, 3, 4)]
	cv.text(2, 0, title, 1)
	cv.fill(0, 9, oledW, 1, true)
	for i, it := range items {
		y := 11 + i*9
		switch it.state {
		case bootPending:
			drawSpinner(cv, 2, y, t+float64(i)*0.3)
		case bootOK:
			drawTick(cv, 2, y)
		case bootFail:
			drawCross(cv, 3, y+1)
		}
		cv.text(12, y, it.name, 1)
		if it.detail != "" {
			cv.text(oledW-1-textWidth(it.detail, 1), y, it.detail, 1)
		}
	}
}

// drawWifi: the WiFi symbol with its arcs lighting up in turn while connecting.
func drawWifi(cv *canvas, t float64, connected bool, ip string) {
	cx, cy := 64, 38
	lit := 3
	if !connected {
		lit = cycle(t, 3, 4) // 0..3 arcs, sweeping outwards
	}
	cv.rrect(cx-2, cy-2, 5, 5, 2, true)
	for k, r := range []float64{9, 16, 23} {
		on := k < lit
		for a := 45.0; a <= 135; a += 1.5 {
			rad := a * math.Pi / 180
			for w := 0.0; w < 3; w++ {
				x := cx + int(math.Round((r+w)*math.Cos(rad)))
				y := cy - int(math.Round((r+w)*math.Sin(rad)))
				if on {
					cv.set(x, y, true)
				} else if int(a)%9 == 0 && w == 1 { // faint dotted outline of the arcs to come
					cv.set(x, y, true)
				}
			}
		}
	}
	if connected {
		s := "Connected"
		cv.text((oledW-textWidth(s, 1))/2, 46, s, 1)
		cv.text((oledW-textWidth(ip, 1))/2, 56, ip, 1)
		return
	}
	s := "Connecting to WiFi" + []string{"", ".", "..", "..."}[cycle(t, 2, 4)]
	cv.text((oledW-textWidth("Connecting to WiFi...", 1))/2, 50, s, 1)
}

var bootStart = time.Now()

// drawBootLog: the checklist as a Linux-style boot log — timestamps, [ OK ] / [FAIL], a
// bouncing [ *  ] on the step that's running, scrolling up as lines are added.
func drawBootLog(cv *canvas, items []bootItem, t, el float64) {
	type line struct {
		tag, text string
		fail      bool
	}
	ts := func(s float64) string { return fmt.Sprintf("[%4.2f]", s) }
	lines := []line{}
	head := []struct {
		at   float64
		text string
	}{{0, "Linux 6.5.9"}, {0.3, "F1C100s 23MB"}, {0.6, "i2c-0: oled"}, {0.9, "lumi: waking up"}}
	for _, h := range head {
		if el >= h.at {
			lines = append(lines, line{"", ts(h.at) + " " + h.text, false})
		}
	}
	if el >= 1.2 {
		names := map[string]string{"WiFi": "Network", "Clock": "Time sync", "Bulbs": "Bulbs", "Plugs": "Plugs",
			"Weather": "Weather", "Spotify": "Spotify"}
		for _, it := range items {
			n := names[it.name]
			if it.state == bootPending {
				pos := cycle(t, 6, 6) // bouncing star inside the brackets
				if pos > 3 {
					pos = 6 - pos
				}
				lines = append(lines, line{"[" + strings.Repeat(" ", pos) + "*" + strings.Repeat(" ", 3-pos) + "]", n + "...", false})
				break // later steps haven't started yet
			}
			txt := n
			if it.detail != "" {
				txt += " " + it.detail
			}
			if it.state == bootOK {
				lines = append(lines, line{"[ OK ]", txt, false})
			} else {
				lines = append(lines, line{"[FAIL]", txt, true})
			}
		}
		done := true
		for _, it := range items {
			done = done && it.state != bootPending
		}
		if done {
			lines = append(lines, line{"", "Reached target Lights.", false})
			if cycle(t, 2, 2) == 0 {
				lines = append(lines, line{"", "_", false})
			}
		}
	}
	if len(lines) > 8 {
		lines = lines[len(lines)-8:]
	}
	for i, l := range lines {
		y := i * 8
		x := 0
		if l.tag != "" {
			if l.fail {
				cv.text(0, y, l.tag, 1) // then inverted, like red text
				for px := 0; px < 6*6-1; px++ {
					for py := 0; py < 8; py++ {
						cv.set(px, y+py, !cv.get(px, y+py))
					}
				}
			} else {
				cv.text(0, y, l.tag, 1)
			}
			x = 6 * 7
		}
		cv.text(x, y, l.text, 1)
	}
}
