package enforce

import (
	"path/filepath"
	"regexp"
	"strings"
)

// The PreToolUse hook reads a Bash command as text, before any shell runs
// it. This file splits that text into simple commands well enough to see
// which program runs with which arguments and where output is redirected.
// It is best-effort by design: a command built at run time (variables the
// hook cannot see, eval, scripts) passes, and the skills' own scripts,
// which Polaris trusts, are never read.

// word is one token of a command line: a word with its quotes removed, or
// an operator. Redirections and command separators are operators.
type word struct {
	text string
	op   bool
}

// shellCommand is one simple command: its words, in order, and the
// operators between them, with heredoc bodies kept apart.
type shellCommand struct {
	words []word
}

// parsedShell is a whole Bash command split into simple commands, with
// the text of every heredoc body.
type parsedShell struct {
	commands []shellCommand
	bodies   []string
}

// parseShell splits command into simple commands. Variables assigned with
// NAME=value earlier in the same text are substituted into later words, so
// `SIM=X; xcodebuild -destination id=$SIM` reads as id=X.
func parseShell(command string) parsedShell {
	text, bodies := cutHeredocs(command)
	var out parsedShell
	out.bodies = bodies
	vars := map[string]string{}
	for _, cmd := range splitCommands(lex(text)) {
		cmd = substitute(cmd, vars)
		out.commands = append(out.commands, cmd)
		// A word inside sh -c "..." is a command line of its own.
		if inner, ok := cmd.shellString(); ok {
			nested := parseShell(inner)
			out.commands = append(out.commands, nested.commands...)
			out.bodies = append(out.bodies, nested.bodies...)
		}
	}
	return out
}

// cutHeredocs removes the bodies of heredocs (<<WORD … WORD) from command,
// so code inside one is not read as shell, and returns them.
func cutHeredocs(command string) (string, []string) {
	lines := strings.Split(command, "\n")
	var kept, bodies []string
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		kept = append(kept, line)
		for _, delim := range heredocDelims(line) {
			var body []string
			for i+1 < len(lines) {
				i++
				end := strings.TrimLeft(lines[i], "\t")
				if strings.TrimSpace(end) == delim {
					break
				}
				body = append(body, lines[i])
			}
			bodies = append(bodies, strings.Join(body, "\n"))
		}
	}
	return strings.Join(kept, "\n"), bodies
}

var heredocPattern = regexp.MustCompile(`<<-?[ \t]*(?:'([^']+)'|"([^"]+)"|\\?([A-Za-z_][A-Za-z0-9_]*))`)

// heredocDelims are the delimiters of the heredocs line opens, in order.
// A here-string (<<<) opens none.
func heredocDelims(line string) []string {
	var delims []string
	for _, m := range heredocPattern.FindAllStringSubmatchIndex(line, -1) {
		start := m[0]
		if start > 0 && line[start-1] == '<' || start+2 < len(line) && line[start+2] == '<' {
			continue
		}
		for g := 1; g <= 3; g++ {
			if m[2*g] >= 0 {
				delims = append(delims, line[m[2*g]:m[2*g+1]])
				break
			}
		}
	}
	return delims
}

// lex splits text into words and operators, removing quotes and escapes.
func lex(text string) []word {
	var (
		words  []word
		cur    strings.Builder
		inWord bool
		quoted bool
	)
	flush := func() {
		if inWord {
			words = append(words, word{text: cur.String()})
		}
		cur.Reset()
		inWord, quoted = false, false
	}
	emit := func(op string) {
		flush()
		words = append(words, word{text: op, op: true})
	}
	rs := []rune(text)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '\\' && i+1 < len(rs):
			i++
			if rs[i] != '\n' {
				cur.WriteRune(rs[i])
				inWord = true
			}
		case r == '\'':
			inWord, quoted = true, true
			for i++; i < len(rs) && rs[i] != '\''; i++ {
				cur.WriteRune(rs[i])
			}
		case r == '"':
			inWord, quoted = true, true
			for i++; i < len(rs) && rs[i] != '"'; i++ {
				if rs[i] == '\\' && i+1 < len(rs) && strings.ContainsRune(`"\$`+"`", rs[i+1]) {
					i++
				}
				cur.WriteRune(rs[i])
			}
		case r == '#' && !inWord:
			for i < len(rs) && rs[i] != '\n' {
				i++
			}
			i--
		case r == ' ' || r == '\t':
			flush()
		case r == '\n' || r == ';' || r == '(' || r == ')' || r == '{' && !inWord || r == '}' && !inWord:
			emit(";")
		case r == '|':
			if i+1 < len(rs) && rs[i+1] == '|' {
				i++
			}
			emit(";")
		case r == '&':
			switch {
			case i+1 < len(rs) && rs[i+1] == '>':
				i++
				op := "&>"
				if i+1 < len(rs) && rs[i+1] == '>' {
					i++
					op = "&>>"
				}
				emit(op)
			case i+1 < len(rs) && rs[i+1] == '&':
				i++
				emit(";")
			default:
				emit(";")
			}
		case r == '>':
			// A word of digits right before > is the descriptor: 2>file.
			if inWord && !quoted && isDigits(cur.String()) {
				cur.Reset()
				inWord = false
			}
			op := ">"
			if i+1 < len(rs) && (rs[i+1] == '>' || rs[i+1] == '|' || rs[i+1] == '&') {
				i++
				op += string(rs[i])
			}
			emit(op)
		case r == '<':
			if inWord && !quoted && isDigits(cur.String()) {
				cur.Reset()
				inWord = false
			}
			op := "<"
			for i+1 < len(rs) && rs[i+1] == '<' && len(op) < 3 {
				i++
				op += "<"
			}
			if i+1 < len(rs) && (rs[i+1] == '-' && op == "<<" || rs[i+1] == '&' || rs[i+1] == '(') {
				i++
				if rs[i] == '(' {
					emit(";")
					continue
				}
				op += string(rs[i])
			}
			emit(op)
		case r == '$' && i+1 < len(rs) && rs[i+1] == '(':
			// A command substitution is a command of its own.
			i++
			emit(";")
		case r == '`':
			emit(";")
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	flush()
	return words
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// splitCommands cuts words into simple commands at the ";" separators lex
// emits for ; & && || | ( ) and newlines.
func splitCommands(words []word) []shellCommand {
	var cmds []shellCommand
	var cur []word
	for _, w := range words {
		if w.op && w.text == ";" {
			if len(cur) > 0 {
				cmds = append(cmds, shellCommand{words: cur})
			}
			cur = nil
			continue
		}
		cur = append(cur, w)
	}
	if len(cur) > 0 {
		cmds = append(cmds, shellCommand{words: cur})
	}
	return cmds
}

var (
	assignPattern = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)=(.*)$`)
	varPattern    = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}|\$([A-Za-z_][A-Za-z0-9_]*)`)
)

