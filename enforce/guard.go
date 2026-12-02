package enforce

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
)

// Denial rules, as a recorded denial names them.
const (
	RuleNewMarkdown = "new-markdown"
	RuleSourceWrite = "source-write"
	RuleGitWorktree = "git-worktree"
	RuleSimulator   = "simulator"
	RuleSleepPoll   = "sleep-poll"
	RuleGitForceAdd = "git-force-add"
)

// sourceWriterRoles are the agent roles that write source files. Every
// other agent role, and the driver, only reads source and writes notes,
// instructions and reports.
var sourceWriterRoles = map[string]bool{"student": true, "tester": true}

// caller is the session a hook runs for, from the environment Polaris
// starts it with. An agent has an ID and a role; the driver's drive stage
// has the role driver; other stages (resolve, land, …) have neither.
type caller struct {
	orderID, agentID, role, taskKey, stageIndex, sessionID, scratch string
}

func (h Hook) caller() caller {
	get := func(key string) string { return strings.TrimSpace(h.Getenv(key)) }
	return caller{
		orderID:    get("POLARIS_ORDER_ID"),
		agentID:    get("POLARIS_AGENT_ID"),
		role:       get("POLARIS_ROLE"),
		taskKey:    get("POLARIS_TASK_KEY"),
		stageIndex: get("POLARIS_STAGE_INDEX"),
		sessionID:  get("POLARIS_SESSION_ID"),
		scratch:    get(scratchEnv),
	}
}

// scratchEnv names the session's private scratch directory.
const scratchEnv = "POLARIS_SCRATCH"

// scratchToolRoles may not write source even in their scratch directory: a
// teacher's script there is a draft its student would copy, and the driver
// directs others. Every other role may keep helper scripts there.
var scratchToolRoles = map[string]bool{"teacher": false, "driver": false}

// guardsSource returns whether a write to path is a source write the
// caller may not make: a source file outside its scratch directory, or for
// a teacher or the driver anywhere. inScratchDir says a relative path is
// inside the scratch directory, after a cd there.
func (h Hook) guardsSource(c caller, path string, inScratchDir bool) bool {
	if c.writesSource() || !h.isSource(path) {
		return false
	}
	if allowed, listed := scratchToolRoles[c.role]; listed && !allowed {
		return true
	}
	return !c.inScratch(path, inScratchDir)
}

// inScratch reports whether path lies in the caller's scratch directory:
// written as $POLARIS_SCRATCH/…, absolute under it, or relative while the
// command works in it.
func (c caller) inScratch(path string, inScratchDir bool) bool {
	if c.scratch == "" {
		return false
	}
	for _, prefix := range []string{"$" + scratchEnv, "${" + scratchEnv + "}"} {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	if !filepath.IsAbs(path) {
		return inScratchDir && !strings.HasPrefix(filepath.Clean(path), "..")
	}
	rel, err := filepath.Rel(filepath.Clean(c.scratch), filepath.Clean(path))
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

// writesSource reports whether the caller may write source files: a
// student or tester agent, or a stage without a role, such as resolve or
// land, which changes the branch itself.
func (c caller) writesSource() bool {
	if c.agentID == "" && c.role == "" {
		return true
	}
	return sourceWriterRoles[c.role]
}

// holder is who a simulator lease of the caller's is held by: its agent,
// or outside agents its stage.
func (c caller) holder() string {
	if c.agentID != "" {
		return c.agentID
	}
	return c.taskKey
}

// denial is why a tool call is refused: the rule, what it targeted and the
// reason the agent is told.
type denial struct {
	rule, target, reason string
}

// denyPreToolUse says why a tool call must not run, or nil when it may.
func (h Hook) denyPreToolUse(in toolCall) *denial {
	who := h.caller()
	switch in.ToolName {
	case "Write", "Edit", "MultiEdit", "NotebookEdit":
		path := in.path()
		if h.guardsSource(who, path, false) {
			return &denial{RuleSourceWrite, path, sourceWriteReason(who.role, in.ToolName+" of "+path)}
		}
		if in.ToolName == "Write" {
			if reason := h.denyWrite(in); reason != "" {
				return &denial{RuleNewMarkdown, path, reason}
			}
		}
	case "Bash":
		return h.denyBash(who, in.ToolInput.Command)
	}
	return nil
}

func (h Hook) sourceExtensions() []string {
	if h.Config.SourceExtensions == nil {
		return config.DefaultSourceExtensions()
	}
	return h.Config.SourceExtensions
}

// isSource reports whether path is a source file by its extension.
func (h Hook) isSource(path string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(path)))
	return ext != "" && slices.Contains(h.sourceExtensions(), ext)
}

