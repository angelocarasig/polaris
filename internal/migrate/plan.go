package migrate

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// Scan is everything Plan needs to know about a project. Paths in it are
// slash-separated and relative to the project root. Scan builds one from
// disk; tests build them directly.
type Scan struct {
	// LinkedWorktree is true when the project is a linked worktree
	// (git-dir differs from git-common-dir).
	LinkedWorktree bool
	// HeldLocks lists the lock files currently held.
	HeldLocks []string

	// LegacyConfig and Config are the contents of .polaris.toml and
	// .polaris/config.toml; nil when absent.
	LegacyConfig *string
	Config       *string

	// PolarisDir reports whether .polaris/ exists. PolarisEntries and
	// StateEntries are the names directly inside .polaris/ and
	// .polaris/state/.
	PolarisDir     bool
	PolarisEntries []string
	StateEntries   []string
	// RuntimeOverlaps describes each runtime entry that exists both as
	// .polaris/<name> and .polaris/state/<name>, keyed by name. Plan refuses
	// to touch a duplicate it has no Overlap for.
	RuntimeOverlaps map[string]Overlap

	// AgentsEntries is the names inside .agents/; nil when it is absent.
	AgentsEntries []string

	// Exists reports which of the fixed legacy and target paths exist:
	// todos.md, brain, brain/todos.md, .polaris/skills, .polaris/hooks,
	// .polaris/todos.md, .polaris/brain and .worktrees.
	Exists map[string]bool

	// Worktrees are the entries under .worktrees/ to relocate.
	Worktrees []WorktreeEntry

	// RootGitignore and PolarisGitignore are the contents of .gitignore and
	// .polaris/.gitignore; nil when absent.
	RootGitignore    *string
	PolarisGitignore *string

	// ClaudeLinks are the symlinks among .claude/skills, .claude/hooks and
	// .claude/agents, keyed by name.
	ClaudeLinks map[string]Link

	// References maps an old path to tracked files whose contents mention it.
	References map[string][]string
	// Prunable lists registered worktrees under .worktrees/ whose directory
	// is missing.
	Prunable []string
}

// WorktreeEntry is one path under .worktrees/.
type WorktreeEntry struct {
	// Rel is the path relative to .worktrees/, slash-separated.
	Rel string
	// Registered is true for a linked git worktree.
	Registered bool
	// MergeLock is true for .worktrees/.merge-lock.
	MergeLock bool
	// DestExists reports whether .polaris/worktrees/<Rel> already exists.
	DestExists bool
}

// Overlap compares a legacy runtime path with the path of the same name under
// .polaris/state/. A symlink counts as a file.
type Overlap struct {
	LegacyDir bool
	StateDir  bool
	// Children is set when both are directories. It maps each child name of
	// the legacy directory to its overlap with the state child of the same
	// name, or to nil when the state directory has no such child.
	Children map[string]*Overlap
}

// Link is a symlink and its target.
type Link struct {
	Target   string
	Dangling bool
}

// keptPolarisEntries are the .polaris/ entries that belong to the new layout
// and stay where they are. Everything else is runtime state.
var keptPolarisEntries = map[string]bool{
	"config.toml": true, ".gitignore": true, "skills": true, "hooks": true,
	"brain": true, "proof": true, "todos.md": true, "state": true, "worktrees": true,
}

// removedRootIgnoreLines are the root .gitignore lines the new layout makes
// obsolete.
var removedRootIgnoreLines = []string{".polaris/*", ".polaris/", ".worktrees/", ".worktrees"}

const (
	legacySkillsPath = `".agents/skills"`
	newSkillsPath    = `".polaris/skills"`
	maxRefFiles      = 10
)

// Plan returns the steps still needed to migrate the scanned project. It is a
// pure function of s.
func Plan(s Scan) (Result, error) {
	if s.LinkedWorktree {
		return Result{}, ErrLinkedWorktree
	}
	if len(s.HeldLocks) > 0 {
		return Result{}, fmt.Errorf("%w: %s", ErrLockHeld, strings.Join(s.HeldLocks, ", "))
	}

	p := planner{scan: s}
	p.config()
	p.runtimeFiles()
	p.gitignore()
	p.agents()
	p.claudeLinks()
	p.todosAndBrain()
	p.worktrees()
	if len(p.conflicts) > 0 {
		return Result{}, fmt.Errorf("%w: %s; move or delete one of each pair, then retry",
			ErrConflict, strings.Join(p.conflicts, "; "))
	}
	p.prependGitignoreWrite()
	if len(p.steps) == 0 {
		return Result{}, nil
	}
	return Result{Steps: p.steps, Warnings: p.warnings()}, nil
}

