package enforce

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/angelocarasig/polaris/config"
	"github.com/angelocarasig/polaris/internal/reducer"
	"github.com/angelocarasig/polaris/internal/state"
	"github.com/angelocarasig/polaris/internal/statever"
)

func toolInput(t *testing.T, tool string, input map[string]any) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse",
		"cwd":             "/repo",
		"tool_name":       tool,
		"tool_input":      input,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func bashInput(t *testing.T, command string) string {
	return toolInput(t, "Bash", map[string]any{"command": command})
}

// envOf is a session environment from key=value pairs.
func envOf(pairs ...string) func(string) string {
	env := map[string]string{}
	for _, p := range pairs {
		k, v, _ := strings.Cut(p, "=")
		env[k] = v
	}
	return func(key string) string { return env[key] }
}

// agentEnv is the environment of agent id of order 42 with role.
func agentEnv(id, role string) func(string) string {
	return envOf("POLARIS_ORDER_ID=42", "POLARIS_AGENT_ID="+id, "POLARIS_ROLE="+role, "POLARIS_TASK_KEY=learn", "POLARIS_SESSION_ID=s-"+id)
}

// preDeny runs the pre-tool-use hook and returns its deny reason, or ""
// when the call may run.
func preDeny(t *testing.T, h Hook, input string) string {
	t.Helper()
	out := runHook(t, h, EventPreToolUse, input)
	if out == "" {
		return ""
	}
	var got preDecision
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("decode %q: %v", out, err)
	}
	if got.HookSpecificOutput.HookEventName != "PreToolUse" || got.HookSpecificOutput.PermissionDecision != "deny" {
		t.Fatalf("decision = %+v, want a PreToolUse deny", got)
	}
	return got.HookSpecificOutput.PermissionDecisionReason
}

// TestSourceWritesByRole lets only students, testers and role-less stages
// write source files with the file tools.
func TestSourceWritesByRole(t *testing.T) {
	sessions := []struct {
		name   string
		env    func(string) string
		writes bool
	}{
		{"student", agentEnv("student-1", "student"), true},
		{"tester", agentEnv("tester-1", "tester"), true},
		{"resolve stage", envOf("POLARIS_ORDER_ID=42", "POLARIS_TASK_KEY=resolve", "POLARIS_STAGE_INDEX=3"), true},
		{"outside polaris", noEnv, true},
		{"driver", envOf("POLARIS_ORDER_ID=42", "POLARIS_ROLE=driver", "POLARIS_TASK_KEY=drive", "POLARIS_STAGE_INDEX=1"), false},
		{"teacher", agentEnv("teacher-1", "teacher"), false},
		{"gatherer", agentEnv("gatherer-1", "gatherer"), false},
		{"reviewer", agentEnv("reviewer-1", "reviewer"), false},
		{"auditor", agentEnv("auditor-1", "auditor"), false},
		{"pilot", agentEnv("pilot-1", "pilot"), false},
		{"profiler", agentEnv("profiler-1", "profiler"), false},
		{"scribe", agentEnv("scribe-1", "scribe"), false},
		{"chronicler", agentEnv("chronicler-1", "chronicler"), false},
		{"agent without a role", agentEnv("odd-1", ""), false},
	}
	tools := []struct {
		tool, key, path string
		source          bool
	}{
		{"Write", "file_path", "/repo/App/View.swift", true},
		{"Edit", "file_path", "/repo/App/View.swift", true},
		{"MultiEdit", "file_path", "cmd/main.go", true},
		{"NotebookEdit", "notebook_path", "/repo/analysis.ipynb", true},
		{"Write", "file_path", "/order/agents/teacher-1/drafts/Engine.SWIFT", true},
		{"Edit", "file_path", "/repo/README.md", false},
		{"Write", "file_path", "/repo/.polaris/state/orders/42/agents/x/report.md", false},
		{"Write", "file_path", "/repo/verify.sh", false},
	}
	for _, s := range sessions {
		for _, tool := range tools {
			t.Run(s.name+"/"+tool.tool+" "+filepath.Base(tool.path), func(t *testing.T) {
				h := Hook{Getenv: s.env}
				reason := preDeny(t, h, toolInput(t, tool.tool, map[string]any{tool.key: tool.path}))
				wantDeny := tool.source && !s.writes
				if wantDeny != (reason != "") {
					t.Fatalf("reason = %q, want deny %v", reason, wantDeny)
				}
				if wantDeny && !strings.Contains(reason, tool.path) {
					t.Fatalf("reason = %q, want it to name %s", reason, tool.path)
				}
			})
		}
	}
}

