package proof

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

// Perf verdicts, one per metric, as Polaris judges them.
const (
	PerfImproved               = "improved"
	PerfRegressed              = "regressed"
	PerfWorseWithinThreshold   = "worse, within threshold"
	PerfNoMeasurableDifference = "no measurable difference"
	// PerfInconclusive is a better median the runs cannot back: the two
	// sides' interquartile ranges overlap, yet the change is past the
	// threshold.
	PerfInconclusive = "inconclusive"
)

// MinPerfRuns is the fewest runs per side a perf metric may report: fewer
// cannot tell a change from run-to-run noise.
const MinPerfRuns = 5

// MaxPerfThresholdPct caps a metric's threshold: one looser than this would
// let almost any slowdown pass as noise.
const MaxPerfThresholdPct = 50

// PerfMeta is a perf item's meta: what the profiler measured at the base
// commit and at head, the same way. Polaris fills each metric's ChangePct
// and Verdict, and Regressions.
type PerfMeta struct {
	// BaseSHA is the commit the base side was measured at.
	BaseSHA string `json:"base_sha"`
	// Statistic says in plain words what each run's number is, such as
	// "Slowest 5% of frames (p95)"; empty when the metric names say it.
	Statistic string       `json:"statistic"`
	Metrics   []PerfMetric `json:"metrics"`
	// Regressions counts the metrics whose verdict is PerfRegressed.
	Regressions int `json:"regressions"`
}

// PerfMetric is one measured metric: the median, interquartile range and
// full range of Runs runs on each side.
type PerfMetric struct {
	Name string `json:"name"`
	// Label is the metric's name for a reader, such as "Reader first
	// page"; empty derives one from Name.
	Label string `json:"label"`
	Unit  string `json:"unit"`
	// Better is "lower" or "higher": which way is an improvement.
	Better string `json:"better"`
	Runs   int    `json:"runs"`
	// ThresholdPct is how much worse, in percent of the base, a metric may
	// get before it is a regression; at most MaxPerfThresholdPct.
	ThresholdPct *float64 `json:"threshold_pct"`
	// BaseRuns and HeadRuns are the runs themselves, as bench.sh records
	// them; the medians, quartiles and ranges must be theirs.
	BaseRuns  []float64 `json:"base_runs"`
	HeadRuns  []float64 `json:"head_runs"`
	Base      float64   `json:"base"`
	Head      float64   `json:"head"`
	BaseIQR   []float64 `json:"base_iqr"`
	HeadIQR   []float64 `json:"head_iqr"`
	BaseRange []float64 `json:"base_range"`
	HeadRange []float64 `json:"head_range"`
	// ChangePct is head against base in percent, rounded to 2 places: 0
	// when both are 0, nil when only the base is.
	ChangePct *float64 `json:"change_pct"`
	Verdict   string   `json:"verdict"`
}

// NormalizePerfMeta checks a perf item's meta and judges each metric,
// returning the meta with ChangePct, Verdict and Regressions filled in and
// any other keys, such as dirty, kept.
//
// Noise is judged by the interquartile ranges, so one outlier run cannot
// hide a change. A metric is no measurable difference only when the two
// sides' interquartile ranges overlap and the change is within the
// threshold; 0 at both sides is no change. A worse head past the
// threshold, or worse at all from a base of 0, is a regression. A better head counts as improved only when the
// ranges are apart; past the threshold with overlapping ranges it is
// inconclusive.
func NormalizePerfMeta(meta map[string]any) (map[string]any, error) {
	data, err := json.Marshal(meta)
	if err != nil {
		return nil, fmt.Errorf("perf meta: %w", err)
	}
	var perf PerfMeta
	if err := json.Unmarshal(data, &perf); err != nil {
		return nil, fmt.Errorf("perf meta is not in the perf shape: %w", err)
	}
	if strings.TrimSpace(perf.BaseSHA) == "" {
		return nil, errors.New("perf meta has no base_sha: name the commit the base side was measured at")
	}
	if len(perf.Metrics) == 0 {
		return nil, errors.New("perf meta has no metrics")
	}
	if err := checkLabel("statistic", perf.Statistic, false); err != nil {
		return nil, fmt.Errorf("perf %w", err)
	}
	perf.Regressions = 0
	seen := map[string]bool{}
	for i := range perf.Metrics {
		m := &perf.Metrics[i]
		if seen[m.Name] {
			return nil, fmt.Errorf("perf meta names metric %q twice: give each measurement its own name", m.Name)
		}
		seen[m.Name] = true
		if err := m.check(); err != nil {
			return nil, fmt.Errorf("perf metric %d (%s): %w", i+1, m.Name, err)
		}
		m.judge()
		if m.Verdict == PerfRegressed {
			perf.Regressions++
		}
	}
	data, err = json.Marshal(perf)
	if err != nil {
		return nil, err
	}
	var judged map[string]any
	if err := json.Unmarshal(data, &judged); err != nil {
		return nil, err
	}
	for k, v := range meta {
		if _, ok := judged[k]; !ok {
			judged[k] = v
		}
	}
	return judged, nil
}

