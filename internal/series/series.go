// Package series ingests timestamped CSV observations and enforces regular cadences.
package series

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Observation is a single timestamped numeric measurement in the series.
type Observation struct {
	Time  time.Time
	Value float64
}

// Options configures CSV parsing, filtering, grouping, and timestamp layout detection.
type Options struct {
	TimeCol    string
	ValueCol   string
	TimeFormat string
	Filter     string
	GroupBy    string
	NoHeader   bool
}

// GroupSeries pairs a group's identifier values with its validated Series.
type GroupSeries struct {
	Key       string
	GroupVals []string
	Series    *Series
}

// CadenceKind identifies how consecutive Observations step through time.
type CadenceKind int

const (
	// CadenceDuration represents a constant elapsed time.Duration between Observations.
	CadenceDuration CadenceKind = iota + 1
	// CadenceMonths represents a regular calendar-month step (1, 2, 3, 4, 6, 12 months).
	CadenceMonths
	// CadenceDaysWallClock represents a calendar day step preserving wall-clock time across DST.
	CadenceDaysWallClock
)

// Cadence describes the uniform step between consecutive Observations.
type Cadence struct {
	Kind       CadenceKind
	Duration   time.Duration
	Months     int
	EndOfMonth bool
}

// Series is a chronologically sorted, regular sequence of Observations.
type Series struct {
	Observations []Observation
	Cadence      Cadence
	TimeLayout   string
}

var knownTimeLayouts = []string{
	time.RFC3339Nano,
	time.RFC3339,
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	"2006-01-02T15:04",
	"2006-01-02 15:04",
	"2006-01-02",
	"2006-01",
	"2006/01/02 15:04:05",
	"2006/01/02",
}

// ReadCSV parses a CSV stream into a single validated, chronologically regular Series.
func ReadCSV(r io.Reader, opts Options) (*Series, error) {
	opts.GroupBy = ""
	groups, err := ReadGroupedCSV(r, opts)
	if err != nil {
		return nil, err
	}
	return groups[0].Series, nil
}

// ReadGroupedCSV parses a CSV stream, applies optional row filters, and partitions rows
// by GroupBy columns into validated regular Series in encounter order.
func ReadGroupedCSV(r io.Reader, opts Options) ([]GroupSeries, error) {
	br := bufio.NewReader(r)
	if bom, err := br.Peek(3); err == nil && len(bom) == 3 && bom[0] == 0xEF && bom[1] == 0xBB && bom[2] == 0xBF {
		_, _ = br.Discard(3)
	}

	cr := csv.NewReader(br)
	cr.FieldsPerRecord = -1

	records, err := cr.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("read csv: %w", err)
	}
	if len(records) == 0 {
		return nil, errors.New("csv input is empty")
	}

	startRow := 0
	timeIdx, valIdx := 0, 1
	var filterRules []indexedFilter
	var groupIdxs []int

	if !opts.NoHeader {
		header := records[0]
		if len(header) > 0 {
			header[0] = strings.TrimPrefix(header[0], "\ufeff")
		}
		timeIdx, valIdx, err = resolveColumns(header, opts.TimeCol, opts.ValueCol)
		if err != nil {
			return nil, err
		}
		filterRules, err = resolveFilterRules(header, opts.Filter)
		if err != nil {
			return nil, err
		}
		groupIdxs, err = resolveGroupCols(header, opts.GroupBy)
		if err != nil {
			return nil, err
		}
		startRow = 1
	} else {
		if opts.Filter != "" || opts.GroupBy != "" {
			return nil, errors.New("filter and group-by require a CSV header row")
		}
		if len(records[0]) < 2 {
			return nil, fmt.Errorf("expected at least 2 columns, got %d", len(records[0]))
		}
	}

	rawRows := records[startRow:]
	filteredRows, rowNums := filterCSVRows(rawRows, startRow, filterRules)
	if len(filteredRows) == 0 {
		return nil, errors.New("no observations match the filter")
	}

	layout, err := resolveTimeLayout(filteredRows, timeIdx, opts.TimeFormat)
	if err != nil {
		return nil, err
	}

	type bucket struct {
		key       string
		groupVals []string
		points    []Observation
	}
	var order []string
	buckets := map[string]*bucket{}

	minCols := max(timeIdx, valIdx) + 1
	for _, idx := range groupIdxs {
		if idx+1 > minCols {
			minCols = idx + 1
		}
	}

	for i, row := range filteredRows {
		rowNum := rowNums[i]
		if len(row) < minCols {
			return nil, fmt.Errorf("csv row %d: has %d columns, expected at least %d", rowNum, len(row), minCols)
		}

		ts, err := parseTimestamp(strings.TrimSpace(row[timeIdx]), layout)
		if err != nil {
			return nil, fmt.Errorf("csv row %d: timestamp %q: %w", rowNum, row[timeIdx], err)
		}

		valStr := strings.TrimSpace(row[valIdx])
		val, err := strconv.ParseFloat(valStr, 64)
		if err != nil || math.IsNaN(val) || math.IsInf(val, 0) {
			return nil, fmt.Errorf("csv row %d: invalid target number %q", rowNum, row[valIdx])
		}

		var groupVals []string
		key := ""
		if len(groupIdxs) > 0 {
			groupVals = make([]string, len(groupIdxs))
			for j, gi := range groupIdxs {
				groupVals[j] = strings.TrimSpace(row[gi])
			}
			key = strings.Join(groupVals, "|")
		}

		b, exists := buckets[key]
		if !exists {
			b = &bucket{key: key, groupVals: groupVals}
			buckets[key] = b
			order = append(order, key)
		}
		b.points = append(b.points, Observation{Time: ts, Value: val})
	}

	out := make([]GroupSeries, 0, len(order))
	for _, key := range order {
		b := buckets[key]
		s, err := buildValidatedSeries(b.points, layout)
		if err != nil {
			if key != "" {
				return nil, fmt.Errorf("group %q: %w", key, err)
			}
			return nil, err
		}
		out = append(out, GroupSeries{
			Key:       key,
			GroupVals: b.groupVals,
			Series:    s,
		})
	}

	return out, nil
}

