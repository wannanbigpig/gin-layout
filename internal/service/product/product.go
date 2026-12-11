package product

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/query_builder"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/service/auth"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// ProductService 产品服务（示例：演示数据权限接入）。
type ProductService struct {
	service.Base          // 当前请求上下文及操作管理员身份
	db           *gorm.DB // 商品查询和写入使用的数据库连接
}

// productDataScopeFilter 为产品查询生成当前操作者可见的数据范围条件。
type productDataScopeFilter interface {
	// Build 将用户的数据范围应用到产品的部门列和所有者列，返回 SQL 条件及参数。
	Build(ctx context.Context, input access.DataScopeInput, deptCol, ownerCol string) (string, []any)
}

// newProductDataScopeFilter 创建限定产品读写范围的数据权限过滤器。
var newProductDataScopeFilter = func() productDataScopeFilter {
	return access.NewDataScopeFilter()
}

// NewProductService 创建产品服务实例。
func NewProductService() *ProductService {
	return &ProductService{}
}

// List 分页查询产品列表（接入数据权限）。
func (s *ProductService) List(params *form.ProductList) (interface{}, error) {
	condition, args := query_builder.New().
		AddLike("name", params.Name).
		AddEq("status", params.Status).
		Build()

	// 接入数据权限过滤
	dataScopeCond, dataScopeArgs := s.buildDataScopeCondition()
	if dataScopeCond != "" {
		if condition != "" {
			condition = "(" + condition + ") AND " + dataScopeCond
		} else {
			condition = dataScopeCond
		}
		args = append(args, dataScopeArgs...)
	}

	productModel := model.NewProduct()
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	productModel.SetDB(db)
	listOptions := model.ListOptionalParams{
		OrderBy: query_builder.ResolveListOrder(params.SortBy, params.SortOrder, "id desc", "id", "name", "price", "created_at"),
		Preload: map[string]func(db *gorm.DB) *gorm.DB{
			"Department": nil,
		},
	}
	total, collection, err := model.ListPageE(
		productModel,
		params.Page,
		params.PerPage,
		condition,
		args,
		listOptions,
	)
	if err != nil {
		return nil, err
	}

	return resources.NewProductTransformer().ToCollection(params.Page, params.PerPage, total, collection), nil
}

// buildDataScopeCondition 构建数据权限过滤条件。
// 展示如何在业务 service 中接入 DataScopeFilter。
func (s *ProductService) buildDataScopeCondition() (string, []any) {
	// 构建数据权限输入
	input := access.DataScopeInput{
		UID:          s.GetAdminUserId(),
		IsSuperAdmin: s.isSuperAdmin(),
	}

	// 使用 DataScopeFilter 构建过滤条件
	// deptCol: 业务表的部门列名
	// ownerCol: 业务表的创建者列名
	filter := newProductDataScopeFilter()
	return filter.Build(s.context(), input, "dept_id", "created_by")
}

// Create 新增产品（写入 created_by 和 dept_id）。
func (s *ProductService) Create(params *form.CreateProduct) error {
	_, err := s.CreateWithAuditDiff(params)
	return err
}

// Update 更新产品（校验行级权限）。
func (s *ProductService) Update(params *form.UpdateProduct) error {
	_, err := s.UpdateWithAuditDiff(params)
	return err
}

// Delete 删除产品（校验行级权限）。
func (s *ProductService) Delete(id uint) error {
	_, err := s.DeleteWithAuditDiff(id)
	return err
}

// Detail 获取产品详情（校验行级权限）。
func (s *ProductService) Detail(id uint) (any, error) {
	product := model.NewProduct()
	// 查询产品时加上数据权限条件，确保只能查看有权限的数据
	condition, args := s.buildDetailCondition(id)
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	if err := db.Preload("Department").Where(condition, args...).First(product).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		return nil, err
	}

	return resources.NewProductTransformer().ToStruct(product), nil
}

// buildDetailCondition 构建详情查询条件（包含数据权限）。
func (s *ProductService) buildDetailCondition(id uint) (string, []any) {
	// 基础条件：ID
	condition := "id = ?"
	args := []any{id}

	// 接入数据权限过滤
	dataScopeCond, dataScopeArgs := s.buildDataScopeCondition()
	if dataScopeCond != "" {
		condition = "(" + condition + ") AND " + dataScopeCond
		args = append(args, dataScopeArgs...)
	}

	return condition, args
}

