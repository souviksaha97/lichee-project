package main

// glider moves a bulb's colour toward a target a limited step at a time. Tapo bulbs can't
// fade by themselves (every command is an instant jump), so effects send many small steps
// instead of a few big ones. Each step covers a share of the remaining distance (easing in
// and out) but never more than the limits; hue goes the short way round the colour wheel,
// and brightness steps are relative, since 1% looks much bigger at 5% than at 30%.

import "math"

type glider struct {
	h, s, b float64
	ok      bool
}

func clampF(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

// toward returns the next step. share: fraction of the remaining distance per step (0..1);
// maxH (degrees), maxS (points) and maxBRel (fraction of the current brightness, at least 1%)
// cap each step.
func (g *glider) toward(h, s, b, share, maxH, maxS, maxBRel float64) (int, int, int) {
	if !g.ok {
		g.h, g.s, g.b, g.ok = h, s, b, true
	} else {
		dh := math.Mod(h-g.h+540, 360) - 180
		g.h = math.Mod(g.h+clampF(dh*share, -maxH, maxH)+360, 360)
		g.s += clampF((s-g.s)*share, -maxS, maxS)
		mb := math.Max(1, g.b*maxBRel)
		g.b += clampF((b-g.b)*share, -mb, mb)
	}
	return int(math.Round(g.h)) % 360, int(math.Round(g.s)), max(1, int(math.Round(g.b)))
}
