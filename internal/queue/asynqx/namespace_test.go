package asynqx

import (
	"context"
	"testing"

	"github.com/hibiken/asynq"
)

type namespaceInspector struct{ inspectorBackend }

func (namespaceInspector) Queues() ([]string, error) {
	return []string{"app:default", "application:foreign", "other:default", "default"}, nil
}
func (namespaceInspector) GetQueueInfo(name string) (*asynq.QueueInfo, error) {
	return &asynq.QueueInfo{Queue: name, Pending: 1}, nil
}

func TestQueueStatsRespectNamespace(t *testing.T) {
	for _, tc := range []struct {
		namespace string
		want      int
	}{{"app", 1}, {" app ", 1}, {"", 4}} {
		stats, err := (&inspector{raw: namespaceInspector{}, namespace: tc.namespace}).GetAllQueueStats(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(stats) != tc.want {
			t.Fatalf("namespace=%q: got %d queues want %d: %+v", tc.namespace, len(stats), tc.want, stats)
		}
		if tc.want == 1 && (stats[0].Queue != "default" || stats[0].Pending != 1) {
			t.Fatalf("own queue stats: %+v", stats)
		}
	}
}
