package featuremap

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func readFixture(t *testing.T) Map {
	t.Helper()
	m, err := Read(filepath.Join("testdata", "screens.json"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// hops lists a path's screens, start first.
func hops(start string, path []Edge) []string {
	ids := []string{start}
	for _, e := range path {
		ids = append(ids, e.To)
	}
	return ids
}

// TestPathFromLaunch finds the fewest steps from the launch screen, ties
// going to the edge listed first, and keeps each step's trigger.
func TestPathFromLaunch(t *testing.T) {
	m := readFixture(t)
	start, err := m.Start()
	if err != nil || start != "app.launch.loading" {
		t.Fatalf("start = %q, %v; want the map's start", start, err)
	}
	path, err := m.Path(start, "reader.page", PathOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"app.launch.loading", "app.tabs.bar", "library.main.populated", "library.series.detail", "reader.page"}
	if got := hops(start, path); !reflect.DeepEqual(got, want) {
		t.Fatalf("path = %v, want %v", got, want)
	}
	if path[0].Trigger != "Bootstrap finishes" || path[0].Gesture != "auto" || path[1].Trigger != `Tap "Library" tab` {
		t.Fatalf("steps = %+v, want each edge's trigger and gesture", path)
	}
}

// TestPathSkipsSystemEdges leaves out edges that need something outside
// the app, unless asked to take them.
func TestPathSkipsSystemEdges(t *testing.T) {
	m := readFixture(t)
	path, err := m.Path("app.launch.loading", "sources.trust.secure", PathOptions{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"app.launch.loading", "app.tabs.bar", "settings.main", "settings.sources", "sources.trust.secure"}
	if got := hops("app.launch.loading", path); !reflect.DeepEqual(got, want) {
		t.Fatalf("path = %v, want %v, through the app", got, want)
	}
	path, err = m.Path("app.launch.loading", "sources.trust.secure", PathOptions{AllowSystem: true})
	if err != nil || len(path) != 1 || path[0].Gesture != "system" {
		t.Fatalf("path with system edges = %+v, %v; want the one system step", path, err)
	}
}

// TestPathTieTakesTheEarliestStepFirst picks, among equally short paths,
// the one whose first step is listed earliest, then its second, and so on:
// a-b-e-t over a-c-d-t, though d's edge to t is listed before e's.
func TestPathTieTakesTheEarliestStepFirst(t *testing.T) {
	m := writeAndRead(t, `{"nodes":[{"id":"a"},{"id":"b"},{"id":"c"},{"id":"d"},{"id":"e"},{"id":"t"}],"edges":[`+
		`{"from":"a","to":"b","trigger":"1"},{"from":"a","to":"c","trigger":"2"},{"from":"c","to":"d","trigger":"3"},`+
		`{"from":"b","to":"e","trigger":"4"},{"from":"d","to":"t","trigger":"5"},{"from":"e","to":"t","trigger":"6"}]}`)
	path, err := m.Path("a", "t", PathOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := hops("a", path), []string{"a", "b", "e", "t"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("path = %v, want %v", got, want)
	}
}

func TestPathToItself(t *testing.T) {
	path, err := readFixture(t).Path("settings.main", "settings.main", PathOptions{})
	if err != nil || len(path) != 0 {
		t.Fatalf("path = %+v, %v; want no steps", path, err)
	}
}

// TestPathRefusals names what is wrong: an unknown screen, with the ones
// that look like it, and a screen no path reaches.
func TestPathRefusals(t *testing.T) {
	m := readFixture(t)
	for _, tt := range []struct {
		from, to string
		want     []string
	}{
		{"app.launch.loading", "reader", []string{`no screen "reader"`, "reader.page"}},
		{"app.launch.loading", "sources", []string{"settings.sources", "sources.trust.secure"}},
		{"nowhere", "reader.page", []string{`no screen "nowhere"`}},
		{"app.launch.loading", "app.whats-new", []string{"no path from app.launch.loading to app.whats-new"}},
	} {
		_, err := m.Path(tt.from, tt.to, PathOptions{})
		if err == nil {
			t.Fatalf("path %s to %s succeeded", tt.from, tt.to)
		}
		for _, w := range tt.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("path %s to %s: %v, want %q in it", tt.from, tt.to, err, w)
			}
		}
	}
}

// TestStart takes the map's "start", else its one screen nothing leads
// to, and otherwise says how to name one.
func TestStart(t *testing.T) {
	for _, tt := range []struct {
		name, json, want, err string
	}{
		{"declared", `{"start":"b","nodes":[{"id":"a"},{"id":"b"}],"edges":[]}`, "b", ""},
		{"one root", `{"nodes":[{"id":"a"},{"id":"b"}],"edges":[{"from":"a","to":"b","trigger":"t"}]}`, "a", ""},
		{"no root", `{"nodes":[{"id":"a"},{"id":"b"}],"edges":[{"from":"a","to":"b","trigger":"t"},{"from":"b","to":"a","trigger":"t"}]}`, "", `"start"`},
		{"two roots", `{"nodes":[{"id":"a"},{"id":"b"},{"id":"c"}],"edges":[{"from":"a","to":"c","trigger":"t"},{"from":"b","to":"c","trigger":"t"}]}`, "", "a, b"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := writeAndRead(t, tt.json)
			got, err := m.Start()
			if tt.err == "" {
				if err != nil || got != tt.want {
					t.Fatalf("start = %q, %v; want %q", got, err, tt.want)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.err) || !strings.Contains(err.Error(), "--from") {
				t.Fatalf("start = %q, %v; want an error naming %s and --from", got, err, tt.err)
			}
		})
	}
}

// TestReadListsEveryProblem refuses a map whose edges or start name
// screens it does not have, or that lists a screen twice, naming each.
func TestReadListsEveryProblem(t *testing.T) {
	path := filepath.Join(t.TempDir(), "screens.json")
	body := `{"start":"gone","nodes":[{"id":"a"},{"id":"a"},{"id":""}],` +
		`"edges":[{"from":"a","to":"b","trigger":"Tap"},{"from":"c","to":"a","trigger":"Tap"},{"from":"a","to":"a"},` +
		`{"from":"","to":"a","trigger":"Tap"},{"from":"a","trigger":"Tap"}]}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Read(path)
	if err == nil {
		t.Fatal("Read accepted a broken map")
	}
	for _, want := range []string{
		`screen "a" is listed twice`, "screen 3 has no id", `edge 1 (a to b) leads to "b", which is not a screen`,
		`edge 2 (c to a) starts at "c", which is not a screen`, "edge 3 (a to a) has no trigger", `start "gone" is not a screen`,
		// An id-less screen does not make an edge naming no screen valid.
		`edge 4 has no "from" screen`, `edge 5 has no "to" screen`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %q", err, want)
		}
	}
}

func writeAndRead(t *testing.T, body string) Map {
	t.Helper()
	path := filepath.Join(t.TempDir(), "screens.json")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	return m
}
