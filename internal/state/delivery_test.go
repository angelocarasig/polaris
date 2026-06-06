package state

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// deliveryState returns a State with one in_review order carrying a fully
// populated Delivery and stages of several kinds and review rounds.
func deliveryState() State {
	now := time.Date(2026, 11, 28, 9, 30, 0, 0, time.UTC)
	return State{
		Orders: map[string]OrderNode{
			"order-d": {
				OrderID:   "order-d",
				Status:    OrderInReview,
				CreatedAt: now,
				UpdatedAt: now,
				Stages: []StageNode{
					{StageIndex: 0, TaskKey: "execute", Status: StageCompleted},
					{StageIndex: 1, TaskKey: "verify-ios", Status: StageCompleted, Kind: StageKindProof},
					{StageIndex: 2, TaskKey: "revise", Status: StageCompleted, Kind: StageKindRevise, ReviewRound: 1},
				},
				Delivery: &OrderDeliveryNode{
					Branch:            "polaris/order-d",
					BaseSHA:           "base111",
					HeadSHA:           "head222",
					PRNumber:          42,
					PRURL:             "https://github.com/example/repo/pull/42",
					PRDraft:           true,
					ReviewRound:       1,
					ReviewRequestedAt: now,
					Tracker: TrackerRef{
						Provider: "linear",
						ID:       "uuid-1",
						Key:      "POL-7",
						URL:      "https://linear.app/example/issue/POL-7",
					},
					LastExternalState: "Rework",
					LastExternalRound: 0,
					LastLandError:     "rebase conflict",
					SyncPending:       true,
				},
			},
		},
	}
}

func TestDeliveryJSONRoundTrip(t *testing.T) {
	s := deliveryState()
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got State
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !reflect.DeepEqual(s, got) {
		t.Fatalf("round-trip mismatch:\n  original: %+v\n  decoded:  %+v", s.Orders["order-d"], got.Orders["order-d"])
	}

	raw := string(data)
	for _, field := range []string{
		`"status":"in_review"`,
		`"kind":"proof"`,
		`"review_round":1`,
		`"delivery":{`,
		`"branch":"polaris/order-d"`,
		`"base_sha":"base111"`,
		`"head_sha":"head222"`,
		`"pr_number":42`,
		`"pr_url":`,
		`"pr_draft":true`,
		`"review_requested_at":"2026-11-28T09:30:00Z"`,
		`"tracker":{"provider":"linear","id":"uuid-1","key":"POL-7","url":`,
		`"last_external_state":"Rework"`,
		`"last_land_error":"rebase conflict"`,
		`"sync_pending":true`,
	} {
		if !strings.Contains(raw, field) {
			t.Errorf("expected %s in JSON: %s", field, raw)
		}
	}
}

func TestDeliveryFieldsOmittedWhenUnset(t *testing.T) {
	data, err := json.Marshal(OrderNode{
		OrderID: "plain",
		Status:  OrderActive,
		Stages:  []StageNode{{StageIndex: 0, Status: StagePending}},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	raw := string(data)
	for _, field := range []string{`"delivery"`, `"kind"`, `"review_round"`} {
		if strings.Contains(raw, field) {
			t.Errorf("expected %s to be omitted for a non-delivery order: %s", field, raw)
		}
	}
}

func TestCloneDeepCopiesDelivery(t *testing.T) {
	original := deliveryState()
	clone := original.Clone()

	cloned := clone.Orders["order-d"]
	if cloned.Delivery == original.Orders["order-d"].Delivery {
		t.Fatal("clone shares the Delivery pointer with the original")
	}
	if !reflect.DeepEqual(cloned.Delivery, original.Orders["order-d"].Delivery) {
		t.Fatalf("clone delivery differs: got %+v", cloned.Delivery)
	}

	cloned.Delivery.HeadSHA = "mutated"
	cloned.Delivery.Tracker.Key = "MUT-1"
	cloned.Stages[1].Kind = StageKindLand

	orig := original.Orders["order-d"]
	if orig.Delivery.HeadSHA != "head222" || orig.Delivery.Tracker.Key != "POL-7" {
		t.Fatalf("mutating clone delivery affected the original: %+v", orig.Delivery)
	}
	if orig.Stages[1].Kind != StageKindProof {
		t.Fatalf("mutating clone stage kind affected the original: %q", orig.Stages[1].Kind)
	}
}

func TestCloneNilDelivery(t *testing.T) {
	clone := fullState().Clone()
	if clone.Orders["order-1"].Delivery != nil {
		t.Fatal("clone of an order without delivery must keep Delivery nil")
	}
}

func TestValidateDeliveryStatusesAllowAllTerminalStages(t *testing.T) {
	for _, status := range []OrderLifecycleStatus{OrderInReview, OrderLanding} {
		s := deliveryState()
		order := s.Orders["order-d"]
		order.Status = status
		s.Orders["order-d"] = order
		if err := s.Validate(); err != nil {
			t.Fatalf("%s order with all stages terminal should validate, got: %v", status, err)
		}
	}
}

func TestValidateActiveDeliveryOrderAllTerminalStagesFails(t *testing.T) {
	s := deliveryState()
	order := s.Orders["order-d"]
	order.Status = OrderActive
	order.Delivery.SyncPending = false
	s.Orders["order-d"] = order
	if err := s.Validate(); err == nil {
		t.Fatal("active order with all stages terminal must fail validation")
	}
}

func TestValidateActiveOrderOwingRebaseAllowsAllTerminalStages(t *testing.T) {
	s := deliveryState()
	order := s.Orders["order-d"]
	order.Status = OrderActive
	order.Delivery.SyncPending = true
	s.Orders["order-d"] = order
	if err := s.Validate(); err != nil {
		t.Fatalf("active order waiting on a rebase should validate, got: %v", err)
	}

	// Without a branch there is nothing to rebase, so the flag excuses
	// nothing.
	order.Delivery.Branch = ""
	s.Orders["order-d"] = order
	if err := s.Validate(); err == nil {
		t.Fatal("active order with no branch and all stages terminal must fail validation")
	}
}

func TestInReviewOrderIsNotBusy(t *testing.T) {
	s := deliveryState()
	s.Orders["order-b"] = OrderNode{
		OrderID: "order-b",
		Status:  OrderActive,
		Stages: []StageNode{
			{StageIndex: 0, Status: StageRunning, Attempts: []AttemptNode{{AttemptID: "a1", Status: AttemptRunning}}},
		},
	}

	idx := s.OrderBusyIndex()
	if _, busy := idx["order-d"]; busy {
		t.Fatal("in_review order must not count toward concurrency")
	}
	if len(idx) != 1 {
		t.Fatalf("busy index = %v, want only order-b", idx)
	}
}