func sourceWriteReason(role, what string) string {
	who := "a " + role
	if role == "" {
		who = "an agent without a source-writing role"
	}
	reason := fmt.Sprintf("%s refused: %s does not write source files; only student and tester agents do.", what, who)
	switch role {
	case "teacher":
		return reason + " Write numbered instructions instead: for each change the file, the symbol, the behaviour, " +
			"and the existing code to copy by path. Your student writes the code. Do not draft it anywhere, " +
			"not in your agent folder or $POLARIS_SCRATCH either."
	case "driver":
		return reason + " Spawn a student (through its teacher) or a tester to change the code, and judge their work."
	}
	return reason + " Put what should change in your report (file, line, what and why); the driver assigns a student to change the code."
}

// denyBash checks a Bash command: source files written by a role that
// does not write source, worktrees Polaris does not own, and simulators
// the caller holds no lease on.
func (h Hook) denyBash(who caller, command string) *denial {
	return h.checkBash(who, command, h.currentLeases)
}

// currentLeases are the simulator leases canonical state holds now; false
// when there is no runtime directory or snapshot to read.
func (h Hook) currentLeases() ([]state.SimLease, bool) {
	if h.RuntimeDir == "" {
		return nil, false
	}
	snapshot, err := reducer.ReadSnapshot(filepath.Join(h.RuntimeDir, "state.snapshot.json"))
	if err != nil {
		return nil, false
	}
	return snapshot.State.Simulators.Leases, true
}

// checkBash is denyBash with the simulator leases read by leases, which is
// called only when the command may touch a simulator.
func (h Hook) checkBash(who caller, command string, leases func() ([]state.SimLease, bool)) *denial {
	parsed := parseShell(command)
	if !who.writesSource() {
		inScratchDir := worksInScratch(who, parsed)
		guarded := func(path string) bool { return h.guardsSource(who, path, inScratchDir) }
		if target := h.bashSourceWrite(parsed, guarded); target != "" {
			return &denial{RuleSourceWrite, target, sourceWriteReason(who.role, "Bash writing "+target)}
		}
	}
	for _, cmd := range parsed.commands {
		if gitForceAdd(cmd.argv()) {
			return &denial{RuleGitForceAdd, "git add --force", "git add --force refused: the project's .gitignore keeps those files out " +
				"on purpose, so they never belong in a commit. Leave an ignored file uncommitted: Polaris keeps what it needs elsewhere " +
				"(a pilot's flows in `polaris proof config --json`'s flows_dir when flows_tracked is false). " +
				"Run `git check-ignore -v <path>` to see which rule ignores it."}
		}
		if sub := gitWorktreeChange(cmd.argv()); sub != "" {
			return &denial{RuleGitWorktree, "git worktree " + sub, "git worktree " + sub + " refused: Polaris owns worktrees, " +
				"and one it does not make is never cleaned up, leased a simulator or shown. Work in your own checkout ($POLARIS_WORKTREE). " +
				"To read another revision use `git show <rev>:<path>` or `git diff <rev>`. To build one, export it: " +
				"`mkdir -p \"$POLARIS_SCRATCH/src-<rev>\" && git archive <rev> | tar -x -C \"$POLARIS_SCRATCH/src-<rev>\"`, then build that folder as a job."}
		}
	}
	if loop := sleepPollingLoop(parsed); loop != "" {
		return &denial{RuleSleepPoll, loop + " … sleep", "the " + loop + " loop that sleeps between checks refused: it holds this call open " +
			"and is cut off at 10 minutes, losing what it waited for. Let Polaris wait instead: run a long command with " +
			"`polaris job run --name <name> -- <command>` and wait for it with `polaris job wait <name>`, again while it exits 3 (still running); " +
			"for a simulator run `polaris sim acquire --wait` (add --exclusive to measure performance), again while it exits 3 (still queued)."}
	}
	if who.orderID != "" && mentionsSimulator(command, parsed) {
		if all, ok := leases(); ok {
			return denySimulator(who, command, parsed, all)
		}
	}
	return nil
}

