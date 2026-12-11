package query_builder

import "testing"

func TestResolveListOrder(t *testing.T) {
	for _, tc := range []struct {
		field     string
		direction uint8
		want      string
	}{
		{"", 0, "sort DESC, id DESC"},
		{"created_at", SortAscending, "created_at ASC, id DESC"},
		{"id", SortDescending, "id DESC"},
		{"created_at; DROP TABLE users", SortAscending, "sort DESC, id DESC"},
		{"created_at", 99, "sort DESC, id DESC"},
	} {
		got := ResolveListOrder(tc.field, tc.direction, "sort DESC, id DESC", "id", "created_at")
		if got != tc.want {
			t.Fatalf("ResolveListOrder(%q, %d) = %q, want %q", tc.field, tc.direction, got, tc.want)
		}
	}
}
