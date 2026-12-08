package main

// Moods for the display's eyes: happy when you come home, sad when the lights go off or you
// leave, asleep at night once the lights are off, and a waking-up stretch in the morning.

import (
	"math"
	"slices"
	"sync"
	"time"
)

var mood struct {
	sync.Mutex
	kind  string
	start time.Time
	until time.Time
}

// setMood shows an expression for d (it replaces whatever expression was showing).
func setMood(kind string, d time.Duration) {
	mood.Lock()
	mood.kind, mood.start, mood.until = kind, time.Now(), time.Now().Add(d)
	mood.Unlock()
}

func currentMood() (string, time.Time) {
	mood.Lock()
	defer mood.Unlock()
	if time.Now().After(mood.until) {
		return "", time.Time{}
	}
	return mood.kind, mood.start
}

// eyeShape draws one eye (side -1 = left, +1 = right) with an expression mask.
func eyeShape(cv *canvas, cx, cy, w, h float64, side int, expr string) {
	x, y := int(math.Round(cx-w/2)), int(math.Round(cy-h/2))
	wi, hi := int(w), max(2, int(math.Round(h)))
	cv.rrect(x, y, wi, hi, min(9, hi/2), true)
	switch expr {
	case "happy": // cheeks push the bottom up into an arch: ^ ^
		for i := 0; i < wi; i++ {
			fx := float64(i)/float64(wi-1)*2 - 1
			keep := int(math.Round(float64(hi) * (0.36 + 0.5*fx*fx)))
			cv.fill(x+i, y+keep, 1, hi-keep, false)
		}
	case "sad": // the outer top corner droops
		for i := 0; i < wi; i++ {
			f := float64(i) / float64(wi-1) // 0 at the left edge
			if side < 0 {
				f = 1 - f // left eye: outer side is the left
			}
			cut := int(math.Round(float64(hi) * 0.55 * f))
			cv.fill(x+i, y, 1, cut, false)
		}
	}
}

func drawMood(cv *canvas, d dispData) bool {
	t := float64(d.now.UnixMilli()) / 1000
	el := d.now.Sub(d.moodStart).Seconds()
	if slices.Contains(activities, d.mood) {
		drawActivity(cv, d.mood, math.Min(el, activityLen))
		return true
	}
	switch d.mood {
	case "happy":
		bounce := 3 * math.Abs(math.Sin(el*7)) * math.Max(0, 1-el/3) // hops, then settles
		for i, cx := range []float64{38, 90} {
			eyeShape(cv, cx, 30-bounce, 36, 34, i*2-1, "happy")
		}
		return true
	case "sad":
		look := math.Min(1, el/0.8) * 7 // eyes sink and look down
		open := 1.0
		if bp := math.Mod(el, 3.5); bp > 2.8 && bp < 3.2 { // slow, heavy blink
			open = math.Abs(bp-3.0) / 0.2
		}
		for i, cx := range []float64{40, 88} {
			eyeShape(cv, cx, 32+look, 32, math.Max(3, 30*open), i*2-1, "sad")
		}
		// a tear runs down from the left eye
		ty := 44 + math.Mod(el*14, 22)
		if el > 0.8 && ty < 64 {
			cv.rrect(27, int(ty), 3, 4, 1, true)
			cv.set(28, int(ty)-1, true)
		}
		return true
	case "sleep":
		drawAsleep(cv, t, true)
		return true
	case "welcome":
		drawWelcome(cv, el)
		return true
	case "water":
		drawThirsty(cv, t)
		return true
	case "grumpy-welcome": // a plug stayed on while you were out: grumble, then dance anyway
		if el < 6 {
			drawGrumpy(cv, t, grumpyText())
		} else {
			drawWelcome(cv, el-6)
		}
		return true
	case "grumpy":
		drawGrumpy(cv, t, "Globe was on!")
		return true
	case "coding":
		drawCoding(cv, t)
		return true
	case "vinyl":
		drawTurntable(cv, t)
		return true
	case "forest":
		forest.Lock()
		n, rec, best := forest.trees, forest.record, forest.best
		forest.Unlock()
		drawForest(cv, n, rec, best, el)
		return true
	case "shiver", "scared", "sweat", "party", "bored", "love":
		return drawPersona(cv, d.mood, t)
	case "drank":
		drawDrank(cv, el)
		return true
	case "wake":
		drawWaking(cv, el)
		return true
	}
	return false
}

