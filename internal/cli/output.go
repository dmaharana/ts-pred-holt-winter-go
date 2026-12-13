package cli

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"

	"ts-pred-holt-winter/internal/config"
	"ts-pred-holt-winter/internal/hw"
	"ts-pred-holt-winter/internal/series"
)

type groupResult struct {
	Group  series.GroupSeries
	Result *hw.Result
}

type jsonModel struct {
	Mode      string   `json:"mode"`
	Period    int      `json:"period"`
	Damped    bool     `json:"damped"`
	LossSteps int      `json:"loss_steps"`
	Alpha     float64  `json:"alpha"`
	Beta      float64  `json:"beta"`
	Gamma     float64  `json:"gamma"`
	Phi       float64  `json:"phi"`
	SSE       float64  `json:"sse"`
	RMSE      float64  `json:"rmse"`
	MAE       float64  `json:"mae"`
	MAPE      *float64 `json:"mape"`
}

type jsonFittedRow struct {
	Timestamp string  `json:"timestamp"`
	Observed  float64 `json:"observed"`
	Fitted    float64 `json:"fitted"`
	Residual  float64 `json:"residual"`
}

type jsonInterval struct {
	Confidence float64 `json:"confidence"`
	Lower      float64 `json:"lower"`
	Upper      float64 `json:"upper"`
}

type jsonForecastRow struct {
	Step      int            `json:"step"`
	Timestamp string         `json:"timestamp"`
	Forecast  float64        `json:"forecast"`
	Intervals []jsonInterval `json:"intervals,omitempty"`
}

type jsonPayload struct {
	Group     string            `json:"group,omitempty"`
	Model     *jsonModel        `json:"model,omitempty"`
	Fitted    []jsonFittedRow   `json:"fitted,omitempty"`
	Forecasts []jsonForecastRow `json:"forecasts"`
}

type jsonGroupedPayload struct {
	Groups []jsonPayload `json:"groups"`
}

func writeOutput(
	stdout io.Writer,
	stderr io.Writer,
	cfg config.Config,
	results []groupResult,
) error {
	grouped := strings.TrimSpace(cfg.Input.GroupBy) != ""
	if cfg.Output.Format == "json" {
		return writeJSON(stdout, cfg, results, grouped)
	}

	headers, rows := buildTabularRows(cfg, results, grouped)
	switch cfg.Output.Format {
	case "csv":
		if err := writeCSV(stdout, headers, rows); err != nil {
			return err
		}
	case "table":
		if err := writeTable(stdout, headers, rows); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported format %q", cfg.Output.Format)
	}

	if cfg.Output.Metrics {
		for _, gr := range results {
			writeMetricsStderr(stderr, gr.Group.Key, gr.Result)
		}
	}
	return nil
}

func writeJSON(
	w io.Writer,
	cfg config.Config,
	results []groupResult,
	grouped bool,
) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")

	if !grouped {
		return enc.Encode(buildJSONPayload(cfg, results[0]))
	}

	out := jsonGroupedPayload{
		Groups: make([]jsonPayload, len(results)),
	}
	for i, gr := range results {
		p := buildJSONPayload(cfg, gr)
		p.Group = gr.Group.Key
		out.Groups[i] = p
	}
	return enc.Encode(out)
}

func buildJSONPayload(cfg config.Config, gr groupResult) jsonPayload {
	ts := gr.Group.Series
	res := gr.Result
	futureTimes := ts.FutureTimestamps(len(res.Forecasts))

	payload := jsonPayload{
		Forecasts: make([]jsonForecastRow, len(res.Forecasts)),
	}

	if cfg.Output.Metrics {
		payload.Model = &jsonModel{
			Mode:      string(res.Mode),
			Period:    res.Period,
			Damped:    res.Damped,
			LossSteps: res.LossSteps,
			Alpha:     res.Alpha,
			Beta:      res.Beta,
			Gamma:     res.Gamma,
			Phi:       res.Phi,
			SSE:       res.Metrics.SSE,
			RMSE:      res.Metrics.RMSE,
			MAE:       res.Metrics.MAE,
			MAPE:      res.Metrics.MAPE,
		}
	}

	if cfg.Output.IncludeFitted {
		payload.Fitted = make([]jsonFittedRow, len(res.Fitted))
		for i, fp := range res.Fitted {
			payload.Fitted[i] = jsonFittedRow{
				Timestamp: ts.FormatTime(ts.Observations[fp.Index].Time),
				Observed:  fp.Observed,
				Fitted:    fp.Fitted,
				Residual:  fp.Residual,
			}
		}
	}

	for i, fc := range res.Forecasts {
		row := jsonForecastRow{
			Step:      fc.Step,
			Timestamp: ts.FormatTime(futureTimes[i]),
			Forecast:  fc.Point,
		}
		if len(fc.Intervals) > 0 {
			row.Intervals = make([]jsonInterval, len(fc.Intervals))
			for j, iv := range fc.Intervals {
				row.Intervals[j] = jsonInterval{
					Confidence: iv.Confidence,
					Lower:      iv.Lower,
					Upper:      iv.Upper,
				}
			}
		}
		payload.Forecasts[i] = row
	}
	return payload
}

