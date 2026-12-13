// Package hw implements Holt-Winters additive, multiplicative, and double exponential smoothing.
package hw

import (
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"sort"

	"ts-pred-holt-winter/internal/period"
)

// SeasonalityMode identifies the structural form of seasonal variation.
type SeasonalityMode string

const (
	// ModeAdditive models seasonal swings with constant magnitude.
	ModeAdditive SeasonalityMode = "additive"
	// ModeMultiplicative models seasonal swings proportional to the series level.
	ModeMultiplicative SeasonalityMode = "multiplicative"
	// ModeNone models linear trend without seasonality (double exponential smoothing).
	ModeNone SeasonalityMode = "none"
	// ModeAuto automatically selects between additive, multiplicative, and none.
	ModeAuto SeasonalityMode = "auto"
)

// Options configures model selection, smoothing overrides, and forecasting.
type Options struct {
	Seasonal   SeasonalityMode
	Period     int
	Damped     bool
	LossSteps  int
	Alpha      *float64
	Beta       *float64
	Gamma      *float64
	Phi        *float64
	Steps      int
	PI         bool
	Confidence []float64
	Seed       uint64
}

// Interval represents upper and lower Prediction Interval bounds at a confidence level.
type Interval struct {
	Confidence float64
	Lower      float64
	Upper      float64
}

// PointForecast holds a single future Point Forecast and optional Prediction Intervals.
type PointForecast struct {
	Step      int
	Point     float64
	Intervals []Interval
}

// FittedValue holds an in-sample one-step-ahead Fitted Value and its Residual.
type FittedValue struct {
	Index    int
	Observed float64
	Fitted   float64
	Residual float64
}

// Metrics summarizes in-sample accuracy. MAPE is nil when no fitted target is non-zero.
type Metrics struct {
	SSE  float64
	RMSE float64
	MAE  float64
	MAPE *float64
}

// Result contains the fitted parameters, metrics, historical fits, and future forecasts.
type Result struct {
	Mode      SeasonalityMode
	Period    int
	Damped    bool
	LossSteps int
	Alpha     float64
	Beta      float64
	Gamma     float64
	Phi       float64
	Metrics   Metrics
	Fitted    []FittedValue
	Forecasts []PointForecast
}

type fitState struct {
	mode         SeasonalityMode
	period       int
	damped       bool
	lossSteps    int
	alpha        float64
	beta         float64
	gamma        float64
	phi          float64
	level        float64
	trend        float64
	season       []float64
	sse          float64
	optSSE       float64
	fitted       []FittedValue
	relResiduals []float64
}

// FitAndForecast fits a Holt-Winters (or double exponential) model and forecasts future steps.
func FitAndForecast(values []float64, opts Options) (*Result, error) {
	if opts.Steps <= 0 {
		return nil, fmt.Errorf("steps must be > 0, got %d", opts.Steps)
	}
	if opts.Phi != nil && (*opts.Phi <= 0 || *opts.Phi > 1) {
		return nil, fmt.Errorf("phi must be in (0, 1], got %g", *opts.Phi)
	}
	if opts.LossSteps < 0 {
		return nil, fmt.Errorf("loss_steps must be >= 1, got %d", opts.LossSteps)
	}
	if opts.LossSteps == 0 {
		opts.LossSteps = 1
	}
	if len(values) < 2 {
		return nil, fmt.Errorf("need at least 2 observations, got %d", len(values))
	}

	mode := opts.Seasonal
	if mode == "" {
		mode = ModeAdditive
	}

	if opts.Period > 0 && len(values) < 2*opts.Period {
		return nil, fmt.Errorf("need at least 2 seasonal periods (%d observations) for period %d, got %d", 2*opts.Period, opts.Period, len(values))
	}

	m := opts.Period
	if mode == ModeNone {
		if opts.Gamma != nil && *opts.Gamma != 0 {
			return nil, errors.New("gamma cannot be non-zero when seasonal mode is 'none'")
		}
		m = 0
	} else if m == 0 {
		detected, err := period.Detect(values)
		if err != nil {
			if errors.Is(err, period.ErrNoSeasonalPeriod) {
				if mode == ModeAuto {
					mode = ModeNone
					m = 0
				} else {
					return nil, fmt.Errorf("%w (specify --period explicitly, or use --seasonal auto / --seasonal none)", err)
				}
			} else {
				return nil, err
			}
		} else {
			m = detected
		}
	}

	if mode == ModeAuto {
		return fitAuto(values, m, opts)
	}

	if err := validateSeriesForMode(values, mode, m); err != nil {
		return nil, err
	}

	state, err := fitSingle(values, mode, m, opts)
	if err != nil {
		return nil, err
	}
	return buildResult(state, opts), nil
}

