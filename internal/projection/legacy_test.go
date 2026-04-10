package projection

import (
	"reflect"
	"testing"

	"github.com/angelocarasig/polaris/internal/orderx"
	"github.com/angelocarasig/polaris/internal/state"
)

func TestLegacyOrdersFileProjectsCanonicalOrders(t *testing.T) {
	s := state.State{
		Orders: map[string]state.OrderNode{
			"second": {OrderID: "second", Sequence: 2, Status: state.OrderPending, Stages: []state.StageNode{
				{TaskKey: "execute", Status: state.StagePending},
			}},
			"first": {OrderID: "first", Sequence: 1, Status: state.OrderActive, Stages: []state.StageNode{
				{TaskKey: "execute", Status: state.StageCompleted},
				{TaskKey: "quality", Status: state.StageReview},
			}},
			"failed": {OrderID: "failed", Sequence: 3, Status: state.OrderFailed, Stages: []state.StageNode{
				{TaskKey: "execute", Status: state.StageFailed},
			}},
			"done": {OrderID: "done", Sequence: 0, Status: state.OrderCompleted},
		},
		ActionNeeded: []string{"look at this"},
	}

	got := LegacyOrdersFile(s)

	ids := make([]string, 0, len(got.Orders))
	for _, order := range got.Orders {
		ids = append(ids, order.ID)
	}
	if want := []string{"first", "second", "failed"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("order ids = %v, want %v (sequence order, completed removed)", ids, want)
	}
	if got.Orders[1].Status != orderx.OrderStatusActive {
		t.Fatalf("pending order legacy status = %q, want active", got.Orders[1].Status)
	}
	if got.Orders[2].Status != orderx.OrderStatusFailed {
		t.Fatalf("failed order legacy status = %q, want failed", got.Orders[2].Status)
	}
	if got.Orders[0].Stages[1].Status != orderx.StageStatusActive {
		t.Fatalf("review stage legacy status = %q, want active", got.Orders[0].Stages[1].Status)
	}
	if !reflect.DeepEqual(got.ActionNeeded, []string{"look at this"}) {
		t.Fatalf("action needed = %v", got.ActionNeeded)
	}
}
