package main

import "testing"

func TestDanceable(t *testing.T) {
	cases := []struct {
		f    trackFeatures
		want bool
	}{
		{trackFeatures{OK: true, Tempo: 186, Dance: 0.679, Energy: 0.587}, true},  // Starboy
		{trackFeatures{OK: true, Tempo: 116, Dance: 0.79, Energy: 0.81}, true},    // Get Lucky
		{trackFeatures{OK: true, Tempo: 128, Dance: 0.431, Energy: 0.373}, false}, // Breathe
		{trackFeatures{OK: true, Tempo: 113, Dance: 0.37, Energy: 0.46}, false},   // Purple Rain
	}
	for _, c := range cases {
		if got := c.f.danceable(); got != c.want {
			t.Errorf("%+v: danceable=%v want %v", c.f, got, c.want)
		}
	}
}