func TestSourceWriteReasonsSayWhatToDoInstead(t *testing.T) {
	tests := []struct {
		env  func(string) string
		want string
	}{
		{agentEnv("teacher-1", "teacher"), "Your student writes the code"},
		{envOf("POLARIS_ORDER_ID=42", "POLARIS_ROLE=driver"), "Spawn a student"},
		{agentEnv("reviewer-1", "reviewer"), "Put what should change in your report"},
	}
	for _, tt := range tests {
		reason := preDeny(t, Hook{Getenv: tt.env}, toolInput(t, "Write", map[string]any{"file_path": "/repo/A.swift"}))
		if !strings.Contains(reason, tt.want) || !strings.Contains(reason, "only student and tester agents") {
			t.Errorf("reason = %q, want it to contain %q", reason, tt.want)
		}
	}
}

// TestSourceExtensionsAreConfigurable checks only the configured
// extensions count as source.
func TestSourceExtensionsAreConfigurable(t *testing.T) {
	h := Hook{Getenv: agentEnv("teacher-1", "teacher"), Config: config.EnforceConfig{SourceExtensions: []string{".lua"}}}
	if reason := preDeny(t, h, toolInput(t, "Write", map[string]any{"file_path": "/repo/a.swift"})); reason != "" {
		t.Fatalf("swift write refused with only .lua configured: %q", reason)
	}
	if reason := preDeny(t, h, toolInput(t, "Write", map[string]any{"file_path": "/repo/init.lua"})); reason == "" {
		t.Fatal("lua write allowed with .lua configured")
	}
}

