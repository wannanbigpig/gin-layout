package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/auditdiff"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/auth"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TestUpdateWithAuditDiffUsesExplicitFieldsAndTrimsName 验证更新会去除名称首尾空白、保留归属字段，并记录修改差异。
func TestUpdateWithAuditDiffUsesExplicitFieldsAndTrimsName(t *testing.T) {
	db, service := newProductTestService(t)
	seedProduct(t, db, model.Product{
		ContainsDeleteBaseModel: model.ContainsDeleteBaseModel{BaseModel: model.BaseModel{ID: 1}},
		Name:                    "旧产品",
		Description:             "原描述",
		Price:                   100,
		Status:                  1,
		DeptId:                  8,
		CreatedBy:               99,
	})

	diffJSON, err := service.UpdateWithAuditDiff(updateProductForm(1, "  新产品  ", "原描述", 250, 0, 0))
	if err != nil {
		t.Fatalf("UpdateWithAuditDiff() error = %v", err)
	}

	var got model.Product
	if err := db.First(&got, 1).Error; err != nil {
		t.Fatalf("query updated product: %v", err)
	}
	if got.Name != "新产品" || got.Price != 250 || got.Status != 0 {
		t.Fatalf("unexpected mutable fields: %#v", got)
	}
	if got.DeptId != 8 || got.CreatedBy != 99 {
		t.Fatalf("update overwrote ownership fields: dept_id=%d created_by=%d", got.DeptId, got.CreatedBy)
	}

	diff := decodeProductDiff(t, diffJSON)
	if len(diff) != 3 {
		t.Fatalf("expected 3 changed fields, got %d: %s", len(diff), diffJSON)
	}
	assertProductDiff(t, diff, "name", "旧产品", "新产品", "")
	assertProductDiff(t, diff, "price", float64(100), float64(250), "")
	assertProductDiff(t, diff, "status", float64(1), float64(0), "禁用")
}

// TestUpdateWithAuditDiffDoesNotRecreateDeletedProduct 验证更新已软删除的产品会被拒绝，并保留原记录。
func TestUpdateWithAuditDiffDoesNotRecreateDeletedProduct(t *testing.T) {
	db, service := newProductTestService(t)
	seedProduct(t, db, model.Product{
		ContainsDeleteBaseModel: model.ContainsDeleteBaseModel{BaseModel: model.BaseModel{ID: 2}},
		Name:                    "待删除产品",
		Status:                  1,
		DeptId:                  3,
		CreatedBy:               7,
	})
	if err := db.Model(&model.Product{}).Where("id = ?", 2).Update("deleted_at", time.Now().Unix()).Error; err != nil {
		t.Fatalf("soft delete seed product: %v", err)
	}

	_, err := service.UpdateWithAuditDiff(updateProductForm(2, "复活产品", "", 0, 1, 0))
	assertBusinessErrorCode(t, err, e.NotFound)

	var got model.Product
	if err := db.Unscoped().First(&got, 2).Error; err != nil {
		t.Fatalf("query deleted product: %v", err)
	}
	if got.Name != "待删除产品" || got.DeletedAt == 0 {
		t.Fatalf("deleted product was unexpectedly recreated or changed: %#v", got)
	}
}

// TestUpdateWithAuditDiffKeepsDataScopePredicateOnWrite 验证更新部门范围外的产品返回 NotFound，原名称保持不变。
func TestUpdateWithAuditDiffKeepsDataScopePredicateOnWrite(t *testing.T) {
	previous := newProductDataScopeFilter
	newProductDataScopeFilter = func() productDataScopeFilter {
		return fixedProductDataScopeFilter{condition: "dept_id = ?", args: []any{uint(8)}}
	}
	defer func() { newProductDataScopeFilter = previous }()

	db, service := newProductTestService(t)
	seedProduct(t, db, model.Product{
		ContainsDeleteBaseModel: model.ContainsDeleteBaseModel{BaseModel: model.BaseModel{ID: 4}},
		Name:                    "范围外产品",
		Status:                  1,
		DeptId:                  9,
		CreatedBy:               7,
	})

	_, err := service.UpdateWithAuditDiff(updateProductForm(4, "越权修改", "", 0, 1, 0))
	assertBusinessErrorCode(t, err, e.NotFound)
	var got model.Product
	if err := db.First(&got, 4).Error; err != nil {
		t.Fatalf("query product outside scope: %v", err)
	}
	if got.Name != "范围外产品" {
		t.Fatalf("product outside scope was updated: %#v", got)
	}
}

