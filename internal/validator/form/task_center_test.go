package form

import "testing"

func TestTaskRunListRejectsInvalidStatus(t *testing.T) {
	for _, body := range []string{`{"status":99}`, `{"status":"success"}`} {
		if err := bindJSONBody(t, body, NewTaskRunListQuery()); err == nil {
			t.Errorf("expected invalid task run status in %s to fail validation", body)
		}
	}
}

func TestTaskRunListAllowsKnownStatus(t *testing.T) {
	err := bindJSONBody(t, `{"status":3}`, NewTaskRunListQuery())
	if err != nil {
		t.Fatalf("expected known task run status to pass validation, got %v", err)
	}
}

func TestTaskRunListValidatesTimeBasis(t *testing.T) {
	if err := bindJSONBody(t, `{"time_basis":2}`, NewTaskRunListQuery()); err != nil {
		t.Fatalf("expected finished_at time basis to pass validation, got %v", err)
	}
	if err := bindJSONBody(t, `{"time_basis":"updated_at"}`, NewTaskRunListQuery()); err == nil {
		t.Fatal("expected unsupported time basis to fail validation")
	}
}

func TestCronTaskStateListRejectsInvalidLastStatus(t *testing.T) {
	err := bindJSONBody(t, `{"last_status":"succeeded"}`, NewCronTaskStateListQuery())
	if err == nil {
		t.Fatal("expected invalid cron task status to fail validation")
	}
}

func TestCronTaskStateListAllowsKnownLastStatus(t *testing.T) {
	err := bindJSONBody(t, `{"last_status":6}`, NewCronTaskStateListQuery())
	if err != nil {
		t.Fatalf("expected known cron task status to pass validation, got %v", err)
	}
}