// loopBodyWords are shell keywords that can come before a command inside a
// loop or condition.
var loopBodyWords = map[string]bool{"do": true, "then": true, "else": true, "elif": true, "if": true, "!": true}

// sleepPollingLoop is the keyword of an until or while loop the command
// runs sleep inside, in its condition or its body, or "".
func sleepPollingLoop(parsed parsedShell) string {
	var open []string
	for _, cmd := range parsed.commands {
		args := cmd.argv()
	words:
		for len(args) > 0 {
			head := args[0]
			switch {
			case head == "until" || head == "while":
				open = append(open, head)
				args = args[1:]
				continue
			case head == "for" || head == "select":
				// Its word list follows, not a command.
				open = append(open, head)
				args = nil
				continue
			case head == "done":
				if len(open) > 0 {
					open = open[:len(open)-1]
				}
				args = args[1:]
				continue
			case loopBodyWords[head]:
				args = args[1:]
				continue
			case filepath.Base(head) == "sleep":
				for i := len(open) - 1; i >= 0; i-- {
					if open[i] == "until" || open[i] == "while" {
						return open[i]
					}
				}
			}
			break words
		}
	}
	return ""
}

// worksInScratch reports whether the command changes into the caller's
// scratch directory, so its relative paths are inside it.
func worksInScratch(c caller, parsed parsedShell) bool {
	for _, cmd := range parsed.commands {
		if args := cmd.argv(); len(args) == 2 && args[0] == "cd" && c.inScratch(args[1], false) {
			return true
		}
	}
	return false
}

// bashSourceWrite is a guarded source file the parsed command obviously
// writes, or "": redirected into, tee'd, copied or moved onto, edited in
// place by sed or perl, or written by an interpreter's script.
func (h Hook) bashSourceWrite(parsed parsedShell, guarded func(string) bool) string {
	var interpreters []shellCommand
	for _, cmd := range parsed.commands {
		for _, target := range cmd.redirectTargets() {
			if guarded(target) {
				return target
			}
		}
		args := cmd.argv()
		if len(args) == 0 {
			continue
		}
		switch name := args[0]; {
		case name == "tee":
			for _, a := range args[1:] {
				if !strings.HasPrefix(a, "-") && guarded(a) {
					return a
				}
			}
		case name == "cp" || name == "mv" || name == "install" || name == "ln" || name == "ditto" || name == "rsync":
			if target := copySourceWrite(name, args[1:], guarded); target != "" {
				return target
			}
		case name == "sed" && inPlace(args[1:], "efl", "iI") || (name == "perl" || name == "ruby") && inPlace(args[1:], "eEMmIlx0CdDV", "i"):
			for _, a := range args[1:] {
				if guarded(a) {
					return a
				}
			}
			if name != "sed" {
				interpreters = append(interpreters, cmd)
			}
		case isInterpreter(name):
			interpreters = append(interpreters, cmd)
		}
	}
	if len(interpreters) > 0 {
		return scriptSourceWrite(parsed, interpreters, guarded)
	}
	return ""
}

// argFlags take the next word as their value in cp, mv, install and
// rsync; -t is the target directory and read apart.
var argFlags = map[string]bool{"-m": true, "-o": true, "-g": true, "-S": true, "-e": true, "--exclude": true, "--include": true, "-f": true}

// copySourceWrite is the source file a cp-like command writes: a
// destination that is a source file, a source file copied into a
// directory, or for mv a source file moved away.
func copySourceWrite(name string, args []string, guarded func(string) bool) string {
	var operands []string
	target := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-t" || a == "--target-directory":
			if i+1 < len(args) {
				target = args[i+1]
			}
			i++
		case strings.HasPrefix(a, "--target-directory="):
			target = strings.TrimPrefix(a, "--target-directory=")
		case argFlags[a]:
			i++
		case strings.HasPrefix(a, "-") && a != "-":
		default:
			operands = append(operands, a)
		}
	}
	if target == "" {
		if len(operands) < 2 {
			return ""
		}
		target, operands = operands[len(operands)-1], operands[:len(operands)-1]
	}
	if strings.HasPrefix(target, "/dev/") {
		return ""
	}
	if guarded(target) {
		return target
	}
	intoDir := strings.HasSuffix(target, "/") || filepath.Ext(target) == "" || target == "."
	for _, src := range operands {
		if guarded(src) && (intoDir || name == "mv") {
			return src
		}
	}
	return ""
}