// TestDeleteWithAuditDiffSoftDeletesAndCapturesBeforeState 验证产品软删除后从活动记录中移除，并保留删除前的审计值。
func TestDeleteWithAuditDiffSoftDeletesAndCapturesBeforeState(t *testing.T) {
	db, service := newProductTestService(t)
	seedProduct(t, db, model.Product{
		ContainsDeleteBaseModel: model.ContainsDeleteBaseModel{BaseModel: model.BaseModel{ID: 3}},
		Name:                    "下架产品",
		Description:             "删除前快照",
		Price:                   880,
		Status:                  1,
		DeptId:                  6,
		CreatedBy:               12,
	})

	diffJSON, err := service.DeleteWithAuditDiff(3)
	if err != nil {
		t.Fatalf("DeleteWithAuditDiff() error = %v", err)
	}
	var active int64
	if err := db.Model(&model.Product{}).Where("id = ?", 3).Count(&active).Error; err != nil {
		t.Fatalf("count active product: %v", err)
	}
	if active != 0 {
		t.Fatalf("expected soft-deleted product, active count = %d", active)
	}
	diff := decodeProductDiff(t, diffJSON)
	assertProductDiff(t, diff, "name", "下架产品", nil, "")
	assertProductDiff(t, diff, "status", float64(1), nil, "")
}

// TestDeleteWithAuditDiffKeepsDataScopePredicateOnWrite 验证删除数据范围外的产品返回 NotFound，原记录仍然有效。
func TestDeleteWithAuditDiffKeepsDataScopePredicateOnWrite(t *testing.T) {
	previous := newProductDataScopeFilter
	newProductDataScopeFilter = func() productDataScopeFilter {
		return fixedProductDataScopeFilter{condition: "dept_id = ?", args: []any{uint(8)}}
	}
	defer func() { newProductDataScopeFilter = previous }()

	db, service := newProductTestService(t)
	seedProduct(t, db, model.Product{
		ContainsDeleteBaseModel: model.ContainsDeleteBaseModel{BaseModel: model.BaseModel{ID: 5}},
		Name:                    "不可删除产品",
		Status:                  1,
		DeptId:                  9,
		CreatedBy:               7,
	})

	_, err := service.DeleteWithAuditDiff(5)
	assertBusinessErrorCode(t, err, e.NotFound)
	var active int64
	if err := db.Model(&model.Product{}).Where("id = ?", 5).Count(&active).Error; err != nil {
		t.Fatalf("count product outside scope: %v", err)
	}
	if active != 1 {
		t.Fatalf("product outside scope was deleted, active count = %d", active)
	}
}

// TestCreateWithAuditDiffPreservesDisabledStatus 验证创建停用产品时显式传入的零值状态能正确保存。
func TestCreateWithAuditDiffPreservesDisabledStatus(t *testing.T) {
	db, service := newProductTestService(t)
	seedDepartment(t, db, 4)

	diffJSON, err := service.CreateWithAuditDiff(createProductForm("  新建产品  ", "描述", 1200, 0, 4))
	if err != nil {
		t.Fatalf("CreateWithAuditDiff() error = %v", err)
	}
	var got model.Product
	if err := db.First(&got).Error; err != nil {
		t.Fatalf("query created product: %v", err)
	}
	if got.Name != "新建产品" || got.Status != 0 || got.DeptId != 4 || got.CreatedBy != 42 {
		t.Fatalf("unexpected created product: %#v", got)
	}
	diff := decodeProductDiff(t, diffJSON)
	assertProductDiff(t, diff, "name", nil, "新建产品", "")
	assertProductDiff(t, diff, "status", nil, float64(0), "禁用")
}

