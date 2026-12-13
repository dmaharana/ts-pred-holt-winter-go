package hw

import (
	"math"
	"testing"
)

var airPassengers = []float64{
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

func TestFitAndForecast_AdditiveSynthetic(t *testing.T) {
	t.Parallel()

	m := 4
	season := []float64{-10, 5, 15, -10}
	vals := make([]float64, 24)
	for i := range vals {
		vals[i] = 50 + 2*float64(i) + season[i%m]
	}

	res, err := FitAndForecast(vals, Options{
		Seasonal:   ModeAdditive,
		Period:     m,
		Steps:      4,
		PI:         true,
		Confidence: []float64{0.80, 0.95},
	})
	if err != nil {
		t.Fatalf("FitAndForecast() error: %v", err)
	}

	if res.Mode != ModeAdditive {
		t.Errorf("Mode = %q, want additive", res.Mode)
	}
	if res.Metrics.RMSE > 1.0 {
		t.Errorf("RMSE = %v, want < 1.0 on noiseless additive series", res.Metrics.RMSE)
	}
	for h, fc := range res.Forecasts {
		expected := 50 + 2*float64(len(vals)+h) + season[(len(vals)+h)%m]
		if math.Abs(fc.Point-expected) > 1.5 {
			t.Errorf("step %d forecast = %.3f, want ~%.3f", h+1, fc.Point, expected)
		}
		b80 := fc.Intervals[0]
		b95 := fc.Intervals[1]
		if !(b95.Lower <= b80.Lower && b80.Lower <= fc.Point && fc.Point <= b80.Upper && b80.Upper <= b95.Upper) {
			t.Errorf("step %d invalid interval nesting: 80%%=%+v 95%%=%+v point=%v", h+1, b80, b95, fc.Point)
		}
	}
}

func TestFitAndForecast_AirPassengersAutoPicksMultiplicativeAndDeterministicPI(t *testing.T) {
	t.Parallel()

	opts := Options{
		Seasonal:   ModeAuto,
		Period:     0, // auto-detect 12
		Steps:      12,
		PI:         true,
		Confidence: []float64{0.80, 0.95},
		Seed:       42,
	}

	res1, err := FitAndForecast(airPassengers, opts)
	if err != nil {
		t.Fatalf("FitAndForecast() error: %v", err)
	}
	res2, err := FitAndForecast(airPassengers, opts)
	if err != nil {
		t.Fatalf("FitAndForecast() second run error: %v", err)
	}

	if res1.Period != 12 {
		t.Errorf("detected Period = %d, want 12", res1.Period)
	}
	if res1.Mode != ModeMultiplicative {
		t.Errorf("Mode = %q, want multiplicative for AirPassengers", res1.Mode)
	}
	if res1.Metrics.MAPE == nil || *res1.Metrics.MAPE > 6.0 {
		t.Errorf("MAPE = %v, want < 6%% on AirPassengers", res1.Metrics.MAPE)
	}

	for i := range res1.Forecasts {
		f1, f2 := res1.Forecasts[i], res2.Forecasts[i]
		if f1.Point != f2.Point {
			t.Fatalf("non-deterministic point forecast at %d", i)
		}
		if f1.Intervals[1] != f2.Intervals[1] {
			t.Fatalf("non-deterministic Monte Carlo PI at %d with same seed", i)
		}
		b80, b95 := f1.Intervals[0], f1.Intervals[1]
		if !(b95.Lower < b80.Lower && b80.Lower < f1.Point && f1.Point < b80.Upper && b80.Upper < b95.Upper) {
			t.Errorf("step %d invalid interval nesting: 80%%=%+v 95%%=%+v point=%v", i+1, b80, b95, f1.Point)
		}
	}
}

func TestFitAndForecast_AutoFallsBackToNoneWhenNonSeasonal(t *testing.T) {
	t.Parallel()

	vals := make([]float64, 30)
	for i := range vals {
		vals[i] = 10 + 3.0*float64(i)
	}

	res, err := FitAndForecast(vals, Options{
		Seasonal:   ModeAuto,
		Steps:      5,
		PI:         true,
		Confidence: []float64{0.95},
	})
	if err != nil {
		t.Fatalf("FitAndForecast(auto, linear) error: %v", err)
	}
	if res.Mode != ModeNone {
		t.Errorf("Mode = %q, want none", res.Mode)
	}
	if math.Abs(res.Forecasts[0].Point-100.0) > 1.0 {
		t.Errorf("step 1 forecast = %.3f, want ~100.0", res.Forecasts[0].Point)
	}

	// Default additive without period on non-seasonal series should error.
	if _, err := FitAndForecast(vals, Options{Seasonal: ModeAdditive, Steps: 5}); err == nil {
		t.Error("expected error for additive mode with no seasonal period detected")
	}
}

func TestFitAndForecast_ValidationAndManualOverrides(t *testing.T) {
	t.Parallel()

	// Reject non-positive values in multiplicative mode.
	nonPos := []float64{10, 12, 0, 14, 11, 13, 15, 16}
	if _, err := FitAndForecast(nonPos, Options{Seasonal: ModeMultiplicative, Period: 4, Steps: 2}); err == nil {
		t.Error("expected error for zero value in multiplicative mode")
	}

	// Reject N < 2*m across all modes when period is explicitly set.
	if _, err := FitAndForecast([]float64{1, 2, 3, 4, 5, 6}, Options{Seasonal: ModeAdditive, Period: 4, Steps: 2}); err == nil {
		t.Error("expected error when len(values) < 2*period")
	}
	if _, err := FitAndForecast([]float64{1, 2, 3, 4, 5, 6}, Options{Seasonal: ModeNone, Period: 4, Steps: 2}); err == nil {
		t.Error("expected error when len(values) < 2*period in none mode")
	}

	// Reject non-zero gamma with seasonal mode none.
	nonZeroGamma := 0.2
	if _, err := FitAndForecast([]float64{1, 2, 3, 4, 5, 6}, Options{Seasonal: ModeNone, Gamma: &nonZeroGamma, Steps: 2}); err == nil {
		t.Error("expected error when non-zero gamma is passed with none mode")
	}

	// Reject phi outside (0, 1].
	badPhi := 0.0
	if _, err := FitAndForecast([]float64{1, 2, 3, 4, 5, 6}, Options{Seasonal: ModeNone, Damped: true, Phi: &badPhi, Steps: 2}); err == nil {
		t.Error("expected error when phi <= 0")
	}

	// Reject lossSteps exceeding available residuals.
	if _, err := FitAndForecast([]float64{1, 2, 3, 4, 5}, Options{Seasonal: ModeNone, LossSteps: 5, Steps: 2}); err == nil {
		t.Error("expected error when lossSteps >= available residuals")
	}

	// Manual parameter overrides must be preserved.
	alpha := 0.25
	gamma := 0.35
	res, err := FitAndForecast(airPassengers, Options{
		Seasonal: ModeAdditive,
		Period:   12,
		Alpha:    &alpha,
		Gamma:    &gamma,
		Steps:    3,
	})
	if err != nil {
		t.Fatalf("FitAndForecast(overrides) error: %v", err)
	}
	if res.Alpha != alpha || res.Gamma != gamma {
		t.Errorf("got alpha=%.4f gamma=%.4f, want %.4f / %.4f", res.Alpha, res.Gamma, alpha, gamma)
	}

	// Zero values in additive mode skip zero rows in MAPE, or yield nil if all fitted targets are zero.
	zeros := make([]float64, 16)
	resZero, err := FitAndForecast(zeros, Options{Seasonal: ModeAdditive, Period: 4, Steps: 2})
	if err != nil {
		t.Fatalf("FitAndForecast(zeros) error: %v", err)
	}
	if resZero.Metrics.MAPE != nil {
		t.Errorf("MAPE on all-zero series = %v, want nil (N/A)", *resZero.Metrics.MAPE)
	}
}

func TestFitAndForecast_DampedTrendFlattensHorizonAndAutoOptimizesPhi(t *testing.T) {
	t.Parallel()

	vals := make([]float64, 24)
	for i := range vals {
		vals[i] = 10 + 2.0*float64(i)
	}

	undamped, err := FitAndForecast(vals, Options{
		Seasonal:   ModeNone,
		Steps:      10,
		PI:         true,
		Confidence: []float64{0.95},
	})
	if err != nil {
		t.Fatalf("undamped error: %v", err)
	}

	phi := 0.8
	damped, err := FitAndForecast(vals, Options{
		Seasonal:   ModeNone,
		Damped:     true,
		Phi:        &phi,
		Steps:      10,
		PI:         true,
		Confidence: []float64{0.95},
	})
	if err != nil {
		t.Fatalf("damped error: %v", err)
	}
	if !damped.Damped || damped.Phi != phi {
		t.Errorf("Damped/Phi = (%v, %v), want (true, 0.8)", damped.Damped, damped.Phi)
	}
	if damped.Forecasts[9].Point >= undamped.Forecasts[9].Point {
		t.Errorf("damped h=10 (%v) should be below undamped linear trend (%v)", damped.Forecasts[9].Point, undamped.Forecasts[9].Point)
	}

	// Auto-optimized damped trend on additive seasonal series with decelerating growth.
	m := 4
	season := []float64{-4, 2, 5, -3}
	curve := make([]float64, 24)
	for i := range curve {
		curve[i] = 50 + 15*math.Log1p(float64(i)) + season[i%m]
	}
	autoDamped, err := FitAndForecast(curve, Options{
		Seasonal: ModeAdditive,
		Period:   m,
		Damped:   true,
		Steps:    6,
	})
	if err != nil {
		t.Fatalf("autoDamped error: %v", err)
	}
	if !autoDamped.Damped || autoDamped.Phi <= 0 || autoDamped.Phi > 1 {
		t.Errorf("invalid auto-optimized damped phi: %v", autoDamped.Phi)
	}
}

func TestFitAndForecast_MultiStepHorizonOptimization(t *testing.T) {
	t.Parallel()

	m := 4
	season := []float64{-6, 3, 7, -4}
	vals := make([]float64, 32)
	for i := range vals {
		vals[i] = 40 + 1.2*float64(i) + season[i%m]
	}

	res, err := FitAndForecast(vals, Options{
		Seasonal:  ModeAdditive,
		Period:    m,
		Damped:    true,
		LossSteps: 4,
		Steps:     4,
	})
	if err != nil {
		t.Fatalf("FitAndForecast(LossSteps=4) error: %v", err)
	}
	if res.LossSteps != 4 {
		t.Errorf("LossSteps = %d, want 4", res.LossSteps)
	}
	if res.Metrics.RMSE > 1.0 {
		t.Errorf("RMSE = %v, want < 1.0 on noiseless additive series", res.Metrics.RMSE)
	}
}
