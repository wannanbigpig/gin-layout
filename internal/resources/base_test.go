package resources

import (
	"encoding/json"
	"testing"
)

type baseTestModel struct {
	ID uint
}

type baseTestResource struct {
	ID       uint
	Computed string
}

func (r *baseTestResource) SetCustomFields(data baseTestModel) {
	r.Computed = "ok"
}

func TestBaseResourcesToCollectionTransformsItems(t *testing.T) {
	transformer := BaseResources[baseTestModel, *baseTestResource]{
		NewResource: func() *baseTestResource {
			return &baseTestResource{}
		},
	}

	collection := transformer.ToCollection(1, 10, 2, []baseTestModel{{ID: 1}, {ID: 2}})
	if len(collection.Data) != 2 {
		t.Fatalf("unexpected data len: %d", len(collection.Data))
	}

	item, ok := collection.Data[0].(*baseTestResource)
	if !ok {
		t.Fatalf("expected transformed resource, got %#v", collection.Data[0])
	}
	if item.Computed != "ok" {
		t.Fatalf("expected custom field to be applied, got %#v", item)
	}
}

func TestPaginateCalculateLastPageUsesIntegerCeil(t *testing.T) {
	collection := NewCollection().SetPaginate(1, 10, 21)
	if collection.LastPage != 3 {
		t.Fatalf("expected last page 3, got %d", collection.LastPage)
	}
}

// TestListSummaryResourcesKeepPaginationFields 验证待办和个人导出列表的 JSON 同时保留分页记录与汇总数据。
func TestListSummaryResourcesKeepPaginationFields(t *testing.T) {
	collection := NewCollection().SetPaginate(1, 10, 1).ToCollection([]any{map[string]string{"name": "item"}})
	for name, value := range map[string]any{
		"todo":   &UserTodoListResources{Collection: collection, Summary: &UserTodoSummaryResources{Total: 3}},
		"export": &MyExportRecordListResources{Collection: collection, Summary: &MyExportSummaryResources{Total: 5}},
	} {
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var result struct {
			Total       int64 `json:"total"`
			CurrentPage int   `json:"current_page"`
			Data        []any `json:"data"`
			Summary     struct {
				Total int64 `json:"total"`
			} `json:"summary"`
		}
		if err := json.Unmarshal(encoded, &result); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if result.Total != 1 || result.CurrentPage != 1 || len(result.Data) != 1 || result.Summary.Total < 3 {
			t.Fatalf("%s: unexpected response %s", name, encoded)
		}
	}
}
