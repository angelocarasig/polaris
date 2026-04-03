package migrate

import (
	"errors"
	"strings"
	"testing"
)

func str(s string) *string { return &s }

const legacyGitignore = `bin/
.worktrees/

# Polaris runtime state (not tracked)
.polaris/*

# Obsidian
brain/.obsidian/
brain/vision/slides/node_modules/
node_modules/
.worktrees/
`

// legacyScan is a project entirely on the old layout, shaped like this repo.
func legacyScan() Scan {
	return Scan{
		LegacyConfig:   str("[skills]\npaths = [\".agents/skills\"]\n"),
		PolarisDir:     true,
		PolarisEntries: []string{"mise.json", "orders.json", "polaris.lock", "sessions"},
		AgentsEntries:  []string{"hooks", "skills"},
		Exists:         map[string]bool{"brain": true, "brain/todos.md": true, ".worktrees": true},
		Worktrees: []WorktreeEntry{
			{Rel: "x", Registered: true},
			{Rel: ".merge-lock", MergeLock: true},
		},
		RootGitignore: str(legacyGitignore),
		ClaudeLinks: map[string]Link{
			"skills": {Target: "../.agents/skills"},
			"hooks":  {Target: "../.agents/hooks"},
			"agents": {Target: "../.agents/agents", Dangling: true},
		},
		References: map[string][]string{".agents/": {"CLAUDE.md"}},
	}
}

// migratedScan is a project fully on the new layout.
func migratedScan() Scan {
	return Scan{
		Config:           str("[skills]\npaths = [\".polaris/skills\"]\n"),
		PolarisDir:       true,
		PolarisEntries:   []string{".gitignore", "brain", "config.toml", "hooks", "skills", "state", "todos.md", "worktrees"},
		StateEntries:     []string{"mise.json"},
		Exists:           map[string]bool{".polaris/skills": true, ".polaris/hooks": true, ".polaris/todos.md": true, ".polaris/brain": true},
		RootGitignore:    str("bin/\nnode_modules/\n"),
		PolarisGitignore: str("state/\nworktrees/\nbrain/.obsidian/\n"),
		ClaudeLinks: map[string]Link{
			"skills": {Target: "../.polaris/skills"},
			"hooks":  {Target: "../.polaris/hooks"},
		},
		References: map[string][]string{".agents/": {"CLAUDE.md"}},
	}
}

func render(steps []MigrationStep) []string {
	out := make([]string, len(steps))
	for i, s := range steps {
		out[i] = string(s.Kind) + " " + s.From + " -> " + s.To
		if s.Kind == KindDeleteLine {
			out[i] = string(s.Kind) + " " + s.From + ": " + s.Content
		}
	}
	return out
}

