package workorder

import (
	"context"
	"io"
	"mime/multipart"
	"time"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
)

// fileOwner 标记每次提交独有的附件快照。
const fileOwner = "work_order_submission"

// fileField 表示申请表中的附件字段。
const fileField = "attachments"

// UploadAttachment 为申请人保存私有的待关联附件。
func UploadAttachment(ctx context.Context, uid uint, header *multipart.FileHeader) (*resources.ArticleAttachment, error) {
	f, err := service.NewFileResourceService().UploadPrivateAttachment(ctx, uid, "work_order", header)
	if err != nil {
		return nil, err
	}
	return &resources.ArticleAttachment{UUID: f.UUID, Name: f.DisplayName, MimeType: f.MimeType, Size: f.Size}, nil
}

// bindAttachments 保存申请人自有的私有文件；重提时可保留同一工单历史快照中的附件。
func bindAttachments(tx *gorm.DB, uid uint, order *model.WorkOrder, eventID uint, uuids []string) error {
	if len(uuids) == 0 {
		return nil
	}
	query := tx.Where("is_public = 0")
	if order.Round > 1 {
		references := tx.Table("upload_file_references ref").Select("ref.file_id").
			Joins("JOIN work_order_event ev ON ev.id = ref.owner_id").
			Where("ev.order_id = ? AND ev.id <> ? AND ref.owner_type = ? AND ref.owner_field = ?", order.ID, eventID, fileOwner, fileField)
		query = query.Where("(uid = ? OR id IN (?))", uid, references)
	} else {
		query = query.Where("uid = ?", uid)
	}
	files, err := service.LockAttachmentFilesByUUID(query, uuids)
	if err != nil {
		return err
	}
	if len(files) != len(uuids) {
		if uid != order.ApplicantID {
			return invalid("附件必须为当前申请人自有的有效私有文件或本工单已关联的附件")
		}
		return invalid("附件必须是申请人自己的有效私有文件")
	}
	refs := make([]model.UploadFileReference, 0, len(files))
	for _, file := range files {
		refs = append(refs, model.UploadFileReference{FileID: file.ID, UUID: file.UUID, OwnerType: fileOwner, OwnerID: eventID, OwnerField: fileField})
	}
	return tx.Create(&refs).Error
}

// attachments 批量获取所属提交事件及其可用附件，避免不同申请通过 UUID 互访。
func attachments(db *gorm.DB, id uint) (map[uint][]resources.ArticleAttachment, error) {
	var rows []resources.ArticleAttachment
	err := db.Table("upload_file_references fref").Joins("JOIN work_order_event ev ON ev.id=fref.owner_id").
		Joins("JOIN upload_files f ON f.id=fref.file_id AND f.deleted_at=0").
		Where("ev.order_id=? AND fref.owner_type=? AND fref.owner_field=? AND f.is_public=0 AND f.upload_status=? AND f.storage_status=? AND (f.expires_at IS NULL OR f.expires_at>?)", id, fileOwner, fileField, model.UploadStatusUploaded, model.StorageStatusStored, time.Now()).
		Select("f.uuid,COALESCE(NULLIF(f.display_name,''),f.origin_name) AS name,f.mime_type,f.size,ev.id AS revision_id").Order("fref.id").Scan(&rows).Error
	result := make(map[uint][]resources.ArticleAttachment)
	for _, row := range rows {
		result[row.RevisionID] = append(result[row.RevisionID], row)
	}
	return result, err
}

// Attachment 在每次下载时核对该单的当前访问资格，再打开对应提交事件的文件引用。
func (s *Service) Attachment(ctx context.Context, actor access.DataScopeInput, id uint, uuid string) (io.ReadCloser, *resources.ArticleAttachment, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, nil, err
	}
	db = db.WithContext(ctx)
	if _, err := readRow(db, actor, id); err != nil {
		return nil, nil, err
	}
	files, err := attachments(db, id)
	if err != nil {
		return nil, nil, err
	}
	for _, group := range files {
		for _, f := range group {
			if f.UUID == uuid {
				stream, err := service.NewFileReferenceService().Open(ctx, fileOwner, f.RevisionID, fileField, uuid)
				return stream, &f, err
			}
		}
	}
	return nil, nil, e.NewBusinessError(e.NotFound)
}