type indexedFilter struct {
	colIdx int
	value  string
}

func resolveFilterRules(header []string, raw string) ([]indexedFilter, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var rules []indexedFilter
	for _, clause := range strings.Split(raw, ",") {
		clause = strings.TrimSpace(clause)
		if clause == "" {
			continue
		}
		col, val, ok := strings.Cut(clause, "=")
		if !ok || strings.TrimSpace(col) == "" {
			return nil, fmt.Errorf("invalid filter %q (expected col=value)", clause)
		}
		idx, err := requireHeader(header, "filter", strings.TrimSpace(col))
		if err != nil {
			return nil, err
		}
		rules = append(rules, indexedFilter{colIdx: idx, value: strings.TrimSpace(val)})
	}
	return rules, nil
}

func resolveGroupCols(header []string, raw string) ([]int, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	var idxs []int
	for _, col := range strings.Split(raw, ",") {
		col = strings.TrimSpace(col)
		if col == "" {
			continue
		}
		idx, err := requireHeader(header, "group-by", col)
		if err != nil {
			return nil, err
		}
		idxs = append(idxs, idx)
	}
	return idxs, nil
}

func filterCSVRows(rows [][]string, startRow int, rules []indexedFilter) ([][]string, []int) {
	filtered := make([][]string, 0, len(rows))
	rowNums := make([]int, 0, len(rows))
	for i, row := range rows {
		matched := true
		for _, r := range rules {
			if r.colIdx >= len(row) || strings.TrimSpace(row[r.colIdx]) != r.value {
				matched = false
				break
			}
		}
		if matched {
			filtered = append(filtered, row)
			rowNums = append(rowNums, startRow+i+1)
		}
	}
	return filtered, rowNums
}

func buildValidatedSeries(points []Observation, layout string) (*Series, error) {
	if len(points) < 2 {
		return nil, fmt.Errorf("need at least 2 observations to detect cadence, got %d", len(points))
	}

	sort.Slice(points, func(i, j int) bool {
		return points[i].Time.Before(points[j].Time)
	})

	for i := 1; i < len(points); i++ {
		if points[i].Time.Equal(points[i-1].Time) {
			return nil, fmt.Errorf("duplicate timestamp %s at sorted index %d", points[i].Time.Format(layout), i)
		}
	}

	cadence, err := detectCadence(points, layout)
	if err != nil {
		return nil, err
	}

	return &Series{
		Observations: points,
		Cadence:      cadence,
		TimeLayout:   layout,
	}, nil
}

// Values returns the numeric target values in chronological order.
func (s *Series) Values() []float64 {
	vals := make([]float64, len(s.Observations))
	for i, obs := range s.Observations {
		vals[i] = obs.Value
	}
	return vals
}

// FormatTime formats a timestamp using the series' detected or configured layout.
func (s *Series) FormatTime(t time.Time) string {
	return t.Format(s.TimeLayout)
}

// FutureTimestamps returns the next steps timestamps following the last Observation.
func (s *Series) FutureTimestamps(steps int) []time.Time {
	if len(s.Observations) == 0 || steps <= 0 {
		return []time.Time{}
	}
	anchor := s.Observations[0].Time
	base := len(s.Observations) - 1
	out := make([]time.Time, steps)
	for h := 1; h <= steps; h++ {
		out[h-1] = s.Cadence.stepFrom(anchor, base+h)
	}
	return out
}

