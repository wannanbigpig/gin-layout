package service

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io/fs"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	pkgErrors "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

const (
	officeTestXLSXMIME = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	officeTestDOCXMIME = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
)

// TestFileResourceOfficeUploadsKeepVerifiedMetadata 验证本地、直传和分片上传的 Word、Excel 文件按实际内容保存类型，响应与落库结果一致。
func TestFileResourceOfficeUploadsKeepVerifiedMetadata(t *testing.T) {
	for _, mode := range []string{"direct", "multipart", "local"} {
		for _, document := range []struct {
			ext      string
			mimeType string
			fileType uint8
		}{
			{ext: ".xlsx", mimeType: officeTestXLSXMIME, fileType: model.FileTypeExcel},
			{ext: ".docx", mimeType: officeTestDOCXMIME, fileType: model.FileTypeWord},
		} {
			for _, declaration := range []struct{ name, mimeType string }{
				{name: "canonical", mimeType: document.mimeType},
				{name: "case_and_parameter", mimeType: strings.ToUpper(document.mimeType) + "; charset=binary"},
				{name: "octet_stream", mimeType: "application/octet-stream"},
			} {
				t.Run(mode+"/"+document.ext[1:]+"/"+declaration.name, func(t *testing.T) {
					content := newOfficeUploadFixture(t, document.ext)
					db, result, token, err := uploadOfficeTestFile(t, mode, "report"+document.ext, declaration.mimeType, content)
					if err != nil {
						t.Fatalf("upload genuine Office document: %v", err)
					}
					if result == nil || result.ID == 0 {
						t.Fatalf("missing uploaded resource: %#v", result)
					}
					if result.MimeType != document.mimeType || result.Ext != document.ext || result.FileType != document.fileType {
						t.Errorf("resource metadata = %q/%q/%d, want %q/%q/%d", result.MimeType, result.Ext, result.FileType, document.mimeType, document.ext, document.fileType)
					}
					var stored model.UploadFiles
					if err := db.First(&stored, result.ID).Error; err != nil {
						t.Fatalf("read uploaded file: %v", err)
					}
					if stored.MimeType != document.mimeType || stored.Ext != document.ext || stored.FileType != document.fileType {
						t.Errorf("stored metadata = %q/%q/%d, want %q/%q/%d", stored.MimeType, stored.Ext, stored.FileType, document.mimeType, document.ext, document.fileType)
					}
					if stored.Size != uint(len(content)) || stored.Hash != testSHA256(content) {
						t.Errorf("stored content identity differs: size=%d hash=%s", stored.Size, stored.Hash)
					}
					var object model.UploadFileObject
					if err := db.First(&object, stored.FileObjectID).Error; err != nil {
						t.Fatalf("read uploaded object: %v", err)
					}
					if object.MimeType != document.mimeType {
						t.Errorf("physical object MIME = %q, want %q", object.MimeType, document.mimeType)
					}
					if token != "" {
						var session model.UploadSession
						if err := db.Where("complete_token_hash = ?", uploadCompleteTokenHash(token)).First(&session).Error; err != nil {
							t.Fatalf("read upload session: %v", err)
						}
						if session.Status != model.UploadSessionStatusCompleted || session.FileID != result.ID {
							t.Errorf("upload session not completed for file %d: status=%d file_id=%d", result.ID, session.Status, session.FileID)
						}
					}
				})
			}
		}
	}
}

