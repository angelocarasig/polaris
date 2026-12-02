package delivery

import (
	"regexp"
	"strings"

	"github.com/angelocarasig/polaris/proof"
)

// labelNoise is what metric names carry that a reader's label does not:
// statistics, units and directions.
var labelNoise = regexp.MustCompile(`(?i)\b(?:p\d{2}|median|mean|avg|average|ms|msec|secs?|seconds|us|ns|mb|kb|gb|lower is better|higher is better)\b|%`)

// labelAcronyms are words a derived label writes in capitals.
var labelAcronyms = map[string]bool{"cpu": true, "gpu": true, "fps": true, "ui": true, "io": true, "ram": true}

// labelAbbreviations are short forms a derived label spells out; each
// means one thing in any project.
var labelAbbreviations = map[string]string{"src": "source", "mem": "memory"}

// runWords describe the run rather than the metric, such as a check
// across a rebase; a derived label leaves them out.
var runWords = map[string]bool{"rebase": true, "rebased": true, "rerun": true, "retry": true, "again": true}

// hexWord matches a commit SHA in a metric name, such as "vs-f70c54c6".
var hexWord = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// metricLabel is a metric's name for a reader; see metricLabelWords.
func metricLabel(m proof.PerfMetric) string {
	label, _ := metricLabelWords(m)
	return label
}

// metricLabelWords is a metric's name for a reader: its label, else its
// name without brackets, statistics, units, directions or the words that
// describe the run, with CPU and FPS in capitals, src and mem spelled out,
// and only the first word capitalised: "Reader First Page p95 (ms, lower
// is better)" is "Reader first page", "idle-cpu-home-rebase" is "Idle CPU
// home". run is the run words it left out, "rebase", so two labels that
// would read the same can be told apart.
func metricLabelWords(m proof.PerfMetric) (label, run string) {
	if label := inline(Clean(m.Label)); label != "" {
		return label, ""
	}
	name := m.Name
	for {
		open := strings.IndexAny(name, "([")
		if open < 0 {
			break
		}
		end := strings.IndexAny(name[open:], ")]")
		if end < 0 {
			name = name[:open]
			break
		}
		name = name[:open] + " " + name[open+end+1:]
	}
	name = strings.NewReplacer("_", " ", "-", " ", ".", " ", "/", " ").Replace(name)
	name = labelNoise.ReplaceAllString(name, " ")
	var words, dropped []string
	fields := strings.Fields(name)
	for i := 0; i < len(fields); i++ {
		lower := strings.ToLower(fields[i])
		switch {
		case runWords[lower]:
			dropped = append(dropped, lower)
		case lower == "vs" && i+1 < len(fields) && isSHAWord(fields[i+1]):
			i++
		case isSHAWord(lower):
		default:
			words = append(words, fields[i])
		}
	}
	if len(words) == 0 {
		return inline(m.Name), ""
	}
	for i, w := range words {
		lower := strings.ToLower(w)
		if long, ok := labelAbbreviations[lower]; ok {
			w, lower = long, long
		}
		switch {
		case labelAcronyms[lower]:
			words[i] = strings.ToUpper(lower)
		case isAcronym(w):
			words[i] = w
		case i == 0:
			words[i] = strings.ToUpper(lower[:1]) + lower[1:]
		default:
			words[i] = lower
		}
	}
	return strings.Join(words, " "), strings.Join(dropped, " ")
}

// isSHAWord reports whether w looks like a commit SHA: 7 to 40 hex digits,
// at least one a digit.
func isSHAWord(w string) bool {
	w = strings.ToLower(w)
	return hexWord.MatchString(w) && strings.ContainsAny(w, "0123456789")
}
