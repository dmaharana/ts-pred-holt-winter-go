package series

import (
	"strings"
	"testing"
	"time"
)

func TestReadCSV_DefaultColumnsAndSort(t *testing.T) {
	t.Parallel()

	csvData := `date,passengers
1949-03-01,132
1949-01-01,112
1949-02-01,118
1949-04-01,129
`
	s, err := ReadCSV(strings.NewReader(csvData), Options{})
	if err != nil {
		t.Fatalf("ReadCSV() unexpected error: %v", err)
	}

	if len(s.Observations) != 4 {
		t.Fatalf("len(Observations) = %d, want 4", len(s.Observations))
	}
	wantVals := []float64{112, 118, 132, 129}
	for i, want := range wantVals {
		if s.Observations[i].Value != want {
			t.Errorf("Observations[%d].Value = %v, want %v", i, s.Observations[i].Value, want)
		}
	}

	next := s.FutureTimestamps(2)
	wantTimes := []string{"1949-05-01", "1949-06-01"}
	for i, wt := range wantTimes {
		if got := s.FormatTime(next[i]); got != wt {
			t.Errorf("Future[%d] = %q, want %q", i, got, wt)
		}
	}
}

func TestReadCSV_NamedColumnsAndNoHeader(t *testing.T) {
	t.Parallel()

	namedCSV := `id,ts,region,sales
1,2026-01-01 00:00:00,east,10.5
2,2026-01-01 01:00:00,east,12.0
3,2026-01-01 02:00:00,east,14.5
`
	s, err := ReadCSV(strings.NewReader(namedCSV), Options{
		TimeCol:  "ts",
		ValueCol: "sales",
	})
	if err != nil {
		t.Fatalf("ReadCSV(named) error: %v", err)
	}
	if s.Observations[2].Value != 14.5 {
		t.Errorf("Observations[2].Value = %v, want 14.5", s.Observations[2].Value)
	}

	reversedCSV := "sales,ts\n10.5,2026-01-01\n12.0,2026-01-02\n"
	sRev, err := ReadCSV(strings.NewReader(reversedCSV), Options{TimeCol: "ts"})
	if err != nil {
		t.Fatalf("ReadCSV(reversed time-col only) error: %v", err)
	}
	if sRev.Observations[1].Value != 12.0 {
		t.Errorf("Observations[1].Value = %v, want 12.0", sRev.Observations[1].Value)
	}

	headerlessCSV := `2026-01-01,100
2026-01-02,110
2026-01-03,120
`
	s2, err := ReadCSV(strings.NewReader(headerlessCSV), Options{NoHeader: true})
	if err != nil {
		t.Fatalf("ReadCSV(noHeader) error: %v", err)
	}
	if len(s2.Observations) != 3 || s2.Observations[1].Value != 110 {
		t.Errorf("unexpected headerless series: %+v", s2.Observations)
	}
}

func TestReadCSV_EndOfMonthCalendarCadence(t *testing.T) {
	t.Parallel()

	csvData := `month,val
2024-01-31,10
2024-02-29,20
2024-03-31,30
2024-04-30,40
`
	s, err := ReadCSV(strings.NewReader(csvData), Options{})
	if err != nil {
		t.Fatalf("ReadCSV() error: %v", err)
	}
	next := s.FutureTimestamps(2)
	if got := s.FormatTime(next[0]); got != "2024-05-31" {
		t.Errorf("next[0] = %q, want 2024-05-31", got)
	}
	if got := s.FormatTime(next[1]); got != "2024-06-30" {
		t.Errorf("next[1] = %q, want 2024-06-30", got)
	}
}

func TestReadCSV_RejectsDuplicatesAndGaps(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		csv  string
	}{
		{
			name: "duplicate timestamp",
			csv:  "t,v\n2026-01-01,1\n2026-01-01,2\n2026-01-02,3\n",
		},
		{
			name: "missing day gap",
			csv:  "t,v\n2026-01-01,1\n2026-01-02,2\n2026-01-04,4\n",
		},
		{
			name: "single observation",
			csv:  "t,v\n2026-01-01,1\n",
		},
		{
			name: "non-numeric value",
			csv:  "t,v\n2026-01-01,1\n2026-01-02,abc\n",
		},
		{
			name: "NaN value",
			csv:  "t,v\n2026-01-01,1\n2026-01-02,NaN\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := ReadCSV(strings.NewReader(tt.csv), Options{})
			if err == nil {
				t.Fatalf("expected error for %s, got nil", tt.name)
			}
		})
	}
}

