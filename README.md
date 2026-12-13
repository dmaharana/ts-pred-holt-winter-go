# ts-pred-holt-winter

Pure-Go (zero-CGO) CLI for time-series forecasting with **Holt-Winters** exponential smoothing (`additive`, `multiplicative`, `none` double exponential smoothing, and `auto`), modeled on R's `HoltWinters()` with automatic seasonal period detection, prediction intervals, and panel-CSV filtering/grouping.

See [GLOSSARY.md](./GLOSSARY.md) for domain terms.

## Build & Test

```sh
make build   # builds bin/holtwinters with CGO_ENABLED=0 and -ldflags="-s -w"
make test    # runs go test -race ./...
make vet     # runs go vet ./...
make clean   # removes bin/
```

## Configuration (`app.ini` & Precedence)

Configuration resolves in order: **CLI flags > INI file > defaults**.

- If `./app.ini` exists in the working directory, it is loaded automatically.
- Pass `--config <path>` to load a specific INI file (fails if missing).
- See [app.ini.example](./app.ini.example) for a full template.

## Options Reference

### `[input]` / Input Flags

| INI Key (`[input]`) | CLI Flag | Default | Description |
| --- | --- | --- | --- |
| `file` | `--file` (or positional `[csv-file]`) | — | Input CSV file path, or `-` for `stdin`. |
| `time_col` | `--time-col` | column 1 | Timestamp column header name. |
| `value_col` | `--value-col` | column 2 | Target numeric column header name. |
| `time_format` | `--time-format` | auto-detect | Go time layout (e.g. `2006-01`) or tokens (`YYYY`, `YY`, `MM`, `DD`, `HH`, `mm`, `ss`, `SSS`, e.g. `YYYY-MM`). Date-only inputs use UTC. |
| `filter` | `--filter` | — | Comma-separated `col=value` exact row filters (e.g. `LOCATION=AUT` or `LOCATION=AUT,SUBJECT=TOT`). |
| `group_by` | `--group-by` | — | Comma-separated column name(s) to partition a panel CSV into independent series (e.g. `LOCATION`). |
| `no_header` | `--no-header` | `false` | Treat CSV as headerless (cannot be combined with `--time-col`, `--value-col`, `--filter`, or `--group-by`). |

Input ingestion strips leading UTF-8 BOMs, sorts rows chronologically, detects fixed-duration and calendar cadences (monthly/quarterly/yearly/daily wall-clock), and errors on duplicate timestamps or missing gaps.

### `[model]` / Model Flags

| INI Key (`[model]`) | CLI Flag | Default | Description |
| --- | --- | --- | --- |
| `seasonal` | `--seasonal` | `additive` | `additive`, `multiplicative` (requires all values `> 0`), `none` (double exponential smoothing, $\gamma = 0$), or `auto` (picks `additive` vs `multiplicative` by SSE when seasonal, or falls back to `none`). |
| `period` | `--period` | `0` | Seasonal period $m \ge 2$, or `0` to auto-detect via detrended ACF & periodogram. Requires $N \ge 2m$. |
| `damped` | `--damped` | `false` | Enable damped trend ($\phi \in (0, 1]$) to prevent linear trend overshoot over the forecast horizon. |
| `loss_steps` | `--loss-steps` | `1` | Horizon steps ($h = 1 \dots k$) minimized during parameter optimization (set `> 1` for multi-step horizon optimization). |
| `alpha` | `--alpha` | auto | Manual level smoothing weight in `[0, 1]` (overrides Nelder-Mead SSE optimization). |
| `beta` | `--beta` | auto | Manual trend smoothing weight in `[0, 1]`. |
| `gamma` | `--gamma` | auto | Manual seasonal smoothing weight in `[0, 1]` (must be `0` or unset when `seasonal = none`). |
| `phi` | `--phi` | auto (`1.0` undamped) | Manual trend damping factor in `(0, 1]` (implies `--damped`). |

> **Tip for non-seasonal / seasonally-adjusted series:** When `period = 0` and `seasonal = additive` (or `multiplicative`), the CLI errors if no statistically significant repeating cycle is found. Set `seasonal = auto` (falls back to double exponential smoothing) or `seasonal = none`, or specify `period = 12` explicitly.

### `[forecast]` / Forecast Flags

| INI Key (`[forecast]`) | CLI Flag | Default | Description |
| --- | --- | --- | --- |
| `steps` | `--steps` | `12` | Number of future cadence steps to forecast. |
| `horizon` | `--horizon` | — | Future duration (e.g. `24h`, `7d`, `2w`); mutually exclusive with `steps`/`until`. |
| `until` | `--until` | — | Target end timestamp (emits aligned steps $\le$ target); mutually exclusive with `steps`/`horizon`. |
| `pi` | `--pi` | `false` | Emit prediction intervals (analytical multi-step variance for `additive`/`none`; Monte Carlo residual simulation for `multiplicative`). |
| `confidence` | `--confidence` | `0.95` | Comma-separated confidence levels in `(0, 1)` (e.g. `0.80,0.95`). |
| `seed` | `--seed` | `42` | Deterministic RNG seed for multiplicative prediction interval simulation. |

### `[output]` / Output Flags

| INI Key (`[output]`) | CLI Flag | Default | Description |
| --- | --- | --- | --- |
| `format` | `--format` | `csv` | `csv`, `json`, or `table`. |
| `metrics` | `--metrics` | `true` | Emit fitted parameters (`α, β, γ, φ`) and `SSE`/`RMSE`/`MAE`/`MAPE` (to `stderr` for `csv`/`table`, or inside JSON; pass `--metrics=false` to suppress). Zero observations are skipped in `MAPE` (`N/A` / `null` if all are zero). |
| `include_fitted` | `--include-fitted` | `false` | Include historical one-step-ahead fitted values alongside future forecasts. |

## Examples

Run using `./app.ini`:
```sh
bin/holtwinters
```

Filter one country from a panel CSV, auto-select seasonality, include 80%/95% prediction intervals, and print metrics:
```sh
bin/holtwinters \
  --file unemployment_data_europe_oecd.csv \
  --time-col TIME \
  --value-col Value \
  --time-format YYYY-MM \
  --filter LOCATION=AUT \
  --seasonal auto \
  --steps 6 \
  --pi \
  --confidence 0.80,0.95 \
  --metrics
```

Forecast every country in the CSV in one run as JSON:
```sh
bin/holtwinters \
  --file unemployment_data_europe_oecd.csv \
  --time-col TIME \
  --value-col Value \
  --time-format YYYY-MM \
  --group-by LOCATION \
  --seasonal auto \
  --steps 3 \
  --format json \
  --metrics
```
