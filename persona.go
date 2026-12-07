package main

// Lumi's personalities: what the face does when it drops by, depending on the weather, the
// day and what's going on — shivering in the cold, scared of thunderstorms, sweating in the
// heat, partying on Friday and Saturday evenings, bored when nothing has happened for hours,
// heart eyes for liked songs, and grumpy when a plug was left on while you were out.

import (
	"math"
	"strings"
	"sync"
	"time"
)

const lumi = "Lumi"

// interaction: the last time you did something (web page, phone buttons, music, arriving).
var interaction = struct {
	sync.Mutex
	at time.Time
}{at: time.Now()}

func touchInteraction() {
	interaction.Lock()
	interaction.at = time.Now()
	interaction.Unlock()
}

// persona picks the idle personality (empty: the normal face).
func persona(d dispData) string {
	if d.wxOK {
		switch desc := wxDesc(d.code); {
		case desc == "thunderstorm":
			return "scared"
		case d.temp < 0:
			return "shiver"
		case d.temp > 28:
			return "sweat"
		}
	}
	if wd, h := d.now.Weekday(), d.now.Hour(); (wd == time.Friday || wd == time.Saturday) && h >= 19 {
		return "party"
	}
	interaction.Lock()
	last := interaction.at
	interaction.Unlock()
	if time.Since(last) > 2*time.Hour {
		return "bored"
	}
	return ""
}

// ---------- grumpy: a plug was left on while you were out ----------

var leftOn = struct {
	sync.Mutex
	names []string
	text  string
}{}

// rememberLeftOn runs when you leave: which plugs are still on.
func rememberLeftOn(pool *bulbPool, c Config) {
	names := []string{}
	for _, p := range c.Plugs {
		if s := pool.state(p, "plug"); s.Online && s.On {
			names = append(names, s.Name)
		}
	}
	leftOn.Lock()
	leftOn.names = names
	leftOn.Unlock()
}

// greetOnArrival: grumpy first if a plug stayed on the whole time, then the welcome dance.
func greetOnArrival(pool *bulbPool, c Config) {
	leftOn.Lock()
	was := leftOn.names
	leftOn.names = nil
	leftOn.Unlock()
	still := []string{}
	for _, p := range c.Plugs {
		if s := pool.state(p, "plug"); s.Online && s.On {
			for _, n := range was {
				if n == s.Name {
					still = append(still, n)
				}
			}
		}
	}
	if len(still) == 0 {
		setMood("welcome", 4*time.Minute)
		return
	}
	leftOn.Lock()
	leftOn.text = joinNames(still)
	if len(still) == 1 {
		leftOn.text += " was on!"
	} else {
		leftOn.text += " were on!"
	}
	leftOn.Unlock()
	setMood("grumpy-welcome", 4*time.Minute+6*time.Second)
}

// ---------- drawing ----------

func drawShiver(cv *canvas, t float64) {
	jit := float64(cycle(t, 22, 3) - 1) // chattering
	for i, cx := range []float64{40, 88} {
		eyeShape(cv, cx+jit, 28, 30, 22, i*2-1, "")
		x := int(cx+jit) - 15
		cv.fill(x, 17, 30, 7, false) // squinting against the cold
	}
	for k := 0; k < 7; k++ { // snowflakes
		p := math.Mod(t/4+float64(k)/7, 1)
		x := int(8+float64(k)*17+4*math.Sin(t*1.5+float64(k))) % 128
		y := int(p * 64)
		cv.set(x, y, true)
		cv.set(x-1, y, true)
		cv.set(x+1, y, true)
		cv.set(x, y-1, true)
		cv.set(x, y+1, true)
	}
	if math.Mod(t, 5) > 3 {
		cv.text(48, 48, "Brrr!", 1)
	}
}

func drawScared(cv *canvas, t float64) {
	trem := float64(cycle(t, 14, 2)) // trembling
	for i, cx := range []float64{42, 86} {
		eyeShape(cv, cx, 30+trem, 26, 28, i*2-1, "")
		cv.rrect(int(cx)-3, 28+int(trem), 7, 8, 3, false) // wide pupils
	}
	// the blanket pulled up to the eyes
	top := 38
	for x := 0; x < oledW; x++ {
		edge := top + int(math.Round(1.5*math.Sin(float64(x)/7+t)))
		for y := edge; y < oledH; y++ {
			cv.set(x, y, !(y > edge+1 && (x+y)%6 == 0 && y%3 == 0))
		}
	}
	// lightning every few seconds
	if p := math.Mod(t, 4.5); p < 0.25 {
		bolt := [][2]int{{110, 0}, {104, 9}, {110, 9}, {102, 20}}
		for k := 0; k < len(bolt)-1; k++ {
			a, b := bolt[k], bolt[k+1]
			for s := 0; s <= 12; s++ {
				f := float64(s) / 12
				cv.fill(a[0]+int(float64(b[0]-a[0])*f), a[1]+int(float64(b[1]-a[1])*f), 2, 2, true)
			}
		}
		if p < 0.08 {
			cv.invert()
		}
	}
}

