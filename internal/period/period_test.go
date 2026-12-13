package period

import (
	"errors"
	"math"
	"testing"
)

func TestDetect_AirPassengers(t *testing.T) {
	t.Parallel()

	// Classic Box & Jenkins AirPassengers monthly dataset (1949-1960, m = 12).
	ap := []float64{
		112, 118, 132, 129, 121, 135, 148, 148, 136, 119, 104, 118,
		115, 126, 141, 135, 125, 149, 170, 170, 158, 133, 114, 140,
		145, 150, 178, 163, 172, 178, 199, 199, 184, 162, 146, 166,
		171, 180, 193, 181, 183, 218, 230, 242, 209, 191, 172, 194,
		196, 196, 236, 235, 229, 243, 264, 272, 237, 211, 180, 201,
		204, 188, 235, 227, 234, 264, 302, 293, 259, 229, 203, 229,
		242, 233, 267, 269, 270, 315, 364, 347, 312, 274, 237, 278,
		284, 277, 317, 313, 318, 374, 413, 405, 355, 306, 271, 306,
		315, 301, 356, 348, 355, 422, 465, 467, 404, 347, 305, 336,
		340, 318, 362, 348, 363, 435, 491, 505, 404, 359, 310, 337,
		360, 342, 406, 396, 420, 472, 548, 559, 463, 407, 362, 405,
		417, 391, 419, 461, 472, 535, 622, 606, 508, 461, 390, 432,
	}

	got, err := Detect(ap)
	if err != nil {
		t.Fatalf("Detect(AirPassengers) unexpected error: %v", err)
	}
	if got != 12 {
		t.Errorf("Detect(AirPassengers) = %d, want 12", got)
	}
}

func TestDetect_SyntheticPeriods(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		n      int
		period int
		trend  float64
	}{
		{name: "weekly non-integer cycle count", n: 50, period: 7, trend: 0.5},
		{name: "hourly daily cycle with strong trend", n: 96, period: 24, trend: 1.5},
		{name: "quarterly cycle", n: 40, period: 4, trend: 2.0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			vals := make([]float64, tt.n)
			for i := range tt.n {
				phase := 2 * math.Pi * float64(i) / float64(tt.period)
				vals[i] = 100 + tt.trend*float64(i) + 20*math.Sin(phase)
			}

			got, err := Detect(vals)
			if err != nil {
				t.Fatalf("Detect() unexpected error: %v", err)
			}
			if got != tt.period {
				t.Errorf("Detect() = %d, want %d", got, tt.period)
			}
		})
	}
}

func TestDetect_NoSeasonalityErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		vals []float64
	}{
		{
			name: "pure linear trend",
			vals: func() []float64 {
				v := make([]float64, 40)
				for i := range v {
					v[i] = 10 + 2.5*float64(i)
				}
				return v
			}(),
		},
		{
			name: "constant series",
			vals: []float64{5, 5, 5, 5, 5, 5, 5, 5, 5, 5},
		},
		{
			name: "too short",
			vals: []float64{1, 2, 3},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := Detect(tt.vals)
			if !errors.Is(err, ErrNoSeasonalPeriod) {
				t.Fatalf("expected ErrNoSeasonalPeriod, got %v", err)
			}
		})
	}
}
