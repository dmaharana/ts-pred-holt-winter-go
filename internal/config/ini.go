package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

func loadINIFile(cfg *Config, explicitPath string, hasExplicit bool, workDir string) error {
	path := explicitPath
	if !hasExplicit {
		path = filepath.Join(workDir, "app.ini")
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if !hasExplicit && errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read config %q: %w", path, err)
	}

	return applyINI(cfg, string(data))
}

func applyINI(cfg *Config, content string) error {
	section := ""
	iniHorizonSet := map[string]bool{}
	scanner := bufio.NewScanner(strings.NewReader(content))
	lineNum := 0

	for scanner.Scan() {
		lineNum++
		line := stripINIComment(strings.TrimSpace(scanner.Text()))
		if line == "" {
			continue
		}

		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			switch section {
			case "input", "model", "forecast", "output":
			default:
				return fmt.Errorf("app.ini line %d: unknown section %q", lineNum, section)
			}
			continue
		}

		eqIdx := strings.IndexByte(line, '=')
		if eqIdx < 0 {
			return fmt.Errorf("app.ini line %d: expected key = value", lineNum)
		}

		key := strings.ToLower(strings.TrimSpace(line[:eqIdx]))
		val := unquoteINI(strings.TrimSpace(line[eqIdx+1:]))
		if val == "" {
			continue
		}

		if err := setINIKey(cfg, section, key, val, iniHorizonSet); err != nil {
			return fmt.Errorf("app.ini line %d: %w", lineNum, err)
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("scan app.ini: %w", err)
	}

	if len(iniHorizonSet) > 1 {
		return errors.New("app.ini [forecast]: specify at most one of steps, horizon, or until")
	}

	return nil
}

func setINIKey(
	cfg *Config,
	section string,
	key string,
	val string,
	iniHorizonSet map[string]bool,
) error {
	switch section {
	case "input":
		return setInputINIKey(&cfg.Input, key, val)
	case "model":
		return setModelINIKey(&cfg.Model, key, val)
	case "forecast":
		return setForecastINIKey(&cfg.Forecast, key, val, iniHorizonSet)
	case "output":
		return setOutputINIKey(&cfg.Output, key, val)
	default:
		return fmt.Errorf("key %q must be inside a section ([input], [model], [forecast], [output])", key)
	}
}

func setInputINIKey(in *InputConfig, key, val string) error {
	switch key {
	case "file":
		in.File = val
	case "time_col":
		in.TimeCol = val
	case "value_col":
		in.ValueCol = val
	case "time_format":
		in.TimeFormat = val
	case "filter":
		in.Filter = val
	case "group_by":
		in.GroupBy = val
	case "no_header":
		b, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("no_header: %w", err)
		}
		in.NoHeader = b
	default:
		return fmt.Errorf("unknown [input] key %q", key)
	}
	return nil
}

func setModelINIKey(m *ModelConfig, key, val string) error {
	switch key {
	case "seasonal":
		m.Seasonal = strings.ToLower(val)
	case "period":
		p, err := strconv.Atoi(val)
		if err != nil {
			return fmt.Errorf("period: %w", err)
		}
		m.Period = p
	case "damped":
		b, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("damped: %w", err)
		}
		m.Damped = b
	case "loss_steps":
		ls, err := strconv.Atoi(val)
		if err != nil {
			return fmt.Errorf("loss_steps: %w", err)
		}
		m.LossSteps = ls
	case "alpha", "beta", "gamma", "phi":
		f, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		switch key {
		case "alpha":
			m.Alpha = &f
		case "beta":
			m.Beta = &f
		case "gamma":
			m.Gamma = &f
		case "phi":
			m.Phi = &f
			m.Damped = true
		}
	default:
		return fmt.Errorf("unknown [model] key %q", key)
	}
	return nil
}

func setForecastINIKey(fc *ForecastConfig, key, val string, iniHorizonSet map[string]bool) error {
	switch key {
	case "steps":
		n, err := strconv.Atoi(val)
		if err != nil {
			return fmt.Errorf("steps: %w", err)
		}
		setHorizonChoice(fc, n, "", "")
		iniHorizonSet["steps"] = true
	case "horizon":
		setHorizonChoice(fc, 0, val, "")
		iniHorizonSet["horizon"] = true
	case "until":
		setHorizonChoice(fc, 0, "", val)
		iniHorizonSet["until"] = true
	case "pi":
		b, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("pi: %w", err)
		}
		fc.PI = b
	case "confidence":
		levels, err := parseConfidenceList(val)
		if err != nil {
			return fmt.Errorf("confidence: %w", err)
		}
		fc.Confidence = levels
	case "seed":
		s, err := strconv.ParseUint(val, 10, 64)
		if err != nil {
			return fmt.Errorf("seed: %w", err)
		}
		fc.Seed = s
	default:
		return fmt.Errorf("unknown [forecast] key %q", key)
	}
	return nil
}

func setOutputINIKey(out *OutputConfig, key, val string) error {
	switch key {
	case "format":
		out.Format = strings.ToLower(val)
	case "metrics":
		b, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("metrics: %w", err)
		}
		out.Metrics = b
	case "include_fitted":
		b, err := strconv.ParseBool(val)
		if err != nil {
			return fmt.Errorf("include_fitted: %w", err)
		}
		out.IncludeFitted = b
	default:
		return fmt.Errorf("unknown [output] key %q", key)
	}
	return nil
}

func stripINIComment(line string) string {
	inQuotes := false
	var quoteChar byte
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if inQuotes {
			if ch == quoteChar {
				inQuotes = false
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			inQuotes = true
			quoteChar = ch
			continue
		}
		if ch == '#' || ch == ';' {
			return strings.TrimSpace(line[:i])
		}
	}
	return line
}

func unquoteINI(val string) string {
	if len(val) >= 2 {
		if (val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'') {
			return val[1 : len(val)-1]
		}
	}
	return val
}