// TestBashSourceWrites refuses Bash commands that obviously write source
// files for a role that does not write source, and lets reads through.
func TestBashSourceWrites(t *testing.T) {
	tests := []struct {
		name, command string
		deny          string
	}{
		{"cat a source file", "cat foo.swift", ""},
		{"grep a source file", "grep -n x a.swift", ""},
		{"git diff a source file", "git diff a.swift", ""},
		{"copy to /dev/null", "cp a.swift /dev/null", ""},
		{"copy to a backup name", "cp a.swift $POLARIS_SCRATCH/a.swift.orig", ""},
		{"list source files", "ls Sources/*.swift | wc -l", ""},
		{"print sed", "sed -n '1,20p' A.swift", ""},
		{"sed to stdout", "sed -E 's/a/b/' A.swift > /dev/null", ""},
		{"perl read", "perl -ne 'print if /x/' A.swift", ""},
		{"python read", `python3 -c "print(open('a.swift').read())"`, ""},
		{"build output to a log", "xcodebuild test -scheme App -destination 'generic/platform=iOS Simulator' > $POLARIS_SCRATCH/test.log 2>&1", ""},
		{"stderr to stdout", "swift build 2>&1 | tail -5", ""},
		{"quoted arrow", `echo "a > b.swift"`, ""},
		{"markdown notes", "echo hi > $POLARIS_SCRATCH/notes.md", ""},
		{"old revision to text", "git show HEAD:A.swift > $POLARIS_SCRATCH/old.txt", ""},
		{"redirect into source", "echo hi >> Sources/A.swift", "Sources/A.swift"},
		{"descriptor redirect into source", "echo hi 1>Sources/A.swift", "Sources/A.swift"},
		{"heredoc into source", "cat > App/A.swift <<'EOF'\nlet x = 1 > 2\nEOF", "App/A.swift"},
		{"heredoc body is not shell", "cat <<'EOF' > $POLARIS_SCRATCH/plan.txt\necho x > A.swift\nEOF", ""},
		{"tee into source", "printf x | tee -a Sources/A.swift", "Sources/A.swift"},
		{"tee into log", "make 2>&1 | tee build.log", ""},
		{"copy into a directory", "cp $F/ReaderSources.swift Aletheia/Screens/Reader", "$F/ReaderSources.swift"},
		{"copy into a directory with slash", "cp drafts/A.swift drafts/B.swift App/", "drafts/A.swift"},
		{"copy onto source", "cp notes.txt App/A.swift", "App/A.swift"},
		{"copy to target directory", "cp -t App drafts/A.swift", "drafts/A.swift"},
		{"move source", "mv A.swift B.txt", "A.swift"},
		{"install source", "install -m 644 a.swift /repo/App/a.swift", "/repo/App/a.swift"},
		{"sed in place", "sed -i '' 's/a/b/' A.swift", "A.swift"},
		{"sed in place gnu", "sed -Ei.bak 's/a/b/' A.swift", "A.swift"},
		{"perl in place", "perl -pi -e 's/a/b/' A.swift", "A.swift"},
		{"perl with a module", "perl -Mstrict -ne 'print' A.swift", ""},
		{"python heredoc", "python3 - <<'EOF'\np = 'Aletheia/Engine.swift'\nopen(p, 'w').write(src)\nEOF", "Aletheia/Engine.swift"},
		{"python write_text", `python3 -c "import pathlib; pathlib.Path('x/A.swift').write_text(s)"`, "x/A.swift"},
		{"node writeFileSync", `node -e "require('fs').writeFileSync('src/a.ts', s)"`, "src/a.ts"},
		{"through bash -c", `bash -lc "cat x > A.swift"`, "A.swift"},
		{"after cd", "cd /tmp/x && cat > View.swift <<EOF\nx\nEOF", "View.swift"},
		{"in a subshell", "(cd App; echo x > A.go)", "A.go"},
		{"driver writes verify.sh", "cat > $ORDER/verify.sh <<'EOF'\nxcodebuild test -scheme App > out.swift\nEOF\nchmod +x $ORDER/verify.sh", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			teacher := preDeny(t, Hook{Getenv: agentEnv("teacher-1", "teacher")}, bashInput(t, tt.command))
			if (tt.deny != "") != (teacher != "") {
				t.Fatalf("teacher: reason = %q, want deny %v", teacher, tt.deny != "")
			}
			if tt.deny != "" && !strings.Contains(teacher, tt.deny) {
				t.Fatalf("teacher: reason = %q, want it to name %s", teacher, tt.deny)
			}
			if student := preDeny(t, Hook{Getenv: agentEnv("student-1", "student")}, bashInput(t, tt.command)); student != "" {
				t.Fatalf("student: refused %q: %s", tt.command, student)
			}
		})
	}
}

// TestScriptsOnlyCountWhatTheyWrite lets a script edit a report that
// mentions source files, as ALE-4's gatherer did with python3 on gather.md,
// and still refuses one whose write call targets a source file, directly,
// through a variable or through an argument.
func TestScriptsOnlyCountWhatTheyWrite(t *testing.T) {
	tests := []struct {
		name, command, deny string
	}{
		{"report edit naming source files", "G=\"$(dirname \"$POLARIS_BRIEF\")/gather.md\"\npython3 -I - \"$G\" <<'EOF'\nimport sys\np=sys.argv[1];s=open(p).read()\ns=s.replace('`Compositor+Refresh.swift:471`','`Compositor+Refresh.swift:444`')\nopen(p,'w').write(s)\nEOF", ""},
		{"argument naming a source file", "python3 - App/A.swift <<'EOF'\nimport sys\np=sys.argv[1]\nopen(p,'w').write('x')\nEOF", "App/A.swift"},
		{"unresolved target with a source argument", "python3 edit.py App/A.swift <<'EOF'\nf = choose()\nopen(f,'w').write('x')\nEOF", "App/A.swift"},
		{"literal source target", "python3 -c \"open('App/A.swift','w').write('x')\"", "App/A.swift"},
		{"text write mentioning a source file", "python3 -c \"open('notes.txt','w').write('see App/A.swift')\"", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := preDeny(t, Hook{Getenv: agentEnv("gatherer-1", "gatherer")}, bashInput(t, tt.command))
			if (tt.deny != "") != (got != "") || tt.deny != "" && !strings.Contains(got, tt.deny) {
				t.Fatalf("reason = %q, want deny naming %q", got, tt.deny)
			}
		})
	}
}