// TestFileResourceOfficeUploadsRejectDisguisedArchives 验证各上传入口拒绝内容与 Office 类型不符的文件，且不创建文件或对象记录。
func TestFileResourceOfficeUploadsRejectDisguisedArchives(t *testing.T) {
	xlsx := newOfficeUploadFixture(t, ".xlsx")
	ordinaryZIP := newOfficeTestArchive(t, []officeTestArchiveMember{{
		name: "readme.txt",
		body: "This is an ordinary ZIP archive.",
	}})
	for _, mode := range []string{"direct", "multipart", "local"} {
		for _, test := range []struct {
			name, filename, mimeType string
			content                  []byte
		}{
			{
				name:     "zip_renamed_xlsx",
				filename: "report.xlsx",
				mimeType: "application/octet-stream",
				content:  ordinaryZIP,
			},
			{
				name:     "zip_declared_xlsx",
				filename: "report.xlsx",
				mimeType: officeTestXLSXMIME,
				content:  ordinaryZIP,
			},
			{
				name:     "zip_declared_docx",
				filename: "report.docx",
				mimeType: officeTestDOCXMIME,
				content:  ordinaryZIP,
			},
			{
				name:     "xlsx_declared_docx",
				filename: "report.docx",
				mimeType: officeTestDOCXMIME,
				content:  xlsx,
			},
			{
				name:     "xlsx_mime_mismatch",
				filename: "report.xlsx",
				mimeType: officeTestDOCXMIME,
				content:  xlsx,
			},
			{
				name:     "xlsx_extension_mismatch",
				filename: "report.docx",
				mimeType: "application/octet-stream",
				content:  xlsx,
			},
			{
				name:     "unknown_binary_declared_xlsx",
				filename: "report.xlsx",
				mimeType: officeTestXLSXMIME,
				content:  bytes.Repeat([]byte{0, 1, 2, 3, 255}, 200),
			},
		} {
			t.Run(mode+"/"+test.name, func(t *testing.T) {
				db, _, token, err := uploadOfficeTestFile(t, mode, test.filename, test.mimeType, test.content)
				if err == nil {
					t.Error("expected disguised or mismatched Office upload to be rejected")
				}
				assertOfficeUploadHasNoRecords(t, db)
				if token != "" {
					var session model.UploadSession
					if err := db.Where("complete_token_hash = ?", uploadCompleteTokenHash(token)).First(&session).Error; err != nil {
						t.Fatalf("read rejected upload session: %v", err)
					}
					if session.Status != model.UploadSessionStatusPending && session.Status != model.UploadSessionStatusExpired {
						t.Errorf("rejected upload left session in status %q", session.Status)
					}
				}
			})
		}
	}
}

// TestFileResourceOfficeUploadRevalidatesFinalObject 验证直传的最终对象被替换为普通 ZIP 时，重新校验会阻止文件登记。
func TestFileResourceOfficeUploadRevalidatesFinalObject(t *testing.T) {
	db := newFileResourceSQLiteDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get test database: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	content := newOfficeUploadFixture(t, ".xlsx")
	ordinaryZIP := newOfficeTestArchive(t, []officeTestArchiveMember{{
		name: "readme.txt",
		body: "Replaced final object.",
	}})
	var finalObjectKey string
	finalObjectRead := false
	driver := fakeFileResourceDriver{
		name: model.StorageDriverAliyunOSS,
		onPut: func(_, objectKey string) {
			finalObjectKey = objectKey
		},
		openFunc: func(_, objectKey string) ([]byte, error) {
			if finalObjectKey != "" && objectKey == finalObjectKey {
				finalObjectRead = true
				return ordinaryZIP, nil
			}
			return content, nil
		},
	}
	service := newOfficeUploadService(db, driver)
	credential, err := service.UploadCredential(&form.FileUploadCredential{
		OriginName: "report.xlsx",
		Size:       int64(len(content)),
		Hash:       testSHA256(content),
		MimeType:   officeTestXLSXMIME,
		IsPublic:   global.Yes,
	}, 7)
	if err != nil {
		t.Fatalf("create direct upload credential: %v", err)
	}
	_, err = service.CompleteDirectUpload(&form.FileUploadComplete{
		CompleteToken: credential.CompleteToken,
		IsPublic:      global.Yes,
	}, 7)
	if err == nil {
		t.Error("expected replacement of the final Office object with ordinary ZIP to fail")
	}
	if !finalObjectRead {
		t.Error("upload did not reach final-object content revalidation")
	}
	assertOfficeUploadHasNoRecords(t, db)
}

