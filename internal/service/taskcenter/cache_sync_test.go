package taskcenter

import "testing"

// TestDecodeTaskDefinitionChangePayload 验证任务定义通知可解析来源节点、任务代码和时间戳。
func TestDecodeTaskDefinitionChangePayload(t *testing.T) {
	payload, ok := DecodeTaskDefinitionChangePayload(`{"source":"node-1","task_code":"cron:demo","timestamp":123}`)
	if !ok {
		t.Fatal("expected payload to decode")
	}
	if payload.Source != "node-1" || payload.TaskCode != "cron:demo" || payload.Timestamp != 123 {
		t.Fatalf("unexpected payload: %+v", payload)
	}
}

// TestDecodeTaskDefinitionChangePayloadRejectsInvalidJSON 验证非法 JSON 无法解析为任务定义变更通知。
func TestDecodeTaskDefinitionChangePayloadRejectsInvalidJSON(t *testing.T) {
	_, ok := DecodeTaskDefinitionChangePayload("{invalid")
	if ok {
		t.Fatal("expected invalid payload to be rejected")
	}
}