type planner struct {
	scan      Scan
	steps     []MigrationStep
	conflicts []string
	// polarisIgnoreAdds are lines moved from the root .gitignore into
	// .polaris/.gitignore.
	polarisIgnoreAdds []string
	// gitignoreAt is the index at which the .polaris/.gitignore write goes.
	gitignoreAt int
}

func (p *planner) add(s MigrationStep) { p.steps = append(p.steps, s) }

func (p *planner) exists(rel string) bool { return p.scan.Exists[rel] }

// move adds a move from -> to, or records a conflict when both exist.
func (p *planner) move(from, to string, toExists bool, note string) {
	if toExists {
		p.conflicts = append(p.conflicts, from+" and "+to)
		return
	}
	p.add(MigrationStep{Kind: KindMove, From: from, To: to, Note: note})
}

func (p *planner) config() {
	s := p.scan
	switch {
	case s.LegacyConfig != nil && s.Config != nil &&
		*s.Config == strings.ReplaceAll(*s.LegacyConfig, legacySkillsPath, newSkillsPath):
		// An earlier run wrote the config and stopped before deleting the
		// legacy file; only the delete is left.
		p.add(MigrationStep{Kind: KindDelete, From: ".polaris.toml", Note: "already copied to .polaris/config.toml"})
	case s.LegacyConfig != nil && s.Config != nil:
		p.conflicts = append(p.conflicts, ".polaris.toml and .polaris/config.toml")
	case s.LegacyConfig != nil && strings.Contains(*s.LegacyConfig, legacySkillsPath):
		p.add(MigrationStep{
			Kind: KindWrite, From: ".polaris.toml", To: ".polaris/config.toml",
			Note:    "from .polaris.toml, rewriting " + legacySkillsPath + " to " + newSkillsPath,
			Content: strings.ReplaceAll(*s.LegacyConfig, legacySkillsPath, newSkillsPath),
		})
		p.add(MigrationStep{Kind: KindDelete, From: ".polaris.toml", Note: "replaced by .polaris/config.toml"})
	case s.LegacyConfig != nil:
		p.add(MigrationStep{Kind: KindMove, From: ".polaris.toml", To: ".polaris/config.toml"})
	case s.Config != nil && strings.Contains(*s.Config, legacySkillsPath):
		p.add(MigrationStep{
			Kind: KindWrite, From: ".polaris/config.toml", To: ".polaris/config.toml",
			Note:    "rewriting " + legacySkillsPath + " to " + newSkillsPath,
			Content: strings.ReplaceAll(*s.Config, legacySkillsPath, newSkillsPath),
		})
	}
}

func (p *planner) runtimeFiles() {
	inState := make(map[string]bool, len(p.scan.StateEntries))
	for _, name := range p.scan.StateEntries {
		inState[name] = true
	}
	for _, name := range sorted(p.scan.PolarisEntries) {
		if keptPolarisEntries[name] {
			continue
		}
		from := ".polaris/" + name
		to := ".polaris/state/" + name
		if !inState[name] {
			p.add(MigrationStep{Kind: KindMove, From: from, To: to})
			continue
		}
		o, ok := p.scan.RuntimeOverlaps[name]
		if !ok {
			p.conflicts = append(p.conflicts, from+" and "+to+" (not compared)")
			continue
		}
		p.mergeRuntime(from, to, o)
		if o.LegacyDir && o.StateDir {
			p.add(MigrationStep{Kind: KindDelete, From: from, IfEmpty: true, Note: "empty after merging into " + to})
		}
	}
}

// mergeRuntime folds the legacy runtime path from into its existing state
// counterpart to. Two files: the legacy copy is deleted. Two directories:
// each legacy child without a state counterpart moves, and children present
// on both sides merge the same way. A file facing a directory is a conflict.
func (p *planner) mergeRuntime(from, to string, o Overlap) {
	switch {
	case !o.LegacyDir && !o.StateDir:
		p.add(MigrationStep{Kind: KindDelete, From: from, Note: "legacy copy; " + to + " already exists"})
	case o.LegacyDir && o.StateDir:
		names := make([]string, 0, len(o.Children))
		for name := range o.Children {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			child := o.Children[name]
			if child == nil {
				p.add(MigrationStep{Kind: KindMove, From: from + "/" + name, To: to + "/" + name, Note: "merging into " + to})
				continue
			}
			p.mergeRuntime(from+"/"+name, to+"/"+name, *child)
		}
	default:
		p.conflicts = append(p.conflicts, from+" and "+to+" (one is a directory, the other is not)")
	}
}

