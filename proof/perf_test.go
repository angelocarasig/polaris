package proof

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func perfMeta(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// metric is one metric's JSON with the given medians and interquartile
// ranges (the full ranges the same), over 7 runs and a 5% threshold. The
// runs are three at each end of the range around the median, so the
// figures are theirs.
func metric(name, better string, base, head float64, baseIQR, headIQR [2]float64) string {
	runs := func(median float64, iqr [2]float64) []float64 {
		return []float64{iqr[0], iqr[0], iqr[0], median, iqr[1], iqr[1], iqr[1]}
	}
	data, _ := json.Marshal(map[string]any{
		"name": name, "unit": "ms", "better": better, "runs": 7, "threshold_pct": 5,
		"base_runs": runs(base, baseIQR), "head_runs": runs(head, headIQR),
		"base": base, "head": head, "base_iqr": baseIQR, "head_iqr": headIQR, "base_range": baseIQR, "head_range": headIQR,
	})
	return string(data)
}

func judge(t *testing.T, metrics ...string) PerfMeta {
	t.Helper()
	out, err := NormalizePerfMeta(perfMeta(t, `{"base_sha":"9f8e7d6","metrics":[`+strings.Join(metrics, ",")+`]}`))
	if err != nil {
		t.Fatal(err)
	}
	var got PerfMeta
	data, _ := json.Marshal(out)
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// TestNormalizePerfMetaJudgesEachMetric computes each metric's change
// against the base and its verdict, by the benchmark rules: overlapping
// interquartile ranges with a change inside the threshold are no
// measurable difference, a worse result past the threshold is a
// regression, and a worse one inside it is not.
func TestNormalizePerfMetaJudgesEachMetric(t *testing.T) {
	in := perfMeta(t, `{"base_sha":"9f8e7d6","dirty":true,"metrics":[`+
		metric("cold launch", "lower", 2304, 1395, [2]float64{2280, 2350}, [2]float64{1380, 1420})+","+
		metric("scroll frame", "lower", 8, 9.6, [2]float64{7.8, 8.2}, [2]float64{9.4, 9.9})+","+
		metric("search", "lower", 100, 103, [2]float64{99, 101}, [2]float64{102, 104})+","+
		metric("throughput", "higher", 50, 51, [2]float64{48, 52}, [2]float64{49, 53})+","+
		metric("errors", "lower", 0, 2, [2]float64{0, 0}, [2]float64{1, 3})+`]}`)
	out, err := NormalizePerfMeta(in)
	if err != nil {
		t.Fatal(err)
	}
	var got PerfMeta
	data, _ := json.Marshal(out)
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	want := []struct {
		verdict string
		change  *float64
	}{
		{PerfImproved, ptr(-39.45)},
		{PerfRegressed, ptr(20)},
		{PerfWorseWithinThreshold, ptr(3)},
		{PerfNoMeasurableDifference, ptr(2)},
		{PerfRegressed, nil},
	}
	for i, w := range want {
		m := got.Metrics[i]
		if m.Verdict != w.verdict || (w.change == nil) != (m.ChangePct == nil) || (w.change != nil && *m.ChangePct != *w.change) {
			t.Errorf("%s: verdict %q, change %v; want %q, %v", m.Name, m.Verdict, deref(m.ChangePct), w.verdict, deref(w.change))
		}
	}
	if got.Regressions != 2 {
		t.Errorf("regressions = %d, want 2", got.Regressions)
	}
	if out["dirty"] != true {
		t.Error("the dirty flag was dropped")
	}
}

// TestPerfOutlierDoesNotHideARegression judges noise by the interquartile
// range, not the full range: one slow base run must not make a real
// slowdown look like noise.
func TestPerfOutlierDoesNotHideARegression(t *testing.T) {
	got := judge(t, `{"name":"launch","unit":"ms","better":"lower","runs":7,"threshold_pct":5,`+
		`"base_runs":[100,100,100,100,100,100,150],"base":100,"base_iqr":[100,100],"base_range":[100,150],`+
		`"head_runs":[140,141,142,143,144,145,145],"head":143,"head_iqr":[141.5,144.5],"head_range":[140,145]}`)
	if m := got.Metrics[0]; m.Verdict != PerfRegressed {
		t.Fatalf("verdict = %q, want regressed: the base's one 150 is an outlier", m.Verdict)
	}
}

// TestPerfNeverClaimsAnUnclearImprovement calls a better median whose
// interquartile ranges still overlap inconclusive, never improved; a worse
// one past the threshold is still a regression.
func TestPerfNeverClaimsAnUnclearImprovement(t *testing.T) {
	got := judge(t,
		metric("faster maybe", "lower", 100, 80, [2]float64{78, 110}, [2]float64{75, 95}),
		metric("slower maybe", "lower", 80, 100, [2]float64{75, 95}, [2]float64{78, 110}))
	if v := got.Metrics[0].Verdict; v != PerfInconclusive {
		t.Errorf("better but overlapping: %q, want inconclusive", v)
	}
	if v := got.Metrics[1].Verdict; v != PerfRegressed {
		t.Errorf("worse past the threshold but overlapping: %q, want regressed", v)
	}
}

// TestPerfZeroOnBothSidesIsNoDifference judges a metric that is 0 at base
// and at head, such as an error count that stayed at none, as no
// measurable difference with no change, not as inconclusive.
func TestPerfZeroOnBothSidesIsNoDifference(t *testing.T) {
	got := judge(t, metric("errors", "lower", 0, 0, [2]float64{0, 0}, [2]float64{0, 0}))
	m := got.Metrics[0]
	if m.Verdict != PerfNoMeasurableDifference || m.ChangePct == nil || *m.ChangePct != 0 {
		t.Fatalf("verdict %q, change %v; want no measurable difference, 0", m.Verdict, deref(m.ChangePct))
	}
	if got.Regressions != 0 {
		t.Fatalf("regressions = %d, want 0", got.Regressions)
	}
}

func ptr(f float64) *float64 { return &f }

func deref(f *float64) any {
	if f == nil {
		return nil
	}
	return *f
}

// TestNormalizePerfMetaRefusals names what a perf measurement lacks.
func TestNormalizePerfMetaRefusals(t *testing.T) {
	ok := metric("launch", "lower", 100, 90, [2]float64{98, 102}, [2]float64{88, 92})
	withRuns := `{"name":"launch","unit":"ms","better":"lower","runs":5,"threshold_pct":5,` +
		`"base_runs":[98,99,100,101,102],"base":100,"base_iqr":[99,101],"base_range":[98,102],` +
		`"head_runs":[88,89,90,91,92],"head":90,"head_iqr":[89,91],"head_range":[88,92]}`
	for _, tt := range []struct{ name, meta, want string }{
		{"no base commit", `{"metrics":[` + ok + `]}`, "base_sha"},
		{"no metrics", `{"base_sha":"9f8e7d6","metrics":[]}`, "no metrics"},
		{"few runs", `{"base_sha":"9f8e7d6","metrics":[` + strings.Replace(ok, `"runs":7`, `"runs":3`, 1) + `]}`, "at least 5"},
		{"bad direction", `{"base_sha":"9f8e7d6","metrics":[` + strings.Replace(ok, `"better":"lower"`, `"better":"faster"`, 1) + `]}`, `"lower" or "higher"`},
		{"no threshold", `{"base_sha":"9f8e7d6","metrics":[` + strings.Replace(ok, `"threshold_pct":5,`, ``, 1) + `]}`, "threshold_pct"},
		{"threshold too loose", `{"base_sha":"9f8e7d6","metrics":[` + strings.Replace(ok, `"threshold_pct":5`, `"threshold_pct":60`, 1) + `]}`, "at most 50"},
		{"median outside its range", `{"base_sha":"9f8e7d6","metrics":[` +
			metric("launch", "lower", 100, 90, [2]float64{98, 102}, [2]float64{91, 95}) + `]}`, "head 90 is outside its interquartile range"},
		{"no unit", `{"base_sha":"9f8e7d6","metrics":[` + strings.Replace(ok, `"unit":"ms"`, `"unit":""`, 1) + `]}`, "unit"},
		{"no interquartile range", `{"base_sha":"9f8e7d6","metrics":[` + strings.Replace(ok, `"base_iqr":[98,102],`, ``, 1) + `]}`, "base_iqr"},
		{"same name twice", `{"base_sha":"9f8e7d6","metrics":[` + ok + `,` + ok + `]}`, `"launch" twice`},
		{"median not its runs'", `{"base_sha":"9f8e7d6","metrics":[` + strings.Replace(withRuns, `"head":90,`, `"head":89,`, 1) + `]}`, "head 89 is not the median of its runs (90)"},
		{"run count not runs", `{"base_sha":"9f8e7d6","metrics":[` + strings.Replace(withRuns, `"runs":5`, `"runs":6`, 1) + `]}`, "base_runs holds 5 runs, not 6"},
		{"no base runs", `{"base_sha":"9f8e7d6","metrics":[` + strings.Replace(withRuns, `"base_runs":[98,99,100,101,102],`, ``, 1) + `]}`, "no base_runs"},
		{"no head runs", `{"base_sha":"9f8e7d6","metrics":[` + strings.Replace(withRuns, `"head_runs":[88,89,90,91,92],`, ``, 1) + `]}`, "no head_runs"},
	} {
		if _, err := NormalizePerfMeta(perfMeta(t, tt.meta)); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: %v, want an error naming %s", tt.name, err, tt.want)
		}
	}
	if _, err := NormalizePerfMeta(perfMeta(t, `{"base_sha":"9f8e7d6","metrics":[`+withRuns+`]}`)); err != nil {
		t.Errorf("a metric whose figures match its runs: %v", err)
	}
}

// TestAddPerfStoresTheJudgedMeta runs the perf meta through Add: a bad
// measurement is refused, and a good one is stored with its verdicts. The
// file is the profiler's markdown notes.
func TestAddPerfStoresTheJudgedMeta(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "proof")
	notes := writeFile(t, filepath.Join(t.TempDir(), "perf.md"), "# Launch\nBound by asset decoding.\n")
	if err := ValidateSource(KindPerf, writeFile(t, filepath.Join(t.TempDir(), "perf.txt"), "x")); err == nil {
		t.Error("perf with a .txt file: no error")
	}
	bad := perfMeta(t, `{"base_sha":"9f8e7d6","metrics":[]}`)
	if _, err := Add(AddRequest{Dir: dir, Source: notes, Kind: KindPerf, Title: "Launch", Meta: bad}); err == nil {
		t.Fatal("Add accepted perf meta with no metrics")
	}
	good := perfMeta(t, `{"base_sha":"9f8e7d6","metrics":[`+metric("launch", "lower", 100, 120, [2]float64{98, 102}, [2]float64{118, 122})+`]}`)
	item, err := Add(AddRequest{Dir: dir, Source: notes, Kind: KindPerf, Title: "Launch", Meta: good})
	if err != nil {
		t.Fatal(err)
	}
	m, err := Read(dir)
	if err != nil || len(m.Items) != 1 || m.Items[0].ID != item.ID {
		t.Fatalf("manifest = %+v, %v", m, err)
	}
	if regressions, _ := m.Items[0].Meta["regressions"].(float64); regressions != 1 {
		t.Fatalf("stored meta = %v, want 1 regression", m.Items[0].Meta)
	}
}
