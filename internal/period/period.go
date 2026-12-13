// Package period detects repeating seasonal periods using detrended autocorrelation and periodogram analysis.
package period

import (
	"errors"
	"math"
)

// ErrNoSeasonalPeriod indicates no statistically significant seasonal cycle was detected.
var ErrNoSeasonalPeriod = errors.New("no significant seasonal period detected")

// Detect estimates the fundamental seasonal period m >= 2 from a chronological series.
// It detrends the series linearly, evaluates sample autocorrelation (ACF) and DFT
// periodogram power across candidate periods [2, n/2], and returns ErrNoSeasonalPeriod
// if no clear repeating cycle exists.
func Detect(values []float64) (int, error) {
	n := len(values)
	if n < 4 {
		return 0, ErrNoSeasonalPeriod
	}

	detrended, energy := linearDetrend(values)
	if energy <= 1e-12 {
		return 0, ErrNoSeasonalPeriod
	}

	maxLag := n / 2
	acf := computeACF(detrended, energy, maxLag)
	meanPower := spectralMeanPower(detrended)

	// Minimum significance threshold: Bartlett 95% bound (1.96/sqrt(n)), floored at 0.25.
	sigBound := max(0.25, 1.96/math.Sqrt(float64(n)))

	type candidate struct {
		lag   int
		acf   float64
		score float64
	}

	var candidates []candidate
	for k := 2; k <= maxLag; k++ {
		if acf[k] <= acf[k-1] {
			continue
		}
		if k < maxLag && acf[k] < acf[k+1] {
			continue
		}

		// Compensate standard ACF taper (n-k)/n when checking against the significance bound.
		taperAdj := acf[k] * float64(n) / float64(n-k)
		if taperAdj < sigBound || acf[k] < 0.20 {
			continue
		}

		power := periodPower(detrended, k)
		snr := 1.0
		if meanPower > 0 {
			snr = power / meanPower
		}
		if snr < 2.0 {
			continue
		}

		candidates = append(candidates, candidate{
			lag:   k,
			acf:   acf[k],
			score: acf[k] * math.Log1p(snr),
		})
	}

	if len(candidates) == 0 {
		return 0, ErrNoSeasonalPeriod
	}

	best := candidates[0]
	for _, c := range candidates[1:] {
		if c.score > best.score {
			best = c
		}
	}

	// Prefer the fundamental period over a harmonic multiple when both are strong peaks.
	for _, c := range candidates {
		if c.lag < best.lag && best.lag%c.lag == 0 && c.acf >= 0.75*best.acf {
			return c.lag, nil
		}
	}

	return best.lag, nil
}

func linearDetrend(values []float64) ([]float64, float64) {
	n := float64(len(values))
	meanX := (n - 1) / 2.0
	var sumY float64
	for _, v := range values {
		sumY += v
	}
	meanY := sumY / n

	var num, den float64
	for i, v := range values {
		dx := float64(i) - meanX
		num += dx * (v - meanY)
		den += dx * dx
	}

	slope := 0.0
	if den > 0 {
		slope = num / den
	}
	intercept := meanY - slope*meanX

	res := make([]float64, len(values))
	var resMean float64
	for i, v := range values {
		res[i] = v - (intercept + slope*float64(i))
		resMean += res[i]
	}
	resMean /= n

	var energy float64
	for i := range res {
		res[i] -= resMean
		energy += res[i] * res[i]
	}
	return res, energy
}

func computeACF(detrended []float64, energy float64, maxLag int) []float64 {
	n := len(detrended)
	acf := make([]float64, maxLag+1)
	acf[0] = 1.0
	for k := 1; k <= maxLag; k++ {
		var sum float64
		for i := k; i < n; i++ {
			sum += detrended[i] * detrended[i-k]
		}
		acf[k] = sum / energy
	}
	return acf
}

func periodPower(detrended []float64, period int) float64 {
	return dftPower(detrended, 2*math.Pi/float64(period))
}

func spectralMeanPower(detrended []float64) float64 {
	n := len(detrended)
	half := n / 2
	if half == 0 {
		return 0
	}
	var total float64
	for j := 1; j <= half; j++ {
		total += dftPower(detrended, 2*math.Pi*float64(j)/float64(n))
	}
	return total / float64(half)
}

func dftPower(detrended []float64, omega float64) float64 {
	var re, im float64
	for t, x := range detrended {
		angle := omega * float64(t)
		re += x * math.Cos(angle)
		im -= x * math.Sin(angle)
	}
	return (re*re + im*im) / float64(len(detrended))
}
