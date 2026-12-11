package service

import (
	"cmp"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/query_builder"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// FileReferenceService 管理业务对象与逻辑文件之间的引用关系。
type FileReferenceService struct {
	db *gorm.DB // 查找文件和业务引用时使用的数据库连接
}

// NewFileReferenceService 创建文件引用服务，可绑定到调用方当前事务。
func NewFileReferenceService(tx ...*gorm.DB) *FileReferenceService {
	var db *gorm.DB
	if len(tx) > 0 {
		db = tx[0]
	}
	return &FileReferenceService{db: db}
}

// LockAttachmentFilesByUUID 在调用方事务中定位并锁定可用附件，按请求顺序返回数据库记录。
// tx 可附加业务筛选条件。发现无效或重复附件时返回空结果，调用方应立即回滚事务并沿用本业务的错误。
func LockAttachmentFilesByUUID(tx *gorm.DB, uuids []string) ([]model.UploadFiles, error) {
	positions := make([]int, len(uuids))
	for i := range positions {
		positions[i] = i
	}
	// UUID 是十六进制，按不区分大小写的索引顺序定位，文件仍放回原请求位置。
	slices.SortFunc(positions, func(a, b int) int {
		return strings.Compare(strings.ToLower(uuids[a]), strings.ToLower(uuids[b]))
	})
	now := time.Now()
	var ids []uint
	isMySQL := tx.Dialector.Name() == "mysql"
	if isMySQL && len(positions) > 1 {
		var err error
		ids, err = findAttachmentFileIDsForShare(tx, uuids, positions)
		if err != nil || ids == nil {
			return nil, err
		}
		// 与目录变更、批量移动和删除沿用相同的文件主键顺序。
		slices.SortFunc(positions, func(a, b int) int { return cmp.Compare(ids[a], ids[b]) })
	}
	query := tx.Model(&model.UploadFiles{}).Clauses(clauseLockForUpdate()).
		Where("upload_status = ? AND storage_status = ?", model.UploadStatusUploaded, model.StorageStatusStored).
		Where("(expires_at IS NULL OR expires_at > ?)", now).Limit(1)
	switch {
	case ids != nil:
		query = query.Table("`upload_files` FORCE INDEX (`PRIMARY`)")
	case isMySQL:
		query = query.Table("`upload_files` FORCE INDEX (`idx_uuid`)")
	}
	query = query.Session(&gorm.Session{})
	files := make([]model.UploadFiles, len(uuids))
	seen := make(map[uint]bool, len(uuids))
	for _, pos := range positions {
		var file model.UploadFiles
		point := query.Where("uuid = ?", uuids[pos])
		if ids != nil {
			point = point.Where("id = ?", ids[pos])
		}
		result := point.Find(&file)
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected == 0 || seen[file.ID] {
			return nil, nil
		}
		seen[file.ID] = true
		files[pos] = file
	}
	return files, nil
}

// findAttachmentFileIDsForShare 用 UUID 唯一索引的覆盖当前读取得文件主键，按请求位置返回。
// 业务条件在后续主键读取时校验，避免定位阶段提前锁定文件主键或受外层旧快照影响。
func findAttachmentFileIDsForShare(tx *gorm.DB, uuids []string, positions []int) ([]uint, error) {
	query := tx.Session(&gorm.Session{NewDB: true}).Unscoped().Model(&model.UploadFiles{}).
		Table("`upload_files` FORCE INDEX (`idx_uuid`)").Clauses(clause.Locking{Strength: "SHARE"}).
		Select("id").Limit(1).Session(&gorm.Session{})
	ids := make([]uint, len(uuids))
	seen := make(map[uint]bool, len(uuids))
	for _, pos := range positions {
		var candidate struct {
			ID uint // UUID 唯一索引中保存的文件主键
		}
		result := query.Where("uuid = ?", uuids[pos]).Find(&candidate)
		if result.Error != nil {
			return nil, result.Error
		}
		// 缺失时立即结束，避免持有空查间隙锁再等同批其他文件。
		if result.RowsAffected == 0 || seen[candidate.ID] {
			return nil, nil
		}
		seen[candidate.ID] = true
		ids[pos] = candidate.ID
	}
	return ids, nil
}

// BindReference 从文件地址识别平台文件并绑定到指定业务对象。
func (s *FileReferenceService) BindReference(fileURL, ownerType string, ownerID uint, ownerField string) error {
	return s.ReplaceReference("", fileURL, ownerType, ownerID, ownerField)
}

// ReplaceReference 在同一事务中更换业务引用，先锁定待绑定的文件，再修改引用。
// 旧文件即使已删除也可释放引用。新地址不是平台文件时只释放已变更的旧引用。
func (s *FileReferenceService) ReplaceReference(oldURL, newURL, ownerType string, ownerID uint, ownerField string) error {
	bindUUID := ExtractFileUUID(newURL)
	if ownerType == "" || ownerID == 0 || ownerField == "" {
		bindUUID = ""
	}
	releaseOld := oldURL != newURL && ExtractFileUUID(oldURL) != ""
	if bindUUID == "" {
		if releaseOld {
			return s.ReleaseReference(oldURL, ownerType, ownerID, ownerField)
		}
		return nil
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return err
	}
	return access.RunInTransaction(db, func(tx *gorm.DB) error {
		var file model.UploadFiles
		if err := tx.Clauses(clauseLockForUpdate()).Where("uuid = ? AND deleted_at = 0", bindUUID).First(&file).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return e.NewBusinessError(e.NotFound)
			}
			return err
		}
		// 删除文件也先锁文件再检查引用。换绑不能先锁旧引用，再等待新文件。
		if releaseOld {
			if err := NewFileReferenceService(tx).ReleaseReference(oldURL, ownerType, ownerID, ownerField); err != nil {
				return err
			}
		}
		row := model.UploadFileReference{
			FileID: file.ID, UUID: file.UUID, OwnerType: ownerType, OwnerID: ownerID, OwnerField: ownerField,
		}
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "owner_type"}, {Name: "owner_id"}, {Name: "owner_field"}, {Name: "file_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"uuid", "updated_at"}),
		}).Create(&row).Error
	})
}

