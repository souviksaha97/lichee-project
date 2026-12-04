package main

// Moods for the display's eyes: happy when you come home, sad when the lights go off or you
// leave, asleep at night once the lights are off, and a waking-up stretch in the morning.

import (
	"math"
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

// drawStudy: Pomodoro work. Focused, slightly narrowed eyes look down and read along the
// lines of an open book (left to right, then a quick jump back), and a page turns now and then.
func drawStudy(cv *canvas, t float64) {
	line := math.Mod(t, 2.2) / 2.2 // reading one line
	gx := -9 + 18*smoothstep(math.Min(1, line/0.85))
	if line > 0.85 { // jump back to the next line
		gx = 9 - 18*smoothstep((line-0.85)/0.15)
	}
	blink := 1.0
	if bp := math.Mod(t, 5.1); bp < 0.14 {
		blink = math.Abs(bp-0.07) / 0.07
	}
	for i, cx := range []float64{40, 88} {
		x, y := int(cx+gx-15), 13
		h := int(math.Max(3, 26*blink))
		cv.rrect(x, y+(26-h)/2, 30, h, 8, true)
		// focused lids: a flat top with the inner corners pulled down a little
		for k := 0; k < 30; k++ {
			f := float64(k) / 29
			if i == 1 {
				f = 1 - f
			}
			cv.fill(x+k, y, 1, 8+int(4*f), false)
		}
	}
	// the book
	bx, by := 34, 46
	cv.fill(bx, by+16, 61, 1, true)   // base
	cv.fill(bx+30, by+1, 1, 16, true) // spine
	cv.rect(bx, by+2, 31, 15)         // left page
	cv.rect(bx+30, by+2, 31, 15)      // right page
	for l := 0; l < 3; l++ {          // text lines
		cv.fill(bx+4, by+6+l*3, 22-(l%2)*6, 1, true)
		cv.fill(bx+34, by+6+l*3, 22-((l+1)%2)*6, 1, true)
	}
	// a page turn every 6.6 s: a page sweeps from right to left over the spine
	if pt := math.Mod(t, 6.6); pt < 0.7 {
		a := smoothstep(pt / 0.7) // 0 → 1
		w := int(math.Round(30 * math.Cos(a*math.Pi)))
		lift := int(math.Round(5 * math.Sin(a*math.Pi)))
		x0, x1 := bx+30, bx+30+w
		if w < 0 {
			x0, x1 = x1, x0
		}
		cv.fill(x0, by+2-lift, x1-x0+1, 15, false)
		cv.rect(x0, by+2-lift, x1-x0+1, 15)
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
