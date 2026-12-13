package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleMonthlyCSV = `date,passengers
1949-01-01,112
1949-02-01,118
1949-03-01,132
1949-04-01,129
1949-05-01,121
1949-06-01,135
1949-07-01,148
1949-08-01,148
1949-09-01,136
1949-10-01,119
1949-11-01,104
1949-12-01,118
1950-01-01,115
1950-02-01,126
1950-03-01,141
1950-04-01,135
1950-05-01,125
1950-06-01,149
1950-07-01,170
1950-08-01,170
1950-09-01,158
1950-10-01,133
1950-11-01,114
1950-12-01,140
`

func TestRun_CSVDefaultAndMetricsToStderr(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	csvPath := filepath.Join(dir, "monthly.csv")
	if err := os.WriteFile(csvPath, []byte(sampleMonthlyCSV), 0o600); err != nil {
		t.Fatalf("write csv: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := Run(
		[]string{"--file", csvPath, "--steps", "3", "--damped", "--loss-steps", "3", "--pi", "--metrics"},
		dir,
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	if code != 0 {
		t.Fatalf("Run() code = %d, stderr = %s", code, stderr.String())
	}

	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("got %d CSV lines, want 4 (1 header + 3 forecasts):\n%s", len(lines), stdout.String())
	}
	if lines[0] != "timestamp,forecast,lower_95,upper_95" {
		t.Errorf("header = %q, want timestamp,forecast,lower_95,upper_95", lines[0])
	}
	if !strings.HasPrefix(lines[1], "1951-01-01,") {
		t.Errorf("first forecast row = %q, want 1951-01-01 prefix", lines[1])
	}
	if !strings.Contains(stderr.String(), "RMSE=") || !strings.Contains(stderr.String(), "alpha=") || !strings.Contains(stderr.String(), "phi=") || !strings.Contains(stderr.String(), "loss_steps=3") {
		t.Errorf("expected model summary with phi and loss_steps on stderr, got %q", stderr.String())
	}
}

func TestRun_StdinAndJSONWithIncludeFitted(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	var stdout, stderr bytes.Buffer
	code := Run(
		[]string{"--file", "-", "--steps", "2", "--format", "json", "--metrics", "--include-fitted"},
		dir,
		strings.NewReader(sampleMonthlyCSV),
		&stdout,
		&stderr,
	)
	if code != 0 {
		t.Fatalf("Run() code = %d, stderr = %s", code, stderr.String())
	}

	var payload struct {
		Model *struct {
			Mode   string  `json:"mode"`
			Period int     `json:"period"`
			Alpha  float64 `json:"alpha"`
			SSE    float64 `json:"sse"`
			RMSE   float64 `json:"rmse"`
			MAE    float64 `json:"mae"`
		} `json:"model"`
		Fitted []struct {
			Timestamp string `json:"timestamp"`
		} `json:"fitted"`
		Forecasts []struct {
			Timestamp string  `json:"timestamp"`
			Forecast  float64 `json:"forecast"`
		} `json:"forecasts"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal json: %v\nraw: %s", err, stdout.String())
	}
	if payload.Model == nil || payload.Model.Mode != "additive" || payload.Model.Period != 12 {
		t.Errorf("unexpected model metadata: %+v", payload.Model)
	}
	if len(payload.Fitted) != 12 {
		t.Errorf("len(Fitted) = %d, want 12 (n - period)", len(payload.Fitted))
	}
	if len(payload.Forecasts) != 2 || payload.Forecasts[0].Timestamp != "1951-01-01" {
		t.Errorf("unexpected forecasts: %+v", payload.Forecasts)
	}
	if stderr.Len() != 0 {
		t.Errorf("expected empty stderr for JSON output, got %q", stderr.String())
	}
}

func TestRun_AppINIAndTableOutput(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	csvPath := filepath.Join(dir, "monthly.csv")
	if err := os.WriteFile(csvPath, []byte(sampleMonthlyCSV), 0o600); err != nil {
		t.Fatalf("write csv: %v", err)
	}
	iniContent := `
[input]
file = ` + csvPath + `

[model]
seasonal = auto

[forecast]
steps = 2
pi = true
confidence = 0.80, 0.95

[output]
format = table
`
	if err := os.WriteFile(filepath.Join(dir, "app.ini"), []byte(iniContent), 0o600); err != nil {
		t.Fatalf("write app.ini: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := Run(nil, dir, strings.NewReader(""), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("Run() code = %d, stderr = %s", code, stderr.String())
	}

	out := stdout.String()
	if !strings.Contains(out, "LOWER_80") || !strings.Contains(out, "UPPER_95") || !strings.Contains(out, "1951-01-01") {
		t.Errorf("unexpected table output:\n%s", out)
	}
	errOut := stderr.String()
	for _, want := range []string{"MAPE=", "alpha=", "beta=", "phi="} {
		if !strings.Contains(errOut, want) {
			t.Errorf("expected %q in default stderr summary, got %q", want, errOut)
		}
	}
}

func TestRun_ErrorExitCodes(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := Run([]string{"--seasonal", "bogus", "--file", "-"}, t.TempDir(), strings.NewReader(sampleMonthlyCSV), &stdout, &stderr)
	if code != 2 {
		t.Errorf("config error exit code = %d, want 2", code)
	}

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"--file", filepath.Join(t.TempDir(), "nonexistent.csv")}, t.TempDir(), strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Errorf("missing file error exit code = %d, want 1", code)
	}

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"--help"}, t.TempDir(), strings.NewReader(""), &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), "Usage:") {
		t.Errorf("help exit code = %d, stdout = %q", code, stdout.String())
	}
}

func TestRun_PanelCSVWithFilterAndGroupBy(t *testing.T) {
	t.Parallel()

	var sb strings.Builder
	sb.WriteString("LOCATION,TIME,Value\n")
	for _, loc := range []string{"AUT", "BEL"} {
		for m := 1; m <= 12; m++ {
			sb.WriteString(loc + ",2021-" + pad2(m) + "," + pad2(m+10) + "\n")
		}
	}

	var stdout, stderr bytes.Buffer
	code := Run(
		[]string{"--file", "-", "--time-col", "TIME", "--value-col", "Value", "--group-by", "LOCATION", "--period", "4", "--steps", "2", "--metrics"},
		t.TempDir(),
		strings.NewReader(sb.String()),
		&stdout,
		&stderr,
	)
	if code != 0 {
		t.Fatalf("Run(group-by) code = %d, stderr = %s", code, stderr.String())
	}
	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("got %d CSV lines, want 5 (header + 2x2 forecasts):\n%s", len(lines), stdout.String())
	}
	if lines[0] != "LOCATION,timestamp,forecast" {
		t.Errorf("header = %q, want LOCATION,timestamp,forecast", lines[0])
	}
	if !strings.HasPrefix(lines[1], "AUT,2022-01,") || !strings.HasPrefix(lines[3], "BEL,2022-01,") {
		t.Errorf("unexpected grouped rows:\n%s", stdout.String())
	}
	if !strings.Contains(stderr.String(), "group=AUT ") || !strings.Contains(stderr.String(), "group=BEL ") {
		t.Errorf("expected grouped metrics on stderr, got %q", stderr.String())
	}

	// JSON grouped output with --filter.
	stdout.Reset()
	stderr.Reset()
	code = Run(
		[]string{"--file", "-", "--time-col", "TIME", "--value-col", "Value", "--filter", "LOCATION=BEL", "--group-by", "LOCATION", "--period", "4", "--steps", "2", "--format", "json"},
		t.TempDir(),
		strings.NewReader(sb.String()),
		&stdout,
		&stderr,
	)
	if code != 0 {
		t.Fatalf("Run(filter+group json) code = %d, stderr = %s", code, stderr.String())
	}
	var grouped struct {
		Groups []struct {
			Group     string `json:"group"`
			Forecasts []struct {
				Timestamp string `json:"timestamp"`
			} `json:"forecasts"`
		} `json:"groups"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &grouped); err != nil {
		t.Fatalf("unmarshal grouped json: %v", err)
	}
	if len(grouped.Groups) != 1 || grouped.Groups[0].Group != "BEL" || len(grouped.Groups[0].Forecasts) != 2 {
		t.Errorf("unexpected grouped json: %+v", grouped)
	}
}

func pad2(n int) string {
	if n < 10 {
		return "0" + string(rune('0'+n))
	}
	return string(rune('0'+n/10)) + string(rune('0'+n%10))
}
