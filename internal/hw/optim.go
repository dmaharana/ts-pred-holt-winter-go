package hw

import (
	"math"
	"sort"
)

// nelderMeadBox minimizes fn(x) over x in [0, 1]^dim via bounded Nelder-Mead.
func nelderMeadBox(fn func([]float64) float64, starts [][]float64, maxIter int) []float64 {
	if len(starts) == 0 {
		return nil
	}
	dim := len(starts[0])
	if dim == 0 {
		return nil
	}

	bestX := clampBox(starts[0])
	bestVal := fn(bestX)

	for _, start := range starts {
		x, val := nelderMeadSingle(fn, start, maxIter)
		if val < bestVal {
			bestVal = val
			bestX = x
		}
	}
	return bestX
}

func nelderMeadSingle(fn func([]float64) float64, start []float64, maxIter int) ([]float64, float64) {
	dim := len(start)
	type vertex struct {
		x   []float64
		val float64
	}

	eval := func(x []float64) (float64, []float64) {
		c := clampBox(x)
		v := fn(c)
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return math.MaxFloat64 / 4, c
		}
		return v, c
	}

	simplex := make([]vertex, dim+1)
	x0 := clampBox(start)
	v0, x0 := eval(x0)
	simplex[0] = vertex{x: x0, val: v0}

	for i := range dim {
		xi := make([]float64, dim)
		copy(xi, x0)
		step := 0.15
		if xi[i]+step > 1.0 {
			step = -0.15
		}
		xi[i] += step
		vi, xi := eval(xi)
		simplex[i+1] = vertex{x: xi, val: vi}
	}

	const (
		reflectCoeff  = 1.0
		expandCoeff   = 2.0
		contractCoeff = 0.5
		shrinkCoeff   = 0.5
	)

	for range maxIter {
		sort.Slice(simplex, func(i, j int) bool {
			return simplex[i].val < simplex[j].val
		})

		// Converged if simplex diameter and spread are tiny.
		if math.Abs(simplex[dim].val-simplex[0].val) < 1e-10 {
			maxDist := 0.0
			for i := 1; i <= dim; i++ {
				for d := range dim {
					if diff := math.Abs(simplex[i].x[d] - simplex[0].x[d]); diff > maxDist {
						maxDist = diff
					}
				}
			}
			if maxDist < 1e-6 {
				break
			}
		}

		centroid := make([]float64, dim)
		for i := range dim {
			for d := range dim {
				centroid[d] += simplex[i].x[d]
			}
		}
		for d := range dim {
			centroid[d] /= float64(dim)
		}

		xr := make([]float64, dim)
		for d := range dim {
			xr[d] = centroid[d] + reflectCoeff*(centroid[d]-simplex[dim].x[d])
		}
		vr, xr := eval(xr)

		if vr >= simplex[0].val && vr < simplex[dim-1].val {
			simplex[dim] = vertex{x: xr, val: vr}
			continue
		}

		if vr < simplex[0].val {
			xe := make([]float64, dim)
			for d := range dim {
				xe[d] = centroid[d] + expandCoeff*(xr[d]-centroid[d])
			}
			ve, xe := eval(xe)
			if ve < vr {
				simplex[dim] = vertex{x: xe, val: ve}
			} else {
				simplex[dim] = vertex{x: xr, val: vr}
			}
			continue
		}

		// Contraction.
		xc := make([]float64, dim)
		if vr < simplex[dim].val {
			for d := range dim {
				xc[d] = centroid[d] + contractCoeff*(xr[d]-centroid[d])
			}
		} else {
			for d := range dim {
				xc[d] = centroid[d] + contractCoeff*(simplex[dim].x[d]-centroid[d])
			}
		}
		vc, xc := eval(xc)
		if vc < simplex[dim].val {
			simplex[dim] = vertex{x: xc, val: vc}
			continue
		}

		// Shrink toward best vertex.
		for i := 1; i <= dim; i++ {
			xs := make([]float64, dim)
			for d := range dim {
				xs[d] = simplex[0].x[d] + shrinkCoeff*(simplex[i].x[d]-simplex[0].x[d])
			}
			vs, xs := eval(xs)
			simplex[i] = vertex{x: xs, val: vs}
		}
	}

	sort.Slice(simplex, func(i, j int) bool {
		return simplex[i].val < simplex[j].val
	})
	return simplex[0].x, simplex[0].val
}

func clampBox(x []float64) []float64 {
	out := make([]float64, len(x))
	for i, v := range x {
		switch {
		case v < 0:
			out[i] = 0
		case v > 1:
			out[i] = 1
		default:
			out[i] = v
		}
	}
	return out
}

// invNormCDF computes the standard normal quantile (Acklam's rational approximation).
func invNormCDF(p float64) float64 {
	const (
		a1 = -3.969683028665376e+01
		a2 = 2.209460984245205e+02
		a3 = -2.759285104469687e+02
		a4 = 1.383577518672690e+02
		a5 = -3.066479806614716e+01
		a6 = 2.506628277459239e+00

		b1 = -5.447609879822406e+01
		b2 = 1.615858368580409e+02
		b3 = -1.556989798598866e+02
		b4 = 6.680131188771972e+01
		b5 = -1.328068155288572e+01

		c1 = -7.784894002430293e-03
		c2 = -3.223964580411365e-01
		c3 = -2.400758277161838e+00
		c4 = -2.549732539343734e+00
		c5 = 4.374664141464968e+00
		c6 = 2.938163982698783e+00

		d1 = 7.784695709041462e-03
		d2 = 3.224671290700398e-01
		d3 = 2.445134137142996e+00
		d4 = 3.754408661907416e+00

		pLow  = 0.02425
		pHigh = 1 - pLow
	)

	if p < pLow {
		q := math.Sqrt(-2 * math.Log(p))
		return (((((c1*q+c2)*q+c3)*q+c4)*q+c5)*q + c6) / ((((d1*q+d2)*q+d3)*q+d4)*q + 1)
	}
	if p <= pHigh {
		q := p - 0.5
		r := q * q
		return (((((a1*r+a2)*r+a3)*r+a4)*r+a5)*r + a6) * q / (((((b1*r+b2)*r+b3)*r+b4)*r+b5)*r + 1)
	}
	q := math.Sqrt(-2 * math.Log(1-p))
	return -(((((c1*q+c2)*q+c3)*q+c4)*q+c5)*q + c6) / ((((d1*q+d2)*q+d3)*q+d4)*q + 1)
}
