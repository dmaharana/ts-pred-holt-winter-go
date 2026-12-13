// Package config loads CLI configuration from defaults, an optional INI file, and CLI flags.
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Config holds the resolved runtime settings after applying CLI > INI > defaults precedence.
type Config struct {
	Input    InputConfig
	Model    ModelConfig
	Forecast ForecastConfig
	Output   OutputConfig
}

// InputConfig configures CSV reading and timestamp parsing.
type InputConfig struct {
	File       string
	TimeCol    string
	ValueCol   string
	TimeFormat string
	Filter     string
	GroupBy    string
	NoHeader   bool
}

// ModelConfig configures seasonal detection and Holt-Winters smoothing.
type ModelConfig struct {
	Seasonal  string
	Period    int
	Damped    bool
	LossSteps int
	Alpha     *float64
	Beta      *float64
	Gamma     *float64
	Phi       *float64
}

// ForecastConfig configures horizon length, prediction intervals, and simulation seeding.
type ForecastConfig struct {
	Steps      int
	Horizon    string
	Until      string
	PI         bool
	Confidence []float64
	Seed       uint64
}

// OutputConfig configures output serialization and diagnostics.
type OutputConfig struct {
	Format        string
	Metrics       bool
	IncludeFitted bool
}

// Default returns the baseline configuration before INI or CLI overrides.
func Default() Config {
	return Config{
		Model: ModelConfig{
			Seasonal:  "additive",
			LossSteps: 1,
		},
		Forecast: ForecastConfig{
			Steps:      12,
			Confidence: []float64{0.95},
			Seed:       42,
		},
		Output: OutputConfig{
			Format:  "csv",
			Metrics: true,
		},
	}
}

type rawFlags struct {
	configPath    string
	file          string
	timeCol       string
	valueCol      string
	timeFormat    string
	filter        string
	groupBy       string
	noHeader      bool
	seasonal      string
	period        int
	damped        bool
	lossSteps     int
	alpha         float64
	beta          float64
	gamma         float64
	phi           float64
	steps         int
	horizon       string
	until         string
	pi            bool
	confidence    string
	seed          uint64
	format        string
	metrics       bool
	includeFitted bool
}