// TestProductWritesUseCompleteDataScope 验证产品写入按部门、创建人及组合权限判定目标部门是否可用。
func TestProductWritesUseCompleteDataScope(t *testing.T) {
	for _, tc := range []struct {
		name      string
		condition string
		args      []any
		owner     uint
		allowed   bool
	}{
		{"all", "", nil, 99, true},
		{"department_and_children", "dept_id IN (?)", []any{[]uint{3, 4}}, 99, true},
		{"custom_department", "dept_id IN (?)", []any{[]uint{4}}, 99, true},
		{"outside_department", "dept_id IN (?)", []any{[]uint{3}}, 99, false},
		{"self", "created_by = ?", []any{uint(42)}, 42, true},
		{"other_owner", "created_by = ?", []any{uint(42)}, 99, false},
		{"union_own", "(dept_id IN (?) OR created_by = ?)", []any{[]uint{3}, uint(42)}, 42, true},
		{"denied", "1=0", nil, 42, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			previous := newProductDataScopeFilter
			newProductDataScopeFilter = func() productDataScopeFilter {
				return fixedProductDataScopeFilter{condition: tc.condition, args: tc.args}
			}
			defer func() { newProductDataScopeFilter = previous }()
			db, service := newProductTestService(t)
			seedDepartment(t, db, 4)
			deptID, err := service.resolveWritableDeptID(db, 4, tc.owner)
			if tc.allowed {
				if err != nil {
					t.Fatal(err)
				}
				if deptID != 4 {
					t.Fatalf("allowed candidate rejected: dept=%d", deptID)
				}
			} else {
				assertBusinessErrorCode(t, err, e.InvalidParameter)
			}
		})
	}
}

// TestProductSuperAdminIDFallback 验证默认超级管理员 ID 仍拥有完整产品数据范围。
func TestProductSuperAdminIDFallback(t *testing.T) {
	_, service := newProductTestService(t)
	service.SetAdminUserId(global.SuperAdminId)
	auth.StoreAuthPrincipal(service.GetCtx(), &auth.AuthPrincipal{UserID: global.SuperAdminId})
	if !service.isSuperAdmin() {
		t.Fatal("default super admin ID must retain its data scope")
	}
	condition, _ := service.buildDataScopeCondition()
	if condition != "" {
		t.Fatalf("default super admin unexpectedly restricted: %s", condition)
	}
}

// TestDisabledProductTodoLifecycle 验证停用产品的待办随编辑更新、随启用完成，再次停用后新建并在删除产品时取消。
func TestDisabledProductTodoLifecycle(t *testing.T) {
	db, service := newProductTestService(t)
	seedDepartment(t, db, 4)

	if _, err := service.CreateWithAuditDiff(createProductForm("待启用产品", "初始描述", 1200, 0, 4)); err != nil {
		t.Fatalf("create disabled product: %v", err)
	}
	var product model.Product
	if err := db.First(&product).Error; err != nil {
		t.Fatalf("query created product: %v", err)
	}
	first := findActiveProductTodo(t, db, product.ID)
	if first.AssigneeID != 42 || first.CreatorID != 42 || first.Title != "启用产品：待启用产品" || first.ActionURL != "/business/product" {
		t.Fatalf("unexpected product todo: %#v", first)
	}

	if _, err := service.UpdateWithAuditDiff(updateProductForm(product.ID, "待启用产品 V2", "更新描述", 1500, 0, 0)); err != nil {
		t.Fatalf("update disabled product: %v", err)
	}
	updated := findActiveProductTodo(t, db, product.ID)
	if updated.ID != first.ID || updated.Title != "启用产品：待启用产品 V2" {
		t.Fatalf("disabled product update must refresh the same todo: first=%#v updated=%#v", first, updated)
	}

	if _, err := service.UpdateWithAuditDiff(updateProductForm(product.ID, "已启用产品", "", 1500, 1, 0)); err != nil {
		t.Fatalf("enable product: %v", err)
	}
	completed := findLatestProductTodo(t, db, product.ID)
	if completed.ID != first.ID || completed.Status != model.TodoStatusCompleted || completed.CompletedAt == nil {
		t.Fatalf("enabling product must complete its todo: %#v", completed)
	}

	if _, err := service.UpdateWithAuditDiff(updateProductForm(product.ID, "再次停用产品", "", 1500, 0, 0)); err != nil {
		t.Fatalf("disable product again: %v", err)
	}
	reopened := findActiveProductTodo(t, db, product.ID)
	if reopened.ID == first.ID || reopened.Status != model.TodoStatusPending || reopened.Title != "启用产品：再次停用产品" {
		t.Fatalf("disabling again must create a new active todo: first=%#v reopened=%#v", first, reopened)
	}

	if _, err := service.DeleteWithAuditDiff(product.ID); err != nil {
		t.Fatalf("delete disabled product: %v", err)
	}
	canceled := findLatestProductTodo(t, db, product.ID)
	if canceled.ID != reopened.ID || canceled.Status != model.TodoStatusCanceled || canceled.CanceledAt == nil {
		t.Fatalf("deleting disabled product must cancel its todo: %#v", canceled)
	}
}