// gitignore plans the root .gitignore edits and records the lines that move
// into .polaris/.gitignore. The .polaris/.gitignore write itself is placed
// by prependGitignoreWrite, once the rest of the plan is known.
func (p *planner) gitignore() {
	p.gitignoreAt = len(p.steps)
	if p.scan.RootGitignore == nil {
		return
	}
	lines := strings.Split(*p.scan.RootGitignore, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	// Orphaned comments go first: if a run stops partway, the entries under
	// a comment are still there for the next plan to recognise it by.
	for _, c := range orphanedComments(lines) {
		p.add(MigrationStep{Kind: KindDeleteLine, From: ".gitignore", Content: c, Note: "comment left without entries"})
	}
	seen := map[string]bool{}
	for _, t := range lines {
		if t == "" || seen[t] {
			continue
		}
		switch {
		case contains(removedRootIgnoreLines, t):
			p.add(MigrationStep{Kind: KindDeleteLine, From: ".gitignore", Content: t})
		case isBrainIgnoreLine(t):
			moved := strings.TrimPrefix(t, "/")
			p.polarisIgnoreAdds = append(p.polarisIgnoreAdds, moved)
			p.add(MigrationStep{Kind: KindDeleteLine, From: ".gitignore", Content: t, Note: "moved to .polaris/.gitignore as " + moved})
		default:
			continue
		}
		seen[t] = true
	}
}

// removedRootIgnoreLine reports whether migrate removes the trimmed root
// .gitignore line.
func removedRootIgnoreLine(t string) bool {
	return contains(removedRootIgnoreLines, t) || isBrainIgnoreLine(t)
}

// orphanedComments returns, in file order, the comment lines that would be
// left heading nothing: every non-blank line under the comment, up to the
// next blank line or comment, is removed, and there is at least one. A
// delete_line removes every copy of a line, so a comment text is returned
// only when all its copies are orphaned.
func orphanedComments(lines []string) []string {
	orphaned := map[string]bool{}
	var order []string
	for i, t := range lines {
		if !strings.HasPrefix(t, "#") {
			continue
		}
		entries, allRemoved := 0, true
		for _, next := range lines[i+1:] {
			if next == "" || strings.HasPrefix(next, "#") {
				break
			}
			entries++
			if !removedRootIgnoreLine(next) {
				allRemoved = false
			}
		}
		o := entries > 0 && allRemoved
		if prev, ok := orphaned[t]; ok {
			orphaned[t] = prev && o
			continue
		}
		orphaned[t] = o
		order = append(order, t)
	}
	var out []string
	for _, t := range order {
		if orphaned[t] {
			out = append(out, t)
		}
	}
	return out
}

func isBrainIgnoreLine(line string) bool {
	l := strings.TrimPrefix(line, "/")
	return strings.HasPrefix(l, "brain/.obsidian") || strings.HasPrefix(l, "brain/vision/slides/")
}

// prependGitignoreWrite inserts the .polaris/.gitignore write before the root
// .gitignore edits, so nothing is unignored in between. It is planned only
// for a project that has or will have a .polaris/ directory.
func (p *planner) prependGitignoreWrite() {
	if !p.scan.PolarisDir && len(p.steps) == 0 {
		return
	}
	existing := ""
	if p.scan.PolarisGitignore != nil {
		existing = *p.scan.PolarisGitignore
	}
	var missing []string
	if !hasIgnoreRule(existing, "state") {
		missing = append(missing, "state/")
	}
	if !hasIgnoreRule(existing, "worktrees") {
		missing = append(missing, "worktrees/")
	}
	for _, line := range p.polarisIgnoreAdds {
		if !hasLine(existing, line) && !contains(missing, line) {
			missing = append(missing, line)
		}
	}
	if len(missing) == 0 {
		return
	}
	content := existing
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += strings.Join(missing, "\n") + "\n"
	step := MigrationStep{
		Kind: KindWrite, To: ".polaris/.gitignore", Content: content,
		Note: "adds " + strings.Join(missing, ", "),
	}
	p.steps = append(p.steps[:p.gitignoreAt], append([]MigrationStep{step}, p.steps[p.gitignoreAt:]...)...)
}

// hasIgnoreRule reports whether gitignore content ignores the directory name
// in any equivalent spelling.
func hasIgnoreRule(content, name string) bool {
	for _, line := range strings.Split(content, "\n") {
		switch strings.TrimSpace(line) {
		case name, name + "/", "/" + name, "/" + name + "/":
			return true
		}
	}
	return false
}

func hasLine(content, want string) bool {
	for _, line := range strings.Split(content, "\n") {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}

func (p *planner) agents() {
	if p.scan.AgentsEntries == nil {
		return
	}
	remaining := 0
	for _, name := range p.scan.AgentsEntries {
		switch name {
		case "skills":
			p.move(".agents/skills", ".polaris/skills", p.exists(".polaris/skills"), "")
		case "hooks":
			p.move(".agents/hooks", ".polaris/hooks", p.exists(".polaris/hooks"), "")
		default:
			remaining++
		}
	}
	if remaining == 0 {
		p.add(MigrationStep{Kind: KindDelete, From: ".agents", IfEmpty: true, Note: "empty after the move"})
	}
}

func (p *planner) claudeLinks() {
	for _, name := range []string{"skills", "hooks"} {
		link, ok := p.scan.ClaudeLinks[name]
		if !ok {
			continue
		}
		// The link lives in .claude/, so its target resolves from there.
		rel := path.Clean(path.Join(".claude", link.Target))
		if !strings.HasPrefix(rel, ".agents/") {
			continue
		}
		p.add(MigrationStep{
			Kind: KindRelink, From: ".claude/" + name,
			To:   "../.polaris/" + strings.TrimPrefix(rel, ".agents/"),
			Note: "was " + link.Target,
		})
	}
	if link, ok := p.scan.ClaudeLinks["agents"]; ok && link.Dangling {
		p.add(MigrationStep{Kind: KindDelete, From: ".claude/agents", Note: "dangling link to " + link.Target})
	}
}

func (p *planner) todosAndBrain() {
	switch {
	case p.exists("todos.md"):
		p.move("todos.md", ".polaris/todos.md", p.exists(".polaris/todos.md"), "")
	case p.exists("brain/todos.md"):
		p.move("brain/todos.md", ".polaris/todos.md", p.exists(".polaris/todos.md"), "before brain/ moves")
	}
	if p.exists("brain") {
		p.move("brain", ".polaris/brain", p.exists(".polaris/brain"), "")
	}
}

func (p *planner) worktrees() {
	for _, wt := range p.scan.Worktrees {
		from := ".worktrees/" + wt.Rel
		to := ".polaris/worktrees/" + wt.Rel
		switch {
		case wt.MergeLock:
			p.add(MigrationStep{Kind: KindDelete, From: from, Note: "stale merge lock, not held"})
		case wt.DestExists:
			p.conflicts = append(p.conflicts, from+" and "+to)
		case wt.Registered:
			p.add(MigrationStep{Kind: KindMoveWorktree, From: from, To: to})
		default:
			p.add(MigrationStep{Kind: KindMove, From: from, To: to, Note: "not a registered git worktree"})
		}
	}
	if p.exists(".worktrees") {
		p.add(MigrationStep{Kind: KindDelete, From: ".worktrees", IfEmpty: true, Note: "empty after the moves"})
	}
}

// warnings lists what migrate leaves for a human: content references to old
// paths, and prunable worktrees.
func (p *planner) warnings() []string {
	var out []string
	refs := p.scan.References
	keys := make([]string, 0, len(refs))
	for k := range refs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, old := range keys {
		files := sorted(refs[old])
		if len(files) == 0 {
			continue
		}
		shown := files
		more := ""
		if len(shown) > maxRefFiles {
			shown = shown[:maxRefFiles]
			more = fmt.Sprintf(", and %d more", len(files)-maxRefFiles)
		}
		out = append(out, fmt.Sprintf("%d tracked file(s) still mention %q; migrate does not edit them: %s%s",
			len(files), old, strings.Join(shown, ", "), more))
	}
	for _, wt := range sorted(p.scan.Prunable) {
		out = append(out, fmt.Sprintf("registered worktree .worktrees/%s is missing on disk; run `git worktree prune`", wt))
	}
	return out
}

func sorted(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