// Load resolves configuration with precedence: CLI flags > INI file > defaults.
func Load(args []string, workDir string) (Config, error) {
	var cli rawFlags
	fs := flag.NewFlagSet("holtwinters", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	fs.StringVar(&cli.configPath, "config", "", "path to INI config file")
	fs.StringVar(&cli.file, "file", "", "input CSV file path or '-' for stdin")
	fs.StringVar(&cli.timeCol, "time-col", "", "timestamp column header name")
	fs.StringVar(&cli.valueCol, "value-col", "", "target numeric column header name")
	fs.StringVar(&cli.timeFormat, "time-format", "", "custom Go time layout")
	fs.StringVar(&cli.filter, "filter", "", "comma-separated col=value row filters")
	fs.StringVar(&cli.groupBy, "group-by", "", "column name(s) to partition into separate series")
	fs.BoolVar(&cli.noHeader, "no-header", false, "treat CSV as headerless")
	fs.StringVar(&cli.seasonal, "seasonal", "", "seasonality mode: additive|multiplicative|none|auto")
	fs.IntVar(&cli.period, "period", 0, "seasonal period length (0 = auto-detect)")
	fs.BoolVar(&cli.damped, "damped", false, "use damped trend (phi in (0, 1])")
	fs.IntVar(&cli.lossSteps, "loss-steps", 1, "horizon steps for SSE parameter optimization")
	fs.Float64Var(&cli.alpha, "alpha", 0, "manual level smoothing parameter in [0, 1]")
	fs.Float64Var(&cli.beta, "beta", 0, "manual trend smoothing parameter in [0, 1]")
	fs.Float64Var(&cli.gamma, "gamma", 0, "manual seasonal smoothing parameter in [0, 1]")
	fs.Float64Var(&cli.phi, "phi", 1.0, "manual trend damping factor in (0, 1]")
	fs.IntVar(&cli.steps, "steps", 0, "number of future steps to forecast")
	fs.StringVar(&cli.horizon, "horizon", "", "forecast duration (e.g. 7d, 24h)")
	fs.StringVar(&cli.until, "until", "", "forecast end timestamp")
	fs.BoolVar(&cli.pi, "pi", false, "emit prediction intervals")
	fs.StringVar(&cli.confidence, "confidence", "", "comma-separated confidence levels in (0, 1)")
	fs.Uint64Var(&cli.seed, "seed", 42, "random seed for multiplicative prediction intervals")
	fs.StringVar(&cli.format, "format", "", "output format: csv|json|table")
	fs.BoolVar(&cli.metrics, "metrics", true, "print model parameters and accuracy metrics")
	fs.BoolVar(&cli.includeFitted, "include-fitted", false, "include historical fitted rows in output")

	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}

	if fs.NArg() > 1 {
		return Config{}, fmt.Errorf("expected at most 1 positional file argument, got %d", fs.NArg())
	}

	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})

	cfg := Default()
	if err := loadINIFile(&cfg, cli.configPath, visited["config"], workDir); err != nil {
		return Config{}, err
	}

	if err := applyCLIOverrides(&cfg, cli, visited, fs.Args()); err != nil {
		return Config{}, err
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

// UsageText returns the CLI usage help string.
func UsageText() string {
	return `Usage: holtwinters [flags] [csv-file]

Flags:
  --config <path>          INI config file (default: ./app.ini if present)
  --file <path>            Input CSV file path, or '-' for stdin
  --time-col <name>        Timestamp column header name (default: column 1)
  --value-col <name>       Target value column header name (default: column 2)
  --time-format <layout>   Custom Go time layout for parsing/formatting
  --filter <col=val,...>   Keep only rows matching exact column values
  --group-by <col,...>     Partition rows into separate series by column value(s)
  --no-header              CSV has no header row
  --seasonal <mode>        additive (default) | multiplicative | none | auto
  --period <n>             Seasonal period length (0 = auto-detect via ACF/periodogram)
  --damped                 Enable damped trend (phi in (0, 1])
  --loss-steps <n>         Horizon steps minimized during optimization (default: 1)
  --alpha <f>              Manual level smoothing weight in [0, 1]
  --beta <f>               Manual trend smoothing weight in [0, 1]
  --gamma <f>              Manual seasonal smoothing weight in [0, 1]
  --phi <f>                Manual trend damping factor in (0, 1] (implies --damped)
  --steps <n>              Number of future steps to forecast (default: 12)
  --horizon <duration>     Future duration to forecast (e.g. 24h, 7d)
  --until <timestamp>      Target end timestamp for forecast
  --pi                     Include prediction intervals in output
  --confidence <levels>    Comma-separated confidence levels in (0, 1) (default: 0.95)
  --seed <n>               RNG seed for multiplicative prediction intervals (default: 42)
  --format <fmt>           Output format: csv (default) | json | table
  --metrics                Emit fitted parameters and accuracy metrics (default: true; --metrics=false to disable)
  --include-fitted         Include historical fitted values in output
`
}

func applyCLIOverrides(
	cfg *Config,
	cli rawFlags,
	visited map[string]bool,
	posArgs []string,
) error {
	if visited["file"] {
		cfg.Input.File = cli.file
	} else if len(posArgs) == 1 {
		cfg.Input.File = posArgs[0]
	}

	if visited["time-col"] {
		cfg.Input.TimeCol = cli.timeCol
	}
	if visited["value-col"] {
		cfg.Input.ValueCol = cli.valueCol
	}
	if visited["time-format"] {
		cfg.Input.TimeFormat = cli.timeFormat
	}
	if visited["filter"] {
		cfg.Input.Filter = cli.filter
	}
	if visited["group-by"] {
		cfg.Input.GroupBy = cli.groupBy
	}
	if visited["no-header"] {
		cfg.Input.NoHeader = cli.noHeader
	}

	if visited["seasonal"] {
		cfg.Model.Seasonal = strings.ToLower(cli.seasonal)
	}
	if visited["period"] {
		cfg.Model.Period = cli.period
	}
	if visited["damped"] {
		cfg.Model.Damped = cli.damped
	}
	if visited["loss-steps"] {
		cfg.Model.LossSteps = cli.lossSteps
	}
	if visited["alpha"] {
		v := cli.alpha
		cfg.Model.Alpha = &v
	}
	if visited["beta"] {
		v := cli.beta
		cfg.Model.Beta = &v
	}
	if visited["gamma"] {
		v := cli.gamma
		cfg.Model.Gamma = &v
	}
	if visited["phi"] {
		v := cli.phi
		cfg.Model.Phi = &v
		if !visited["damped"] {
			cfg.Model.Damped = true
		}
	}

	cliHorizons := 0
	for _, name := range []string{"steps", "horizon", "until"} {
		if visited[name] {
			cliHorizons++
		}
	}
	if cliHorizons > 1 {
		return errors.New("specify at most one of --steps, --horizon, or --until")
	}
	switch {
	case visited["steps"]:
		setHorizonChoice(&cfg.Forecast, cli.steps, "", "")
	case visited["horizon"]:
		setHorizonChoice(&cfg.Forecast, 0, cli.horizon, "")
	case visited["until"]:
		setHorizonChoice(&cfg.Forecast, 0, "", cli.until)
	}

	if visited["pi"] {
		cfg.Forecast.PI = cli.pi
	}
	if visited["confidence"] {
		levels, err := parseConfidenceList(cli.confidence)
		if err != nil {
			return fmt.Errorf("--confidence: %w", err)
		}
		cfg.Forecast.Confidence = levels
	}
	if visited["seed"] {
		cfg.Forecast.Seed = cli.seed
	}

	if visited["format"] {
		cfg.Output.Format = strings.ToLower(cli.format)
	}
	if visited["metrics"] {
		cfg.Output.Metrics = cli.metrics
	}
	if visited["include-fitted"] {
		cfg.Output.IncludeFitted = cli.includeFitted
	}

	return nil
}

// Validate checks semantic constraints across all configuration sections.
func (c Config) Validate() error {
	if c.Input.File == "" {
		return errors.New("missing input CSV path (set --file, positional arg, or [input] file in app.ini; use '-' for stdin)")
	}
	if c.Input.NoHeader && (c.Input.TimeCol != "" || c.Input.ValueCol != "") {
		return errors.New("--time-col and --value-col cannot be used with --no-header")
	}
	if c.Input.NoHeader && (c.Input.Filter != "" || c.Input.GroupBy != "") {
		return errors.New("--filter and --group-by cannot be used with --no-header")
	}
	if c.Input.Filter != "" {
		for _, clause := range strings.Split(c.Input.Filter, ",") {
			clause = strings.TrimSpace(clause)
			if clause == "" {
				continue
			}
			col, _, ok := strings.Cut(clause, "=")
			if !ok || strings.TrimSpace(col) == "" {
				return fmt.Errorf("invalid filter %q (expected col=value)", clause)
			}
		}
	}

	switch c.Model.Seasonal {
	case "additive", "multiplicative", "none", "auto":
	default:
		return fmt.Errorf("invalid seasonal mode %q (want additive, multiplicative, none, or auto)", c.Model.Seasonal)
	}

	if c.Model.Period < 0 || c.Model.Period == 1 {
		return fmt.Errorf("invalid seasonal period %d (must be 0 for auto-detect, or >= 2)", c.Model.Period)
	}
	if c.Model.LossSteps < 1 {
		return fmt.Errorf("loss-steps must be >= 1, got %d", c.Model.LossSteps)
	}

	params := []struct {
		name string
		ptr  *float64
	}{
		{name: "alpha", ptr: c.Model.Alpha},
		{name: "beta", ptr: c.Model.Beta},
		{name: "gamma", ptr: c.Model.Gamma},
	}
	for _, p := range params {
		if p.ptr != nil && (*p.ptr < 0 || *p.ptr > 1) {
			return fmt.Errorf("%s must be in [0, 1], got %g", p.name, *p.ptr)
		}
	}
	if c.Model.Phi != nil && (*c.Model.Phi <= 0 || *c.Model.Phi > 1) {
		return fmt.Errorf("phi must be in (0, 1], got %g", *c.Model.Phi)
	}

	if c.Forecast.Horizon == "" && c.Forecast.Until == "" && c.Forecast.Steps <= 0 {
		return fmt.Errorf("steps must be > 0, got %d", c.Forecast.Steps)
	}
	if len(c.Forecast.Confidence) == 0 {
		return errors.New("at least one confidence level is required")
	}
	for _, lv := range c.Forecast.Confidence {
		if lv <= 0 || lv >= 1 {
			return fmt.Errorf("confidence level must be in (0, 1), got %g", lv)
		}
	}

	switch c.Output.Format {
	case "csv", "json", "table":
	default:
		return fmt.Errorf("invalid output format %q (want csv, json, or table)", c.Output.Format)
	}

	return nil
}

func setHorizonChoice(fc *ForecastConfig, steps int, horizon, until string) {
	fc.Steps = steps
	fc.Horizon = horizon
	fc.Until = until
}

func parseConfidenceList(raw string) ([]float64, error) {
	parts := strings.Split(raw, ",")
	levels := make([]float64, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		v, err := strconv.ParseFloat(trimmed, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid float %q: %w", trimmed, err)
		}
		if v <= 0 || v >= 1 {
			return nil, fmt.Errorf("confidence level %g must be strictly between 0 and 1", v)
		}
		levels = append(levels, v)
	}
	if len(levels) == 0 {
		return nil, errors.New("no confidence levels provided")
	}
	return levels, nil
}