// TestProductAndActivationTodoCommitAtomically 验证启用待办写入失败时，产品创建也随事务回滚。
func TestProductAndActivationTodoCommitAtomically(t *testing.T) {
	db, service := newProductTestService(t)
	seedDepartment(t, db, 4)
	if err := db.Exec("DROP TABLE user_todos").Error; err != nil {
		t.Fatalf("drop user_todos: %v", err)
	}

	if _, err := service.CreateWithAuditDiff(createProductForm("不能部分创建", "", 100, 0, 4)); err == nil {
		t.Fatal("expected todo write failure to abort product creation")
	}
	var count int64
	if err := db.Model(&model.Product{}).Count(&count).Error; err != nil {
		t.Fatalf("count products: %v", err)
	}
	if count != 0 {
		t.Fatalf("product was committed without its business todo, count=%d", count)
	}
}

// TestEnabledProductDoesNotCreateActivationTodo 验证直接创建启用状态的产品不会产生启用待办。
func TestEnabledProductDoesNotCreateActivationTodo(t *testing.T) {
	db, service := newProductTestService(t)
	seedDepartment(t, db, 4)
	if _, err := service.CreateWithAuditDiff(createProductForm("已启用产品", "", 100, 1, 4)); err != nil {
		t.Fatalf("create enabled product: %v", err)
	}
	var count int64
	if err := db.Model(&model.UserTodo{}).Count(&count).Error; err != nil {
		t.Fatalf("count product todos: %v", err)
	}
	if count != 0 {
		t.Fatalf("enabled product should not create activation todo, count=%d", count)
	}
}

// TestProductMutationRejectsBlankAndTooLongNameBeforeDatabaseAccess 验证创建时的空白名称和更新时的超长名称均在访问数据库前被拒绝。
func TestProductMutationRejectsBlankAndTooLongNameBeforeDatabaseAccess(t *testing.T) {
	service := NewProductService()
	_, err := service.CreateWithAuditDiff(createProductForm(" \t\n ", "", 0, 0, 0))
	assertBusinessErrorCode(t, err, e.InvalidParameter)

	_, err = service.UpdateWithAuditDiff(updateProductForm(1, strings.Repeat("产", 201), "", 0, 0, 0))
	assertBusinessErrorCode(t, err, e.InvalidParameter)
}

// TestUpdateWithAuditDiffPropagatesDatabaseErrors 验证更新时产品表不可读取会返回数据库技术错误。
func TestUpdateWithAuditDiffPropagatesDatabaseErrors(t *testing.T) {
	db, service := newProductTestService(t)
	if err := db.Exec("DROP TABLE product").Error; err != nil {
		t.Fatalf("drop product table: %v", err)
	}

	_, err := service.UpdateWithAuditDiff(updateProductForm(1, "产品", "", 0, 1, 0))
	assertTechnicalError(t, err)
}

