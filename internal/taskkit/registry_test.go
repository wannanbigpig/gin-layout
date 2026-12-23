package taskkit

import (
	"context"
	"testing"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

func TestRegistration(t *testing.T) {
	spec := AsyncSpec{Definition: model.TaskDefinition{Code: "report:registration", Queue: "default"}, Handle: func(context.Context, []byte) error { return nil }}
	spec.Cancel.Mode = RevokeOnAccept
	if RegisterAsync(spec) == nil {
		t.Fatal("accepted revocation without hook")
	}
	spec.Cancel.Mode = ""
	spec.Cancel.Subscribers = map[string]ResultHandler{"report": func(context.Context, CancelResult) error { return nil }}
	if err := RegisterAsync(spec); err != nil {
		t.Fatal(err)
	}
	defer delete(asyncTasks, spec.Definition.Code)
	delete(spec.Cancel.Subscribers, "report")
	got, ok := Async(spec.Definition.Code)
	if !ok || got.Definition.Kind != model.TaskKindAsync || len(got.Cancel.SubscriberNames()) != 1 || RegisterAsync(spec) == nil {
		t.Fatal("registration is missing, mutable or duplicated")
	}
	n := 0
	fn := OnCanceled(func(context.Context, CancelResult) error { n++; return nil })
	for _, s := range []uint8{model.TaskRunStatusSuccess, model.TaskRunStatusFailed, model.TaskRunStatusCanceled} {
		if err := fn(context.Background(), CancelResult{FinalStatus: s}); err != nil {
			t.Fatal(err)
		}
	}
	if n != 1 {
		t.Fatal(n)
	}
}

func TestManagedIDPreservesCustomTaskNames(t *testing.T) {
	if !Managed(NewTaskID()) || Managed("managed:manual-import") || Managed("managed:") || Managed("cron:task") {
		t.Fatal("failed to distinguish managed deliveries")
	}
}
