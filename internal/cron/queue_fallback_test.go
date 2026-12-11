package taskcron

import (
	"context"
	"testing"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/queue"
)

func TestRegisterQueueFallbackHandlersRegistersDisabledNonHighRiskCron(t *testing.T) {
	registry := queue.NewRegistry()

	count := RegisterQueueFallbackHandlers(registry, &config.Conf{})
	if count != 5 {
		t.Fatalf("unexpected fallback handler count: got=%d want=5", count)
	}

	entry, ok := findRegistration(registry, TaskCodeCronDemo)
	if !ok {
		t.Fatalf("expected %s fallback handler to be registered", TaskCodeCronDemo)
	}
	if err := entry.Handler(context.Background(), []byte(`{}`)); err != nil {
		t.Fatalf("fallback handler returned error: %v", err)
	}
	if _, ok := findRegistration(registry, TaskCodeCronFileAccessFlush); !ok {
		t.Fatalf("expected %s fallback handler to be registered", TaskCodeCronFileAccessFlush)
	}
	if _, ok := findRegistration(registry, TaskCodeCronCleanExpiredFiles); !ok {
		t.Fatalf("expected %s fallback handler to be registered", TaskCodeCronCleanExpiredFiles)
	}
	if _, ok := findRegistration(registry, TaskCodeCronTodoReminder); !ok {
		t.Fatalf("expected %s fallback handler to be registered", TaskCodeCronTodoReminder)
	}
}

func TestRegisterQueueFallbackHandlersExcludesRetiredReset(t *testing.T) {
	registry := queue.NewRegistry()

	RegisterQueueFallbackHandlers(registry, &config.Conf{})
	if _, ok := findRegistration(registry, retiredResetTaskCode); ok {
		t.Fatalf("did not expect %s fallback handler to be registered", retiredResetTaskCode)
	}
}

func findRegistration(registry queue.Registry, taskType string) (queue.Registration, bool) {
	for _, entry := range registry.Entries() {
		if entry.TaskType == taskType {
			return entry, true
		}
	}
	return queue.Registration{}, false
}