// ResolveHorizonSteps converts steps, a duration string, or an end timestamp into a step count.
func (s *Series) ResolveHorizonSteps(steps int, horizon, until string) (int, error) {
	if len(s.Observations) == 0 {
		return 0, errors.New("series has no observations")
	}
	if horizon == "" && until == "" {
		if steps <= 0 {
			return 0, fmt.Errorf("steps must be > 0, got %d", steps)
		}
		return steps, nil
	}

	anchor := s.Observations[0].Time
	lastIdx := len(s.Observations) - 1
	lastTime := s.Observations[lastIdx].Time

	var target time.Time
	if horizon != "" {
		dur, err := ParseDuration(horizon)
		if err != nil {
			return 0, fmt.Errorf("invalid --horizon %q: %w", horizon, err)
		}
		if dur <= 0 {
			return 0, fmt.Errorf("--horizon must be > 0, got %s", horizon)
		}
		target = lastTime.Add(dur)
	} else {
		var err error
		target, err = s.parseTargetTime(until)
		if err != nil {
			return 0, fmt.Errorf("invalid --until %q: %w", until, err)
		}
		if !target.After(lastTime) {
			return 0, fmt.Errorf("--until (%s) must be after final observation (%s)", s.FormatTime(target), s.FormatTime(lastTime))
		}
	}

	count := 0
	for h := 1; ; h++ {
		next := s.Cadence.stepFrom(anchor, lastIdx+h)
		if next.After(target) {
			break
		}
		count++
	}
	if count == 0 {
		return 0, fmt.Errorf("target end time %s is before the next cadence step %s", s.FormatTime(target), s.FormatTime(s.Cadence.stepFrom(anchor, lastIdx+1)))
	}
	return count, nil
}

// ParseDuration parses Go durations plus day ('d') and week ('w') suffixes.
func ParseDuration(raw string) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, errors.New("empty duration")
	}

	last := raw[len(raw)-1]
	if last == 'd' || last == 'w' {
		nStr := raw[:len(raw)-1]
		n, err := strconv.ParseFloat(nStr, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return 0, fmt.Errorf("invalid duration %q", raw)
		}
		mult := 24 * time.Hour
		if last == 'w' {
			mult = 7 * 24 * time.Hour
		}
		return time.Duration(n * float64(mult)), nil
	}

	return time.ParseDuration(raw)
}

