package utils

import (
	"encoding/json"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestJSONValuePreservesJSONAndSQLNull(t *testing.T) {
	var value JSONValue
	driverValue, err := value.Value()
	if err != nil || driverValue != nil {
		t.Fatalf("empty value should become SQL NULL, got %v and %v", driverValue, err)
	}

	for _, input := range []string{`{"size":2}`, `["one",true]`, `"text"`, `42`, `null`} {
		if err := json.Unmarshal([]byte(input), &value); err != nil {
			t.Fatal(err)
		}
		driverValue, err = value.Value()
		if err != nil || driverValue != input {
			t.Fatalf("JSON %s changed at SQL boundary: %v, %v", input, driverValue, err)
		}
		if err := value.Scan(driverValue); err != nil {
			t.Fatal(err)
		}
		marshaled, err := json.Marshal(value)
		if err != nil || string(marshaled) != input {
			t.Fatalf("JSON %s changed after scanning: %s, %v", input, marshaled, err)
		}
	}
	if err := value.Scan(nil); err != nil || value != nil {
		t.Fatalf("expected SQL NULL after scan, got %s, %v", value, err)
	}
}

func TestJSONValueGormUpdateSendsJSONText(t *testing.T) {
	type record struct {
		ID      int
		Payload JSONValue
	}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&record{}); err != nil {
		t.Fatal(err)
	}
	row := record{Payload: JSONValue(`{"version":1}`)}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	input := JSONValue(`["updated",true]`)
	if err := db.Model(&row).Updates(map[string]any{"payload": input}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&row, row.ID).Error; err != nil || string(row.Payload) != string(input) {
		t.Fatalf("update changed the wire value: %s, %v", row.Payload, err)
	}
}
