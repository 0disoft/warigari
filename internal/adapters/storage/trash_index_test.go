package storage

import (
	"fmt"
	"reflect"
	"testing"
)

func nestedReceipts(op FileOperation, ops []FileOperation) []map[string]any {
	rows := []map[string]any{}
	for _, step := range op.Steps {
		if step.Kind != "quarantine" || !step.Done {
			continue
		}
		state := "quarantined"
		var restored *string
		for _, later := range ops {
			if later.Plan.File.RestoreOperation == op.Operation.ID && later.Plan.File.RestoreEntity == step.EntityID {
				for _, item := range later.Steps {
					if item.Kind == "restore" && item.Done {
						state = "restored"
						value := item.To
						restored = &value
					}
				}
			}
		}
		ack := false
		if removal, ok := op.Plan.Plan.Removal.(map[string]any); ok {
			value, _ := removal["acknowledgeRisk"].(bool)
			ack = value
		}
		receipt := map[string]any{"format": "warigari.quarantine-receipt", "schemaVersion": 1, "operationId": op.Operation.ID, "deviceId": op.Operation.DeviceID, "workspaceId": op.Operation.WorkspaceID, "entityId": step.EntityID, "originalRelativePath": step.From, "quarantinedAt": op.Operation.Started, "state": state, "restoredRelativePath": restored, "riskAcknowledged": ack, "riskReasons": op.Plan.File.Risk}
		rows = append(rows, receipt)
	}
	return rows
}
func historyFixture(n int) []FileOperation {
	ops := make([]FileOperation, n)
	for i := range ops {
		op := &ops[i]
		op.Operation.ID = fmt.Sprint(i)
		op.Plan.File = &FileDraft{}
		if i%2 == 0 {
			op.Steps = []FileStep{{Kind: "quarantine", EntityID: "same", From: "same", Done: true}}
		} else {
			op.Plan.File.RestoreOperation = ops[i-1].Operation.ID
			op.Plan.File.RestoreEntity = "same"
			op.Steps = []FileStep{{Kind: "restore", EntityID: "same", To: "new", Done: i%3 != 0}}
		}
	}
	return ops
}
func TestReceiptIndexMatchesNested(t *testing.T) {
	for _, n := range []int{1000, 10000} {
		ops := historyFixture(n)
		index := indexReceipts(ops)
		for i, op := range ops {
			if !reflect.DeepEqual(nestedReceipts(op, ops), quarantineReceipts(op, index)) {
				t.Fatal(i)
			}
		}
	}
}
func BenchmarkReceiptHistory(b *testing.B) {
	for _, n := range []int{1000, 10000} {
		ops := historyFixture(n)
		for _, mode := range []string{"nested", "indexed"} {
			b.Run(fmt.Sprintf("%d/%s", n, mode), func(b *testing.B) {
				for b.Loop() {
					var index receiptIndex
					if mode == "indexed" {
						index = indexReceipts(ops)
					}
					for _, op := range ops {
						if mode == "nested" {
							nestedReceipts(op, ops)
						} else {
							quarantineReceipts(op, index)
						}
					}
				}
			})
		}
	}
}