func (s *Series) parseTargetTime(raw string) (time.Time, error) {
	if t, err := parseTimestamp(raw, s.TimeLayout); err == nil {
		return t, nil
	}
	for _, layout := range knownTimeLayouts {
		if t, err := parseTimestamp(raw, layout); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("could not parse %q with layout %q or standard formats", raw, s.TimeLayout)
}

func resolveColumns(header []string, timeCol, valueCol string) (int, int, error) {
	if len(header) < 2 {
		return 0, 0, fmt.Errorf("csv header must have at least 2 columns, got %d", len(header))
	}

	var err error
	timeIdx := 0
	if timeCol != "" {
		timeIdx, err = requireHeader(header, "time", timeCol)
		if err != nil {
			return 0, 0, err
		}
	}

	valIdx := 1
	if valueCol != "" {
		valIdx, err = requireHeader(header, "value", valueCol)
		if err != nil {
			return 0, 0, err
		}
	}

	if timeCol != "" && valueCol == "" && valIdx == timeIdx {
		if timeIdx == 1 {
			valIdx = 0
		} else {
			valIdx = 1
		}
	} else if valueCol != "" && timeCol == "" && timeIdx == valIdx {
		if valIdx == 0 {
			timeIdx = 1
		} else {
			timeIdx = 0
		}
	}

	if timeIdx == valIdx {
		return 0, 0, fmt.Errorf("time column and value column resolve to the same index (%d)", timeIdx)
	}

	return timeIdx, valIdx, nil
}

func requireHeader(header []string, role, target string) (int, error) {
	for i, col := range header {
		if strings.TrimSpace(col) == target {
			return i, nil
		}
	}
	return -1, fmt.Errorf("%s column %q not found in header %v", role, target, header)
}

func resolveTimeLayout(rows [][]string, timeIdx int, explicit string) (string, error) {
	if explicit != "" {
		return normalizeTimeLayout(explicit), nil
	}
	if timeIdx >= len(rows[0]) {
		return "", fmt.Errorf("csv row 2: missing column index %d", timeIdx)
	}
	first := strings.TrimSpace(rows[0][timeIdx])
	for _, layout := range knownTimeLayouts {
		if _, err := parseTimestamp(first, layout); err != nil {
			continue
		}
		allMatch := true
		for _, row := range rows[1:] {
			if timeIdx >= len(row) {
				allMatch = false
				break
			}
			if _, err := parseTimestamp(strings.TrimSpace(row[timeIdx]), layout); err != nil {
				allMatch = false
				break
			}
		}
		if allMatch {
			return layout, nil
		}
	}
	return "", fmt.Errorf("could not auto-detect timestamp format from %q; specify --time-format", first)
}

func normalizeTimeLayout(layout string) string {
	if strings.Contains(layout, "2006") {
		return layout
	}
	replacer := strings.NewReplacer(
		"YYYY", "2006",
		"YY", "06",
		"MM", "01",
		"DD", "02",
		"HH", "15",
		"mm", "04",
		"ss", "05",
		"SSS", "000",
	)
	return replacer.Replace(layout)
}

func parseTimestamp(raw, layout string) (time.Time, error) {
	return time.ParseInLocation(layout, raw, time.UTC)
}

func detectCadence(points []Observation, layout string) (Cadence, error) {
	if c, ok := detectMonthCadence(points); ok {
		return c, nil
	}

	step := points[1].Time.Sub(points[0].Time)
	if step > 0 {
		matched := true
		for i := 2; i < len(points); i++ {
			if points[i].Time.Sub(points[i-1].Time) != step {
				matched = false
				break
			}
		}
		if matched {
			return Cadence{Kind: CadenceDuration, Duration: step}, nil
		}
	}

	if c, ok := detectWallClockDayCadence(points); ok {
		return c, nil
	}

	// Find the first irregular gap to report an actionable error.
	for i := 2; i < len(points); i++ {
		if points[i].Time.Sub(points[i-1].Time) != step {
			return Cadence{}, fmt.Errorf(
				"irregular time series: step between %s and %s is %s (expected %s)",
				points[i-1].Time.Format(layout),
				points[i].Time.Format(layout),
				points[i].Time.Sub(points[i-1].Time),
				step,
			)
		}
	}

	return Cadence{}, errors.New("could not determine a regular cadence")
}

func detectMonthCadence(points []Observation) (Cadence, bool) {
	t0, t1 := points[0].Time, points[1].Time
	if !sameClockAndZone(t0, t1) {
		return Cadence{}, false
	}

	monthDiff := (t1.Year()-t0.Year())*12 + int(t1.Month()-t0.Month())
	switch monthDiff {
	case 1, 2, 3, 4, 6, 12:
	default:
		return Cadence{}, false
	}

	eom := isLastDayOfMonth(t0) && isLastDayOfMonth(t1) &&
		(t0.Day() != t1.Day() || t0.Day() >= 28)

	c := Cadence{
		Kind:       CadenceMonths,
		Months:     monthDiff,
		EndOfMonth: eom,
	}
	for i := 1; i < len(points); i++ {
		want := c.stepFrom(t0, i)
		if !points[i].Time.Equal(want) {
			return Cadence{}, false
		}
	}
	return c, true
}

func detectWallClockDayCadence(points []Observation) (Cadence, bool) {
	t0 := points[0].Time
	c := Cadence{Kind: CadenceDaysWallClock}
	for i := 1; i < len(points); i++ {
		if !points[i].Time.Equal(c.stepFrom(t0, i)) {
			return Cadence{}, false
		}
	}
	return c, true
}

func (c Cadence) stepFrom(anchor time.Time, steps int) time.Time {
	switch c.Kind {
	case CadenceDuration:
		return anchor.Add(time.Duration(steps) * c.Duration)
	case CadenceMonths:
		return addCalendarMonths(anchor, steps*c.Months, c.EndOfMonth)
	case CadenceDaysWallClock:
		return anchor.AddDate(0, 0, steps)
	default:
		return anchor
	}
}

func addCalendarMonths(anchor time.Time, months int, endOfMonth bool) time.Time {
	totalMonths := anchor.Year()*12 + int(anchor.Month()-1) + months
	year := totalMonths / 12
	if totalMonths < 0 && totalMonths%12 != 0 {
		year--
	}
	month := time.Month((totalMonths%12+12)%12 + 1)

	lastDay := daysInMonth(year, month)
	day := anchor.Day()
	if endOfMonth || day > lastDay {
		day = lastDay
	}

	return time.Date(
		year,
		month,
		day,
		anchor.Hour(),
		anchor.Minute(),
		anchor.Second(),
		anchor.Nanosecond(),
		anchor.Location(),
	)
}

func sameClockAndZone(a, b time.Time) bool {
	return a.Hour() == b.Hour() &&
		a.Minute() == b.Minute() &&
		a.Second() == b.Second() &&
		a.Nanosecond() == b.Nanosecond() &&
		a.Location().String() == b.Location().String()
}

func isLastDayOfMonth(t time.Time) bool {
	return t.Day() == daysInMonth(t.Year(), t.Month())
}

func daysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}
