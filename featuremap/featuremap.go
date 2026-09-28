// Package featuremap reads a project's feature map, a screens.json file of
// the app's screens (nodes) and the user actions between them (edges), and
// finds the steps from one screen to another.
package featuremap

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
)

// GestureSystem marks an edge that needs something outside the app, such
// as opening a link from another app. Paths skip these unless asked.
const GestureSystem = "system"

// Map is a feature map. StartID, when set, names the screen the app opens
// on.
type Map struct {
	StartID string `json:"start"`
	Nodes   []Node `json:"nodes"`
	Edges   []Edge `json:"edges"`
}

// Node is one screen, or one state of a screen, as a user sees it.
type Node struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Area  string `json:"area"`
	Kind  string `json:"kind"`
	State string `json:"state"`
}

// Edge is a user action, or an automatic transition, from one screen to
// another.
type Edge struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Trigger string `json:"trigger"`
	Gesture string `json:"gesture"`
}

// PathOptions changes which edges a path may take.
type PathOptions struct {
	AllowSystem bool
}

// Read reads the feature map at path and reports every problem in it at
// once: screens listed twice or without an id, edges or a start naming
// screens the map does not have, and edges without a trigger.
func Read(path string) (Map, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Map{}, fmt.Errorf("read feature map: %w", err)
	}
	var m Map
	if err := json.Unmarshal(data, &m); err != nil {
		return Map{}, fmt.Errorf("feature map %s is not valid JSON: %w", path, err)
	}
	if problems := m.problems(); len(problems) > 0 {
		return Map{}, fmt.Errorf("feature map %s has %d problems:\n  %s", path, len(problems), strings.Join(problems, "\n  "))
	}
	return m, nil
}

func (m Map) problems() []string {
	var problems []string
	seen := map[string]bool{}
	for i, n := range m.Nodes {
		switch {
		case n.ID == "":
			problems = append(problems, fmt.Sprintf("screen %d has no id", i+1))
			continue
		case seen[n.ID]:
			problems = append(problems, fmt.Sprintf("screen %q is listed twice", n.ID))
		}
		seen[n.ID] = true
	}
	for i, e := range m.Edges {
		name := fmt.Sprintf("edge %d (%s to %s)", i+1, e.From, e.To)
		switch {
		case e.From == "":
			problems = append(problems, fmt.Sprintf("edge %d has no \"from\" screen", i+1))
		case !seen[e.From]:
			problems = append(problems, fmt.Sprintf("%s starts at %q, which is not a screen", name, e.From))
		}
		switch {
		case e.To == "":
			problems = append(problems, fmt.Sprintf("edge %d has no \"to\" screen", i+1))
		case !seen[e.To]:
			problems = append(problems, fmt.Sprintf("%s leads to %q, which is not a screen", name, e.To))
		}
		if strings.TrimSpace(e.Trigger) == "" {
			problems = append(problems, name+" has no trigger")
		}
	}
	if m.StartID != "" && !seen[m.StartID] {
		problems = append(problems, fmt.Sprintf("start %q is not a screen", m.StartID))
	}
	return problems
}

// Node returns the screen with id.
func (m Map) Node(id string) (Node, bool) {
	for _, n := range m.Nodes {
		if n.ID == id {
			return n, true
		}
	}
	return Node{}, false
}

// Start returns the screen the app opens on: the map's "start", else its
// one screen no edge leads to.
func (m Map) Start() (string, error) {
	if m.StartID != "" {
		return m.StartID, nil
	}
	reached := map[string]bool{}
	for _, e := range m.Edges {
		reached[e.To] = true
	}
	var roots []string
	for _, n := range m.Nodes {
		if !reached[n.ID] {
			roots = append(roots, n.ID)
		}
	}
	const fix = `pass --from, or add "start": "<screen id>" to the map`
	switch len(roots) {
	case 1:
		return roots[0], nil
	case 0:
		return "", errors.New("the feature map has no \"start\" and every screen has a way in, so it has no first screen: " + fix)
	default:
		return "", fmt.Errorf("the feature map has no \"start\" and several screens with no way in (%s): %s", strings.Join(roots, ", "), fix)
	}
}

// Path returns the fewest edges from one screen to another. When several
// paths are that short, it takes the one whose first step is listed
// earliest, then the earliest second step, and so on: the breadth-first
// search visits screens in the order those steps reach them, and each
// screen keeps the first step that reached it. It takes no system edges
// unless opts allows them.
func (m Map) Path(from, to string, opts PathOptions) ([]Edge, error) {
	for _, id := range []string{from, to} {
		if _, ok := m.Node(id); !ok {
			return nil, m.unknown(id)
		}
	}
	via := map[string]Edge{from: {}}
	queue := []string{from}
	for len(queue) > 0 && from != to {
		at := queue[0]
		queue = queue[1:]
		for _, e := range m.Edges {
			if e.From != at || (e.Gesture == GestureSystem && !opts.AllowSystem) {
				continue
			}
			if _, seen := via[e.To]; seen {
				continue
			}
			via[e.To] = e
			if e.To == to {
				queue = nil
				break
			}
			queue = append(queue, e.To)
		}
	}
	if _, ok := via[to]; !ok {
		msg := fmt.Sprintf("no path from %s to %s", from, to)
		if !opts.AllowSystem {
			msg += " without system edges (--allow-system takes them)"
		}
		return nil, errors.New(msg)
	}
	var path []Edge
	for at := to; at != from; at = via[at].From {
		path = append(path, via[at])
	}
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
	}
	return path, nil
}

// unknown says a screen is not in the map and names the ones whose id or
// title contains it.
func (m Map) unknown(id string) error {
	query := strings.ToLower(id)
	var near []string
	for _, n := range m.Nodes {
		if strings.Contains(strings.ToLower(n.ID), query) || (n.Title != "" && strings.Contains(strings.ToLower(n.Title), query)) {
			near = append(near, n.ID)
		}
	}
	if len(near) == 0 {
		return fmt.Errorf("no screen %q in the feature map", id)
	}
	sort.Strings(near)
	if len(near) > 10 {
		near = append(near[:10], "…")
	}
	return fmt.Errorf("no screen %q in the feature map; did you mean %s?", id, strings.Join(near, ", "))
}