// substitute replaces $NAME and ${NAME} in cmd's words with values vars
// knows, then records cmd's own leading assignments (and export's) in vars.
func substitute(cmd shellCommand, vars map[string]string) shellCommand {
	out := shellCommand{words: make([]word, len(cmd.words))}
	for i, w := range cmd.words {
		if !w.op {
			w.text = varPattern.ReplaceAllStringFunc(w.text, func(ref string) string {
				m := varPattern.FindStringSubmatch(ref)
				name := m[1] + m[2]
				if v, ok := vars[name]; ok {
					return v
				}
				return ref
			})
		}
		out.words[i] = w
	}
	words := out.words
	declare := len(words) > 0 && !words[0].op &&
		(words[0].text == "export" || words[0].text == "local" || words[0].text == "readonly")
	if declare {
		words = words[1:]
	}
	for _, w := range words {
		if w.op {
			break
		}
		m := assignPattern.FindStringSubmatch(w.text)
		if m == nil {
			if declare {
				continue
			}
			break
		}
		vars[m[1]] = m[2]
	}
	return out
}

// wrappers run the command after them: their own options and assignments
// are skipped to find the program.
var wrappers = map[string]bool{
	"sudo": true, "env": true, "command": true, "exec": true, "nohup": true, "time": true,
	"nice": true, "caffeinate": true, "timeout": true, "gtimeout": true, "stdbuf": true,
}

// argv is the program a command runs and its arguments: leading
// assignments, wrappers such as env and nohup, and xcrun are skipped, and
// redirections and their targets are left out. The program is its base
// name, so /usr/bin/sed reads as sed.
func (c shellCommand) argv() []string {
	var args []string
	for i := 0; i < len(c.words); i++ {
		w := c.words[i]
		if w.op {
			i++ // skip the redirection's target
			continue
		}
		args = append(args, w.text)
	}
	for len(args) > 0 {
		head := args[0]
		switch {
		case assignPattern.MatchString(head):
			args = args[1:]
		case wrappers[filepath.Base(head)]:
			args = args[1:]
			// A wrapper's options, and timeout's duration, come before the program.
			for len(args) > 0 && (strings.HasPrefix(args[0], "-") || assignPattern.MatchString(args[0]) || isDuration(args[0])) {
				args = args[1:]
			}
		case filepath.Base(head) == "xcrun":
			args = args[1:]
			for len(args) > 0 && strings.HasPrefix(args[0], "-") {
				if args[0] == "--sdk" || args[0] == "--toolchain" || args[0] == "-sdk" {
					args = args[1:]
				}
				args = args[1:]
			}
		default:
			args[0] = filepath.Base(head)
			return args
		}
	}
	return nil
}

var durationPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?[smhd]?$`)

func isDuration(s string) bool { return durationPattern.MatchString(s) }

// redirectTargets are the files cmd writes by redirection (>, >>, >|, &>).
// A duplicated descriptor such as >&2 is not a file.
func (c shellCommand) redirectTargets() []string {
	var targets []string
	for i := 0; i+1 < len(c.words); i++ {
		w := c.words[i]
		if !w.op || c.words[i+1].op {
			continue
		}
		switch w.text {
		case ">", ">>", ">|", "&>", "&>>":
			targets = append(targets, c.words[i+1].text)
		case ">&":
			if t := c.words[i+1].text; !isDigits(t) && t != "-" {
				targets = append(targets, t)
			}
		}
	}
	return targets
}

// shellString is the command line a shell runs with -c: bash -c '...'.
func (c shellCommand) shellString() (string, bool) {
	args := c.argv()
	if len(args) < 3 {
		return "", false
	}
	switch args[0] {
	case "sh", "bash", "zsh", "dash", "ksh":
	default:
		return "", false
	}
	for i := 1; i+1 < len(args); i++ {
		if strings.HasPrefix(args[i], "-") && !strings.HasPrefix(args[i], "--") && strings.Contains(args[i], "c") {
			return args[i+1], true
		}
	}
	return "", false
}