// getUserDeptID 获取当前用户的默认部门 ID（取第一个部门）。
func (s *ProductService) getUserDeptID(db *gorm.DB) (uint, error) {
	uid := s.GetAdminUserId()
	if uid == 0 {
		return 0, nil
	}
	var deptIDs []uint
	if err := db.Model(&model.AdminUserDeptMap{}).
		Where("uid = ?", uid).
		Order("id ASC").
		Limit(1).
		Pluck("dept_id", &deptIDs).Error; err != nil {
		return 0, err
	}
	if len(deptIDs) == 0 {
		return 0, nil
	}
	return deptIDs[0], nil
}

// resolveWritableDeptID 根据指定或默认部门选择产品归属，并校验部门存在及写入权限。
func (s *ProductService) resolveWritableDeptID(db *gorm.DB, requested, ownerUID uint) (uint, error) {
	deptID := requested
	if deptID == 0 {
		var err error
		deptID, err = s.getUserDeptID(db)
		if err != nil {
			return 0, err
		}
	}
	if deptID == 0 {
		return 0, e.NewBusinessError(e.DepartmentNotFound)
	}
	if err := s.ensureDeptExists(db, deptID); err != nil {
		return 0, err
	}
	// 对写入后的归属套用与读/删相同的条件，保留多角色并集和“仅本人”语义。
	condition, args := s.buildDataScopeCondition()
	if condition != "" {
		var allowed int64
		target := db.Raw("SELECT ? AS dept_id, ? AS created_by", deptID, ownerUID)
		if err := db.Table("(?) AS target_product", target).
			Where(condition, args...).
			Count(&allowed).Error; err != nil {
			return 0, err
		}
		if allowed == 0 {
			return 0, e.NewBusinessError(e.InvalidParameter, "无权使用该部门")
		}
	}
	return deptID, nil
}

// ensureDeptExists 确认产品归属部门存在，缺失时返回部门不存在的业务错误。
func (s *ProductService) ensureDeptExists(db *gorm.DB, deptID uint) error {
	var department model.Department
	err := db.Select("id").Where("id = ?", deptID).Take(&department).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return e.NewBusinessError(e.DepartmentNotFound)
	}
	return err
}

// isSuperAdmin 判断当前产品操作人是否具备超级管理员身份。
func (s *ProductService) isSuperAdmin() bool {
	if s.GetAdminUserId() == global.SuperAdminId {
		return true
	}
	if ctx := s.GetCtx(); ctx != nil {
		if principal := auth.GetAuthPrincipal(ctx); principal != nil {
			return principal.UserID == global.SuperAdminId || principal.IsSuperAdmin == global.Yes
		}
	}
	return false
}

// context 获取当前产品请求的上下文，无请求时使用后台上下文。
func (s *ProductService) context() context.Context {
	if ctx := s.GetCtx(); ctx != nil && ctx.Request != nil {
		return ctx.Request.Context()
	}
	return context.Background()
}

// dbOrDefault 获取产品服务的数据库连接并绑定当前请求上下文。
func (s *ProductService) dbOrDefault() (*gorm.DB, error) {
	if s.db != nil {
		return s.db.WithContext(s.context()), nil
	}
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	return db.WithContext(s.context()), nil
}

// normalizeProductName 去除产品名称首尾空白，并校验非空和字符长度限制。
func normalizeProductName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", e.NewBusinessError(e.InvalidParameter, "产品名称不能为空")
	}
	if utf8.RuneCountInString(name) > 200 {
		return "", e.NewBusinessError(e.InvalidParameter, "产品名称不能超过200个字符")
	}
	return name, nil
}

// findProductForUpdate 在事务中按条件加写锁读取产品，供后续修改。
func findProductForUpdate(tx *gorm.DB, condition string, args ...any) (*model.Product, error) {
	product := model.NewProduct()
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where(condition, args...).First(product).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, e.NewBusinessError(e.NotFound)
	}
	if err != nil {
		return nil, err
	}
	return product, nil
}
