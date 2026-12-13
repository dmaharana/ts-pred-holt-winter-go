# Time-Series Forecasting (Holt-Winters)

Domain vocabulary for ingesting regular time-series observations, fitting triple exponential smoothing models, and producing future predictions.

## Language

**Observation**:
A single timestamped numeric measurement from the input series.
_Avoid_: Data point, record, row, sample

**Cadence**:
The uniform step between consecutive Observations in a regular series (such as one hour, one day, or one calendar month).
_Avoid_: Interval, frequency, spacing, resolution

**Seasonal Period**:
The count of Observations ($m$) that form one complete repeating cycle.
_Avoid_: Frequency, cycle length, window

**Forecast Horizon**:
The future span beyond the final Observation over which predictions are generated, measured in steps or elapsed time.
_Avoid_: Future intervals, lookahead, range

**Point Forecast**:
The single expected target value predicted at a given future step.
_Avoid_: Prediction, estimate, fitted value

**Prediction Interval**:
The lower and upper uncertainty bounds around a Point Forecast at a specified confidence level (such as 80% or 95%).
_Avoid_: Confidence interval, error bar, margin

**Seasonality Mode**:
The structural assumption for seasonal variation: **Additive** when seasonal swings have constant magnitude, **Multiplicative** when swings scale proportionally with the series level, or **None** when the series has no repeating seasonal cycle.
_Avoid_: Model type, smoothing variant

**Fitted Value**:
The model's one-step-ahead in-sample estimate for an existing Observation.
_Avoid_: Historical forecast, backtest value

**Residual**:
The difference between an observed value and its Fitted Value (additive difference or multiplicative ratio).
_Avoid_: Error term, noise, delta

**Smoothing Parameters**:
The weights ($\alpha$ for level, $\beta$ for trend, $\gamma$ for seasonality) governing how strongly the model adapts to recent Observations.
_Avoid_: Coefficients, hyperparameters

**Damping Factor**:
The multiplier ($\phi \in (0, 1]$) that decays the trend slope across future forecast steps to prevent linear overshoot.
_Avoid_: Decay rate, trend attenuation
