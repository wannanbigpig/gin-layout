package data_test

import (
	"database/sql"
	"regexp"
	"slices"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"

	"github.com/wannanbigpig/gin-layout/internal/routers"
)

type seededAPIGroup struct {
	id       int
	parentID int
	code     string
}

func TestSeedAPIGroupsMatchCatalog(t *testing.T) {
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	exec := func(query string) {
		t.Helper()
		if _, err := db.Exec(query); err != nil {
			t.Fatalf("execute catalog seed: %v\n%s", err, query)
		}
	}
	exec(`CREATE TABLE api_group (id INTEGER PRIMARY KEY, pid INTEGER, code TEXT UNIQUE, name TEXT, created_at TEXT, updated_at TEXT)`)
	seedSQL := readDefaultSeedSQL(t)
	for _, statement := range regexp.MustCompile("(?s)INSERT INTO `api_group`[^;]+;").FindAllString(seedSQL, -1) {
		exec(strings.ReplaceAll(statement, "@init_time", "CURRENT_TIMESTAMP"))
	}
	rows, err := db.Query("SELECT id,pid,code FROM api_group ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	var groups []seededAPIGroup
	for rows.Next() {
		var group seededAPIGroup
		if err := rows.Scan(&group.id, &group.parentID, &group.code); err != nil {
			t.Fatal(err)
		}
		groups = append(groups, group)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	byID := make(map[int]seededAPIGroup, len(groups))
	byCode := make(map[string]seededAPIGroup, len(groups))
	for _, group := range groups {
		if _, exists := byID[group.id]; exists {
			t.Errorf("duplicate API group seed ID: %d", group.id)
		}
		if _, exists := byCode[group.code]; exists {
			t.Errorf("duplicate API group seed code: %s", group.code)
		}
		byID[group.id], byCode[group.code] = group, group
	}
	for _, group := range groups {
		seen := map[int]bool{group.id: true}
		for parentID := group.parentID; parentID != 0; {
			parent, exists := byID[parentID]
			if !exists {
				t.Errorf("API group %s has missing parent ID %d", group.code, parentID)
				break
			}
			if seen[parentID] {
				t.Errorf("API group %s has a parent cycle at ID %d", group.code, parentID)
				break
			}
			seen[parentID] = true
			parentID = parent.parentID
		}
	}

	// system 等纯分类父组可以没有直接接口；每个实际接口分组必须有种子。
	missing := make(map[string]bool)
	for _, debug := range []bool{false, true} {
		catalog, err := routers.CompileRouteTree(routers.AppRouteTreeWithOptions(routers.BuildOptions{Debug: debug}))
		if err != nil {
			t.Fatalf("compile route catalog (debug=%t): %v", debug, err)
		}
		for _, route := range catalog.Routes() {
			if route.GroupCode == "" {
				continue
			}
			if _, exists := byCode[route.GroupCode]; !exists {
				missing[route.GroupCode] = true
			}
		}
	}
	missingCodes := make([]string, 0, len(missing))
	for code := range missing {
		missingCodes = append(missingCodes, code)
	}
	slices.Sort(missingCodes)
	if len(missingCodes) > 0 {
		t.Errorf("missing API group seeds for catalog: %v", missingCodes)
	}

	// 验证种子回滚后仍保留用户追加的分组。
	exec("INSERT INTO api_group (id,pid,code,name) VALUES (9000,0,'operator_custom','自定义')")
	down := readSeedMigration(t, "20260425000002_init_data.down.sql")
	for _, statement := range regexp.MustCompile("(?s)DELETE FROM `?api_group`?[^;]+;").FindAllString(down, -1) {
		exec(statement)
	}
	var remaining int
	var code string
	row := db.QueryRow("SELECT COUNT(*), COALESCE(MIN(code),'') FROM api_group")
	if err := row.Scan(&remaining, &code); err != nil {
		t.Fatal(err)
	}
	if remaining != 1 || code != "operator_custom" {
		t.Fatalf("unexpected groups after downgrade: count=%d code=%q", remaining, code)
	}
}