// TestScratchHoldsHelperScripts lets a profiler keep a source-extension
// helper in its scratch directory, as ALE-4's profiler needed for a trace
// analyser, by path or after cd there, but never in the worktree; a
// teacher or the driver may not, since a teacher's script there is a draft.
func TestScratchHoldsHelperScripts(t *testing.T) {
	scratch := "/runtime/orders/42/agents/profiler-1/scratch"
	env := func(id, role string) func(string) string {
		base := agentEnv(id, role)
		return func(key string) string {
			if key == "POLARIS_SCRATCH" {
				return scratch
			}
			return base(key)
		}
	}
	tests := []struct {
		name, role, command string
		deny                bool
	}{
		{"heredoc to $POLARIS_SCRATCH", "profiler", "cat > $POLARIS_SCRATCH/bin/tp.py <<'EOF'\nimport sys\nEOF", false},
		{"absolute scratch path", "profiler", "cat > " + scratch + "/bin/tp.py <<'EOF'\nx\nEOF", false},
		{"relative after cd to scratch", "profiler", "cd $POLARIS_SCRATCH/bin && python3 - <<'EOF'\np='tp.py'\nopen(p,'w').write(s)\nEOF", false},
		{"escape from scratch", "profiler", "cd $POLARIS_SCRATCH && cat > ../../../../Aletheia/A.swift <<'EOF'\nx\nEOF", true},
		{"worktree source", "profiler", "cat > Aletheia/A.swift <<'EOF'\nx\nEOF", true},
		{"teacher draft in scratch", "teacher", "cat > $POLARIS_SCRATCH/A.swift <<'EOF'\nx\nEOF", true},
		{"driver script in scratch", "driver", "cat > $POLARIS_SCRATCH/A.swift <<'EOF'\nx\nEOF", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := preDeny(t, Hook{Getenv: env(tt.role+"-1", tt.role)}, bashInput(t, tt.command))
			if (got != "") != tt.deny {
				t.Fatalf("reason = %q, want deny %v", got, tt.deny)
			}
		})
	}
	write := toolInput(t, "Write", map[string]any{"file_path": scratch + "/bin/tp.py", "content": "x"})
	if got := preDeny(t, Hook{Getenv: env("profiler-1", "profiler")}, write); got != "" {
		t.Fatalf("Write to the profiler's scratch refused: %s", got)
	}
	if got := preDeny(t, Hook{Getenv: env("teacher-1", "teacher")}, write); got == "" {
		t.Fatal("Write of a teacher's draft in scratch allowed")
	}
}

// TestGitWorktreeChangesAreRefused refuses making, moving or removing a
// worktree to every session, and lets git worktree list through.
// TestGitForceAddIsRefused refuses forcing an ignored file into a commit,
// as pilot-2 did with ALE-4's flow, and leaves plain adds alone.
func TestGitForceAddIsRefused(t *testing.T) {
	tests := []struct {
		command string
		deny    bool
	}{
		{"git add -f .polaris/proof/flows/source-home-cover-wall.txt && git commit -qm 'test: add the flow'", true},
		{"git add --force x.txt", true},
		{"git -C /repo add -Af .", true},
		{"git add -fv x", true},
		{"git add .polaris/proof/flows/x.txt", false},
		{"git add -A", false},
		{"git add -p", false},
		{"git add -- -f", false},
		{"git commit -m 'fix: x' -f", false},
		{`echo "git add -f x"`, false},
	}
	sessions := map[string]func(string) string{
		"pilot":   agentEnv("pilot-2", "pilot"),
		"student": agentEnv("student-1", "student"),
		"driver":  envOf("POLARIS_ORDER_ID=42", "POLARIS_ROLE=driver", "POLARIS_TASK_KEY=drive"),
	}
	for _, tt := range tests {
		for name, env := range sessions {
			t.Run(name+"/"+tt.command, func(t *testing.T) {
				reason := preDeny(t, Hook{Getenv: env}, bashInput(t, tt.command))
				if tt.deny != (reason != "") {
					t.Fatalf("reason = %q, want deny %v", reason, tt.deny)
				}
				if tt.deny && !strings.Contains(reason, "git check-ignore -v") {
					t.Fatalf("reason = %q, want it to say how to see the rule", reason)
				}
			})
		}
	}
}