// drawAsleep: closed eyes that rise and fall with slow breaths, and z's drifting up.
func drawAsleep(cv *canvas, t float64, zs bool) {
	breath := 1.5 * math.Sin(t*1.1)
	for _, cx := range []float64{38, 90} {
		for i := 0; i < 32; i++ {
			fx := float64(i)/31*2 - 1
			y := 38 + breath + 4*(1-fx*fx) // a gentle downward curve: ‿
			cv.fill(int(cx)-16+i, int(math.Round(y)), 1, 3, true)
		}
	}
	if !zs {
		return
	}
	for k := 0; k < 3; k++ {
		ph := math.Mod(t/2.4+float64(k)/3, 1) // each z takes 2.4 s to float away
		x := 100 + int(ph*20)
		y := 24 - int(ph*22)
		scale := 1
		if ph > 0.45 {
			scale = 2
		}
		if ph < 0.92 {
			cv.text(x, y, "z", scale)
		}
	}
}

// drawWaking: lids crack open, close again, open properly, a double blink, then a smile.
func drawWaking(cv *canvas, el float64) {
	open := 0.0
	expr := ""
	switch {
	case el < 1.0:
		drawAsleep(cv, el, false)
		return
	case el < 1.8:
		open = 0.18 + 0.04*math.Sin(el*30) // squinting, twitching
	case el < 2.1:
		open = 0.05
	case el < 2.9:
		open = smoothstep((el - 2.1) / 0.8)
	case el < 3.4:
		bp := math.Mod(el-2.9, 0.25)
		open = math.Abs(bp-0.125) / 0.125
	default:
		open, expr = 1, "happy"
	}
	// a little stretch: the eyes widen as they open
	for i, cx := range []float64{38, 90} {
		w := 34 + 4*math.Sin(math.Min(1, math.Max(0, el-2.1))*math.Pi)
		eyeShape(cv, cx, 32, w, math.Max(3, 36*open), i*2-1, expr)
	}
}

// drawDance: disco mode. Happy eyes bop on every beat, the face sways left and right every
// two beats, winks on the fourth beat of every other bar, and music notes float up.
func drawDance(cv *canvas, beats float64) {
	ph := math.Mod(beats, 1)
	bop := 5 * math.Pow(1-ph, 2.2) // jump on the beat, ease down
	sway := 10 * math.Sin(beats*math.Pi/2)
	tilt := 4 * math.Sin(beats*math.Pi/2) // eyes at different heights when leaning
	bar := int(beats) % 8
	for i, cx := range []float64{38, 90} {
		side := float64(i*2 - 1)
		y := 30 - bop + side*tilt/2
		expr := "happy"
		if bar == 7 && i == 1 { // wink
			for k := 0; k < 30; k++ {
				fx := float64(k)/29*2 - 1
				cv.fill(int(cx+sway)-15+k, int(y+4*(fx*fx)), 1, 3, true)
			}
			continue
		}
		eyeShape(cv, cx+sway, y, 36, 34, i*2-1, expr)
	}
	// notes drift up on alternating sides
	for k := 0; k < 2; k++ {
		p := math.Mod(beats/4+float64(k)/2, 1)
		x := 6 + k*108 + int(4*math.Sin(p*9))
		y := 56 - int(p*48)
		cv.fill(x+3, y-6, 1, 7, true) // stem
		cv.fill(x+3, y-6, 3, 2, true) // flag
		cv.rrect(x, y, 4, 3, 1, true) // head
	}
}

// drawDisco alternates every two bars between the dancing face and the disco ball.
func drawDisco(cv *canvas, beats float64) {
	if int(math.Floor(beats/8))%2 == 1 {
		drawDiscoBall(cv, beats)
		return
	}
	drawDance(cv, beats)
}