func assertSteps(t *testing.T, got []MigrationStep, want []string) {
	t.Helper()
	g := render(got)
	if strings.Join(g, "\n") != strings.Join(want, "\n") {
		t.Fatalf("steps:\n  %s\nwant:\n  %s", strings.Join(g, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestPlanLegacyProject(t *testing.T) {
	res, err := Plan(legacyScan())
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	assertSteps(t, res.Steps, []string{
		"write .polaris.toml -> .polaris/config.toml",
		"delete .polaris.toml -> ",
		"move .polaris/mise.json -> .polaris/state/mise.json",
		"move .polaris/orders.json -> .polaris/state/orders.json",
		"move .polaris/polaris.lock -> .polaris/state/polaris.lock",
		"move .polaris/sessions -> .polaris/state/sessions",
		"write  -> .polaris/.gitignore",
		"delete_line .gitignore: # Polaris runtime state (not tracked)",
		"delete_line .gitignore: .worktrees/",
		"delete_line .gitignore: .polaris/*",
		"delete_line .gitignore: brain/.obsidian/",
		"delete_line .gitignore: brain/vision/slides/node_modules/",
		"move .agents/hooks -> .polaris/hooks",
		"move .agents/skills -> .polaris/skills",
		"delete .agents -> ",
		"relink .claude/skills -> ../.polaris/skills",
		"relink .claude/hooks -> ../.polaris/hooks",
		"delete .claude/agents -> ",
		"move brain/todos.md -> .polaris/todos.md",
		"move brain -> .polaris/brain",
		"move_worktree .worktrees/x -> .polaris/worktrees/x",
		"delete .worktrees/.merge-lock -> ",
		"delete .worktrees -> ",
	})

	config := res.Steps[0]
	if config.Content != "[skills]\npaths = [\".polaris/skills\"]\n" {
		t.Errorf("config content = %q, want .agents/skills rewritten", config.Content)
	}
	ignore := res.Steps[6]
	if want := "state/\nworktrees/\nbrain/.obsidian/\nbrain/vision/slides/node_modules/\n"; ignore.Content != want {
		t.Errorf(".polaris/.gitignore content = %q, want %q", ignore.Content, want)
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "CLAUDE.md") {
		t.Errorf("warnings = %q, want one mentioning CLAUDE.md", res.Warnings)
	}
}

func TestPlan(t *testing.T) {
	cases := []struct {
		name    string
		scan    func() Scan
		want    []string
		wantErr error
	}{
		{
			name: "already migrated",
			scan: migratedScan,
			want: nil,
		},
		{
			name: "no polaris files at all",
			scan: func() Scan { return Scan{RootGitignore: str("bin/\n")} },
			want: nil,
		},
		{
			name: "partly migrated: config, skills and runtime moved; brain and worktrees not",
			scan: func() Scan {
				s := migratedScan()
				s.PolarisGitignore = str("state/\nworktrees/\n")
				s.RootGitignore = str("bin/\n.worktrees\nbrain/.obsidian/\n")
				s.Exists = map[string]bool{
					".polaris/skills": true, ".polaris/hooks": true,
					"brain": true, ".worktrees": true,
				}
				s.Worktrees = []WorktreeEntry{{Rel: "feat/a", Registered: true}, {Rel: "notes", DestExists: false}}
				return s
			},
			want: []string{
				"write  -> .polaris/.gitignore",
				"delete_line .gitignore: .worktrees",
				"delete_line .gitignore: brain/.obsidian/",
				"move brain -> .polaris/brain",
				"move_worktree .worktrees/feat/a -> .polaris/worktrees/feat/a",
				"move .worktrees/notes -> .polaris/worktrees/notes",
				"delete .worktrees -> ",
			},
		},
		{
			name: "partly migrated: legacy runtime file duplicates state",
			scan: func() Scan {
				s := migratedScan()
				s.PolarisEntries = append(s.PolarisEntries, "mise.json", "status.json")
				s.RuntimeOverlaps = map[string]Overlap{"mise.json": {}}
				return s
			},
			want: []string{
				"delete .polaris/mise.json -> ",
				"move .polaris/status.json -> .polaris/state/status.json",
			},
		},
		{
			name: "partly migrated: legacy sessions dir merges into state/sessions",
			scan: func() Scan {
				s := migratedScan()
				s.PolarisEntries = append(s.PolarisEntries, "sessions")
				s.StateEntries = append(s.StateEntries, "sessions")
				s.RuntimeOverlaps = map[string]Overlap{"sessions": {
					LegacyDir: true, StateDir: true,
					Children: map[string]*Overlap{
						"old-a": nil,
						"old-b": nil,
						"both": {LegacyDir: true, StateDir: true, Children: map[string]*Overlap{
							"events.ndjson": {},
							"notes.md":      nil,
						}},
						"index.json": {},
					},
				}}
				return s
			},
			want: []string{
				"delete .polaris/sessions/both/events.ndjson -> ",
				"move .polaris/sessions/both/notes.md -> .polaris/state/sessions/both/notes.md",
				"delete .polaris/sessions/index.json -> ",
				"move .polaris/sessions/old-a -> .polaris/state/sessions/old-a",
				"move .polaris/sessions/old-b -> .polaris/state/sessions/old-b",
				"delete .polaris/sessions -> ",
			},
		},
		{
			name: "conflict: legacy runtime dir faces a state file",
			scan: func() Scan {
				s := migratedScan()
				s.PolarisEntries = append(s.PolarisEntries, "sessions")
				s.StateEntries = append(s.StateEntries, "sessions")
				s.RuntimeOverlaps = map[string]Overlap{"sessions": {LegacyDir: true}}
				return s
			},
			wantErr: ErrConflict,
		},
		{
			name: "conflict: nested dir faces a file inside merged sessions",
			scan: func() Scan {
				s := migratedScan()
				s.PolarisEntries = append(s.PolarisEntries, "sessions")
				s.StateEntries = append(s.StateEntries, "sessions")
				s.RuntimeOverlaps = map[string]Overlap{"sessions": {
					LegacyDir: true, StateDir: true,
					Children: map[string]*Overlap{"s1": {StateDir: true}},
				}}
				return s
			},
			wantErr: ErrConflict,
		},
		{
			name: "conflict: duplicate runtime entry was not compared",
			scan: func() Scan {
				s := migratedScan()
				s.PolarisEntries = append(s.PolarisEntries, "mise.json")
				return s
			},
			wantErr: ErrConflict,
		},
		{
			name: "brain/todos.md only",
			scan: func() Scan {
				s := migratedScan()
				s.Exists = map[string]bool{".polaris/skills": true, ".polaris/hooks": true, "brain": true, "brain/todos.md": true}
				return s
			},
			want: []string{
				"move brain/todos.md -> .polaris/todos.md",
				"move brain -> .polaris/brain",
			},
		},
		{
			name: "root todos.md wins over brain/todos.md",
			scan: func() Scan {
				s := migratedScan()
				s.Exists = map[string]bool{".polaris/skills": true, ".polaris/hooks": true, "todos.md": true, "brain": true, "brain/todos.md": true}
				return s
			},
			want: []string{
				"move todos.md -> .polaris/todos.md",
				"move brain -> .polaris/brain",
			},
		},
		{
			name: ".agents keeps unrelated entries",
			scan: func() Scan {
				s := migratedScan()
				s.Exists = map[string]bool{".polaris/todos.md": true, ".polaris/brain": true}
				s.AgentsEntries = []string{"other", "skills"}
				return s
			},
			want: []string{"move .agents/skills -> .polaris/skills"},
		},
		{
			name: "config already moved but still names .agents/skills",
			scan: func() Scan {
				s := migratedScan()
				s.Config = str("paths = [\".agents/skills\"]\n")
				return s
			},
			want: []string{"write .polaris/config.toml -> .polaris/config.toml"},
		},
		{
			name: "claude link outside .agents is left alone",
			scan: func() Scan {
				s := migratedScan()
				s.ClaudeLinks = map[string]Link{"skills": {Target: "../skills"}, "agents": {Target: "../agents"}}
				return s
			},
			want: nil,
		},
		{
			name:    "lock held",
			scan:    func() Scan { s := legacyScan(); s.HeldLocks = []string{".polaris/polaris.lock"}; return s },
			wantErr: ErrLockHeld,
		},
		{
			name:    "linked worktree",
			scan:    func() Scan { s := legacyScan(); s.LinkedWorktree = true; return s },
			wantErr: ErrLinkedWorktree,
		},
		{
			name: "conflict: both configs",
			scan: func() Scan {
				s := legacyScan()
				s.Config = str("")
				return s
			},
			wantErr: ErrConflict,
		},
		{
			name: "stopped after the config write: only the legacy delete is left",
			scan: func() Scan {
				s := migratedScan()
				s.LegacyConfig = str("[skills]\npaths = [\".agents/skills\"]\n")
				return s
			},
			want: []string{"delete .polaris.toml -> "},
		},
		{
			name: "stopped after the config move without a rewrite: only the legacy delete is left",
			scan: func() Scan {
				s := migratedScan()
				s.LegacyConfig = s.Config
				return s
			},
			want: []string{"delete .polaris.toml -> "},
		},
		{
			name: "conflict: both configs with different content",
			scan: func() Scan {
				s := migratedScan()
				s.LegacyConfig = str("[skills]\npaths = [\".agents/skills\"]\nmode = \"auto\"\n")
				return s
			},
			wantErr: ErrConflict,
		},
		{
			name: "conflict: worktree destination taken",
			scan: func() Scan {
				s := legacyScan()
				s.Worktrees[0].DestExists = true
				return s
			},
			wantErr: ErrConflict,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Plan(tc.scan())
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("Plan err = %v, want %v", err, tc.wantErr)
				}
				if len(res.Steps) != 0 {
					t.Fatalf("Plan returned steps with an error: %v", render(res.Steps))
				}
				return
			}
			if err != nil {
				t.Fatalf("Plan: %v", err)
			}
			assertSteps(t, res.Steps, tc.want)
			if len(res.Steps) == 0 && len(res.Warnings) != 0 {
				t.Fatalf("empty plan has warnings: %q", res.Warnings)
			}
		})
	}
}

func TestPlanRemovesOrphanedGitignoreComments(t *testing.T) {
	cases := []struct {
		name   string
		ignore string
		want   []string
	}{
		{
			name: "this repo's headers",
			ignore: "# Build\nbin/\n\n# Git worktrees\n.worktrees/\n\n# Polaris runtime state (not tracked)\n.polaris/*\n\n" +
				"# Obsidian\nbrain/.obsidian/\n\n# Slidev\nbrain/vision/slides/node_modules/\nbrain/vision/slides/dist/\n\n" +
				"# Test artifacts\ne2e/ui/test-results/\n.worktrees/\n",
			want: []string{
				"delete_line .gitignore: # Git worktrees",
				"delete_line .gitignore: # Polaris runtime state (not tracked)",
				"delete_line .gitignore: # Obsidian",
				"delete_line .gitignore: # Slidev",
				"delete_line .gitignore: .worktrees/",
				"delete_line .gitignore: .polaris/*",
				"delete_line .gitignore: brain/.obsidian/",
				"delete_line .gitignore: brain/vision/slides/node_modules/",
				"delete_line .gitignore: brain/vision/slides/dist/",
			},
		},
		{
			name:   "comment over a kept entry stays",
			ignore: "# Obsidian\nbrain/.obsidian/\n.obsidian-cache/\n",
			want:   []string{"delete_line .gitignore: brain/.obsidian/"},
		},
		{
			name:   "comment heading nothing already stays",
			ignore: "# Notes\n\n# Git worktrees\n# more words\n.worktrees\n",
			want: []string{
				"delete_line .gitignore: # more words",
				"delete_line .gitignore: .worktrees",
			},
		},
		{
			name:   "repeated comment text stays unless every copy is orphaned",
			ignore: "# Misc\n.worktrees/\n\n# Misc\nbin/\n",
			want:   []string{"delete_line .gitignore: .worktrees/"},
		},
		{
			name:   "comment at end of file over removed entries goes",
			ignore: "bin/\n# Polaris\n.polaris/",
			want: []string{
				"delete_line .gitignore: # Polaris",
				"delete_line .gitignore: .polaris/",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := migratedScan()
			s.RootGitignore = str(tc.ignore)
			s.PolarisGitignore = str("state/\nworktrees/\nbrain/.obsidian/\nbrain/vision/slides/node_modules/\nbrain/vision/slides/dist/\n")
			res, err := Plan(s)
			if err != nil {
				t.Fatalf("Plan: %v", err)
			}
			assertSteps(t, res.Steps, tc.want)
		})
	}
}

func TestPlanIsPure(t *testing.T) {
	s := legacyScan()
	first, err := Plan(s)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Plan(s)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(render(first.Steps), "\n") != strings.Join(render(second.Steps), "\n") {
		t.Fatal("Plan gave different results for the same scan")
	}
}