func fitAuto(values []float64, m int, opts Options) (*Result, error) {
	if err := validateSeriesForMode(values, ModeAdditive, m); err != nil {
		return nil, err
	}

	best, err := fitSingle(values, ModeAdditive, m, opts)
	if err != nil {
		return nil, err
	}

	if allPositive(values) {
		mult, err := fitSingle(values, ModeMultiplicative, m, opts)
		if err == nil && mult.optSSE < best.optSSE {
			best = mult
		}
	}

	return buildResult(best, opts), nil
}

func validateSeriesForMode(values []float64, mode SeasonalityMode, m int) error {
	switch mode {
	case ModeNone:
		if len(values) < 2 {
			return fmt.Errorf("double exponential smoothing requires at least 2 observations, got %d", len(values))
		}
	case ModeAdditive, ModeMultiplicative:
		if m < 2 {
			return fmt.Errorf("seasonal period must be >= 2, got %d", m)
		}
		if len(values) < 2*m {
			return fmt.Errorf("need at least 2 seasonal periods (%d observations) for period %d, got %d", 2*m, m, len(values))
		}
		if mode == ModeMultiplicative && !allPositive(values) {
			return errors.New("multiplicative seasonality requires all observations > 0")
		}
	default:
		return fmt.Errorf("unknown seasonality mode %q", mode)
	}
	return nil
}

func fitSingle(values []float64, mode SeasonalityMode, m int, opts Options) (*fitState, error) {
	lossSteps := opts.LossSteps
	if lossSteps <= 0 {
		lossSteps = 1
	}
	startIdx := 1
	if mode != ModeNone {
		startIdx = m
	}
	if lossSteps > 1 && startIdx+lossSteps >= len(values) {
		return nil, fmt.Errorf("loss_steps (%d) must be less than available training residuals (%d)", lossSteps, len(values)-startIdx)
	}

	var initLevel, initTrend float64
	var initSeason []float64

	if mode == ModeNone {
		initLevel = values[0]
		initTrend = values[1] - values[0]
	} else {
		initLevel, initTrend, initSeason = initSeasonalStates(values, mode, m)
	}

	damped := opts.Damped || opts.Phi != nil
	fixed := [4]*float64{opts.Alpha, opts.Beta, opts.Gamma, opts.Phi}
	if mode == ModeNone {
		zero := 0.0
		fixed[2] = &zero
	}
	if !damped {
		one := 1.0
		fixed[3] = &one
	}

	freeIndices := make([]int, 0, 4)
	for i, f := range fixed {
		if f == nil {
			freeIndices = append(freeIndices, i)
		}
	}

	unpack := func(x []float64) (float64, float64, float64, float64) {
		var p [4]float64
		for i, f := range fixed {
			if f != nil {
				p[i] = *f
			}
		}
		for idx, freePos := range freeIndices {
			if freePos == 3 {
				// Map optimizer coordinate [0, 1] into practical damping range [0.5, 1.0].
				p[freePos] = 0.5 + 0.5*x[idx]
			} else {
				p[freePos] = x[idx]
			}
		}
		return p[0], p[1], p[2], p[3]
	}

	var alpha, beta, gamma, phi float64
	if len(freeIndices) == 0 {
		alpha, beta, gamma, phi = unpack(nil)
	} else {
		starts := buildStarts(freeIndices)
		best := nelderMeadBox(func(x []float64) float64 {
			a, b, g, ph := unpack(x)
			st := runHoltWinters(values, mode, m, damped, lossSteps, a, b, g, ph, initLevel, initTrend, initSeason, false)
			return st.optSSE
		}, starts, 250)
		alpha, beta, gamma, phi = unpack(best)
	}

	finalState := runHoltWinters(values, mode, m, damped, lossSteps, alpha, beta, gamma, phi, initLevel, initTrend, initSeason, true)
	return finalState, nil
}

func buildStarts(freeIndices []int) [][]float64 {
	seeds := [][4]float64{
		{0.2, 0.1, 0.1, 0.8},
		{0.5, 0.1, 0.2, 0.9},
		{0.8, 0.1, 0.1, 0.6},
		{0.3, 0.05, 0.4, 0.95},
	}
	starts := make([][]float64, len(seeds))
	for i, s := range seeds {
		v := make([]float64, len(freeIndices))
		for j, pos := range freeIndices {
			v[j] = s[pos]
		}
		starts[i] = v
	}
	return starts
}

