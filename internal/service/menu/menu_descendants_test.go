package menu

import (
	"errors"
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

// TestRebuildMenuDescendantsRollsBackInvalidSubtree 验证重建过程中遇到层级超限、路径冲突或路径超长时回滚子树变更。
func TestRebuildMenuDescendantsRollsBackInvalidSubtree(t *testing.T) {
	for _, tc := range []struct {
		name        string
		code        int
		trigger     string
		parentPath  string
		parentLevel uint8
	}{
		{"excessive_depth", e.MaxMenuDepth, "", "/parent", 3},
		{"path_conflict", e.MenuPathExists, "CREATE TRIGGER reject_menu_path BEFORE UPDATE ON menu WHEN new.id = 3 BEGIN SELECT RAISE(ABORT, 'uniq_menu_full_path_active'); END", "/parent", 1},
		{"combined_path_too_long", e.InvalidParameter, "", "/" + strings.Repeat("a", 250), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			sqlDB, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			sqlDB.SetMaxOpenConns(1)
			t.Cleanup(func() { _ = sqlDB.Close() })
			if err := db.Exec("CREATE TABLE menu(id integer primary key,pids text,level integer,full_path text,updated_at datetime,deleted_at integer default 0)").Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Exec("INSERT INTO menu(id,pids,level,full_path) VALUES(2,'1',2,'/old/child'),(3,'1,2',3,'/old/child/grandchild')").Error; err != nil {
				t.Fatal(err)
			}
			if tc.trigger != "" {
				if err := db.Exec(tc.trigger).Error; err != nil {
					t.Fatal(err)
				}
			}
			parent := model.NewMenu()
			parent.ID = 1
			parent.Level = tc.parentLevel
			parent.Pids = "0"
			parent.FullPath = tc.parentPath
			child := model.NewMenu()
			child.ID = 2
			child.Type = model.MENU
			child.Path = "child"
			grandchild := model.NewMenu()
			grandchild.ID = 3
			grandchild.Type = model.MENU
			grandchild.Path = "grandchild"
			err = db.Transaction(func(tx *gorm.DB) error {
				return NewMenuService().rebuildMenuDescendants(tx, parent, map[uint][]*model.Menu{
					1: {child},
					2: {grandchild},
				})
			})
			var business *e.BusinessError
			if !errors.As(err, &business) || business.GetCode() != tc.code {
				t.Fatalf("expected code %d got %v", tc.code, err)
			}
			var path string
			if err := db.Table("menu").Where("id=2").Pluck("full_path", &path).Error; err != nil {
				t.Fatal(err)
			}
			if path != "/old/child" {
				t.Fatalf("rejected mutation changed child path: %s", path)
			}
		})
	}
}

// TestStaleMenuEditCannotReattachChildToButton 在旧请求提交前完成移动和父菜单类型转换。
func TestStaleMenuEditCannotReattachChildToButton(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.Exec("CREATE TABLE permission_policy_versions (id integer primary key, version integer, updated_at datetime)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO permission_policy_versions (id,version) VALUES (1,1)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE menu(id integer primary key, pid integer, pids text, full_path text, type integer, deleted_at integer default 0)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO menu(id,pid,pids,full_path,type) VALUES (1,0,'0','/old',?), (2,0,'0','/new',?), (3,1,'0,1','/old/child',?)", model.MENU, model.MENU, model.MENU).Error; err != nil {
		t.Fatal(err)
	}
	stale := model.NewMenu()
	if err := db.First(stale, 3).Error; err != nil {
		t.Fatal(err)
	}
	stale.SetDB(db)
	prior := &menuEditContext{originPid: stale.Pid, originPids: stale.Pids, originFullPath: stale.FullPath, excludeId: stale.ID}
	params := &menuMutation{Id: stale.ID, Pid: stale.Pid, Type: stale.Type}
	if err := db.Exec("UPDATE menu SET pid=2, pids='0,2', full_path='/new/child' WHERE id=3").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE menu SET type=?, full_path='' WHERE id=1", model.BUTTON).Error; err != nil {
		t.Fatal(err)
	}
	err = NewMenuService().executeEditTransaction(stale, params, prior)
	var business *e.BusinessError
	if !errors.As(err, &business) || business.GetCode() != e.InvalidParameter {
		t.Fatalf("expected stale hierarchy rejection, got %v", err)
	}
	var child model.Menu
	if err := db.First(&child, 3).Error; err != nil {
		t.Fatal(err)
	}
	if child.Pid != 2 || child.Pids != "0,2" || child.FullPath != "/new/child" {
		t.Fatalf("stale edit changed committed hierarchy: %+v", child)
	}
}
