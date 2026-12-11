package article

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"gorm.io/gorm"

	casbinx "github.com/wannanbigpig/gin-layout/internal/access/casbin"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// Service 负责文章的编辑审核、发布和按读者范围查询。
type Service struct{}

// NewService 创建文章服务。
func NewService() *Service { return &Service{} }

// managePrefix 是根据具体文章动作查询接口权限时使用的路由前缀。
const managePrefix = "/admin/v1/article/"

// actionRoutes 将业务动作映射到注册的写接口，用该接口校验权限与数据范围。
var actionRoutes = map[model.ArticleAction]string{
	model.ArticleActionCreate:             managePrefix + "create",
	model.ArticleActionUpdate:             managePrefix + "update",
	model.ArticleActionSubmit:             managePrefix + "submit",
	model.ArticleActionPublishImmediately: managePrefix + "publish-immediately",
	model.ArticleActionApprove:            managePrefix + "approve",
	model.ArticleActionReject:             managePrefix + "reject",
	model.ArticleActionPublish:            managePrefix + "publish",
	model.ArticleActionPublishPublic:      managePrefix + "publish-public",
	model.ArticleActionUnpublish:          managePrefix + "unpublish",
}

// articleActions 列出管理端逐项检查权限和修订状态的动作，顺序也是可用动作的返回顺序。
var articleActions = []model.ArticleAction{
	model.ArticleActionUpdate,
	model.ArticleActionSubmit,
	model.ArticleActionPublishImmediately,
	model.ArticleActionApprove,
	model.ArticleActionReject,
	model.ArticleActionPublish,
	model.ArticleActionPublishPublic,
	model.ArticleActionUnpublish,
}

// articleState 汇集判断修订可执行动作所需的流程状态、人员和发布信息。
type articleState struct {
	Status              uint8 // 修订状态，1=草稿，2=待审核，3=已通过，4=已发布，5=已退回，6=已下架
	Visibility          uint8 // 读者范围，1=公开，2=归属部门，3=指定部门
	EditedBy            uint  // 最后编辑该修订的管理员 ID
	SubmittedBy         uint  // 提交审核的管理员 ID
	PublishedRevisionID uint  // 当前对读者生效的修订 ID，0=未发布
}

// eligible 检查当前版本的独立审核人与公开发布边界。
func (s articleState) eligible(action model.ArticleAction, uid uint) bool {
	switch action {
	case model.ArticleActionApprove, model.ArticleActionReject:
		return uid != s.SubmittedBy && uid != s.EditedBy
	case model.ArticleActionPublish, model.ArticleActionPublishPublic:
		return action == s.publicationAction()
	default:
		return true
	}
}

// publicationAction 返回当前修订的阅读范围对应的发布权限和事件类型。
func (s articleState) publicationAction() model.ArticleAction {
	if s.Visibility == model.ArticleVisibilityPublic {
		return model.ArticleActionPublishPublic
	}
	return model.ArticleActionPublish
}

// ready 判断文章当前流程状态是否允许指定动作。
func (s articleState) ready(action model.ArticleAction) bool {
	switch action {
	case model.ArticleActionUpdate:
		return s.Status == model.ArticleStatusDraft || s.Status == model.ArticleStatusRejected || s.Status == model.ArticleStatusPublished || s.Status == model.ArticleStatusOffline
	case model.ArticleActionSubmit:
		return s.Status == model.ArticleStatusDraft
	case model.ArticleActionPublishImmediately:
		return s.Status == model.ArticleStatusDraft || s.Status == model.ArticleStatusPending
	case model.ArticleActionApprove, model.ArticleActionReject:
		return s.Status == model.ArticleStatusPending
	case model.ArticleActionPublish, model.ArticleActionPublishPublic:
		return s.Status == model.ArticleStatusApproved
	case model.ArticleActionUnpublish:
		return s.PublishedRevisionID != 0
	default:
		return false
	}
}

// operationRows 根据各个实际写接口求范围；对一页文章仅加载一次角色数据。
func operationRows(ctx context.Context, actor access.DataScopeInput, scopes access.RecordScopes, actions []model.ArticleAction) (map[model.ArticleAction]access.RecordRows, error) {
	rows := make(map[model.ArticleAction]access.RecordRows, len(actions))
	var enforcer *casbinx.CasbinEnforcer
	if !actor.IsSuperAdmin {
		var err error
		enforcer, err = casbinx.GetEnforcer()
		if err != nil {
			return nil, err
		}
	}
	subject := access.NewUserPermissionSyncService().UserKey(actor.UID)
	for _, action := range actions {
		route := actionRoutes[action]
		if enforcer != nil {
			ok, version, err := enforcer.EnforceContextVersion(ctx, subject, route, http.MethodPost)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			if err := access.CheckOperationVersion(ctx, version); err != nil {
				return nil, err
			}
		}
		rows[action] = scopes.Rows(access.WithPermissionOperation(ctx, http.MethodPost, route))
	}
	return rows, nil
}

