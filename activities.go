package main

// Lumi's little life: short (~6 s) scenes of a tiny Lumi doing things — dishes, laundry,
// football, watering the orchid, pancakes, skateboarding, painting, juggling. They show in
// Lumi's slot now and then; the clock stays the main screen.

import (
	"fmt"
	"math"
)

var activities = []string{"dishes", "laundry", "football", "watering", "pancakes", "skateboard", "painting", "juggling"}

const activityLen = 6.0 // seconds

// miniLumi: a small Lumi (22×18 head) with dark eyes; expr "happy" = ^ ^, "blink", "" = open.
// lookX shifts the eyes a little. Legs below.
func miniLumi(cv *canvas, x, y int, expr string, lookX int) {
	cv.rrect(x, y, 22, 18, 6, true)
	for _, ex := range []int{x + 5 + lookX, x + 13 + lookX} {
		switch expr {
		case "happy":
			for k := 0; k < 4; k++ { // ^
				cv.set(ex+k, y+8-min(k, 3-k), false)
				cv.set(ex+k, y+9-min(k, 3-k), false)
			}
		case "blink":
			cv.fill(ex, y+8, 4, 1, false)
		default:
			cv.rrect(ex, y+5, 4, 6, 1, false)
		}
	}
	cv.fill(x+6, y+18, 2, 4, true) // legs
	cv.fill(x+14, y+18, 2, 4, true)
}

func line(cv *canvas, x0, y0, x1, y1 int) {
	n := max(abs(x1-x0), abs(y1-y0))
	for i := 0; i <= n; i++ {
		f := 0.0
		if n > 0 {
			f = float64(i) / float64(n)
		}
		cv.set(x0+int(math.Round(float64(x1-x0)*f)), y0+int(math.Round(float64(y1-y0)*f)), true)
	}
}

func circle(cv *canvas, cx, cy int, r float64, fill bool) {
	ri := int(math.Ceil(r))
	r2, in2 := r*r, (r-1.2)*(r-1.2) // squared radii: no sqrt per pixel (the board has no FPU)
	for y := -ri; y <= ri; y++ {
		for x := -ri; x <= ri; x++ {
			d2 := float64(x*x + y*y)
			if d2 <= r2 && (fill || r <= 1.2 || d2 > in2) {
				cv.set(cx+x, cy+y, true)
			}
		}
	}
}

func blinkAt(el float64) string {
	if math.Mod(el, 2.7) < 0.15 {
		return "blink"
	}
	return ""
}

