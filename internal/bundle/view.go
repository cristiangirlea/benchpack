package bundle

// Output statuses for a run, relative to the bundle's expected output.
const (
	OutputMatch         = "match"
	OutputMismatch      = "mismatch"
	OutputNotRecorded   = "not_recorded"
	OutputNotApplicable = "not_applicable"
)

// MetricValue is one metric of one run. Known is false and Value is nil when
// the value was not recorded; it is never replaced by zero.
type MetricValue struct {
	Metric string   `json:"metric"`
	Unit   string   `json:"unit"`
	Known  bool     `json:"known"`
	Value  *float64 `json:"value"`
}

// RunView is one run as it appears in result documents. Every run of the
// input is carried over, whatever its status.
type RunView struct {
	RunID        string        `json:"run_id"`
	Status       string        `json:"status"`
	Reason       string        `json:"reason"`
	OutputStatus string        `json:"output_status"`
	Output       *Output       `json:"output"`
	Values       []MetricValue `json:"values"`
}

// RunCounts counts runs per status.
type RunCounts struct {
	Measured int `json:"measured"`
	Failed   int `json:"failed"`
	NotRun   int `json:"not_run"`
	Other    int `json:"other"`
}

// CountRuns tallies the bundle's runs by status.
func CountRuns(b *Bundle) RunCounts {
	var c RunCounts
	for _, r := range b.Runs {
		switch r.Status {
		case StatusMeasured:
			c.Measured++
		case StatusFailed:
			c.Failed++
		case StatusNotRun:
			c.NotRun++
		default:
			c.Other++
		}
	}
	return c
}

// OutputStatus compares a run's recorded output with the expected output.
func OutputStatus(b *Bundle, r *Run) string {
	if r.Status == StatusNotRun {
		return OutputNotApplicable
	}
	if r.Output == nil || b.ExpectedOutput == nil {
		return OutputNotRecorded
	}
	got, want := r.Output, b.ExpectedOutput
	if got.Count == nil || want.Count == nil {
		return OutputNotRecorded
	}
	if *got.Count != *want.Count || got.Digest != want.Digest {
		return OutputMismatch
	}
	return OutputMatch
}

// Views returns every run, in input order, with one value slot per declared
// metric in declaration order.
func Views(b *Bundle) []RunView {
	views := make([]RunView, 0, len(b.Runs))
	for i := range b.Runs {
		r := &b.Runs[i]
		view := RunView{
			RunID:        r.RunID,
			Status:       r.Status,
			Reason:       r.Reason,
			OutputStatus: OutputStatus(b, r),
			Output:       r.Output,
			Values:       make([]MetricValue, 0, len(b.Measurement.Metrics)),
		}
		for _, m := range b.Measurement.Metrics {
			mv := MetricValue{Metric: m.Name, Unit: m.Unit}
			if value, ok := r.Metrics[m.Name]; ok && value != nil {
				copied := *value
				mv.Known = true
				mv.Value = &copied
			}
			view.Values = append(view.Values, mv)
		}
		views = append(views, view)
	}
	return views
}