// inPlace reports whether a sed, perl or ruby command line edits files in
// place: a short option cluster holding one of inPlaceFlags before any
// option that takes a value (valueFlags), or --in-place.
func inPlace(args []string, valueFlags, inPlaceFlags string) bool {
	for _, a := range args {
		if strings.HasPrefix(a, "--in-place") {
			return true
		}
		if !strings.HasPrefix(a, "-") || strings.HasPrefix(a, "--") {
			continue
		}
		for _, r := range a[1:] {
			if strings.ContainsRune(inPlaceFlags, r) {
				return true
			}
			if strings.ContainsRune(valueFlags, r) {
				break
			}
		}
	}
	return false
}

var interpreterPattern = regexp.MustCompile(`^(python[0-9.]*|node|ruby|perl|bun|deno|osascript|swift)$`)

func isInterpreter(name string) bool { return interpreterPattern.MatchString(name) }

// scriptWritePattern is code that writes a file: open for writing,
// write_text, writeFileSync, File.write, shutil copies and moves.
var scriptWritePattern = regexp.MustCompile(`open\s*\([^)]*,\s*['"][wax+]|\.write_(text|bytes)\s*\(|write(File)?(Sync)?\s*\(\s*['"]|appendFile(Sync)?\s*\(|File\.(write|open\s*\([^)]*['"][wa])|shutil\.(copy|move)|os\.(rename|replace)\s*\(|open\s*\(?\s*\w*\s*,?\s*['"]\s*>`)

// scriptSourceWrite is a guarded source file an interpreter's script, inline
// or in a heredoc, writes: the path its write calls name, directly or
// through a variable assigned a literal or a script argument. A source
// file the script only mentions, such as text it puts in a report, is not
// a write. A write whose target can't be read from the text counts as one
// to each source file passed to the interpreter as an argument.
func scriptSourceWrite(parsed parsedShell, interpreters []shellCommand, guarded func(string) bool) string {
	var text strings.Builder
	for _, cmd := range parsed.commands {
		for _, w := range cmd.words {
			text.WriteString(w.text + " ")
		}
		text.WriteString("\n")
	}
	for _, body := range parsed.bodies {
		text.WriteString(body + "\n")
	}
	script := text.String()
	if !scriptWritePattern.MatchString(script) {
		return ""
	}
	var args []string
	for _, cmd := range interpreters {
		args = append(args, scriptArgs(cmd.argv()[1:])...)
	}
	vars := map[string]string{}
	for _, m := range literalAssignPattern.FindAllStringSubmatch(script, -1) {
		vars[m[1]] = m[2]
	}
	for _, m := range argvAssignPattern.FindAllStringSubmatch(script, -1) {
		if i, err := strconv.Atoi(m[2]); err == nil && i >= 1 && i <= len(args) {
			vars[m[1]] = args[i-1]
		}
	}
	resolved := true
	for _, pattern := range writeTargetPatterns {
		for _, m := range pattern.FindAllStringSubmatch(script, -1) {
			target := m[1]
			if v, ok := vars[target]; ok {
				target = v
			} else if !strings.ContainsAny(target, "./") {
				resolved = false
				continue
			}
			if guarded(target) {
				return target
			}
		}
	}
	if !resolved {
		for _, a := range args {
			if guarded(a) {
				return a
			}
		}
	}
	return ""
}

// scriptArgs are the arguments an interpreter passes its program: what
// follows the inline code of -c or -e, or the script path (or "-").
func scriptArgs(args []string) []string {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-c" || a == "-e" || a == "-E" || a == "--eval":
			return args[min(i+2, len(args)):]
		case a == "-" || !strings.HasPrefix(a, "-"):
			return args[i+1:]
		}
	}
	return nil
}

