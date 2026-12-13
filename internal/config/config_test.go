package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad_DefaultsWithoutAppINI(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	cfg, err := Load([]string{"--file", "data.csv"}, dir)
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.Input.File != "data.csv" {
		t.Errorf("Input.File = %q, want %q", cfg.Input.File, "data.csv")
	}
	if cfg.Model.Seasonal != "additive" {
		t.Errorf("Model.Seasonal = %q, want %q", cfg.Model.Seasonal, "additive")
	}
	if cfg.Forecast.Steps != 12 {
		t.Errorf("Forecast.Steps = %d, want %d", cfg.Forecast.Steps, 12)
	}
	if cfg.Forecast.Seed != 42 {
		t.Errorf("Forecast.Seed = %d, want %d", cfg.Forecast.Seed, 42)
	}
	if len(cfg.Forecast.Confidence) != 1 || cfg.Forecast.Confidence[0] != 0.95 {
		t.Errorf("Forecast.Confidence = %v, want [0.95]", cfg.Forecast.Confidence)
	}
	if cfg.Output.Format != "csv" {
		t.Errorf("Output.Format = %q, want %q", cfg.Output.Format, "csv")
	}
}

func TestLoad_AutoLoadsAppINIAndAppliesCLIOverrides(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	iniContent := `
# Sample config
[input]
file = passengers.csv
time_col = month
value_col = count
filter = LOCATION=AUT,FREQUENCY=M
group_by = LOCATION
no_header = false

[model]
seasonal = multiplicative
period = 12
damped = true
loss_steps = 5
phi = 0.9
alpha = 0.3

[forecast]
steps = 24
pi = true
confidence = 0.80, 0.95
seed = 99

[output]
format = json
metrics = true
include_fitted = true
`
	if err := os.WriteFile(filepath.Join(dir, "app.ini"), []byte(iniContent), 0o600); err != nil {
		t.Fatalf("write app.ini: %v", err)
	}

	cfg, err := Load([]string{"--steps", "6", "--format", "table", "--seasonal", "auto"}, dir)
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}

	if cfg.Input.File != "passengers.csv" {
		t.Errorf("Input.File = %q, want %q", cfg.Input.File, "passengers.csv")
	}
	if cfg.Input.TimeCol != "month" || cfg.Input.ValueCol != "count" {
		t.Errorf("cols = (%q, %q), want (month, count)", cfg.Input.TimeCol, cfg.Input.ValueCol)
	}
	if cfg.Input.Filter != "LOCATION=AUT,FREQUENCY=M" || cfg.Input.GroupBy != "LOCATION" {
		t.Errorf("filter/group_by = (%q, %q)", cfg.Input.Filter, cfg.Input.GroupBy)
	}
	if cfg.Model.Seasonal != "auto" {
		t.Errorf("Model.Seasonal = %q, want %q (CLI override)", cfg.Model.Seasonal, "auto")
	}
	if cfg.Model.Period != 12 {
		t.Errorf("Model.Period = %d, want 12", cfg.Model.Period)
	}
	if !cfg.Model.Damped || cfg.Model.Phi == nil || *cfg.Model.Phi != 0.9 {
		t.Errorf("Model.Damped/Phi = (%v, %v), want (true, 0.9)", cfg.Model.Damped, cfg.Model.Phi)
	}
	if cfg.Model.LossSteps != 5 {
		t.Errorf("Model.LossSteps = %d, want 5", cfg.Model.LossSteps)
	}
	if cfg.Model.Alpha == nil || *cfg.Model.Alpha != 0.3 {
		t.Errorf("Model.Alpha = %v, want 0.3", cfg.Model.Alpha)
	}
	if cfg.Model.Beta != nil || cfg.Model.Gamma != nil {
		t.Errorf("Beta/Gamma should be nil when unset, got (%v, %v)", cfg.Model.Beta, cfg.Model.Gamma)
	}
	if cfg.Forecast.Steps != 6 {
		t.Errorf("Forecast.Steps = %d, want 6 (CLI override)", cfg.Forecast.Steps)
	}
	if !cfg.Forecast.PI {
		t.Errorf("Forecast.PI = false, want true")
	}
	if len(cfg.Forecast.Confidence) != 2 || cfg.Forecast.Confidence[0] != 0.80 || cfg.Forecast.Confidence[1] != 0.95 {
		t.Errorf("Forecast.Confidence = %v, want [0.80 0.95]", cfg.Forecast.Confidence)
	}
	if cfg.Forecast.Seed != 99 {
		t.Errorf("Forecast.Seed = %d, want 99", cfg.Forecast.Seed)
	}
	if cfg.Output.Format != "table" {
		t.Errorf("Output.Format = %q, want %q (CLI override)", cfg.Output.Format, "table")
	}
	if !cfg.Output.Metrics || !cfg.Output.IncludeFitted {
		t.Errorf("Metrics=%v IncludeFitted=%v, want true/true", cfg.Output.Metrics, cfg.Output.IncludeFitted)
	}
}

func TestLoad_ExplicitMissingConfigErrors(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	_, err := Load([]string{"--config", filepath.Join(dir, "missing.ini")}, dir)
	if err == nil {
		t.Fatal("expected error for missing explicit --config, got nil")
	}
}

func TestLoad_ValidationErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		args []string
	}{
		{
			name: "invalid seasonal mode",
			args: []string{"--file", "a.csv", "--seasonal", "quadratic"},
		},
		{
			name: "invalid output format",
			args: []string{"--file", "a.csv", "--format", "xml"},
		},
		{
			name: "alpha out of range",
			args: []string{"--file", "a.csv", "--alpha", "1.5"},
		},
		{
			name: "phi out of range zero",
			args: []string{"--file", "a.csv", "--phi", "0"},
		},
		{
			name: "phi out of range above one",
			args: []string{"--file", "a.csv", "--phi", "1.2"},
		},
		{
			name: "loss-steps below one",
			args: []string{"--file", "a.csv", "--loss-steps", "0"},
		},
		{
			name: "confidence out of range",
			args: []string{"--file", "a.csv", "--confidence", "1.0"},
		},
		{
			name: "negative steps",
			args: []string{"--file", "a.csv", "--steps", "-1"},
		},
		{
			name: "multiple horizon selectors",
			args: []string{"--file", "a.csv", "--steps", "5", "--horizon", "24h"},
		},
		{
			name: "malformed filter",
			args: []string{"--file", "a.csv", "--filter", "LOCATION"},
		},
		{
			name: "filter with no-header",
			args: []string{"--file", "a.csv", "--no-header", "--filter", "LOCATION=AUT"},
		},
		{
			name: "group-by with no-header",
			args: []string{"--file", "a.csv", "--no-header", "--group-by", "LOCATION"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := Load(tt.args, t.TempDir())
			if err == nil {
				t.Fatalf("expected validation error for %s, got nil", tt.name)
			}
		})
	}
}

func TestLoad_PositionalFileArg(t *testing.T) {
	t.Parallel()

	cfg, err := Load([]string{"series.csv"}, t.TempDir())
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	if cfg.Input.File != "series.csv" {
		t.Errorf("Input.File = %q, want %q", cfg.Input.File, "series.csv")
	}
}