func buildTabularRows(
	cfg config.Config,
	results []groupResult,
	grouped bool,
) ([]string, [][]string) {
	var groupCols []string
	if grouped {
		for _, col := range strings.Split(cfg.Input.GroupBy, ",") {
			col = strings.TrimSpace(col)
			if col != "" {
				groupCols = append(groupCols, col)
			}
		}
	}

	headers := make([]string, 0, len(groupCols)+4+2*len(cfg.Forecast.Confidence))
	headers = append(headers, groupCols...)
	if cfg.Output.IncludeFitted {
		headers = append(headers, "kind", "timestamp", "observed", "value")
	} else {
		headers = append(headers, "timestamp", "forecast")
	}

	if cfg.Forecast.PI {
		for _, conf := range cfg.Forecast.Confidence {
			pct := formatConfidenceLabel(conf)
			headers = append(headers, "lower_"+pct, "upper_"+pct)
		}
	}

	var rows [][]string
	for _, gr := range results {
		ts := gr.Group.Series
		res := gr.Result
		futureTimes := ts.FutureTimestamps(len(res.Forecasts))

		if cfg.Output.IncludeFitted {
			for _, fp := range res.Fitted {
				row := make([]string, len(headers))
				copy(row, gr.Group.GroupVals)
				off := len(groupCols)
				row[off] = "fitted"
				row[off+1] = ts.FormatTime(ts.Observations[fp.Index].Time)
				row[off+2] = formatFloat(fp.Observed)
				row[off+3] = formatFloat(fp.Fitted)
				rows = append(rows, row)
			}
		}

		for i, fc := range res.Forecasts {
			row := make([]string, 0, len(headers))
			row = append(row, gr.Group.GroupVals...)
			if cfg.Output.IncludeFitted {
				row = append(row, "forecast", ts.FormatTime(futureTimes[i]), "", formatFloat(fc.Point))
			} else {
				row = append(row, ts.FormatTime(futureTimes[i]), formatFloat(fc.Point))
			}
			for _, iv := range fc.Intervals {
				row = append(row, formatFloat(iv.Lower), formatFloat(iv.Upper))
			}
			rows = append(rows, row)
		}
	}

	return headers, rows
}

func writeCSV(w io.Writer, headers []string, rows [][]string) error {
	cw := csv.NewWriter(w)
	if err := cw.Write(headers); err != nil {
		return err
	}
	for _, row := range rows {
		if err := cw.Write(row); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

func writeTable(w io.Writer, headers []string, rows [][]string) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	upperHeaders := make([]string, len(headers))
	for i, h := range headers {
		upperHeaders[i] = strings.ToUpper(h)
	}
	fmt.Fprintln(tw, strings.Join(upperHeaders, "\t"))
	for _, row := range rows {
		display := make([]string, len(row))
		for i, cell := range row {
			if cell == "" {
				display[i] = "-"
			} else {
				display[i] = cell
			}
		}
		fmt.Fprintln(tw, strings.Join(display, "\t"))
	}
	return tw.Flush()
}

func writeMetricsStderr(w io.Writer, groupKey string, res *hw.Result) {
	mapeStr := "N/A"
	if res.Metrics.MAPE != nil {
		mapeStr = fmt.Sprintf("%.2f%%", *res.Metrics.MAPE)
	}
	prefix := ""
	if groupKey != "" {
		prefix = fmt.Sprintf("group=%s ", groupKey)
	}
	fmt.Fprintf(
		w,
		"%sseasonal=%s period=%d damped=%t loss_steps=%d alpha=%.4f beta=%.4f gamma=%.4f phi=%.4f SSE=%.4f RMSE=%.4f MAE=%.4f MAPE=%s\n",
		prefix,
		res.Mode,
		res.Period,
		res.Damped,
		res.LossSteps,
		res.Alpha,
		res.Beta,
		res.Gamma,
		res.Phi,
		res.Metrics.SSE,
		res.Metrics.RMSE,
		res.Metrics.MAE,
		mapeStr,
	)
}

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'g', 10, 64)
}

func formatConfidenceLabel(conf float64) string {
	return strconv.FormatFloat(conf*100, 'f', -1, 64)
}
