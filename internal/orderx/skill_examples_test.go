package orderx

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// scheduleExamplesPath is the schedule skill's examples file. It lives in
// library/ rather than .polaris/ because go test ./... skips dot-folders.
var scheduleExamplesPath = filepath.Join("..", "..", "library", "skills", "schedule", "references", "examples.md")

var jsonFence = regexp.MustCompile("(?s)```json\\r?\\n(.*?)```")

// TestScheduleSkillExamplesParse parses every json block in the schedule
// skill's examples exactly as the loop parses orders-next.json, so the
// scheduler is never taught an order shape the loop rejects.
func TestScheduleSkillExamplesParse(t *testing.T) {
	data, err := os.ReadFile(scheduleExamplesPath)
	if err != nil {
		t.Fatalf("read examples: %v", err)
	}
	blocks := jsonFence.FindAllSubmatch(data, -1)
	if len(blocks) == 0 {
		t.Fatal("examples.md has no json blocks")
	}
	for i, block := range blocks {
		compact, err := ParseCompactOrders(block[1])
		if err != nil {
			t.Errorf("block %d: %v\n%s", i+1, err, block[1])
			continue
		}
		of, err := ExpandCompactOrders(compact)
		if err != nil {
			t.Errorf("block %d: %v", i+1, err)
			continue
		}
		for _, order := range of.Orders {
			if order.ID == "" {
				t.Errorf("block %d: order with an empty id", i+1)
			}
			if len(order.Stages) == 0 {
				t.Errorf("block %d: order %q has no stages", i+1, order.ID)
			}
			for j, stage := range order.Stages {
				if stage.Runtime != "process" {
					t.Errorf("block %d: order %q stage %d runtime = %q, want process", i+1, order.ID, j, stage.Runtime)
				}
			}
		}
	}
}
