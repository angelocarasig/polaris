package skill

import (
	"strings"
	"testing"
)

func TestParseFrontmatterComplete(t *testing.T) {
	content := []byte(`---
name: deploy
description: Deploy to production
schedule: "After successful execute on main branch"
---
# Deploy Skill

Instructions here.
`)
	fm, body, err := ParseFrontmatter(content)
	if err != nil {
		t.Fatal(err)
	}
	if fm.Name != "deploy" {
		t.Fatalf("name = %q", fm.Name)
	}
	if fm.Description != "Deploy to production" {
		t.Fatalf("description = %q", fm.Description)
	}
	if !fm.IsTaskType() {
		t.Fatal("expected IsTaskType() == true")
	}
	if fm.Schedule != "After successful execute on main branch" {
		t.Fatalf("schedule = %q", fm.Schedule)
	}
	if !strings.Contains(string(body), "# Deploy Skill") {
		t.Fatalf("body = %q", string(body))
	}
}

func TestParseFrontmatterStageKind(t *testing.T) {
	tests := []struct {
		name           string
		yaml           string
		wantKind       string
		wantTaskType   bool
		wantRegistered bool
	}{
		{name: "stage kind only", yaml: "stage_kind: land", wantKind: "land", wantRegistered: true},
		{name: "schedule and stage kind", yaml: "schedule: \"After execute\"\nstage_kind: proof", wantKind: "proof", wantTaskType: true, wantRegistered: true},
		{name: "schedule only", yaml: "schedule: \"After execute\"", wantTaskType: true, wantRegistered: true},
		{name: "neither", yaml: "description: utility"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			content := []byte("---\nname: x\n" + tc.yaml + "\n---\n# Body\n")
			fm, _, err := ParseFrontmatter(content)
			if err != nil {
				t.Fatal(err)
			}
			if fm.StageKind != tc.wantKind {
				t.Errorf("stage kind = %q, want %q", fm.StageKind, tc.wantKind)
			}
			if fm.IsTaskType() != tc.wantTaskType {
				t.Errorf("IsTaskType() = %v, want %v", fm.IsTaskType(), tc.wantTaskType)
			}
			if fm.IsRegistered() != tc.wantRegistered {
				t.Errorf("IsRegistered() = %v, want %v", fm.IsRegistered(), tc.wantRegistered)
			}
		})
	}
}

func TestParseFrontmatterAcceptsEveryStageKind(t *testing.T) {
	for _, kind := range []string{"work", "proof", "revise", "land", "resolve"} {
		content := []byte("---\nname: x\nstage_kind: " + kind + "\n---\n")
		if _, _, err := ParseFrontmatter(content); err != nil {
			t.Errorf("stage_kind %q: %v", kind, err)
		}
	}
}

func TestParseFrontmatterRejectsUnknownStageKind(t *testing.T) {
	content := []byte("---\nname: x\nstage_kind: deploy\n---\n")
	_, _, err := ParseFrontmatter(content)
	if err == nil || !strings.Contains(err.Error(), "stage_kind") {
		t.Fatalf("err = %v, want invalid stage_kind error", err)
	}
}

func TestParseFrontmatterWithoutSchedule(t *testing.T) {
	content := []byte(`---
name: debugging
description: Systematic debugging methodology
---
# Debugging

Body text.
`)
	fm, body, err := ParseFrontmatter(content)
	if err != nil {
		t.Fatal(err)
	}
	if fm.Name != "debugging" {
		t.Fatalf("name = %q", fm.Name)
	}
	if fm.IsTaskType() {
		t.Fatal("expected IsTaskType() == false")
	}
	if fm.Schedule != "" {
		t.Fatalf("expected empty schedule, got %q", fm.Schedule)
	}
	if !strings.Contains(string(body), "# Debugging") {
		t.Fatalf("body = %q", string(body))
	}
}

func TestParseFrontmatterScheduleOnly(t *testing.T) {
	content := []byte(`---
name: reflect
schedule: "After a cook session completes"
---
Body.
`)
	fm, _, err := ParseFrontmatter(content)
	if err != nil {
		t.Fatal(err)
	}
	if !fm.IsTaskType() {
		t.Fatal("expected IsTaskType() == true")
	}
	if fm.Schedule != "After a cook session completes" {
		t.Fatalf("schedule = %q", fm.Schedule)
	}
}

func TestParseFrontmatterNoScheduleDoesNotError(t *testing.T) {
	content := []byte(`---
name: bad
---
Body.
`)
	fm, _, err := ParseFrontmatter(content)
	if err != nil {
		t.Fatalf("expected no error when schedule is absent, got: %v", err)
	}
	if fm.IsTaskType() {
		t.Fatal("expected IsTaskType() == false when schedule is absent")
	}
}

func TestParseFrontmatterNoFrontmatter(t *testing.T) {
	content := []byte("# Just Markdown\n\nNo frontmatter here.\n")
	fm, body, err := ParseFrontmatter(content)
	if err != nil {
		t.Fatal(err)
	}
	if fm.Name != "" {
		t.Fatalf("expected zero frontmatter, got name = %q", fm.Name)
	}
	if fm.IsTaskType() {
		t.Fatal("expected IsTaskType() == false")
	}
	if string(body) != string(content) {
		t.Fatalf("body should equal original content")
	}
}

func TestParseFrontmatterInvalidYAML(t *testing.T) {
	content := []byte(`---
name: [invalid yaml
  : broken
---
Body.
`)
	_, _, err := ParseFrontmatter(content)
	if err == nil {
		t.Fatal("expected error for invalid YAML")
	}
}

func TestStripFrontmatter(t *testing.T) {
	content := []byte(`---
name: test
description: Test skill
schedule: "Always"
---
# Skill Body

Instructions.
`)
	body := StripFrontmatter(content)
	if strings.Contains(string(body), "name: test") {
		t.Fatal("frontmatter not stripped")
	}
	if !strings.Contains(string(body), "# Skill Body") {
		t.Fatalf("body = %q", string(body))
	}
}

func TestStripFrontmatterNoFrontmatter(t *testing.T) {
	content := []byte("# No Frontmatter\n\nJust text.\n")
	body := StripFrontmatter(content)
	if string(body) != string(content) {
		t.Fatal("content should be unchanged")
	}
}

func TestStripFrontmatterInvalidYAML(t *testing.T) {
	content := []byte(`---
: [broken
---
Body.
`)
	body := StripFrontmatter(content)
	if string(body) != string(content) {
		t.Fatal("invalid YAML should return original content")
	}
}
