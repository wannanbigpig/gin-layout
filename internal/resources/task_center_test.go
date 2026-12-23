package resources

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/taskkit"
)

func TestTaskDefinitionBusinessSubmitOnly(t *testing.T) {
	const code = "report:generate"
	restore, err := taskkit.RegisterAsyncForTesting(taskkit.AsyncSpec{
		Definition: model.TaskDefinition{Code: code, Queue: "default"},
		Handle:     func(context.Context, []byte) error { return nil },
	})
	require.NoError(t, err)
	t.Cleanup(restore)

	definitions := []*model.TaskDefinition{
		{Code: code, Kind: model.TaskKindAsync, AllowManual: model.TaskManualAllowed},
		{Code: "legacy:async", Kind: model.TaskKindAsync},
		{Code: "cron:report-scan", Kind: model.TaskKindCron, CronSpec: "0 * * * * *"},
	}
	page := NewTaskDefinitionTransformer().ToCollection(1, 10, 3, definitions)
	raw, err := json.Marshal(page.Data)
	require.NoError(t, err)
	var rows []map[string]any
	require.NoError(t, json.Unmarshal(raw, &rows))
	require.Len(t, rows, len(definitions))
	require.Equal(t, true, rows[0]["business_submit_only"])
	require.NotContains(t, rows[1], "business_submit_only")
	require.NotContains(t, rows[2], "business_submit_only")
	require.NotEmpty(t, rows[2]["cron_spec_description"])
}