// initSeasonalStates mirrors R's stats::HoltWinters classical decomposition on the first two periods.
func initSeasonalStates(values []float64, mode SeasonalityMode, m int) (float64, float64, []float64) {
	span := 2 * m
	initObs := values[:span]

	// Centered moving average of order m on the first 2*m observations.
	type trendPt struct {
		idx int
		val float64
	}
	var trendPts []trendPt
	if m%2 == 1 {
		half := m / 2
		for t := half; t < span-half; t++ {
			var sum float64
			for j := -half; j <= half; j++ {
				sum += initObs[t+j]
			}
			trendPts = append(trendPts, trendPt{idx: t, val: sum / float64(m)})
		}
	} else {
		half := m / 2
		for t := half; t < span-half; t++ {
			sum := 0.5*initObs[t-half] + 0.5*initObs[t+half]
			for j := -half + 1; j <= half-1; j++ {
				sum += initObs[t+j]
			}
			trendPts = append(trendPts, trendPt{idx: t, val: sum / float64(m)})
		}
	}

	// OLS slope and intercept across trend points; level starts at end of first cycle (index m-1).
	var sumX, sumY float64
	for _, pt := range trendPts {
		sumX += float64(pt.idx)
		sumY += pt.val
	}
	meanX := sumX / float64(len(trendPts))
	meanY := sumY / float64(len(trendPts))

	var num, den float64
	for _, pt := range trendPts {
		dx := float64(pt.idx) - meanX
		num += dx * (pt.val - meanY)
		den += dx * dx
	}
	slope := 0.0
	if den > 0 {
		slope = num / den
	}
	intercept := meanY - slope*meanX
	initLevel := intercept + slope*float64(m-1)

	// Guard against extrapolated trend <= 0 on strictly positive multiplicative series.
	if mode == ModeMultiplicative && initLevel <= 0 {
		p1 := mean(values[:m])
		p2 := mean(values[m : 2*m])
		slope = (p2 - p1) / float64(m)
		intercept = p1 - slope*float64(m-1)/2.0
		initLevel = p1 + slope*float64(m-1)/2.0
	}

	// Estimate seasonal indices by averaging detrended values across the first two seasonal periods.
	season := make([]float64, m)
	counts := make([]int, m)
	for t := range span {
		tr := intercept + slope*float64(t)
		sIdx := t % m
		if mode == ModeMultiplicative {
			if tr <= 0 {
				tr = mean(values[:span])
			}
			season[sIdx] += initObs[t] / tr
		} else {
			season[sIdx] += initObs[t] - tr
		}
		counts[sIdx]++
	}

	var sMean float64
	for i := range m {
		if counts[i] > 0 {
			season[i] /= float64(counts[i])
		}
		sMean += season[i]
	}
	sMean /= float64(m)

	for i := range m {
		if mode == ModeMultiplicative {
			if sMean > 0 {
				season[i] /= sMean
			}
			if season[i] <= 0 {
				season[i] = 1.0
			}
		} else {
			season[i] -= sMean
		}
	}

	return initLevel, slope, season
}