// drawDiscoBall: a big mirror ball on a string, spinning (its facet grid slides round), with
// light rays sweeping out from it, facets glinting and sparkles popping on the beat.
func drawDiscoBall(cv *canvas, beats float64) {
	const cx, cy, r = 64, 34, 17
	beat := int64(math.Floor(beats))
	ph := beats - math.Floor(beats)

	// rays: 10 beams turning slowly, dashes streaming outwards
	turn := beats * 0.12
	for k := 0; k < 10; k++ {
		if (int64(k)+beat)%3 == 0 {
			continue // a few beams switch off on each beat
		}
		a := turn + float64(k)*2*math.Pi/10
		ca, sa := math.Cos(a), math.Sin(a)
		for dist := float64(r + 4); dist < 90; dist++ {
			if int(dist-beats*10)%7 < 4 {
				cv.set(cx+int(math.Round(ca*dist)), cy+int(math.Round(sa*dist*0.85)), true)
			}
		}
	}
	// clear around the ball so the rays start at its edge
	cv.rrect(cx-r-3, cy-r-3, 2*r+7, 2*r+7, r+3, false)
	cv.fill(cx, 0, 1, cy-r, true) // string
	cv.fill(cx-2, cy-r-2, 5, 2, true)

	// the ball: light facets with dark seams, sliding round as it spins
	rot := beats * 0.5
	for y := -r; y <= r; y++ {
		for x := -r; x <= r; x++ {
			d2 := x*x + y*y
			if d2 > r*r {
				continue
			}
			if d2 > (r-1)*(r-1) {
				cv.set(cx+x, cy+y, true)
				continue
			}
			half := math.Sqrt(float64(r*r - y*y))
			lon := math.Asin(math.Max(-1, math.Min(1, float64(x)/half)))/math.Pi*10 + rot
			lat := math.Asin(float64(y)/float64(r))/math.Pi*9 + 4.5
			fi, fj := math.Floor(lon), math.Floor(lat)
			seam := lon-fi < 0.22 || lat-fj < 0.22
			on := !seam
			if !seam && x < -r/3 && (int(fi)+int(fj))%2 == 0 {
				on = false // the shaded side
			}
			if hash01(int64(fi)*31+int64(fj)*7+beat*101) < 0.08 {
				on = !on // glints
			}
			cv.set(cx+x, cy+y, on)
		}
	}
	// sparkles all over, popping on the beat
	size := int(math.Round(4 * (1 - ph)))
	for k := int64(0); k < 6; k++ {
		sx := int(3 + hash01(beat*13+k*5)*122)
		sy := int(3 + hash01(beat*29+k*11)*58)
		if dx, dy := sx-cx, sy-cy; dx*dx+dy*dy < (r+6)*(r+6) {
			continue
		}
		for i := -size; i <= size; i++ {
			cv.set(sx+i, sy, true)
			cv.set(sx, sy+i, true)
		}
		if size > 2 { // a little diagonal glint on the biggest ones
			for i := -1; i <= 1; i += 2 {
				cv.set(sx+i, sy+i, true)
				cv.set(sx+i, sy-i, true)
			}
		}
	}
}