func drawActivity(cv *canvas, name string, el float64) {
	switch name {
	case "dishes":
		cv.fill(0, 44, oledW, 1, true) // counter
		cv.rect(50, 44, 42, 10)        // sink
		for x := 52; x < 90; x += 3 {
			cv.set(x, 47+int(math.Round(math.Sin(float64(x)/3+el*4))), true)
		}
		miniLumi(cv, 20, 24, blinkAt(el), 2)
		px := 68 + int(6*math.Cos(el*6))
		py := 38 + int(2*math.Sin(el*6))
		line(cv, 42, 33, px, py)             // arm scrubbing
		cv.rrect(px-6, py-1, 13, 4, 2, true) // plate
		for k := 0; k < 4; k++ {             // bubbles
			p := math.Mod(el/1.6+float64(k)/4, 1)
			circle(cv, 56+k*9+int(2*math.Sin(el*3+float64(k))), 44-int(p*30), 1.5, false)
		}
		for k := 0; k < 1+int(el/1.4); k++ { // the clean stack grows
			cv.rrect(102, 41-k*3, 16, 3, 1, true)
		}
	case "laundry":
		shake := 0
		if el < 4.6 {
			shake = cycle(el, 12, 2)
		}
		mx := 70 + shake
		cv.rect(mx, 10, 42, 50)
		cv.fill(mx, 18, 42, 1, true)
		cv.rrect(mx+4, 12, 6, 4, 1, true) // knob
		circle(cv, mx+21, 38, 14, false)  // door
		circle(cv, mx+21, 38, 11.5, false)
		for k := 0; k < 3; k++ { // tumbling clothes
			a := el*5 + float64(k)*2.1
			cv.rrect(mx+21+int(6*math.Cos(a))-2, 38+int(6*math.Sin(a))-2, 5, 4, 1, true)
		}
		expr, look := blinkAt(el), 3
		if el > 4.6 {
			expr = "happy"
			cv.text(14, 6, "ding!", 1)
		}
		miniLumi(cv, 22, 36, expr, look)
	case "football":
		cv.rect(104, 20, 23, 34) // goal
		for y := 22; y < 53; y += 4 {
			for x := 106; x < 126; x += 4 {
				cv.set(x, y, true)
			}
		}
		cv.fill(0, 58, oledW, 1, true) // pitch
		var bx, by float64
		jump := 0
		expr := blinkAt(el)
		switch {
		case el < 1.2: // ready, ball at the feet
			bx, by = 40, 54
		case el < 2.4: // kick: an arc into the goal
			f := (el - 1.2) / 1.2
			bx, by = 40+76*f, 54-26*math.Sin(f*math.Pi)+(-14)*f
		default:
			bx, by = 116, 40+3*math.Abs(math.Sin((el-2.4)*6))*math.Max(0, 1-(el-2.4)/1.5)
			expr = "happy"
			jump = int(6 * math.Abs(math.Sin((el-2.4)*5)))
			if cycle(el, 3, 2) == 0 {
				cv.text(30, 4, "GOAL!", 2)
			}
		}
		miniLumi(cv, 14, 36-jump, expr, 2)
		if el > 1.0 && el < 1.4 {
			line(cv, 30, 54, 38, 56) // the kick
		}
		circle(cv, int(bx), int(by), 3, true)
		cv.set(int(bx), int(by), false)
	case "watering":
		// the orchid in its pot, growing; a bloom opens at the end
		cv.fill(80, 52, 18, 1, true)
		for y := 52; y < 63; y++ {
			cv.set(80+(y-52)/4, y, true)
			cv.set(97-(y-52)/4, y, true)
		}
		cv.fill(83, 62, 12, 1, true)
		h := 12 + int(8*math.Min(1, el/4))
		line(cv, 89, 52, 89, 52-h)
		cv.rrect(80, 48, 9, 4, 2, true) // leaves
		cv.rrect(90, 47, 10, 4, 2, true)
		if el > 3.2 {
			s := math.Min(1, (el-3.2)/1.2)
			for k := 0; k < 5; k++ {
				a := float64(k) * 2 * math.Pi / 5
				circle(cv, 89+int(4*s*math.Cos(a)), 52-h+int(4*s*math.Sin(a)), 1.5*s+0.5, true)
			}
			cv.set(89, 52-h, false)
		}
		miniLumi(cv, 18, 22, blinkAt(el), 3)
		// watering can, tilted, with drops while pouring
		cv.rrect(46, 26, 16, 10, 2, true)
		line(cv, 61, 28, 72, 22)
		line(cv, 40, 31, 46, 31) // arm
		if el > 0.4 && el < 3.6 {
			for k := 0; k < 4; k++ {
				p := math.Mod(el*1.8+float64(k)/4, 1)
				cv.fill(73+k*2, 23+int(p*24), 1, 2, true)
			}
		}
	case "pancakes":
		cv.fill(0, 56, oledW, 1, true) // stove
		cv.fill(52, 50, 36, 3, true)   // pan
		cv.fill(50, 48, 2, 3, true)
		cv.fill(88, 48, 2, 3, true)
		line(cv, 36, 44, 52, 51) // handle, held by Lumi
		miniLumi(cv, 12, 26, blinkAt(el), 2)
		// the pancake: two flips
		py, w := 47.0, 22.0
		for _, f0 := range []float64{1.4, 3.6} {
			if el > f0 && el < f0+1.0 {
				f := (el - f0) / 1.0
				py = 47 - 22*math.Sin(f*math.Pi)
				w = 22 * math.Abs(math.Cos(f*math.Pi))
			}
		}
		cv.rrect(70-int(w/2), int(py), max(2, int(w)), 3, 1, true)
		for k := 0; k < 3; k++ { // steam
			for j := 0; j < 6; j++ {
				if (j+cycle(el, 6, 6))%6 < 4 {
					cv.set(62+k*8+int(1.5*math.Sin(el*3+float64(j)/1.5+float64(k))), 42-j*2, true)
				}
			}
		}
	case "skateboard":
		x := -26 + el/activityLen*170
		jump := 0.0
		if x > 44 && x < 72 { // an ollie in the middle
			jump = 12 * math.Sin((x-44)/28*math.Pi)
		}
		lx, ly := int(x), int(30-jump)
		expr := ""
		if jump > 2 {
			expr = "happy"
		}
		miniLumi(cv, lx, ly, expr, 3)
		cv.fill(lx-3, ly+22, 28, 2, true) // the board
		circle(cv, lx+2, ly+26, 2, true)
		circle(cv, lx+20, ly+26, 2, true)
		for k := 0; k < 3; k++ { // speed lines
			cv.fill(lx-16-k*4, ly+6+k*5, 9, 1, true)
		}
		cv.fill(0, 59, oledW, 1, true)
	case "painting":
		// easel and canvas; the picture (sun and hills) appears stroke by stroke
		cx, cy, cw, ch := 72, 8, 40, 30
		cv.rect(cx, cy, cw, ch)
		line(cv, cx+6, cy+ch, cx+2, 62)
		line(cv, cx+cw-6, cy+ch, cx+cw-2, 62)
		line(cv, cx+cw/2, cy+ch, cx+cw/2, 62)
		reveal := cx + 2 + int(float64(cw-4)*math.Min(1, el/4.6))
		for x := cx + 2; x < reveal; x++ {
			hill := cy + ch - 6 - int(5*math.Sin(float64(x-cx)/6))
			cv.fill(x, hill, 1, cy+ch-1-hill, true)
		}
		if reveal > cx+28 {
			circle(cv, cx+30, cy+9, 4, true)
		}
		miniLumi(cv, 26, 30, blinkAt(el), 3)
		bx, by := reveal, cy+14+int(4*math.Sin(el*7))
		if el > 4.6 {
			bx, by = 60, 32
			cv.text(2, 2, "ta-da!", 1)
		}
		line(cv, 48, 38, bx, by) // brush
	case "juggling":
		cx := 64
		look := 0
		for k := 0; k < 3; k++ {
			p := math.Mod(el*1.1+float64(k)/3, 1)
			side := 1.0
			if int(el*1.1+float64(k)/3)%2 == 1 {
				side = -1
			}
			bx := float64(cx) + side*14*math.Cos(p*math.Pi)
			by := 34 - 26*math.Sin(p*math.Pi)
			circle(cv, int(bx), int(by), 2.5, true)
			if k == 0 {
				look = int(math.Round(2 * math.Cos(p*math.Pi) * side))
			}
		}
		miniLumi(cv, cx-11, 36, blinkAt(el), look)
		line(cv, cx-11, 44, cx-18, 38)
		line(cv, cx+11, 44, cx+18, 38)
	}
}

