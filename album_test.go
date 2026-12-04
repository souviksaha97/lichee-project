package main

import (
	"image"
	"image/color"
	"testing"
)

func TestAlbumColours(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			switch {
			case y < 8: // white border should be ignored
				img.Set(x, y, color.RGBA{250, 250, 250, 255})
			case x < 40:
				img.Set(x, y, color.RGBA{220, 30, 30, 255}) // red, dominant
			default:
				img.Set(x, y, color.RGBA{30, 60, 220, 255}) // blue, secondary
			}
		}
	}
	a, b := albumColours(img)
	if a.H > 15 || b.H < 210 || b.H > 240 {
		t.Fatalf("got %+v %+v", a, b)
	}
	gray := image.NewGray(image.Rect(0, 0, 8, 8))
	if a, b := albumColours(gray); a != (hs{30, 60}) || b != a {
		t.Fatalf("monochrome: %+v %+v", a, b)
	}
}