func runHoltWinters(
	values []float64,
	mode SeasonalityMode,
	m int,
	damped bool,
	lossSteps int,
	alpha float64,
	beta float64,
	gamma float64,
	phi float64,
	initLevel float64,
	initTrend float64,
	initSeason []float64,
	keepHistory bool,
) *fitState {
	n := len(values)
	level := initLevel
	trend := initTrend

	var seasons []float64
	startIdx := 1
	if mode != ModeNone {
		startIdx = m
		seasons = make([]float64, n)
		copy(seasons[:m], initSeason)
	}

	var fitted []FittedValue
	var relResiduals []float64
	if keepHistory {
		fitted = make([]FittedValue, 0, n-startIdx)
		relResiduals = make([]float64, 0, n-startIdx)
	}

	var sse, optSSE float64
	for t := startIdx; t < n; t++ {
		var yhat float64
		dampedTrend := phi * trend
		switch mode {
		case ModeNone:
			yhat = level + dampedTrend
			nextLevel := alpha*values[t] + (1-alpha)*(level+dampedTrend)
			nextTrend := beta*(nextLevel-level) + (1-beta)*dampedTrend
			level = nextLevel
			trend = nextTrend
		case ModeAdditive:
			sPrev := seasons[t-m]
			yhat = level + dampedTrend + sPrev
			nextLevel := alpha*(values[t]-sPrev) + (1-alpha)*(level+dampedTrend)
			nextTrend := beta*(nextLevel-level) + (1-beta)*dampedTrend
			seasons[t] = gamma*(values[t]-nextLevel) + (1-gamma)*sPrev
			level = nextLevel
			trend = nextTrend
		case ModeMultiplicative:
			sPrev := seasons[t-m]
			yhat = (level + dampedTrend) * sPrev
			level, trend, seasons[t] = multiplicativeStep(level, trend, sPrev, values[t], alpha, beta, gamma, phi)
		}

		residual := values[t] - yhat
		sse += residual * residual

		if lossSteps > 1 && t+lossSteps < n {
			optSSE += multiStepOriginSSE(values, mode, m, t, lossSteps, level, trend, phi, seasons)
		}

		if keepHistory {
			fitted = append(fitted, FittedValue{
				Index:    t,
				Observed: values[t],
				Fitted:   yhat,
				Residual: residual,
			})
			if mode == ModeMultiplicative && yhat > 0 {
				relResiduals = append(relResiduals, residual/yhat)
			}
		}
	}

	if lossSteps <= 1 {
		optSSE = sse
	}

	var finalSeason []float64
	if mode != ModeNone {
		finalSeason = make([]float64, m)
		copy(finalSeason, seasons[n-m:n])
	}

	return &fitState{
		mode:         mode,
		period:       m,
		damped:       damped,
		lossSteps:    lossSteps,
		alpha:        alpha,
		beta:         beta,
		gamma:        gamma,
		phi:          phi,
		level:        level,
		trend:        trend,
		season:       finalSeason,
		sse:          sse,
		optSSE:       optSSE,
		fitted:       fitted,
		relResiduals: relResiduals,
	}
}

func multiStepOriginSSE(
	values []float64,
	mode SeasonalityMode,
	m int,
	t int,
	lossSteps int,
	level float64,
	trend float64,
	phi float64,
	seasons []float64,
) float64 {
	var sum float64
	phiPow := 1.0
	phiSum := 0.0
	for h := 1; h <= lossSteps; h++ {
		phiPow *= phi
		phiSum += phiPow
		var pred float64
		switch mode {
		case ModeNone:
			pred = level + phiSum*trend
		case ModeAdditive:
			s := seasons[t-m+1+((h-1)%m)]
			pred = level + phiSum*trend + s
		case ModeMultiplicative:
			s := seasons[t-m+1+((h-1)%m)]
			pred = (level + phiSum*trend) * s
		}
		diff := values[t+h] - pred
		sum += diff * diff
	}
	return sum
}

func multiplicativeStep(level, trend, sPrev, y, alpha, beta, gamma, phi float64) (float64, float64, float64) {
	if math.Abs(sPrev) < 1e-12 {
		sPrev = 1e-12
	}
	dampedTrend := phi * trend
	nextLevel := alpha*(y/sPrev) + (1-alpha)*(level+dampedTrend)
	nextTrend := beta*(nextLevel-level) + (1-beta)*dampedTrend
	denom := nextLevel
	if math.Abs(denom) < 1e-12 {
		denom = 1e-12
	}
	nextSeason := gamma*(y/denom) + (1-gamma)*sPrev
	return nextLevel, nextTrend, nextSeason
}

func buildResult(st *fitState, opts Options) *Result {
	metrics := computeMetrics(st.sse, st.fitted)
	forecasts := generateForecasts(st, metrics.RMSE, opts)

	return &Result{
		Mode:      st.mode,
		Period:    st.period,
		Damped:    st.damped,
		LossSteps: st.lossSteps,
		Alpha:     st.alpha,
		Beta:      st.beta,
		Gamma:     st.gamma,
		Phi:       st.phi,
		Metrics:   metrics,
		Fitted:    st.fitted,
		Forecasts: forecasts,
	}
}

func computeMetrics(sse float64, fitted []FittedValue) Metrics {
	n := float64(len(fitted))
	if n == 0 {
		return Metrics{}
	}

	var absSum, pctSum float64
	nonZeroCount := 0
	for _, fp := range fitted {
		absErr := math.Abs(fp.Residual)
		absSum += absErr
		if fp.Observed != 0 {
			pctSum += (absErr / math.Abs(fp.Observed)) * 100.0
			nonZeroCount++
		}
	}

	var mape *float64
	if nonZeroCount > 0 {
		v := pctSum / float64(nonZeroCount)
		mape = &v
	}

	return Metrics{
		SSE:  sse,
		RMSE: math.Sqrt(sse / n),
		MAE:  absSum / n,
		MAPE: mape,
	}
}