// ReleaseReference 释放指定业务对象对该文件地址的引用，调用方随后不得再请求文件行锁。
func (s *FileReferenceService) ReleaseReference(fileURL, ownerType string, ownerID uint, ownerField string) error {
	uuid := ExtractFileUUID(fileURL)
	if uuid == "" {
		return nil
	}
	db, err := s.dbOrDefault()
	if err != nil {
		return err
	}
	return db.Where("uuid = ? AND owner_type = ? AND owner_id = ? AND owner_field = ?", uuid, ownerType, ownerID, ownerField).Delete(&model.UploadFileReference{}).Error
}

// ReleaseReferencesByOwner 批量释放业务对象的文件引用，调用方随后不得再请求文件行锁。
func (s *FileReferenceService) ReleaseReferencesByOwner(ownerType string, ownerID uint, ownerField string) error {
	db, err := s.dbOrDefault()
	if err != nil {
		return err
	}
	query := db.Where("owner_type = ? AND owner_id = ?", ownerType, ownerID)
	if ownerField != "" {
		query = query.Where("owner_field = ?", ownerField)
	}
	return query.Delete(&model.UploadFileReference{}).Error
}

// HasActiveReferences 判断指定文件是否仍有有效的业务引用。
func (s *FileReferenceService) HasActiveReferences(fileID uint) (bool, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return false, err
	}
	var count int64
	if err := db.Model(&model.UploadFileReference{}).Where("file_id = ?", fileID).Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// List 按文件标识和业务引用方条件分页查询文件引用。
func (s *FileReferenceService) List(params *form.FileReferenceList) (*resources.Collection, error) {
	query := buildFileReferenceListQuery(params)
	condition, args := query.Build()
	modelRef := model.NewUploadFileReference()
	if s.db != nil {
		modelRef.SetDB(s.db)
	}
	transformer := resources.NewFileReferenceTransformer()
	total, rows, err := model.ListPageE(modelRef, params.Page, params.PerPage, condition, args, model.ListOptionalParams{OrderBy: "created_at DESC, id DESC"})
	if err != nil {
		return nil, err
	}
	return transformer.ToCollection(params.Page, params.PerPage, total, rows), nil
}

// buildFileReferenceListQuery 根据文件和引用方筛选参数构造文件引用查询条件。
func buildFileReferenceListQuery(params *form.FileReferenceList) *query_builder.QueryBuilder {
	if params == nil {
		return query_builder.New()
	}
	fileID := referenceListFileID(params)
	query := query_builder.New().
		AddEq("uuid", params.UUID).
		AddEq("owner_type", params.OwnerType).
		AddEq("owner_field", params.OwnerField)
	if fileID > 0 {
		query.AddEq("file_id", fileID)
	}
	if params.OwnerID > 0 {
		query.AddEq("owner_id", params.OwnerID)
	}
	return query
}

// referenceListFileID 解析文件引用查询的文件 ID，优先使用 file_id，兼容旧参数 id。
func referenceListFileID(params *form.FileReferenceList) uint {
	if params == nil {
		return 0
	}
	if params.FileID > 0 {
		return params.FileID
	}
	return params.ID
}

// ReferencesByFileID 列出指定文件关联的业务引用。
func (s *FileReferenceService) ReferencesByFileID(fileID uint) ([]*model.UploadFileReference, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	var rows []*model.UploadFileReference
	err = db.Where("file_id = ?", fileID).Order("created_at DESC, id DESC").Find(&rows).Error
	return rows, err
}

// ReferencesByFileIDs 批量查询文件引用，并按文件 ID 分组。
func (s *FileReferenceService) ReferencesByFileIDs(fileIDs []uint) (map[uint][]*model.UploadFileReference, error) {
	db, err := s.dbOrDefault()
	if err != nil {
		return nil, err
	}
	result := make(map[uint][]*model.UploadFileReference)
	if len(fileIDs) == 0 {
		return result, nil
	}
	var rows []*model.UploadFileReference
	if err := db.Where("file_id IN ?", fileIDs).Order("created_at DESC, id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		result[row.FileID] = append(result[row.FileID], row)
	}
	return result, nil
}

// ExtractFileUUID 从平台文件访问地址中提取文件 UUID。
func ExtractFileUUID(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err == nil && parsed.Path != "" {
		raw = parsed.Path
	}
	parts := strings.Split(strings.TrimRight(raw, "/"), "/")
	if len(parts) == 0 {
		return ""
	}
	uuid := parts[len(parts)-1]
	if len(uuid) != 32 {
		return ""
	}
	return uuid
}

// dbOrDefault 获取文件引用服务绑定的数据库连接，未绑定时使用默认连接。
func (s *FileReferenceService) dbOrDefault() (*gorm.DB, error) {
	if s.db != nil {
		return s.db, nil
	}
	return model.GetDB()
}