func (m *PerfMetric) check() error {
	switch {
	case strings.TrimSpace(m.Name) == "":
		return errors.New("no name")
	case checkLabel("label", m.Label, false) != nil:
		return checkLabel("label", m.Label, false)
	case strings.TrimSpace(m.Unit) == "":
		return errors.New("no unit")
	case m.Better != "lower" && m.Better != "higher":
		return fmt.Errorf("better is %q: want \"lower\" or \"higher\"", m.Better)
	case m.Runs < MinPerfRuns:
		return fmt.Errorf("%d runs: measure each side at least %d times, alternating, so a difference is not noise", m.Runs, MinPerfRuns)
	case m.ThresholdPct == nil:
		return errors.New("no threshold_pct: say how much worse it may get before it is a regression")
	case *m.ThresholdPct < 0 || math.IsNaN(*m.ThresholdPct):
		return fmt.Errorf("threshold_pct %v is negative", *m.ThresholdPct)
	case *m.ThresholdPct > MaxPerfThresholdPct:
		return fmt.Errorf("threshold_pct %v is too loose: at most %d", *m.ThresholdPct, MaxPerfThresholdPct)
	}
	for _, side := range []struct {
		name     string
		runs     []float64
		median   float64
		iqr, rng []float64
	}{{"base", m.BaseRuns, m.Base, m.BaseIQR, m.BaseRange}, {"head", m.HeadRuns, m.Head, m.HeadIQR, m.HeadRange}} {
		switch {
		case len(side.iqr) != 2 || side.iqr[0] > side.iqr[1]:
			return fmt.Errorf("%s_iqr is not [q1, q3]", side.name)
		case len(side.rng) != 2 || side.rng[0] > side.iqr[0] || side.iqr[1] > side.rng[1]:
			return fmt.Errorf("%s_range is not [min, max] around its interquartile range", side.name)
		case side.median < side.iqr[0] || side.median > side.iqr[1]:
			return fmt.Errorf("%s %v is outside its interquartile range [%v, %v]", side.name, side.median, side.iqr[0], side.iqr[1])
		}
		if side.runs == nil {
			return fmt.Errorf("no %s_runs: record each run, as bench.sh does, so its median, quartiles and range can be checked", side.name)
		}
		if len(side.runs) != m.Runs {
			return fmt.Errorf("%s_runs holds %d runs, not %d", side.name, len(side.runs), m.Runs)
		}
		sorted := slices.Sorted(slices.Values(side.runs))
		if want := quantile(sorted, 0.5); !near(side.median, want) {
			return fmt.Errorf("%s %v is not the median of its runs (%v)", side.name, side.median, want)
		}
		if q1, q3 := quantile(sorted, 0.25), quantile(sorted, 0.75); !near(side.iqr[0], q1) || !near(side.iqr[1], q3) {
			return fmt.Errorf("%s_iqr %v is not its runs' quartiles [%v, %v]", side.name, side.iqr, q1, q3)
		}
		if lo, hi := sorted[0], sorted[len(sorted)-1]; !near(side.rng[0], lo) || !near(side.rng[1], hi) {
			return fmt.Errorf("%s_range %v is not its runs' [%v, %v]", side.name, side.rng, lo, hi)
		}
	}
	return nil
}

// quantile is the p-quantile of sorted by linear interpolation between the
// closest ranks, as bench.sh computes it.
func quantile(sorted []float64, p float64) float64 {
	h := float64(len(sorted)-1) * p
	lo := int(math.Floor(h))
	if lo+1 >= len(sorted) {
		return sorted[lo]
	}
	return sorted[lo] + (h-float64(lo))*(sorted[lo+1]-sorted[lo])
}

func near(a, b float64) bool {
	return math.Abs(a-b) <= 1e-9*math.Max(1, math.Max(math.Abs(a), math.Abs(b)))
}

func (m *PerfMetric) judge() {
	m.ChangePct = nil
	switch {
	case m.Base != 0:
		change := math.Round((m.Head-m.Base)/math.Abs(m.Base)*100*100) / 100
		m.ChangePct = &change
	case m.Head == 0:
		// Nothing at either side, such as no errors before or after: no
		// change at all.
		change := 0.0
		m.ChangePct = &change
	}
	worse := m.Head > m.Base
	if m.Better == "higher" {
		worse = m.Head < m.Base
	}
	overlap := m.BaseIQR[0] <= m.HeadIQR[1] && m.HeadIQR[0] <= m.BaseIQR[1]
	within := m.ChangePct != nil && math.Abs(*m.ChangePct) <= *m.ThresholdPct
	switch {
	case overlap && within:
		m.Verdict = PerfNoMeasurableDifference
	case worse && !within:
		m.Verdict = PerfRegressed
	case worse:
		m.Verdict = PerfWorseWithinThreshold
	case overlap:
		m.Verdict = PerfInconclusive
	default:
		m.Verdict = PerfImproved
	}
}
