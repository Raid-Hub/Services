package cheat_detection

import "testing"

func TestEmblemSignalFactor(t *testing.T) {
	tests := []struct {
		name    string
		weights map[uint32]float64
		worn    []uint32
		want    float64
	}{
		{"empty table adds nothing", nil, []uint32{1, 2}, 0},
		{"unlisted emblem adds nothing", map[uint32]float64{1: 0.02}, []uint32{2}, 0},
		{"a view row above the ceiling is clamped", map[uint32]float64{1: 0.5}, []uint32{1}, maxEmblemFactor},
		{"several listed emblems cannot exceed the ceiling", map[uint32]float64{1: 0.02, 2: 0.02}, []uint32{1, 2}, maxEmblemFactor},
		{"negative weights are ignored", map[uint32]float64{1: -0.5}, []uint32{1}, 0},
		{"no worn emblems adds nothing", map[uint32]float64{1: 0.02}, nil, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := NewEmblemSignal(tt.weights).Factor(tt.worn); got != tt.want {
				t.Fatalf("Factor() = %v, want %v", got, tt.want)
			}
		})
	}
}