var (
	// writeTargetPatterns capture the path, or the variable holding it,
	// that a script's write call writes.
	writeTargetPatterns = []*regexp.Regexp{
		regexp.MustCompile(`open\s*\(\s*['"]?([A-Za-z0-9_./~$-]+)['"]?\s*,\s*['"][wax]`),
		regexp.MustCompile(`Path\s*\(\s*['"]([^'"]+)['"]\s*\)\s*\.write_(?:text|bytes)`),
		regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)\s*\.write_(?:text|bytes)\s*\(`),
		regexp.MustCompile(`(?:writeFile|appendFile)(?:Sync)?\s*\(\s*['"]?([A-Za-z0-9_./~$-]+)['"]?`),
		regexp.MustCompile(`File\.(?:write|open)\s*\(\s*['"]?([A-Za-z0-9_./~$-]+)['"]?`),
		regexp.MustCompile(`shutil\.(?:copy\w*|move)\s*\([^,]+,\s*['"]?([A-Za-z0-9_./~$-]+)['"]?`),
		regexp.MustCompile(`os\.(?:rename|replace)\s*\([^,]+,\s*['"]?([A-Za-z0-9_./~$-]+)['"]?`),
	}
	// literalAssignPattern is a variable assigned a path literal, plain or
	// wrapped in Path().
	literalAssignPattern = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(?:Path\s*\(\s*)?['"]([^'"\n]+)['"]`)
	// argvAssignPattern is a variable assigned a script argument.
	argvAssignPattern = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)\s*=\s*(?:Path\s*\(\s*)?(?:sys\.argv|process\.argv|ARGV)\[(\d+)\]`)
)

// worktreeChanges are the git worktree subcommands that make, move or
// delete a worktree; list and the rest only read.
var worktreeChanges = map[string]bool{"add": true, "move": true, "remove": true, "prune": true}

// gitGlobalValueFlags are git's options before the subcommand that take
// the next word as their value.
var gitGlobalValueFlags = map[string]bool{"-C": true, "-c": true, "--git-dir": true, "--work-tree": true, "--namespace": true, "--exec-path": true, "--config-env": true}

// gitWorktreeChange is the subcommand of a git worktree command that
// changes worktrees, or "".
func gitWorktreeChange(args []string) string {
	if len(args) < 2 || args[0] != "git" {
		return ""
	}
	i := 1
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		if gitGlobalValueFlags[args[i]] {
			i++
		}
		i++
	}
	if i >= len(args) || args[i] != "worktree" {
		return ""
	}
	for _, a := range args[i+1:] {
		if strings.HasPrefix(a, "-") {
			continue
		}
		if worktreeChanges[a] {
			return a
		}
		return ""
	}
	return ""
}

// gitForceAdd reports whether args are a `git add` that forces in files the
// project's .gitignore keeps out (-f, --force, or -f among short flags).
func gitForceAdd(args []string) bool {
	if len(args) < 2 || args[0] != "git" {
		return false
	}
	i := 1
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		if gitGlobalValueFlags[args[i]] {
			i++
		}
		i++
	}
	if i >= len(args) || args[i] != "add" {
		return false
	}
	for _, a := range args[i+1:] {
		switch {
		case a == "--":
			return false
		case a == "--force":
			return true
		case strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.Contains(a, "f"):
			return true
		}
	}
	return false
}

var udidPattern = regexp.MustCompile(`[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}`)

// mentionsSimulator reports whether a command may touch a simulator, so
// canonical state is read only then.
func mentionsSimulator(command string, parsed parsedShell) bool {
	if udidPattern.MatchString(command) || strings.Contains(command, state.SimClonePrefix) {
		return true
	}
	for _, cmd := range parsed.commands {
		if args := cmd.argv(); len(args) > 0 && (args[0] == "simctl" || args[0] == "xcodebuild" || args[0] == "axe") {
			return true
		}
	}
	return false
}