func generateForecasts(st *fitState, sigma float64, opts Options) []PointForecast {
	forecasts := make([]PointForecast, opts.Steps)
	phiSum := 0.0
	phiPow := 1.0
	for h := 1; h <= opts.Steps; h++ {
		phiPow *= st.phi
		phiSum += phiPow
		var point float64
		switch st.mode {
		case ModeNone:
			point = st.level + phiSum*st.trend
		case ModeAdditive:
			point = st.level + phiSum*st.trend + st.season[(h-1)%st.period]
		case ModeMultiplicative:
			point = (st.level + phiSum*st.trend) * st.season[(h-1)%st.period]
		}
		forecasts[h-1] = PointForecast{
			Step:  h,
			Point: point,
		}
	}

	if !opts.PI || len(opts.Confidence) == 0 {
		return forecasts
	}

	if st.mode == ModeMultiplicative {
		applyMultiplicativePI(forecasts, st, opts.Confidence, opts.Seed)
	} else {
		applyAnalyticalPI(forecasts, st, sigma, opts.Confidence)
	}

	return forecasts
}

func applyAnalyticalPI(forecasts []PointForecast, st *fitState, sigma float64, confidence []float64) {
	// Multi-step variance weights psi_j derived from the damped additive/linear smoothing equations.
	cumPsiSq := 1.0
	phiSum := 0.0
	phiPow := 1.0
	for i := range forecasts {
		h := i + 1
		if h > 1 {
			j := h - 1
			phiPow *= st.phi
			phiSum += phiPow
			psi := st.alpha * (1 + st.beta*phiSum)
			if st.period > 0 && j%st.period == 0 {
				psi += st.gamma * (1 - st.alpha)
			}
			cumPsiSq += psi * psi
		}
		se := sigma * math.Sqrt(cumPsiSq)
		intervals := make([]Interval, len(confidence))
		for cIdx, conf := range confidence {
			z := invNormCDF((1 + conf) / 2)
			intervals[cIdx] = Interval{
				Confidence: conf,
				Lower:      forecasts[i].Point - z*se,
				Upper:      forecasts[i].Point + z*se,
			}
		}
		forecasts[i].Intervals = intervals
	}
}

func applyMultiplicativePI(
	forecasts []PointForecast,
	st *fitState,
	confidence []float64,
	seed uint64,
) {
	const numSims = 2000
	steps := len(forecasts)
	if len(st.relResiduals) == 0 {
		for i := range forecasts {
			intervals := make([]Interval, len(confidence))
			for cIdx, conf := range confidence {
				intervals[cIdx] = Interval{
					Confidence: conf,
					Lower:      forecasts[i].Point,
					Upper:      forecasts[i].Point,
				}
			}
			forecasts[i].Intervals = intervals
		}
		return
	}

	rng := rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))
	paths := make([][]float64, steps)
	for h := range steps {
		paths[h] = make([]float64, numSims)
	}

	m := st.period
	seasonBuf := make([]float64, m)
	for sim := range numSims {
		level := st.level
		trend := st.trend
		copy(seasonBuf, st.season)

		for h := range steps {
			sIdx := h % m
			sPrev := seasonBuf[sIdx]
			yhat := (level + st.phi*trend) * sPrev

			relErr := st.relResiduals[rng.IntN(len(st.relResiduals))]
			ySim := yhat * (1 + relErr)
			paths[h][sim] = ySim

			yState := ySim
			if yhat > 0 && yState <= 0 {
				yState = 1e-9
			}
			level, trend, seasonBuf[sIdx] = multiplicativeStep(
				level,
				trend,
				sPrev,
				yState,
				st.alpha,
				st.beta,
				st.gamma,
				st.phi,
			)
		}
	}

	for h := range steps {
		sort.Float64s(paths[h])
		intervals := make([]Interval, len(confidence))
		for cIdx, conf := range confidence {
			alphaHalf := (1 - conf) / 2
			intervals[cIdx] = Interval{
				Confidence: conf,
				Lower:      quantile(paths[h], alphaHalf),
				Upper:      quantile(paths[h], 1-alphaHalf),
			}
		}
		forecasts[h].Intervals = intervals
	}
}

func quantile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	pos := q * float64(len(sorted)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return sorted[lo]
	}
	frac := pos - float64(lo)
	return sorted[lo]*(1-frac) + sorted[hi]*frac
}

func allPositive(values []float64) bool {
	for _, v := range values {
		if v <= 0 {
			return false
		}
	}
	return true
}

func mean(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	var sum float64
	for _, v := range values {
		sum += v
	}
	return sum / float64(len(values))
}