// manageRow 承接管理查询的修订及展示字段，用于计算该行可执行的操作。
type manageRow struct {
	resources.ArticleListItem        // 管理列表可直接返回的文章字段
	RevisionID                uint   // 本次查询的修订 ID，可能是历史版本
	EditedBy                  uint   // 该修订的编辑人 ID
	SubmittedBy               uint   // 该修订的提交审核人 ID
	Content                   string // 指定修订的正文
}

// setActions 按流程状态、审核人与行权限生成当前修订可用的操作，历史修订返回空列表。
func (r *manageRow) setActions(grants map[model.ArticleAction]access.RecordRows, uid uint) {
	r.AllowedActions = []model.ArticleAction{}
	if r.RevisionID != r.CurrentRevisionID {
		return
	}
	state := articleState{Status: r.Status, Visibility: r.Visibility, EditedBy: r.EditedBy, SubmittedBy: r.SubmittedBy, PublishedRevisionID: r.PublishedRevisionID}
	for _, action := range articleActions {
		if !state.ready(action) || !state.eligible(action, uid) || !grants[action].Allows(r.DeptID, r.CreatedBy) {
			continue
		}
		if action == model.ArticleActionApprove && !grants[state.publicationAction()].Allows(r.DeptID, r.CreatedBy) {
			continue
		}
		r.AllowedActions = append(r.AllowedActions, action)
	}
}

// manageColumns 列出管理查询用于文章列表和动作判定的共同字段。
const manageColumns = "a.id, a.version, COALESCE(d.id,0) AS dept_id, COALESCE(d.name,'') AS dept_name, a.created_by, COALESCE(NULLIF(a.editor_type, 0), 1) AS editor_type, a.current_revision_id, a.published_revision_id, a.updated_at, r.id AS revision_id, r.title, r.summary, r.category_id, r.category, COALESCE(r.tags, JSON_ARRAY()) AS tags, r.visibility, r.status, r.submitted_by, r.edited_by"

// managementQuery 在可见范围内联查文章及修订，修订 ID 为零时选用当前编辑版本。
func managementQuery(db *gorm.DB, rows access.RecordRows, revisionID uint) *gorm.DB {
	q := db.Table("article AS a").Joins("LEFT JOIN department AS d ON d.id = a.dept_id AND d.deleted_at = 0")
	if revisionID != 0 {
		q = q.Joins("JOIN article_revision AS r ON r.article_id = a.id AND r.id = ?", revisionID)
	} else {
		q = q.Joins("JOIN article_revision AS r ON r.id = a.current_revision_id AND r.article_id = a.id")
	}
	// 归属部门删除后按未绑定计算当前数据权限，历史归属仍保存在文章记录中。
	if cond, args := rows.Condition("COALESCE(d.id,0)", "a.created_by"); cond != "" {
		q = q.Where(cond, args...)
	}
	return q
}

// filterArticles 将关键词、类目与标签筛选应用于已关联的文章修订。
func filterArticles(q *gorm.DB, params *form.ArticleReadList) *gorm.DB {
	if keyword := strings.TrimSpace(params.Keyword); keyword != "" {
		like := "%" + keyword + "%"
		q = q.Where("(r.title LIKE ? OR r.summary LIKE ?)", like, like)
	}
	if params.CategoryID != 0 {
		q = q.Where("r.category_id = ?", params.CategoryID)
	}
	if params.TagID != 0 {
		q = q.Where("JSON_CONTAINS(r.tags, JSON_OBJECT('id', CAST(? AS UNSIGNED)))", params.TagID)
	}
	if category := strings.TrimSpace(params.Category); category != "" {
		q = q.Where("r.category = ?", category)
	}
	return q
}

// pageBounds 规范化文章列表页码和每页条数，未配置默认条数时使用 10。
func pageBounds(p form.Paginate) (page, perPage int) {
	page, perPage = p.Page, p.PerPage
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = global.PerPage
	}
	if perPage < 1 {
		perPage = 10
	}
	return
}