// drawCoding: Pomodoro work. Lumi codes on a laptop: focused eyes reading along the
// screen, code typing itself out line by line with a blinking cursor, and every ~10 s a
// build — a progress bar, then a tick and a happy look, or (now and then) an error and a
// grumpy squint.
func drawCoding(cv *canvas, t float64) {
	cycleT := math.Mod(t, 10)
	build := cycleT > 7 // the last 3 s of each cycle: building
	failed := hash01(int64(t/10)*13) < 0.2
	result := build && cycleT > 8.6
	// eyes: reading left → right with the typing, a blink now and then
	gx := -6 + 12*math.Mod(t/1.8, 1)
	if build {
		gx = 0
	}
	blink := 1.0
	if bp := math.Mod(t, 5.3); bp < 0.14 {
		blink = math.Abs(bp-0.07) / 0.07
	}
	for i, cx := range []float64{44, 84} {
		x, y := int(cx+gx-13), 5
		h := int(math.Max(3, 20*blink))
		switch {
		case result && !failed:
			eyeShape(cv, cx, 15, 26, 20, i*2-1, "happy")
			continue
		case result && failed: // grumpy squint at the error
			cv.rrect(x, y+8, 26, 8, 3, true)
			continue
		}
		cv.rrect(x, y+(20-h)/2, 26, h, 6, true)
		for k := 0; k < 26; k++ { // focused lids, inner corners a little lower
			f := float64(k) / 25
			if i == 1 {
				f = 1 - f
			}
			cv.fill(x+k, y, 1, 6+int(3*f), false)
		}
	}
	// the laptop
	lx, ly, lw, lh := 30, 29, 68, 27
	cv.rect(lx, ly, lw, lh)
	cv.fill(lx-6, ly+lh, lw+12, 2, true) // base
	cv.fill(lx+lw/2-6, ly+lh, 12, 1, false)
	if build {
		bar := int(math.Min(1, (cycleT-7)/1.6) * float64(lw-12))
		cv.text(lx+4, ly+4, "make", 1)
		cv.rect(lx+5, ly+14, lw-10, 6)
		cv.fill(lx+6, ly+15, bar, 4, true)
		if result {
			cv.fill(lx+1, ly+1, lw-2, lh-2, false)
			if failed {
				cv.text(lx+6, ly+10, "error!", 1)
				drawCross(cv, lx+lw-14, ly+10)
			} else {
				cv.text(lx+6, ly+10, "build ok", 1)
				drawTick(cv, lx+lw-14, ly+9)
			}
		}
		return
	}
	// code: lines (with indentation) type out over the first 7 s of each cycle
	type codeLine struct{ indent, length int }
	lines := []codeLine{{0, 30}, {1, 38}, {2, 26}, {2, 44}, {1, 8}}
	shown := cycleT / 7 * float64(len(lines))
	for i, l := range lines {
		y := ly + 4 + i*4
		w := l.length
		if float64(i) > shown {
			break
		}
		if float64(i+1) > shown { // the line being typed
			w = int(float64(l.length) * (shown - float64(i)))
			if cycle(t, 2.5, 2) == 0 { // blinking cursor
				cv.fill(lx+4+l.indent*5+w+1, y-1, 2, 3, true)
			}
		}
		// "words": dashes with gaps, like code at a glance
		for x := 0; x < w; x++ {
			if (x+i*3)%7 != 6 {
				cv.set(lx+4+l.indent*5+x, y, true)
			}
		}
	}
}

// drawBreak: Pomodoro break. Relaxed happy eyes and a mug of something warm.
func drawBreak(cv *canvas, t float64) {
	sway := 2 * math.Sin(t*1.3)
	for i, cx := range []float64{40, 88} {
		eyeShape(cv, cx+sway, 24, 30, 26, i*2-1, "happy")
	}
	mx, my := 54, 46
	cv.rrect(mx, my, 18, 17, 3, true)
	cv.rrect(mx+2, my+2, 14, 3, 1, false) // the drink's surface
	cv.rect(mx+17, my+4, 6, 8)            // handle
	for s := 0; s < 3; s++ {              // steam
		for k := 0; k < 9; k++ {
			ph := t*3 + float64(k)*0.7 + float64(s)*2
			x := mx + 4 + s*5 + int(math.Round(1.6*math.Sin(ph)))
			y := my - 2 - k
			if (k+cycle(t, 6, 9))%9 < 6 {
				cv.set(x, y, true)
			}
		}
	}
}

