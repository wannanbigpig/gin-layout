package resources

import (
	"slices"
	"testing"

	"github.com/wannanbigpig/gin-layout/internal/model"
)

func TestRequestLogTransformerCarriesRequestKind(t *testing.T) {
	result := NewRequestLogTransformer("zh-CN").ToStruct(&model.RequestLogs{
		RequestID:          "req-1",
		RequestKind:        model.RequestKindWebSocket,
		ExecutionTimeUs:    21110000,
		ExecutionTimeScope: model.ExecutionTimeScopeConnection,
		OperationStatus:    0,
	})
	if result.RequestKind != model.RequestKindWebSocket {
		t.Fatalf("expected request_kind %q, got %q", model.RequestKindWebSocket, result.RequestKind)
	}
	if result.ExecutionTimeUs != 21110000 {
		t.Fatalf("expected execution_time_us %d, got %d", 21110000, result.ExecutionTimeUs)
	}
	if result.ExecutionTimeScope != model.ExecutionTimeScopeConnection {
		t.Fatalf("expected execution_time_scope %q, got %q", model.ExecutionTimeScopeConnection, result.ExecutionTimeScope)
	}
}

func TestRequestLogSelfChangeSummaryMasksOnlySetContactValues(t *testing.T) {
	created := &model.RequestLogs{
		BaseURL: "/admin/v1/admin-user/create",
		ChangeDiff: `[
			{"field":"phone_number","after":""},
			{"field":"email","after":""}
		]`,
	}
	updated := &model.RequestLogs{
		BaseURL: "/admin/v1/admin-user/update",
		ChangeDiff: `[
			{"field":"phone_number","before":"","after":"13800138000"},
			{"field":"email","before":"old@example.com","after":" \t "}
		]`,
	}
	for _, tt := range []struct {
		locale string
		phone  string
		email  string
		unset  string
	}{
		{locale: "zh-CN", phone: "手机号", email: "邮箱", unset: "未设置"},
		{locale: "en-US", phone: "Phone number", email: "Email", unset: "Not set"},
	} {
		t.Run(tt.locale, func(t *testing.T) {
			transformer := NewRequestLogTransformer(tt.locale)
			logs := []*model.RequestLogs{created, updated}
			list := transformer.ToSelfCollection(1, 10, int64(len(logs)), logs)
			want := [][]RequestLogSelfChangeItemResources{
				{
					{Label: tt.phone, ChangeType: selfChangeTypeCreated, AfterText: tt.unset},
					{Label: tt.email, ChangeType: selfChangeTypeCreated, AfterText: tt.unset},
				},
				{
					{Label: tt.phone, ChangeType: selfChangeTypeUpdated, BeforeText: tt.unset, AfterText: "138****8000"},
					{Label: tt.email, ChangeType: selfChangeTypeUpdated, BeforeText: "ol***@example.com", AfterText: tt.unset},
				},
			}
			for i, log := range logs {
				detail := transformer.ToSelfDetail(log)
				if detail.ChangeSummary == nil || !slices.Equal(detail.ChangeSummary.Items, want[i]) {
					t.Errorf("unexpected detail summary for %s: %#v", log.BaseURL, detail.ChangeSummary)
				}
				listed := list.Data[i].(*RequestLogSelfListResources)
				if listed.ChangeSummary == nil || !slices.Equal(listed.ChangeSummary.Items, want[i]) {
					t.Errorf("unexpected list summary for %s: %#v", log.BaseURL, listed.ChangeSummary)
				}
			}
		})
	}
}
