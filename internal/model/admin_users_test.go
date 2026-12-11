package model

import (
	"errors"
	"testing"
)

func TestExistsExcludeIdRejectsUnknownField(t *testing.T) {
	adminUser := NewAdminUsers()
	_, err := adminUser.ExistsExcludeId("status", "1", 1)
	if err == nil {
		t.Fatal("expected unknown field to return error")
	}
}

func TestExistsExcludeIdAllowedFieldReturnsDBErrorWhenUninitialized(t *testing.T) {
	adminUser := NewAdminUsers()
	_, err := adminUser.ExistsExcludeId("username", "tester", 1)
	if !errors.Is(err, ErrDBUninitialized) {
		t.Fatalf("expected ErrDBUninitialized, got %v", err)
	}
}