// drawMovie: watching something (screen sync is on). Eyes up at the screen with the
// screen's light flickering in them, a bucket of popcorn, and a reaction every few seconds:
// mostly calm watching, sometimes a surprised "o", sometimes a laugh.
func drawMovie(cv *canvas, t float64) {
	slot := int64(t / 6)
	r := hash01(slot * 37)
	react := "watch"
	switch {
	case r < 0.18:
		react = "surprised"
	case r < 0.36:
		react = "laugh"
	}
	el := t - float64(slot)*6
	for i, cx := range []float64{42, 86} {
		switch react {
		case "laugh":
			bounce := 2 * math.Abs(math.Sin(el*9)) // giggling
			eyeShape(cv, cx, 20-bounce, 28, 24, i*2-1, "happy")
		case "surprised":
			eyeShape(cv, cx, 19, 26, 30, i*2-1, "")
		default:
			h := 22.0
			if bp := math.Mod(t, 7.3); bp < 0.14 { // the odd blink
				h = math.Max(3, 22*math.Abs(bp-0.07)/0.07)
			}
			eyeShape(cv, cx, 20, 28, h, i*2-1, "")
			// the screen's light flickers in the eyes: a dark glint that wanders
			gx := int(cx) - 6 + cycle(t, 1.7, 4)*3
			if h > 10 {
				cv.rrect(gx, 14+cycle(t, 1.1, 2)*2, 5, 4, 1, false)
			}
		}
	}
	if react == "surprised" {
		cv.rrect(60, 36, 8, 7, 3, true) // "o"
		cv.rrect(62, 38, 4, 3, 1, false)
	}
	// popcorn bucket with stripes
	bx, by := 50, 48
	for y := 0; y < 16; y++ {
		inset := y / 4 // narrower towards the bottom
		for x := inset; x < 28-inset; x++ {
			edge := y == 0 || y == 15 || x == inset || x == 27-inset
			stripe := ((x-inset)*6/(28-2*inset))%2 == 0 // filled stripes that taper with the bucket
			if edge || stripe {
				cv.set(bx+x, by+y, true)
			}
		}
	}
	for k := 0; k < 5; k++ { // popcorn heaped on top
		cv.rrect(bx+2+k*5, by-4+int(2*math.Sin(float64(k)*2.1)), 6, 5, 2, true)
	}
	// a kernel pops out every couple of seconds
	if p := math.Mod(t, 2.6); p < 0.9 {
		u := p / 0.9
		side := 1.0
		if hash01(int64(t/2.6)) < 0.5 {
			side = -1
		}
		x := float64(bx+14) + side*u*22
		y := float64(by-6) - 18*math.Sin(u*math.Pi)
		cv.rrect(int(x), int(y), 3, 3, 1, true)
	}
}

// drawWelcome: happy to see you. A bouncy dance with hearts floating up, and every few
// seconds a "Welcome home!" banner.
func drawWelcome(cv *canvas, el float64) {
	beats := el * 2.2 // a lively ~130 BPM
	if math.Mod(el, 9) > 6.5 {
		msg := "Welcome home!"
		if math.Mod(el, 18) > 9 {
			msg = lumi + " missed you!"
		}
		for i, cx := range []float64{44, 84} {
			eyeShape(cv, cx, 18-2*math.Abs(math.Sin(el*6)), 26, 24, i*2-1, "happy")
		}
		cv.text((oledW-textWidth(msg, 1))/2, 44, msg, 1)
		return
	}
	ph := math.Mod(beats, 1)
	bop := 6 * math.Pow(1-ph, 2.2)
	sway := 12 * math.Sin(beats*math.Pi/2)
	for i, cx := range []float64{38, 90} {
		side := float64(i*2 - 1)
		eyeShape(cv, cx+sway, 30-bop+side*3*math.Sin(beats*math.Pi/2), 36, 34, i*2-1, "happy")
	}
	for k := 0; k < 3; k++ { // hearts drifting up
		p := math.Mod(el/3+float64(k)/3, 1)
		x := []int{8, 112, 60}[k] + int(5*math.Sin(p*8+float64(k)))
		y := 60 - int(p*62)
		heart(cv, x, y)
	}
}

func heart(cv *canvas, x, y int) {
	rows := []string{".##.##.", "#######", "#######", ".#####.", "..###..", "...#..."}
	for j, r := range rows {
		for i, ch := range r {
			if ch == '#' {
				cv.set(x+i, y+j, true)
			}
		}
	}
}