func TestSleepPollingLoopsAreRefused(t *testing.T) {
	tests := []struct {
		command string
		deny    bool
	}{
		// teacher-1 on ALE-4, waiting for the load before measuring.
		{`until [ "$(sysctl -n vm.loadavg | awk '{print int($2)}')" -lt 8 ]; do sleep 20; done; cd /w && for i in 1 2 3; do bash m.sh; done`, true},
		{"while ! test -f out.log; do sleep 5; done", true},
		{"while true\ndo\n  polaris job status build\n  sleep 30\ndone", true},
		{"while sleep 10; do echo tick; done", true},
		{"for i in 1 2; do while pgrep xcodebuild; do sleep 2; done; done", true},
		{`sh -c "until curl -s localhost:8080; do sleep 1; done"`, true},
		{"sleep 5", false},
		{"for i in 1 2 3; do run.sh; sleep 1; done", false},
		{"while read -r line; do echo \"$line\"; done < list.txt", false},
		{"until polaris sim acquire --wait; do echo queued; done", false},
		{"polaris job wait build", false},
		{`echo "while true; do sleep 1; done"`, false},
	}
	sessions := map[string]func(string) string{
		"teacher": agentEnv("teacher-1", "teacher"),
		"student": agentEnv("student-1", "student"),
		"driver":  envOf("POLARIS_ORDER_ID=42", "POLARIS_ROLE=driver", "POLARIS_TASK_KEY=drive"),
	}
	for _, tt := range tests {
		for name, env := range sessions {
			t.Run(name+"/"+tt.command, func(t *testing.T) {
				reason := preDeny(t, Hook{Getenv: env}, bashInput(t, tt.command))
				if tt.deny != (reason != "") {
					t.Fatalf("reason = %q, want deny %v", reason, tt.deny)
				}
				if tt.deny && !(strings.Contains(reason, "polaris job wait") && strings.Contains(reason, "polaris sim acquire --wait")) {
					t.Fatalf("reason = %q, want it to name polaris job wait and polaris sim acquire --wait", reason)
				}
			})
		}
	}
}

func TestGitWorktreeChangesAreRefused(t *testing.T) {
	tests := []struct {
		command string
		deny    bool
	}{
		{"git worktree add /tmp/ale1-t2-check HEAD", true},
		{"git -C /repo worktree add --detach /tmp/t3-fix 8a6f227b", true},
		{"git --git-dir=/repo/.git worktree add x", true},
		{"git worktree remove --force /tmp/x", true},
		{"git worktree move a b", true},
		{"git worktree prune", true},
		{"cd /repo && git worktree add ../x main", true},
		{"/usr/bin/git worktree add x", true},
		{"git worktree list", false},
		{"git worktree list --porcelain | grep worktree", false},
		{`echo "git worktree add x"`, false},
		{"git log --oneline -5", false},
		// Skill scripts make worktrees themselves; the hook reads only the
		// command text, not what a script runs.
		{"sh $POLARIS_SKILL_DIR/scripts/bench.sh HEAD~1", false},
		{"$POLARIS_SKILL_DIR/scripts/at-commit.sh abc123 -- go test ./...", false},
	}
	sessions := map[string]func(string) string{
		"student":       agentEnv("student-1", "student"),
		"teacher":       agentEnv("teacher-1", "teacher"),
		"resolve stage": envOf("POLARIS_ORDER_ID=42", "POLARIS_TASK_KEY=resolve"),
	}
	for _, tt := range tests {
		for name, env := range sessions {
			t.Run(name+"/"+tt.command, func(t *testing.T) {
				reason := preDeny(t, Hook{Getenv: env}, bashInput(t, tt.command))
				if tt.deny != (reason != "") {
					t.Fatalf("reason = %q, want deny %v", reason, tt.deny)
				}
				if tt.deny && !(strings.Contains(reason, "Polaris owns worktrees") && strings.Contains(reason, "git archive <rev> | tar -x -C")) {
					t.Fatalf("reason = %q, want it to say why", reason)
				}
			})
		}
	}
}