func TestSeries_ResolveHorizonSteps(t *testing.T) {
	t.Parallel()

	csvData := `t,v
2026-01-01 00:00:00,10
2026-01-01 06:00:00,20
2026-01-01 12:00:00,30
`
	s, err := ReadCSV(strings.NewReader(csvData), Options{})
	if err != nil {
		t.Fatalf("ReadCSV() error: %v", err)
	}

	n, err := s.ResolveHorizonSteps(0, "1d", "")
	if err != nil {
		t.Fatalf("ResolveHorizonSteps(1d) error: %v", err)
	}
	if n != 4 {
		t.Errorf("steps for 1d on 6h cadence = %d, want 4", n)
	}

	// Non-aligned until emits steps <= until.
	n2, err := s.ResolveHorizonSteps(0, "", "2026-01-02 03:00:00")
	if err != nil {
		t.Fatalf("ResolveHorizonSteps(until) error: %v", err)
	}
	if n2 != 2 {
		t.Errorf("steps for until 03:00 next day = %d, want 2", n2)
	}

	if _, err := s.ResolveHorizonSteps(0, "", "2026-01-01 12:00:00"); err == nil {
		t.Error("expected error when --until is not after last observation")
	}
	if _, err := s.ResolveHorizonSteps(0, "2h", ""); err == nil {
		t.Error("expected error when --horizon is shorter than one step")
	}
}

func TestReadCSV_CustomTimeFormat(t *testing.T) {
	t.Parallel()

	csvData := `dt,val
01/02/2026,5
02/02/2026,6
03/02/2026,7
`
	s, err := ReadCSV(strings.NewReader(csvData), Options{TimeFormat: "02/01/2006"})
	if err != nil {
		t.Fatalf("ReadCSV(custom format) error: %v", err)
	}
	wantLast := time.Date(2026, 2, 3, 0, 0, 0, 0, time.UTC)
	if !s.Observations[2].Time.Equal(wantLast) {
		t.Errorf("last time = %v, want %v", s.Observations[2].Time, wantLast)
	}
}

func TestReadCSV_UTF8BOMQuotedAndHumanTimeFormat(t *testing.T) {
	t.Parallel()

	bomCSV := "\xef\xbb\xbf\"LOCATION\",\"TIME\",\"Value\"\n\"AUT\",\"2003-06\",4.9\n\"AUT\",\"2003-07\",4.8\n\"AUT\",\"2003-08\",4.8\n"
	s, err := ReadCSV(strings.NewReader(bomCSV), Options{
		TimeCol:    "TIME",
		ValueCol:   "Value",
		TimeFormat: "YYYY-MM",
	})
	if err != nil {
		t.Fatalf("ReadCSV(BOM + YYYY-MM) error: %v", err)
	}
	if len(s.Observations) != 3 {
		t.Fatalf("len(Observations) = %d, want 3", len(s.Observations))
	}
	if got := s.FormatTime(s.FutureTimestamps(1)[0]); got != "2003-09" {
		t.Errorf("next month = %q, want 2003-09", got)
	}
}

func TestReadGroupedCSV_FilterAndGroupBy(t *testing.T) {
	t.Parallel()

	panelCSV := `LOCATION,SUBJECT,TIME,Value
AUT,TOT,2020-01,5.0
BEL,TOT,2020-01,6.0
AUT,YTH,2020-01,9.0
AUT,TOT,2020-02,5.1
BEL,TOT,2020-02,6.2
AUT,YTH,2020-02,9.2
`
	// Filter to a single series.
	filtered, err := ReadCSV(strings.NewReader(panelCSV), Options{
		TimeCol:  "TIME",
		ValueCol: "Value",
		Filter:   "LOCATION=AUT,SUBJECT=TOT",
	})
	if err != nil {
		t.Fatalf("ReadCSV(filter) error: %v", err)
	}
	if len(filtered.Observations) != 2 || filtered.Observations[1].Value != 5.1 {
		t.Errorf("unexpected filtered series: %+v", filtered.Observations)
	}

	// Filter + GroupBy across locations.
	groups, err := ReadGroupedCSV(strings.NewReader(panelCSV), Options{
		TimeCol:  "TIME",
		ValueCol: "Value",
		Filter:   "SUBJECT=TOT",
		GroupBy:  "LOCATION",
	})
	if err != nil {
		t.Fatalf("ReadGroupedCSV() error: %v", err)
	}
	if len(groups) != 2 {
		t.Fatalf("len(groups) = %d, want 2", len(groups))
	}
	if groups[0].Key != "AUT" || groups[1].Key != "BEL" {
		t.Errorf("group keys = (%q, %q), want (AUT, BEL)", groups[0].Key, groups[1].Key)
	}
	if groups[1].Series.Observations[1].Value != 6.2 {
		t.Errorf("BEL[1].Value = %v, want 6.2", groups[1].Series.Observations[1].Value)
	}

	// Non-matching filter errors cleanly.
	if _, err := ReadCSV(strings.NewReader(panelCSV), Options{
		TimeCol:  "TIME",
		ValueCol: "Value",
		Filter:   "LOCATION=XYZ",
	}); err == nil {
		t.Error("expected error when filter matches 0 rows")
	}
}