// TestOfficeSniffReadBoundaries 验证读取中断、文件超限和请求取消时，Office 内容校验返回相应错误并清理临时文件。
func TestOfficeSniffReadBoundaries(t *testing.T) {
	const officeMIME = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	for _, scenario := range []string{"read failure after header", "configured size limit", "canceled context"} {
		t.Run(scenario, func(t *testing.T) {
			tempDir := t.TempDir()
			t.Setenv("TMPDIR", tempDir)
			content := make([]byte, (1<<20)+1)
			copy(content, "PK\x03\x04")
			readErr := errors.New("object stream interrupted")
			driver := fakeFileResourceDriver{name: model.StorageDriverAliyunOSS, content: content}
			ctx := context.Background()
			if scenario == "read failure after header" {
				driver.readErr = readErr
			}
			if scenario == "canceled context" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			svc := NewFileResourceServiceWithDeps(FileResourceServiceDeps{
				StorageDriverResolver: func(context.Context, string) (filestorage.Driver, filestorage.Config, error) {
					return driver, filestorage.Config{MaxFileSizeMB: 1}, nil
				},
			})
			_, valid, err := svc.sniffAndValidateMimeType(ctx, driver.name, "assets", "report.xlsx", officeMIME)
			if valid || err == nil {
				t.Fatalf("expected failed Office sniff, got valid=%v err=%v", valid, err)
			}
			switch scenario {
			case "read failure after header":
				if !errors.Is(err, readErr) {
					t.Fatalf("lost storage read error: %v", err)
				}
			case "configured size limit":
				var businessErr *pkgErrors.BusinessError
				if !errors.As(err, &businessErr) || businessErr.GetCode() != pkgErrors.FileTooLarge {
					t.Fatalf("expected FileTooLarge, got %v", err)
				}
			case "canceled context":
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("lost cancellation: %v", err)
				}
			}
			files, err := os.ReadDir(tempDir)
			if err != nil {
				t.Fatal(err)
			}
			if len(files) != 0 {
				t.Fatalf("temporary Office spool was not removed: files=%v", files)
			}
		})
	}
}

func assertOfficeUploadHasNoRecords(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, table := range []string{"upload_files", "upload_file_objects"} {
		var count int64
		if err := db.Table(table).Count(&count).Error; err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 0 {
			t.Errorf("rejected upload created %d rows in %s", count, table)
		}
	}
}