// List 分页返回管理员可见的当前修订及逐篇可执行的操作。
func (s *Service) List(ctx context.Context, actor access.DataScopeInput, params *form.ArticleList) (*resources.Collection, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	scopes, err := access.NewDataScopeFilter().ResolveRecordScopes(ctx, actor)
	if err != nil {
		return nil, err
	}
	grants, err := operationRows(ctx, actor, scopes, articleActions)
	if err != nil {
		return nil, err
	}
	q := filterArticles(managementQuery(db.WithContext(ctx), scopes.Rows(ctx), 0), &params.ArticleReadList)
	if params.DeptID != 0 {
		q = q.Where("d.id = ?", params.DeptID)
	}
	if params.Status != nil {
		q = q.Where("r.status = ?", *params.Status)
	}
	var total int64
	if err = q.Count(&total).Error; err != nil {
		return nil, err
	}
	page, perPage := pageBounds(params.Paginate)
	var rows []manageRow
	if err = q.Select(manageColumns).Order("a.updated_at DESC, a.id DESC").Offset((page - 1) * perPage).Limit(perPage).Scan(&rows).Error; err != nil {
		return nil, err
	}
	items := make([]resources.ArticleListItem, len(rows))
	for i := range rows {
		rows[i].setActions(grants, actor.UID)
		items[i] = rows[i].ArticleListItem
	}
	return resources.ToRawCollection(page, perPage, total, items), nil
}

// Detail 读取指定修订的正文、受众和附件，并附上该文章的操作历史。
func (s *Service) Detail(ctx context.Context, actor access.DataScopeInput, id, revisionID uint) (*resources.ArticleDetail, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	scopes, err := access.NewDataScopeFilter().ResolveRecordScopes(ctx, actor)
	if err != nil {
		return nil, err
	}
	grants, err := operationRows(ctx, actor, scopes, articleActions)
	if err != nil {
		return nil, err
	}
	var row manageRow
	db = db.WithContext(ctx)
	err = managementQuery(db, scopes.Rows(ctx), revisionID).Where("a.id = ?", id).Select(manageColumns + ", r.content").Take(&row).Error
	if err != nil {
		return nil, notFound(err)
	}
	row.setActions(grants, actor.UID)
	result := &resources.ArticleDetail{ArticleListItem: row.ArticleListItem, RevisionID: row.RevisionID, Content: row.Content, ReaderDeptIDs: []uint{}, History: []resources.ArticleHistory{}}
	result.ReaderDeptIDs, err = activeArticleReaderDepartmentIDs(db, row.RevisionID)
	if err != nil {
		return nil, err
	}
	result.Attachments, err = revisionAttachments(db, row.RevisionID)
	if err != nil {
		return nil, err
	}
	err = db.Table("article_event AS ev").Select("ev.id, ev.revision_id, ev.action, ev.actor_id, COALESCE(NULLIF(u.nickname,''),u.username,'') AS actor_name, ev.reason, ev.created_at").
		Joins("LEFT JOIN admin_user AS u ON u.id = ev.actor_id AND u.deleted_at = 0").Where("ev.article_id = ?", id).Order("ev.id DESC").Scan(&result.History).Error
	return result, err
}

// DepartmentOptions 返回读者部门候选项，以及当前操作者可创建文章的归属部门。
func (s *Service) DepartmentOptions(ctx context.Context, actor access.DataScopeInput) (*resources.ArticleDepartments, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	scopes, err := access.NewDataScopeFilter().ResolveRecordScopes(ctx, actor)
	if err != nil {
		return nil, err
	}
	grants, err := operationRows(ctx, actor, scopes, []model.ArticleAction{model.ArticleActionCreate})
	if err != nil {
		return nil, err
	}
	opts := &resources.ArticleDepartments{OwnerDepartments: []resources.ArticleDepartmentOption{}, ReaderDepartments: []resources.ArticleDepartmentOption{}}
	var departments []struct {
		resources.ArticleDepartmentOption      // 可供选择的部门 ID 与名称
		Member                            bool // 操作者是否属于该部门
	}
	err = departmentQuery(db.WithContext(ctx), actor.UID).
		Select("department.id, department.name, (membership.uid IS NOT NULL) AS member").
		Order("department.sort DESC, department.id").Scan(&departments).Error
	if err != nil {
		return nil, err
	}
	for _, dept := range departments {
		opts.ReaderDepartments = append(opts.ReaderDepartments, dept.ArticleDepartmentOption)
		if grants[model.ArticleActionCreate].AllowsCreate(dept.ID, actor.UID, dept.Member) {
			opts.OwnerDepartments = append(opts.OwnerDepartments, dept.ArticleDepartmentOption)
		}
	}
	return opts, nil
}

// departmentQuery 查询部门并标记指定用户是否为该部门的成员。
func departmentQuery(db *gorm.DB, uid uint) *gorm.DB {
	return db.Model(&model.Department{}).
		Joins("LEFT JOIN admin_user_department_map AS membership ON membership.dept_id = department.id AND membership.uid = ?", uid)
}

// notFound 将数据库查无记录转换为资源不存在的业务错误。
func notFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return e.NewBusinessError(e.NotFound)
	}
	return err
}
