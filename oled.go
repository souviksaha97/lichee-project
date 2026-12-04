package main

// SSD1306 128×64 OLED on I2C (/dev/i2c-0, address 0x3C): a tiny driver and a 1-bit canvas.

import (
	"errors"
	"math"
	"os"
	"syscall"
)

const (
	oledW = 128
	oledH = 64
)

type canvas struct{ px [oledW * oledH / 8]byte } // SSD1306 layout: 8 pages of 128 columns, bit 0 = top

func (c *canvas) clear() { c.px = [len(c.px)]byte{} }

func (c *canvas) set(x, y int, on bool) {
	if x < 0 || y < 0 || x >= oledW || y >= oledH {
		return
	}
	i, bit := (y/8)*oledW+x, byte(1)<<(y%8)
	if on {
		c.px[i] |= bit
	} else {
		c.px[i] &^= bit
	}
}

func (c *canvas) get(x, y int) bool {
	if x < 0 || y < 0 || x >= oledW || y >= oledH {
		return false
	}
	return c.px[(y/8)*oledW+x]&(1<<(y%8)) != 0
}

func (c *canvas) fill(x, y, w, h int, on bool) {
	for j := y; j < y+h; j++ {
		for i := x; i < x+w; i++ {
			c.set(i, j, on)
		}
	}
}

// rrect: filled rectangle with corners cut by r (cheap rounded look).
func (c *canvas) rrect(x, y, w, h, r int, on bool) {
	for j := 0; j < h; j++ {
		for i := 0; i < w; i++ {
			dx, dy := min(i, w-1-i), min(j, h-1-j)
			if dx < r && dy < r && (r-dx)*(r-dx)+(r-dy)*(r-dy) > r*r+1 {
				continue
			}
			c.set(x+i, y+j, on)
		}
	}
}

func (c *canvas) rect(x, y, w, h int) {
	c.fill(x, y, w, 1, true)
	c.fill(x, y+h-1, w, 1, true)
	c.fill(x, y, 1, h, true)
	c.fill(x+w-1, y, 1, h, true)
}

func (c *canvas) invert() {
	for i := range c.px {
		c.px[i] = ^c.px[i]
	}
}

// text draws 5×7 characters scaled by s; returns the x after the text.
func (c *canvas) text(x, y int, s string, scale int) int {
	for _, r := range s {
		g, ok := font5x7[r]
		if !ok {
			g = font5x7['?']
		}
		for col := 0; col < 5; col++ {
			for row := 0; row < 7; row++ {
				if g[col]&(1<<row) != 0 {
					c.fill(x+col*scale, y+row*scale, scale, scale, true)
				}
			}
		}
		x += 6 * scale
	}
	return x
}

func textWidth(s string, scale int) int {
	n := 0
	for range s {
		n++
	}
	if n == 0 {
		return 0
	}
	return n*6*scale - scale
}

// ---------- 7-segment style big digits ----------

var segs = map[rune]string{ // segments a b c d e f g
	'0': "abcdef", '1': "bc", '2': "abged", '3': "abgcd", '4': "fgbc",
	'5': "afgcd", '6': "afgedc", '7': "abc", '8': "abcdefg", '9': "abcdfg", '-': "g", ' ': "",
}

// digit draws a w×h seven-segment digit with bar thickness t.
func (c *canvas) digit(x, y, w, h, t int, d rune) {
	half := h / 2
	on := map[byte]bool{}
	for _, s := range []byte(segs[d]) {
		on[s] = true
	}
	r := max(1, t/2)
	if on['a'] {
		c.rrect(x+1, y, w-2, t, r, true)
	}
	if on['g'] {
		c.rrect(x+1, y+half-t/2, w-2, t, r, true)
	}
	if on['d'] {
		c.rrect(x+1, y+h-t, w-2, t, r, true)
	}
	if on['f'] {
		c.rrect(x, y+1, t, half, r, true)
	}
	if on['b'] {
		c.rrect(x+w-t, y+1, t, half, r, true)
	}
	if on['e'] {
		c.rrect(x, y+half, t, h-half-1, r, true)
	}
	if on['c'] {
		c.rrect(x+w-t, y+half, t, h-half-1, r, true)
	}
}

// ---------- the panel ----------

type oled struct {
	f      *os.File
	last   [oledW * oledH / 8]byte
	synced bool
	on     bool
	level  byte
}

const i2cSlave = 0x0703

func openOLED(bus string, addr int) (*oled, error) {
	f, err := os.OpenFile(bus, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), i2cSlave, uintptr(addr)); e != 0 {
		f.Close()
		return nil, e
	}
	o := &oled{f: f}
	init := []byte{
		0xAE,       // display off
		0xD5, 0x80, // clock
		0xA8, 0x3F, // 64 rows
		0xD3, 0x00, // no offset
		0x40,       // start line 0
		0x8D, 0x14, // charge pump on
		0x20, 0x00, // horizontal addressing
		0xA1, 0xC8, // flip to normal orientation
		0xDA, 0x12, // COM pins
		0x81, 0x8F, // contrast
		0xD9, 0xF1, // pre-charge
		0xDB, 0x40, // VCOMH
		0xA4, 0xA6, // follow RAM, not inverted
	}
	if err := o.cmd(init...); err != nil {
		f.Close()
		return nil, err
	}
	o.level = 0x8F
	return o, nil
}

func (o *oled) cmd(b ...byte) error {
	_, err := o.f.Write(append([]byte{0x00}, b...))
	return err
}

// show sends the canvas if it changed.
func (o *oled) show(c *canvas) error {
	if o.synced && c.px == o.last {
		return nil
	}
	if err := o.cmd(0x21, 0, oledW-1, 0x22, 0, oledH/8-1); err != nil {
		return err
	}
	buf := make([]byte, 0, len(c.px)+1)
	buf = append(buf, 0x40)
	buf = append(buf, c.px[:]...)
	if _, err := o.f.Write(buf); err != nil {
		o.synced = false
		return err
	}
	o.last, o.synced = c.px, true
	return nil
}

func (o *oled) power(on bool) error {
	if on == o.on {
		return nil
	}
	o.on = on
	if on {
		return o.cmd(0xAF)
	}
	return o.cmd(0xAE)
}

func (o *oled) contrast(v byte) error {
	if v == o.level {
		return nil
	}
	o.level = v
	return o.cmd(0x81, v)
}

var errNoDisplay = errors.New("no display")

// cycle returns which of n steps an animation running at rate steps/second is on, for a time
// t in seconds. Done in floating point: the board's int is 32-bit, and t*rate of a Unix time
// overflows it (negative indexes crashed the display).
func cycle(t, rate float64, n int) int {
	return int(math.Mod(math.Mod(t*rate, float64(n))+float64(n), float64(n)))
}