func drawSweat(cv *canvas, t float64) {
	for i, cx := range []float64{40, 88} {
		eyeShape(cv, cx, 30, 32, 26, i*2-1, "")
		cv.fill(int(cx)-16, 17, 32, 12, false) // heavy lids
	}
	// a sweat drop sliding down beside the right eye
	p := math.Mod(t, 2.4) / 2.4
	dy := int(p * 26)
	cv.rrect(108, 20+dy, 5, 7, 2, true)
	cv.set(110, 18+dy, true)
	cv.set(110, 19+dy, true)
	// heat shimmer
	for row := 0; row < 3; row++ {
		for x := 0; x < oledW; x += 1 {
			y := 4 + row*4 + int(math.Round(1.2*math.Sin(float64(x)/5+t*3+float64(row))))
			if (x/3+row)%3 != 0 {
				cv.set(x, y, true)
			}
		}
	}
	if math.Mod(t, 6) > 4 {
		cv.text(46, 52, "Phew...", 1)
	}
}

// bigHeart draws a filled heart of size s centred at (cx, cy).
func bigHeart(cv *canvas, cx, cy int, s float64) {
	for y := -int(s); y <= int(s); y++ {
		for x := -int(s); x <= int(s); x++ {
			fx, fy := float64(x)/s*1.3, -float64(y)/s*1.3+0.3
			v := fx*fx + fy*fy - 1
			if v*v*v-fx*fx*fy*fy*fy <= 0 {
				cv.set(cx+x, cy+y, true)
			}
		}
	}
}

func drawLove(cv *canvas, t float64) {
	beat := math.Pow(math.Max(0, math.Sin(t*math.Pi*2.2)), 4) // a heartbeat pulse
	s := 13 + 2.5*beat
	bigHeart(cv, 40, 30, s)
	bigHeart(cv, 88, 30, s)
	for k := 0; k < 3; k++ { // little hearts floating up
		p := math.Mod(t/3+float64(k)/3, 1)
		heart(cv, []int{6, 116, 61}[k]+int(3*math.Sin(p*7)), 62-int(p*64))
	}
}

func drawGrumpy(cv *canvas, t float64, msg string) {
	shake := float64(cycle(t, 6, 2)*2 - 1) // head shaking
	for i, cx := range []float64{40, 88} {
		x0 := cx + shake
		eyeShape(cv, x0, 26, 30, 24, i*2-1, "")
		// angry brows: the inner top corners pulled down
		for k := 0; k < 30; k++ {
			f := float64(k) / 29
			if i == 0 {
				f = 1 - f // left eye: inner side is the right
			}
			cut := int(math.Round(14 * (1 - f)))
			cv.fill(int(x0)-15+k, 14, 1, cut, false)
		}
	}
	if msg != "" {
		cv.text((oledW-textWidth(msg, 1))/2, 50, msg, 1)
	}
}

func drawBored(cv *canvas, t float64) {
	// slow look left … right, a sigh now and then (eyes sink), dots appearing
	look := 10 * math.Sin(t*0.6)
	sigh := 0.0
	if p := math.Mod(t, 7); p > 5 && p < 6.5 {
		sigh = 5 * math.Sin((p-5)/1.5*math.Pi)
	}
	for i, cx := range []float64{40, 88} {
		eyeShape(cv, cx+look, 30+sigh, 30, 22, i*2-1, "")
		cv.fill(int(cx+look)-15, int(19+sigh), 30, 10, false) // half-closed
	}
	dots := cycle(t, 1.2, 4)
	for k := 0; k < dots; k++ {
		cv.rrect(56+k*6, 52, 3, 3, 1, true)
	}
}

func drawParty(cv *canvas, t float64) {
	bop := 4 * math.Abs(math.Sin(t*math.Pi*2))
	for i, cx := range []float64{40, 88} {
		eyeShape(cv, cx, 40-bop, 32, 28, i*2-1, "happy")
	}
	// party hat on the left eye, tilted a little, with stripes and a pom-pom
	base := int(25 - bop) // just above the eye
	for y := 0; y < 20; y++ {
		half := int(float64(y) * 0.5)
		cx := 36 - (20-y)/5 // tilt
		for x := -half; x <= half; x++ {
			if ((y+2)/4)%2 == 0 || x == -half || x == half || y == 19 {
				cv.set(cx+x, base-20+y, true)
			}
		}
	}
	cv.rrect(30, base-24, 6, 5, 2, true)
	// confetti
	for k := 0; k < 12; k++ {
		p := math.Mod(t/3+hash01(int64(k))*1.0, 1)
		x := int(hash01(int64(k*7+3))*124) + int(3*math.Sin(t*2+float64(k)))
		y := int(p * 64)
		if k%2 == 0 {
			cv.fill(x, y, 2, 2, true)
		} else {
			cv.fill(x, y, 3, 1, true)
		}
	}
}

func drawPersona(cv *canvas, p string, t float64) bool {
	switch p {
	case "shiver":
		drawShiver(cv, t)
	case "scared":
		drawScared(cv, t)
	case "sweat":
		drawSweat(cv, t)
	case "party":
		drawParty(cv, t)
	case "bored":
		drawBored(cv, t)
	case "love":
		drawLove(cv, t)
	default:
		return false
	}
	return true
}

func grumpyText() string {
	leftOn.Lock()
	defer leftOn.Unlock()
	return strings.TrimSpace(leftOn.text)
}
