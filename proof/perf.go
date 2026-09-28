package proof

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
)

// Perf verdicts, one per metric, as Polaris judges them.
const (
	PerfImproved               = "improved"
	PerfRegressed              = "regressed"
	PerfWorseWithinThreshold   = "worse, within threshold"
	PerfNoMeasurableDifference = "no measurable difference"
)

// MinPerfRuns is the fewest runs per side a perf metric may report: fewer
// cannot tell a change from run-to-run noise.
const MinPerfRuns = 5

// PerfMeta is a perf item's meta: what the profiler measured at the base
// commit and at head, the same way. Polaris fills each metric's ChangePct
// and Verdict, and Regressions.
type PerfMeta struct {
	// BaseSHA is the commit the base side was measured at.
	BaseSHA string       `json:"base_sha"`
	Metrics []PerfMetric `json:"metrics"`
	// Regressions counts the metrics whose verdict is PerfRegressed.
	Regressions int `json:"regressions"`
}

// PerfMetric is one measured metric: the median and range of Runs runs on
// each side.
type PerfMetric struct {
	Name string `json:"name"`
	Unit string `json:"unit"`
	// Better is "lower" or "higher": which way is an improvement.
	Better string `json:"better"`
	Runs   int    `json:"runs"`
	// ThresholdPct is how much worse, in percent of the base, a metric may
	// get before it is a regression.
	ThresholdPct *float64  `json:"threshold_pct"`
	Base         float64   `json:"base"`
	Head         float64   `json:"head"`
	BaseRange    []float64 `json:"base_range"`
	HeadRange    []float64 `json:"head_range"`
	// ChangePct is head against base in percent, rounded to 2 places; nil
	// when the base is 0.
	ChangePct *float64 `json:"change_pct"`
	Verdict   string   `json:"verdict"`
}

// NormalizePerfMeta checks a perf item's meta and judges each metric,
// returning the meta with ChangePct, Verdict and Regressions filled in and
// any other keys, such as dirty, kept. The verdict follows the benchmark
// checklist: when the two sides' ranges overlap, the gap is within
// run-to-run noise and is no measurable difference; otherwise a worse head
// is a regression past the threshold. From a base of 0, any worse head
// outside the noise is a regression.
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
	perf.Regressions = 0
	for i := range perf.Metrics {
		m := &perf.Metrics[i]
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
	}
	for _, side := range []struct {
		name   string
		median float64
		rng    []float64
	}{{"base", m.Base, m.BaseRange}, {"head", m.Head, m.HeadRange}} {
		if len(side.rng) != 2 || side.rng[0] > side.rng[1] {
			return fmt.Errorf("%s_range is not [min, max]", side.name)
		}
		if side.median < side.rng[0] || side.median > side.rng[1] {
			return fmt.Errorf("%s %v is outside its range [%v, %v]", side.name, side.median, side.rng[0], side.rng[1])
		}
	}
	return nil
}

func (m *PerfMetric) judge() {
	m.ChangePct = nil
	if m.Base != 0 {
		change := math.Round((m.Head-m.Base)/math.Abs(m.Base)*100*100) / 100
		m.ChangePct = &change
	}
	worse := m.Head > m.Base
	if m.Better == "higher" {
		worse = m.Head < m.Base
	}
	overlap := m.BaseRange[0] <= m.HeadRange[1] && m.HeadRange[0] <= m.BaseRange[1]
	switch {
	case overlap:
		m.Verdict = PerfNoMeasurableDifference
	case !worse:
		m.Verdict = PerfImproved
	case m.ChangePct == nil || math.Abs(*m.ChangePct) > *m.ThresholdPct:
		m.Verdict = PerfRegressed
	default:
		m.Verdict = PerfWorseWithinThreshold
	}
}
