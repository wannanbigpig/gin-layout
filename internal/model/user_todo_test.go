package model

import "testing"

func TestUserTodoModelContract(t *testing.T) {
	if got := NewUserTodo().TableName(); got != "user_todos" {
		t.Fatalf("unexpected table name: %s", got)
	}
	if got := [4]uint8{TodoStatusPending, TodoStatusProcessing, TodoStatusCompleted, TodoStatusCanceled}; got != [4]uint8{1, 2, 3, 5} {
		t.Fatalf("unexpected todo status codes: %v", got)
	}
	if TodoSourceManual != "manual" || TodoPriorityNormal != 2 {
		t.Fatalf("unexpected todo defaults: source=%s priority=%d", TodoSourceManual, TodoPriorityNormal)
	}
}