// TestCreateWithAuditDiffPropagatesWriteErrors 验证数据库拒绝插入产品时向上返回技术错误。
func TestCreateWithAuditDiffPropagatesWriteErrors(t *testing.T) {
	db, service := newProductTestService(t)
	seedDepartment(t, db, 4)
	if err := db.Exec("CREATE TRIGGER reject_product_insert BEFORE INSERT ON product BEGIN SELECT RAISE(ABORT, 'rejected'); END;").Error; err != nil {
		t.Fatalf("create insert rejection trigger: %v", err)
	}

	_, err := service.CreateWithAuditDiff(createProductForm("产品", "", 0, 1, 4))
	assertTechnicalError(t, err)
}

// TestDeleteWithAuditDiffPropagatesWriteErrors 验证软删除写入失败后返回技术错误，并保留有效产品。
func TestDeleteWithAuditDiffPropagatesWriteErrors(t *testing.T) {
	db, service := newProductTestService(t)
	seedProduct(t, db, model.Product{
		ContainsDeleteBaseModel: model.ContainsDeleteBaseModel{BaseModel: model.BaseModel{ID: 6}},
		Name:                    "删除失败产品",
		Status:                  1,
		DeptId:                  8,
		CreatedBy:               42,
	})
	if err := db.Exec("CREATE TRIGGER reject_product_delete BEFORE UPDATE OF deleted_at ON product BEGIN SELECT RAISE(ABORT, 'rejected'); END;").Error; err != nil {
		t.Fatalf("create delete rejection trigger: %v", err)
	}

	_, err := service.DeleteWithAuditDiff(6)
	assertTechnicalError(t, err)
	var active int64
	if countErr := db.Model(&model.Product{}).Where("id = ?", 6).Count(&active).Error; countErr != nil {
		t.Fatalf("count product after failed delete: %v", countErr)
	}
	if active != 1 {
		t.Fatalf("failed delete changed product state, active count = %d", active)
	}
}