const (
	studentUDID = "11111111-1111-4111-8111-111111111111"
	teacherUDID = "22222222-2222-4222-8222-222222222222"
	stageUDID   = "33333333-3333-4333-8333-333333333333"
	otherUDID   = "44444444-4444-4444-8444-444444444444"
	strayUDID   = "55555555-5555-4555-8555-555555555555"
	studentSim  = "polaris-abcd1234-42-student-1"
	teacherSim  = "polaris-abcd1234-42-teacher-1"
)

// leasesRuntime writes canonical state where student-1 and teacher-1 of
// order 42, its verify-ios stage, and pilot-1 of order 41 each hold a
// simulator, and returns the runtime directory.
func leasesRuntime(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	lease := func(order, agent, task, udid string) state.SimLease {
		holder := agent + task
		return state.SimLease{LeaseID: "sim-" + holder, OrderID: order, AgentID: agent, TaskKey: task, Project: "abcd1234",
			Name: state.SimCloneName("abcd1234", order, holder), Status: state.SimHeld, UDID: udid}
	}
	st := state.State{
		Orders: map[string]state.OrderNode{
			"42": {OrderID: "42", Status: state.OrderActive},
			"41": {OrderID: "41", Status: state.OrderActive},
		},
		Mode:          state.RunModeAuto,
		SchemaVersion: statever.Current,
		LastEventID:   "1",
		Simulators: state.SimulatorPool{Capacity: 4, Project: "abcd1234", Leases: []state.SimLease{
			lease("42", "student-1", "", studentUDID),
			lease("42", "teacher-1", "", teacherUDID),
			lease("42", "", "verify-ios", stageUDID),
			lease("41", "pilot-1", "", otherUDID),
		}},
	}
	if err := reducer.WriteSnapshotAtomic(filepath.Join(dir, "state.snapshot.json"), reducer.BuildSnapshot(st, reducer.NewEffectLedger(), time.Now())); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestSimulatorsMustBeLeased refuses a command that names a simulator the
// caller does not lease: its own lease passes, its teacher's and any
// unleased one do not.
func TestSimulatorsMustBeLeased(t *testing.T) {
	runtimeDir := leasesRuntime(t)
	student := agentEnv("student-1", "student")
	teacher := agentEnv("teacher-1", "teacher")
	stage := envOf("POLARIS_ORDER_ID=42", "POLARIS_TASK_KEY=verify-ios", "POLARIS_STAGE_INDEX=2")
	unleased := agentEnv("tester-1", "tester")
	dest := func(d string) string { return "xcodebuild test -scheme App -destination '" + d + "'" }
	tests := []struct {
		name    string
		env     func(string) string
		command string
		deny    string
	}{
		{"own udid", student, dest("platform=iOS Simulator,id=" + studentUDID), ""},
		{"own udid lower case", student, dest("platform=iOS Simulator,id=" + strings.ToLower(studentUDID)), ""},
		{"own name", student, dest("platform=iOS Simulator,name=" + studentSim), ""},
		{"teacher's udid", student, dest("platform=iOS Simulator,id=" + teacherUDID), teacherUDID},
		{"teacher's udid through a variable", student, "SIM=" + teacherUDID + "; xcodebuild test -destination \"id=$SIM\"", teacherUDID},
		{"teacher's udid assigned", student, "export SIM=" + teacherUDID, teacherUDID},
		{"teacher's clone by name", student, "xcrun simctl boot " + teacherSim, teacherSim},
		{"another order's udid", student, "axe tap --udid=" + otherUDID + " -x 1 -y 2", otherUDID},
		{"unleased udid", student, dest("id=" + strayUDID), strayUDID},
		{"device by model name", student, dest("platform=iOS Simulator,name=iPhone 17"), "iPhone 17"},
		{"golden simulator", student, "xcrun simctl clone Golden mine", "Golden"},
		{"booted", student, "xcrun simctl io booted screenshot $POLARIS_SCRATCH/a.png", "booted"},
		{"delete unavailable", student, "xcrun simctl delete unavailable", "unavailable"},
		{"generic destination", student, dest("generic/platform=iOS Simulator"), ""},
		{"simctl list", student, "xcrun simctl list devices available", ""},
		{"variable the hook cannot read", student, dest("id=$UDID"), ""},
		{"own simctl boot", student, "xcrun simctl boot " + studentUDID + " && xcrun simctl bootstatus " + studentUDID + " -b", ""},
		{"own axe", student, "axe describe-ui --udid " + studentUDID, ""},
		{"own udid through a script", student, "$POLARIS_SKILL_DIR/scripts/test.sh --udid " + studentUDID + " > $POLARIS_SCRATCH/t.log", ""},
		{"own name through a script", student, "./scripts/run.sh " + studentSim, ""},
		{"teacher's udid through a script", student, "./scripts/run.sh " + teacherUDID, teacherUDID},
		{"teacher's own", teacher, dest("id=" + teacherUDID), ""},
		{"teacher using the student's", teacher, "axe describe-ui --udid " + studentUDID, studentUDID},
		{"stage's own", stage, "xcrun simctl boot " + stageUDID, ""},
		{"stage using an agent's", stage, "xcrun simctl boot " + studentUDID, studentUDID},
		{"no lease", unleased, dest("id=" + studentUDID), studentUDID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reason := preDeny(t, Hook{Getenv: tt.env, RuntimeDir: runtimeDir}, bashInput(t, tt.command))
			if (tt.deny != "") != (reason != "") {
				t.Fatalf("reason = %q, want deny %v", reason, tt.deny != "")
			}
			if tt.deny != "" && (!strings.Contains(reason, tt.deny) || !strings.Contains(reason, "polaris sim acquire --wait")) {
				t.Fatalf("reason = %q, want it to name %s and say how to acquire one", reason, tt.deny)
			}
		})
	}

	if reason := preDeny(t, Hook{Getenv: unleased, RuntimeDir: runtimeDir}, bashInput(t, dest("id="+studentUDID))); !strings.Contains(reason, "you hold no simulator") {
		t.Errorf("reason = %q, want it to say the caller holds none", reason)
	}
	if reason := preDeny(t, Hook{Getenv: student, RuntimeDir: runtimeDir}, bashInput(t, dest("id="+teacherUDID))); !strings.Contains(reason, "yours is "+studentUDID) {
		t.Errorf("reason = %q, want it to name the caller's own simulator", reason)
	}
	// Outside an order, or without canonical state, the hook cannot tell.
	if reason := preDeny(t, Hook{Getenv: noEnv, RuntimeDir: runtimeDir}, bashInput(t, dest("id="+teacherUDID))); reason != "" {
		t.Errorf("outside an order: refused with %q", reason)
	}
	if reason := preDeny(t, Hook{Getenv: student, RuntimeDir: t.TempDir()}, bashInput(t, dest("id="+teacherUDID))); reason != "" {
		t.Errorf("without state: refused with %q", reason)
	}
}

