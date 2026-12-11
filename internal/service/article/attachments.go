package article

import (
	"context"
	"io"
	"mime/multipart"
	"time"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
)

// revisionOwner 标记文件引用归属文章修订，而非整篇文章。
const revisionOwner = "article_revision"

// attachmentField 区分修订记录中用来绑定附件的业务字段。
const attachmentField = "attachments"

// replaceRevisionAttachments 为新修订写入附件引用，允许使用本人文件、公开文件及上一修订已获准使用的文件。
func replaceRevisionAttachments(tx *gorm.DB, actor access.DataScopeInput, previousRevisionID, revisionID uint, uuids []string) error {
	if len(uuids) == 0 {
		return nil
	}
	files, err := service.LockAttachmentFilesByUUID(tx, uuids)
	if err != nil {
		return err
	}
	if len(files) != len(uuids) {
		return e.NewBusinessError(e.InvalidParameter, "附件重复、不可用或已过期")
	}
	var previous []string
	if previousRevisionID != 0 {
		err = tx.Model(&model.UploadFileReference{}).Where("owner_type = ? AND owner_id = ? AND owner_field = ? AND uuid IN ?", revisionOwner, previousRevisionID, attachmentField, uuids).Pluck("uuid", &previous).Error
		if err != nil {
			return err
		}
	}
	original := make(map[string]bool, len(previous))
	for _, uuid := range previous {
		original[uuid] = true
	}
	refs := make([]model.UploadFileReference, 0, len(files))
	for _, file := range files {
		if file.IsPublic != global.Yes && file.UID != actor.UID && !original[file.UUID] {
			return e.NewBusinessError(e.FileAccessDenied)
		}
		refs = append(refs, model.UploadFileReference{FileID: file.ID, UUID: file.UUID, OwnerType: revisionOwner, OwnerID: revisionID, OwnerField: attachmentField})
	}
	return tx.Create(&refs).Error
}

// revisionAttachments 按引用顺序读取指定修订仍可访问的附件。
func revisionAttachments(tx *gorm.DB, revisionID uint) ([]resources.ArticleAttachment, error) {
	rows := make([]resources.ArticleAttachment, 0)
	err := tx.Table("upload_file_references AS ref").
		Joins("JOIN upload_files AS f ON f.id = ref.file_id AND f.deleted_at = 0").
		Where("ref.owner_type = ? AND ref.owner_field = ? AND ref.owner_id = ?", revisionOwner, attachmentField, revisionID).
		Where("f.storage_status = ? AND f.upload_status = ? AND (f.expires_at IS NULL OR f.expires_at > ?)", model.StorageStatusStored, model.UploadStatusUploaded, time.Now()).
		Select("f.uuid, COALESCE(NULLIF(f.display_name, ''), f.origin_name) AS name, f.mime_type, f.size, ref.owner_id AS revision_id").Order("ref.id").Scan(&rows).Error
	return rows, err
}

// OpenAttachment 只打开该请求有权阅读的版本所列的附件。
func OpenAttachment(ctx context.Context, allowed []resources.ArticleAttachment, uuid string) (io.ReadCloser, *resources.ArticleAttachment, error) {
	for i := range allowed {
		if allowed[i].UUID == uuid {
			file := &allowed[i]
			reader, err := service.NewFileReferenceService().Open(ctx, revisionOwner, file.RevisionID, attachmentField, uuid)
			return reader, file, err
		}
	}
	return nil, nil, e.NewBusinessError(e.NotFound)
}

// UploadAttachment 为稿件创建私有文件，保存修订时再建立引用。
func UploadAttachment(ctx context.Context, uid uint, header *multipart.FileHeader) (*resources.ArticleAttachment, error) {
	file, err := service.NewFileResourceService().UploadPrivateAttachment(ctx, uid, "article", header)
	if err != nil {
		return nil, err
	}
	return &resources.ArticleAttachment{UUID: file.UUID, Name: file.DisplayName, MimeType: file.MimeType, Size: file.Size}, nil
}
