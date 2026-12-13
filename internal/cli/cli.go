// Package cli wires configuration, CSV ingestion, Holt-Winters modeling, and output formatting.
package cli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"ts-pred-holt-winter/internal/config"
	"ts-pred-holt-winter/internal/hw"
	"ts-pred-holt-winter/internal/series"
)

// Run executes the CLI pipeline and returns a Unix-style exit code.
func Run(
	args []string,
	workDir string,
	stdin io.Reader,
	stdout io.Writer,
	stderr io.Writer,
) int {
	cfg, err := config.Load(args, workDir)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, config.UsageText())
			return 0
		}
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}

	groups, err := loadSeriesGroups(cfg.Input, stdin)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	results := make([]groupResult, 0, len(groups))
	for _, g := range groups {
		steps, err := g.Series.ResolveHorizonSteps(
			cfg.Forecast.Steps,
			cfg.Forecast.Horizon,
			cfg.Forecast.Until,
		)
		if err != nil {
			if g.Key != "" {
				fmt.Fprintf(stderr, "error: group %q: %v\n", g.Key, err)
			} else {
				fmt.Fprintf(stderr, "error: %v\n", err)
			}
			return 1
		}

		res, err := hw.FitAndForecast(g.Series.Values(), hw.Options{
			Seasonal:   hw.SeasonalityMode(cfg.Model.Seasonal),
			Period:     cfg.Model.Period,
			Damped:     cfg.Model.Damped,
			LossSteps:  cfg.Model.LossSteps,
			Alpha:      cfg.Model.Alpha,
			Beta:       cfg.Model.Beta,
			Gamma:      cfg.Model.Gamma,
			Phi:        cfg.Model.Phi,
			Steps:      steps,
			PI:         cfg.Forecast.PI,
			Confidence: cfg.Forecast.Confidence,
			Seed:       cfg.Forecast.Seed,
		})
		if err != nil {
			if g.Key != "" {
				fmt.Fprintf(stderr, "error: group %q: %v\n", g.Key, err)
			} else {
				fmt.Fprintf(stderr, "error: %v\n", err)
			}
			return 1
		}

		results = append(results, groupResult{
			Group:  g,
			Result: res,
		})
	}

	if err := writeOutput(stdout, stderr, cfg, results); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}

	return 0
}

func loadSeriesGroups(in config.InputConfig, stdin io.Reader) ([]series.GroupSeries, error) {
	opts := series.Options{
		TimeCol:    in.TimeCol,
		ValueCol:   in.ValueCol,
		TimeFormat: in.TimeFormat,
		Filter:     in.Filter,
		GroupBy:    in.GroupBy,
		NoHeader:   in.NoHeader,
	}

	if in.File == "-" {
		return series.ReadGroupedCSV(stdin, opts)
	}

	f, err := os.Open(in.File)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", in.File, err)
	}
	defer f.Close()

	return series.ReadGroupedCSV(f, opts)
}