// smallTree: a finished tree for the forest row.
func smallTree(cv *canvas, x, ground int) {
	cv.fill(x, ground-6, 2, 6, true)
	circle(cv, x+1, ground-10, 4.5, true)
}

// drawGrowingTree: the tree of the current work phase grows with the countdown (seed → sprout
// → sapling → tree); this session's finished trees stand on the left.
func drawGrowingTree(cv *canvas, frac float64, trees int, t float64) {
	ground := 59
	cv.fill(0, ground, oledW, 1, true)
	for k := 0; k < min(trees, 5); k++ {
		smallTree(cv, 4+k*11, ground)
	}
	if trees > 5 {
		cv.text(4, 30, fmt.Sprintf("+%d", trees-5), 1)
	}
	x := 92
	sway := math.Sin(t*1.3) * 1.2
	switch {
	case frac < 0.08: // a seed in a little mound
		cv.rrect(x-6, ground-3, 13, 4, 2, true)
		cv.rrect(x-1, ground-6, 3, 3, 1, true)
	case frac < 0.25: // a sprout with two leaves
		h := 4 + int((frac-0.08)/0.17*8)
		cv.fill(x, ground-h, 1, h, true)
		cv.rrect(x-5+int(sway), ground-h-2, 5, 3, 1, true)
		cv.rrect(x+1+int(sway), ground-h-3, 5, 3, 1, true)
	default: // sapling → tree: the trunk thickens, the crown fills out
		g := smoothstep((frac - 0.25) / 0.75)
		h := 10 + int(18*g)
		w := 1 + int(2*g)
		cv.fill(x-w/2, ground-h, w+1, h, true)
		r := 4 + 11*g
		cx, cy := x+int(sway), ground-h-int(r*0.6)
		circle(cv, cx, cy, r, true)
		circle(cv, cx-int(r*0.6), cy+int(r*0.3), r*0.6, true)
		circle(cv, cx+int(r*0.6), cy+int(r*0.3), r*0.6, true)
		for k := 0; k < int(8*g); k++ { // leafy texture
			a, d := hash01(int64(k*13))*6.28, hash01(int64(k*29))*r*0.8
			cv.set(cx+int(d*math.Cos(a)), cy+int(d*math.Sin(a)), false)
		}
	}
	cv.text(2, 1, fmt.Sprintf("growing %d%%", int(frac*100)), 1)
}

// drawForest: the session's result — the trees popping up one by one, then the count and the
// record.
func drawForest(cv *canvas, trees int, record bool, best int, el float64) {
	ground := 44
	cv.fill(0, ground, oledW, 1, true)
	shown := min(trees, 1+int(el/0.35))
	n := min(shown, 10)
	if n > 0 {
		step := min(12, (oledW-8)/n)
		x0 := (oledW - step*n) / 2
		for k := 0; k < n; k++ {
			smallTree(cv, x0+k*step+step/2-1, ground)
		}
	} else if el > 0.5 {
		cv.rrect(58, ground-3, 13, 4, 2, true) // just a seed
	}
	msg := "No trees this time"
	if trees > 0 {
		msg = "You grew " + treesText(trees) + "!"
	}
	cv.text((oledW-textWidth(msg, 1))/2, 48, msg, 1)
	sub := fmt.Sprintf("Best: %s", treesText(best))
	if record && trees > 0 {
		sub = "New record!"
		if cycle(el, 3, 2) == 0 {
			for k := 0; k < 8; k++ { // confetti
				cv.fill(int(hash01(int64(k)+int64(el*3)*9)*124), int(hash01(int64(k*7)+int64(el*3)*5)*30), 2, 2, true)
			}
		}
	}
	cv.text((oledW-textWidth(sub, 1))/2, 57, sub, 1)
}
