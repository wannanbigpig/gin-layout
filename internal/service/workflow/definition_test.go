package workflow

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

func TestWorkflowValidatesTypedApplicationAgainstSnapshot(t *testing.T) {
	d := model.WorkflowDefinition{Fields: []model.WorkflowField{
		{Key: "reason", Label: "说明", Type: "textarea", Required: true}, {Key: "start", Label: "开始", Type: "date"},
		{Key: "amount", Label: "报销金额", Type: "money"}, {Key: "kind", Label: "种类", Type: "select", Options: []string{"发票", "收据"}},
	}}
	require.NoError(t, ValidateForm(d, map[string]any{"reason": "报销车费", "start": "2028-02-29", "amount": 20.35, "kind": "发票"}))
	for _, data := range []map[string]any{{}, {"reason": "  "}, {"reason": "申请", "amount": 1.001}, {"reason": "申请", "amount": "-8"}, {"reason": "申请", "kind": "自定义"}, {"reason": "申请", "extra": "未定义"}, {"reason": "申请", "start": "2027-02-29"}} {
		require.Error(t, ValidateForm(d, data))
	}
}