// TestDenialsAreRecorded keeps each refused call in the order's
// enforce.ndjson, for the order timeline and the chronicler.
func TestDenialsAreRecorded(t *testing.T) {
	runtimeDir := leasesRuntime(t)
	at := time.Date(2026, 12, 2, 13, 9, 0, 0, time.UTC)
	h := Hook{Getenv: agentEnv("teacher-2", "teacher"), RuntimeDir: runtimeDir, Now: func() time.Time { return at }}
	preDeny(t, h, toolInput(t, "Write", map[string]any{"file_path": "/order/drafts/Engine.swift"}))
	preDeny(t, h, bashInput(t, "git worktree add /tmp/ale1-t2-check HEAD"))
	preDeny(t, h, bashInput(t, "cat foo.swift"))

	got, err := ReadDenials(runtimeDir, "42")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("denials = %+v, want 2", got)
	}
	want := []Denial{
		{At: at, OrderID: "42", AgentID: "teacher-2", Role: "teacher", TaskKey: "learn", SessionID: "s-teacher-2", Tool: "Write", Rule: RuleSourceWrite, Target: "/order/drafts/Engine.swift"},
		{At: at, OrderID: "42", AgentID: "teacher-2", Role: "teacher", TaskKey: "learn", SessionID: "s-teacher-2", Tool: "Bash", Rule: RuleGitWorktree, Target: "git worktree add"},
	}
	for i := range want {
		got[i].Reason = ""
		if got[i] != want[i] {
			t.Errorf("denial %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if none, err := ReadDenials(runtimeDir, "41"); err != nil || none != nil {
		t.Errorf("order with no denials = %v, %v; want none", none, err)
	}
}