// drawTurntable: a record spinning on the platter (grooves glint as it turns, the label's
// mark goes round at 33⅓ rpm), the tonearm resting on it and notes drifting up.
// turntablePx: per pixel of the record, which part it is and its angle (0..255), computed
// once: the board has no FPU, and sqrt/atan2 per pixel per frame cost a lot.
type ttPixel struct {
	dx, dy int8
	part   uint8 // 0 edge, 1 spindle, 2 label (3 = label ring where the mark shows), 4 groove, 5 gap
	angle  uint8
}

var turntablePx = func() []ttPixel {
	const r = 28
	out := []ttPixel{}
	for y := -r; y <= r; y++ {
		for x := -r; x <= r; x++ {
			d := math.Sqrt(float64(x*x + y*y))
			if d > r {
				continue
			}
			p := ttPixel{dx: int8(x), dy: int8(y)}
			p.angle = uint8(int(math.Round((math.Atan2(float64(y), float64(x))+math.Pi)/(2*math.Pi)*256)) & 255)
			switch {
			case d > r-1.2:
				p.part = 0
			case d < 2:
				p.part = 1
			case d < 9:
				p.part = 2
				if d > 4 {
					p.part = 3
				}
			case int(d)%3 == 0:
				p.part = 4
			default:
				p.part = 5
			}
			out = append(out, p)
		}
	}
	return out
}()

// drawTurntable: a record spinning on the platter (grooves glint as it turns, the label's
// mark goes round at 33⅓ rpm), the tonearm resting on it and notes drifting up.
func drawTurntable(cv *canvas, t float64) {
	cx, cy, r := 46, 32, 28
	rot := uint8(int(math.Mod(t*33.333/60, 1) * 256)) // turn as 0..255
	cv.fill(cx-r-2, cy-r-2, 2*r+5, 2*r+5, false)
	near := func(a uint8, width uint8) bool { // within ±width of the turning mark
		d := a - rot
		return d < width || d > 255-width
	}
	for _, p := range turntablePx {
		x, y := cx+int(p.dx), cy+int(p.dy)
		switch p.part {
		case 0:
			cv.set(x, y, true)
		case 1:
			cv.set(x, y, false)
		case 2:
			cv.set(x, y, true)
		case 3:
			cv.set(x, y, !near(p.angle, 14)) // the label's mark
		case 4:
			cv.set(x, y, !near(p.angle, 10)) // a groove, except where the glint is
		}
	}
	// tonearm: pivot top right, arm down to the needle on the outer grooves
	px, py := 104, 8
	cv.rrect(px-4, py-4, 9, 9, 4, true)
	nx, ny := cx+18, cy+12
	for s := 0; s <= 40; s++ {
		f := float64(s) / 40
		x := float64(px) + (float64(nx)-float64(px))*f
		y := float64(py) + (float64(ny)-float64(py))*f + 6*math.Sin(f*math.Pi) // a slight curve
		cv.fill(int(x), int(y), 2, 2, true)
	}
	cv.rrect(nx-3, ny-1, 7, 5, 1, true) // headshell
	// notes drifting up on the right
	for k := 0; k < 2; k++ {
		p := math.Mod(t/3.5+float64(k)/2, 1)
		x := 96 + k*14 + int(4*math.Sin(p*6+float64(k)))
		y := 62 - int(p*44)
		cv.fill(x+3, y-6, 1, 7, true)
		cv.fill(x+3, y-6, 3, 2, true)
		cv.rrect(x, y, 4, 3, 1, true)
	}
}

// drawVinylLumi: Lumi listening, eyes half closed, nodding slowly along.
func drawVinylLumi(cv *canvas, t float64) {
	nod := 3 * math.Sin(t*math.Pi*1.4) // a relaxed ~84 BPM nod
	for i, cx := range []float64{44, 84} {
		eyeShape(cv, cx, 26+nod, 30, 26, i*2-1, "happy")
	}
	cv.text(34, 52, "now spinning", 1)
}