func uploadOfficeTestFile(t *testing.T, mode, filename, declaredMIME string, content []byte) (*gorm.DB, *resources.FileResourceResources, string, error) {
	t.Helper()
	db := newFileResourceSQLiteDB(t)
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("get test database: %v", err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if mode == "local" {
		previousBasePath := config.Config.BasePath
		config.Config.BasePath = t.TempDir()
		t.Cleanup(func() { config.Config.BasePath = previousBasePath })
		header := newMultipartFileHeader(t, filename, content)
		header.Header.Set("Content-Type", declaredMIME)
		batch, err := newLocalUploadTestService(db).UploadLocal([]*multipart.FileHeader{header}, &form.FileLocalUpload{IsPublic: global.Yes}, 7)
		if err != nil {
			if walkErr := filepath.WalkDir(config.Config.BasePath, func(path string, entry fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				if !entry.IsDir() {
					t.Errorf("rejected local upload left a file on disk: %s", path)
				}
				return nil
			}); walkErr != nil {
				t.Fatalf("check rejected local upload cleanup: %v", walkErr)
			}
			return db, nil, "", err
		}
		if batch == nil || len(batch.Items) != 1 || batch.Success != 1 || batch.Failed != 0 {
			t.Fatalf("unexpected local upload batch: %#v", batch)
		}
		return db, batch.Items[0], "", nil
	}

	driver := fakeFileResourceDriver{name: model.StorageDriverAliyunOSS, content: content}
	service := newOfficeUploadService(db, driver)
	if mode == "direct" {
		credential, err := service.UploadCredential(&form.FileUploadCredential{
			OriginName: filename,
			Size:       int64(len(content)),
			Hash:       testSHA256(content),
			MimeType:   declaredMIME,
			IsPublic:   global.Yes,
		}, 7)
		if err != nil {
			return db, nil, "", err
		}
		result, err := service.CompleteDirectUpload(&form.FileUploadComplete{
			CompleteToken: credential.CompleteToken,
			OriginName:    filename,
			MimeType:      declaredMIME,
			IsPublic:      global.Yes,
		}, 7)
		return db, result, credential.CompleteToken, err
	}
	if mode != "multipart" {
		t.Fatalf("unknown upload mode %q", mode)
	}
	init, err := service.MultipartInit(&form.FileMultipartInit{
		OriginName: filename,
		Size:       int64(len(content)),
		Hash:       testSHA256(content),
		MimeType:   declaredMIME,
		IsPublic:   global.Yes,
		PartCount:  1,
	}, 7)
	if err != nil {
		return db, nil, "", err
	}
	result, err := service.MultipartComplete(&form.FileMultipartComplete{
		CompleteToken: init.CompleteToken,
		OriginName:    filename,
		MimeType:      declaredMIME,
		IsPublic:      global.Yes,
		Parts:         []form.MultipartCompletePart{{PartNumber: 1, ETag: "office-part"}},
	}, 7)
	return db, result, init.CompleteToken, err
}

func newOfficeUploadService(db *gorm.DB, driver fakeFileResourceDriver) *FileResourceService {
	cfg := filestorage.DefaultConfig()
	cfg.AliyunOSS.Bucket = "office-test"
	return NewFileResourceServiceWithDeps(FileResourceServiceDeps{
		DB: db,
		ActiveStorageResolver: func(context.Context) (filestorage.Driver, filestorage.Config, string, error) {
			return driver, cfg, model.StorageDriverAliyunOSS, nil
		},
		StorageDriverResolver: func(context.Context, string) (filestorage.Driver, filestorage.Config, error) {
			return driver, cfg, nil
		},
	})
}

type officeTestArchiveMember struct{ name, body string }

func newOfficeUploadFixture(t *testing.T, ext string) []byte {
	t.Helper()
	// 最小 OOXML 包包含内容类型、包级关系及关系指向的真实主文档。
	const contentTypesStart = `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/>`
	const relationshipStart = `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="`
	switch ext {
	case ".xlsx":
		return newOfficeTestArchive(t, []officeTestArchiveMember{
			{
				name: "[Content_Types].xml",
				body: contentTypesStart + `<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>`,
			},
			{name: "_rels/.rels", body: relationshipStart + `xl/workbook.xml"/></Relationships>`},
			{
				name: "xl/workbook.xml",
				body: `<?xml version="1.0" encoding="UTF-8"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Sheet1" sheetId="1" r:id="rId1"/></sheets></workbook>`,
			},
			{
				name: "xl/_rels/workbook.xml.rels",
				body: `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`,
			},
			{
				name: "xl/worksheets/sheet1.xml",
				body: `<?xml version="1.0" encoding="UTF-8"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>Office upload test</t></is></c></row></sheetData></worksheet>`,
			},
		})
	case ".docx":
		return newOfficeTestArchive(t, []officeTestArchiveMember{
			{
				name: "[Content_Types].xml",
				body: contentTypesStart + `<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
			},
			{name: "_rels/.rels", body: relationshipStart + `word/document.xml"/></Relationships>`},
			{
				name: "word/document.xml",
				body: `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Office upload test</w:t></w:r></w:p><w:sectPr/></w:body></w:document>`,
			},
		})
	default:
		t.Fatalf("unsupported Office fixture extension %q", ext)
		return nil
	}
}

func newOfficeTestArchive(t *testing.T, members []officeTestArchiveMember) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, member := range members {
		entry, err := writer.Create(member.name)
		if err != nil {
			t.Fatalf("create ZIP entry %q: %v", member.name, err)
		}
		if _, err := entry.Write([]byte(member.body)); err != nil {
			t.Fatalf("write ZIP entry %q: %v", member.name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("finish ZIP fixture: %v", err)
	}
	return buffer.Bytes()
}