// simulatorTargets are the simulators a command names: simctl's device,
// xcodebuild's -destination id= or name=, axe's --udid.
func simulatorTargets(args []string) []string {
	if len(args) == 0 {
		return nil
	}
	switch args[0] {
	case "simctl":
		return simctlTarget(args[1:])
	case "xcodebuild":
		var targets []string
		for i := 1; i < len(args); i++ {
			value, ok := flagValue(args, &i, "-destination")
			if !ok || strings.HasPrefix(value, "generic/") {
				continue
			}
			for _, part := range strings.Split(value, ",") {
				key, v, found := strings.Cut(strings.TrimSpace(part), "=")
				if found && (key == "id" || key == "name") {
					targets = append(targets, strings.TrimSpace(v))
				}
			}
		}
		return targets
	case "axe":
		var targets []string
		for i := 1; i < len(args); i++ {
			if value, ok := flagValue(args, &i, "--udid"); ok {
				targets = append(targets, value)
			}
		}
		return targets
	}
	return nil
}

// flagValue reads flag's value at args[*i], as "flag value" or
// "flag=value", moving *i past it.
func flagValue(args []string, i *int, flag string) (string, bool) {
	a := args[*i]
	if a == flag && *i+1 < len(args) {
		*i++
		return args[*i], true
	}
	if v, ok := strings.CutPrefix(a, flag+"="); ok {
		return v, true
	}
	return "", false
}

// simctlNoDevice are the simctl subcommands that name no device.
var simctlNoDevice = map[string]bool{"list": true, "help": true, "runtime": true, "version": true, "--version": true, "-h": true, "--help": true}

// simctlTarget is the device a simctl command names: the first word after
// the subcommand that is not an option. `booted` and `all` count.
func simctlTarget(args []string) []string {
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") && !simctlNoDevice[args[i]] {
		if args[i] == "--set" {
			i++
		}
		i++
	}
	if i >= len(args) || simctlNoDevice[args[i]] {
		return nil
	}
	for _, a := range args[i+1:] {
		if !strings.HasPrefix(a, "-") {
			return []string{a}
		}
	}
	return nil
}

// denySimulator refuses a command that names a simulator the caller holds
// no lease on, among leases. A target the hook cannot read, built from a
// variable it does not know, passes.
func denySimulator(who caller, command string, parsed parsedShell, leases []state.SimLease) *denial {
	var mine *state.SimLease
	others := map[string]bool{}
	for _, lease := range leases {
		if lease.OrderID == who.orderID && lease.Holder() == who.holder() {
			if lease.Status == state.SimHeld {
				mine = &lease
			}
			continue
		}
		if lease.UDID != "" {
			others[strings.ToUpper(lease.UDID)] = true
		}
		others[lease.Name] = true
	}
	isMine := func(target string) bool {
		return mine != nil && (strings.EqualFold(target, mine.UDID) || target == mine.Name)
	}
	refuse := func(target string) *denial {
		held := "you hold no simulator"
		if mine != nil {
			held = fmt.Sprintf("yours is %s (%s)", mine.UDID, mine.Name)
		}
		return &denial{RuleSimulator, target, fmt.Sprintf("simulator %s refused: it is not leased to you, and %s. "+
			"Acquire your own: `polaris sim acquire --wait` (exit 3 means still queued: run it again), "+
			"then `polaris sim mine` prints its udid. Never use another agent's simulator, `booted`, or one you made.", target, held)}
	}
	for _, cmd := range parsed.commands {
		for _, target := range simulatorTargets(cmd.argv()) {
			if target == "" || strings.ContainsAny(target, "$`") || isMine(target) {
				continue
			}
			return refuse(target)
		}
	}
	// Another holder's simulator named anywhere, such as SIM=<udid>, is
	// someone else's even before a tool reads it.
	for _, udid := range udidPattern.FindAllString(command, -1) {
		if others[strings.ToUpper(udid)] && !isMine(udid) {
			return refuse(udid)
		}
	}
	for name := range others {
		if strings.HasPrefix(name, state.SimClonePrefix) && containsName(command, name) {
			return refuse(name)
		}
	}
	return nil
}

// containsName reports whether name occurs in text as a whole name, not as
// the start of a longer one: polaris-x-42-student-1 is not in
// polaris-x-42-student-10.
func containsName(text, name string) bool {
	for i := 0; ; {
		j := strings.Index(text[i:], name)
		if j < 0 {
			return false
		}
		end := i + j + len(name)
		if end == len(text) || !isNameByte(text[end]) {
			return true
		}
		i += j + 1
	}
}

func isNameByte(b byte) bool {
	return b == '-' || b == '_' || b >= '0' && b <= '9' || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z'
}