func newProductTestService(t *testing.T) (*gorm.DB, *ProductService) {
	t.Helper()
	dsn := fmt.Sprintf("file:product_%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		DisableForeignKeyConstraintWhenMigrating: true,
		Logger:                                   logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get sql db: %v", err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.Exec(`CREATE TABLE product (
		id integer primary key autoincrement,
		created_at datetime,
		updated_at datetime,
		deleted_at integer not null default 0,
		name text not null default '',
		description text,
		price integer not null default 0,
		status integer not null default 1,
		dept_id integer not null default 0,
		created_by integer not null default 0
	)`).Error; err != nil {
		t.Fatalf("create product table: %v", err)
	}
	if err := db.Exec(`CREATE TABLE user_todos (
		id integer primary key autoincrement,
		assignee_id integer not null default 0,
		creator_id integer not null default 0,
		group_id integer not null default 0,
		source_type text not null default '',
		source_key text not null default '',
		title text not null default '',
		description text,
		priority integer not null default 2,
		status integer not null default 1,
		action_url text not null default '',
		due_at datetime,
		completed_at datetime,
		canceled_at datetime,
		active_source_key text,
		created_at datetime,
		updated_at datetime,
		deleted_at integer not null default 0
	)`).Error; err != nil {
		t.Fatalf("create user_todos table: %v", err)
	}
	if err := db.Exec(`CREATE UNIQUE INDEX user_todos_active_source_key
		ON user_todos(assignee_id, source_type, source_key)
		WHERE deleted_at = 0 AND status IN (1, 2)`).Error; err != nil {
		t.Fatalf("create active user todo unique index: %v", err)
	}

	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(nil)
	auth.StoreAuthPrincipal(ctx, &auth.AuthPrincipal{UserID: 42, IsSuperAdmin: global.Yes})
	service := NewProductService()
	service.db = db
	service.SetCtx(ctx)
	service.SetAdminUserId(42)
	return db, service
}

func findActiveProductTodo(t *testing.T, db *gorm.DB, productID uint) model.UserTodo {
	t.Helper()
	var item model.UserTodo
	err := db.Where("source_type = ? AND source_key = ? AND status IN ?", "product_activation", fmt.Sprintf("product:%d", productID), []any{model.TodoStatusPending, model.TodoStatusProcessing}).
		Order("id DESC").First(&item).Error
	if err != nil {
		t.Fatalf("query active product todo: %v", err)
	}
	return item
}

func findLatestProductTodo(t *testing.T, db *gorm.DB, productID uint) model.UserTodo {
	t.Helper()
	var item model.UserTodo
	err := db.Where("source_type = ? AND source_key = ?", "product_activation", fmt.Sprintf("product:%d", productID)).
		Order("id DESC").First(&item).Error
	if err != nil {
		t.Fatalf("query latest product todo: %v", err)
	}
	return item
}

func seedProduct(t *testing.T, db *gorm.DB, product model.Product) {
	t.Helper()
	if err := db.Create(&product).Error; err != nil {
		t.Fatalf("seed product: %v", err)
	}
}

func seedDepartment(t *testing.T, db *gorm.DB, id uint) {
	t.Helper()
	if err := db.Exec(`CREATE TABLE department (
		id integer primary key autoincrement,
		created_at datetime,
		updated_at datetime,
		deleted_at integer not null default 0
	)`).Error; err != nil {
		t.Fatalf("create department table: %v", err)
	}
	if err := db.Exec("INSERT INTO department (id, deleted_at) VALUES (?, 0)", id).Error; err != nil {
		t.Fatalf("seed department: %v", err)
	}
}

func createProductForm(name, description string, price int64, status uint8, deptID uint) *form.CreateProduct {
	params := form.NewCreateProductForm()
	params.Name = name
	params.Description = description
	params.Price = price
	params.Status = status
	params.DeptId = deptID
	return params
}

func updateProductForm(id uint, name, description string, price int64, status uint8, deptID uint) *form.UpdateProduct {
	params := form.NewUpdateProductForm()
	params.Id = id
	params.Name = name
	params.Description = description
	params.Price = price
	params.Status = status
	params.DeptId = deptID
	return params
}

func decodeProductDiff(t *testing.T, raw string) []auditdiff.ChangeDiffItem {
	t.Helper()
	var diff []auditdiff.ChangeDiffItem
	if err := json.Unmarshal([]byte(raw), &diff); err != nil {
		t.Fatalf("decode product diff %q: %v", raw, err)
	}
	return diff
}

func assertProductDiff(t *testing.T, diff []auditdiff.ChangeDiffItem, field string, before, after any, afterDisplay string) {
	t.Helper()
	for _, item := range diff {
		if item.Field != field {
			continue
		}
		if fmt.Sprint(item.Before) != fmt.Sprint(before) || fmt.Sprint(item.After) != fmt.Sprint(after) {
			t.Fatalf("unexpected %s diff: %#v", field, item)
		}
		if afterDisplay != "" && item.AfterDisplay != afterDisplay {
			t.Fatalf("unexpected %s after display: %q", field, item.AfterDisplay)
		}
		return
	}
	t.Fatalf("missing %s diff in %#v", field, diff)
}

func assertBusinessErrorCode(t *testing.T, err error, code int) {
	t.Helper()
	var businessErr *e.BusinessError
	if !errors.As(err, &businessErr) {
		t.Fatalf("expected business error code %d, got %v", code, err)
	}
	if businessErr.GetCode() != code {
		t.Fatalf("expected business error code %d, got %d", code, businessErr.GetCode())
	}
}

func assertTechnicalError(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected technical error")
	}
	var businessErr *e.BusinessError
	if errors.As(err, &businessErr) {
		t.Fatalf("technical error was incorrectly converted to business error: %v", err)
	}
}

type fixedProductDataScopeFilter struct {
	condition string
	args      []any
}

func (f fixedProductDataScopeFilter) Build(_ context.Context, _ access.DataScopeInput, _, _ string) (string, []any) {
	return f.condition, f.args
}
