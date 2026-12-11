package admin_v1

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/global"
	pkgErrors "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
)

// TestFileResourceController_MultipartInitLocalDriverUnsupported 验证本地存储拒绝分片上传初始化时返回 HTTP 400 和对应业务码。
func TestFileResourceController_MultipartInitLocalDriverUnsupported(t *testing.T) {
	initControllerAuthTest(t)
	previous := newFileMultipartInitService
	newFileMultipartInitService = func() *service.FileResourceService {
		return service.NewFileResourceServiceWithDeps(service.FileResourceServiceDeps{
			ActiveStorageResolver: func(context.Context) (filestorage.Driver, filestorage.Config, string, error) {
				cfg := filestorage.DefaultConfig()
				return filestorage.NewLocalDriver(cfg.Local, t.TempDir(), t.TempDir()), cfg, "local", nil
			},
		})
	}
	t.Cleanup(func() { newFileMultipartInitService = previous })
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)

	// 构造分片上传初始化的参数
	body := map[string]any{
		"hash":        "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		"origin_name": "test.txt",
		"size":        1024,
	}

	jsonBytes, _ := json.Marshal(body)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/admin/v1/system/file/upload/multipart/init", bytes.NewBuffer(jsonBytes))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set(global.ContextKeyRequestStartTime, time.Now())
	ctx.Set(global.ContextKeyRequestID, "test-multipart-init-request-id")

	// 调用控制器
	FileResourceController{}.MultipartInit(ctx)

	// 业务规则失败（本地驱动不支持分片）走 InferHTTPStatus fallback → 400。
	// 前端 `SILENT_BUSINESS_CODES = [11011]` 会静默该 code 的提示，但 HTTP 状态
	// 仍要落到 4xx，确保网关/审计/Network 能看见这次失败。
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected http status 400, got %d", recorder.Code)
	}

	var resp struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to unmarshal response: %v", err)
	}

	// 期望是 LocalStorageMultipartUnsupported (11011) 业务错误码
	if resp.Code != pkgErrors.LocalStorageMultipartUnsupported {
		t.Fatalf("expected code %d, got %d. Response: %s", pkgErrors.LocalStorageMultipartUnsupported, resp.Code, recorder.Body.String())
	}
}

// TestFileAuditMutationControllersUseTransactionalWrappers 验证修改或移动文件和目录时调用带审计的事务方法，并记录相应操作名称。
func TestFileAuditMutationControllersUseTransactionalWrappers(t *testing.T) {
	initControllerAuthTest(t)
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name       string
		path       string
		body       map[string]any
		invoke     func(FileResourceController, *gin.Context)
		wantCalled string
		wantAction string
	}{
		{
			name:       "update file",
			path:       "/admin/v1/system/file/update",
			body:       map[string]any{"id": 11, "origin_name": "new.txt"},
			invoke:     func(controller FileResourceController, ctx *gin.Context) { controller.Update(ctx) },
			wantCalled: "update_file",
			wantAction: "update_file",
		},
		{
			name:       "update folder",
			path:       "/admin/v1/system/file/folder/update",
			body:       map[string]any{"id": 12, "name": "new-folder"},
			invoke:     func(controller FileResourceController, ctx *gin.Context) { controller.FolderUpdate(ctx) },
			wantCalled: "update_folder",
			wantAction: "update_file_folder",
		},
		{
			name:       "move folder",
			path:       "/admin/v1/system/file/folder/move",
			body:       map[string]any{"id": 13, "parent_id": 2},
			invoke:     func(controller FileResourceController, ctx *gin.Context) { controller.FolderMove(ctx) },
			wantCalled: "move_folder",
			wantAction: "move_file_folder",
		},
		{
			name:       "move files",
			path:       "/admin/v1/system/file/move",
			body:       map[string]any{"ids": []uint{14}, "folder_id": 2},
			invoke:     func(controller FileResourceController, ctx *gin.Context) { controller.Move(ctx) },
			wantCalled: "move_files",
			wantAction: "move_files",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fake := &fakeFileAuditMutationService{}
			previous := newFileAuditMutationService
			newFileAuditMutationService = func() fileAuditMutationService { return fake }
			t.Cleanup(func() { newFileAuditMutationService = previous })

			body, err := json.Marshal(test.body)
			if err != nil {
				t.Fatalf("marshal request: %v", err)
			}
			recorder := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(recorder)
			ctx.Request = httptest.NewRequest(http.MethodPost, test.path, bytes.NewReader(body))
			ctx.Request.Header.Set("Content-Type", "application/json")
			ctx.Set(global.ContextKeyUID, uint(9))
			ctx.Set(global.ContextKeyRequestStartTime, time.Now())

			test.invoke(FileResourceController{}, ctx)
			if recorder.Code != http.StatusOK {
				t.Fatalf("expected status 200, got %d: %s", recorder.Code, recorder.Body.String())
			}
			if fake.called != test.wantCalled {
				t.Fatalf("called wrapper = %q, want %q", fake.called, test.wantCalled)
			}
			raw, exists := ctx.Get(global.ContextKeyAuditChangeDiff)
			if !exists || !strings.Contains(raw.(string), `"action":"`+test.wantAction+`"`) {
				t.Fatalf("missing audit action %q in %v", test.wantAction, raw)
			}
		})
	}
}

// TestFileAuditMutationControllerDoesNotWriteDiffOnFailure 验证更新文件时获取审计快照失败会返回 HTTP 500，且不写入审计差异。
func TestFileAuditMutationControllerDoesNotWriteDiffOnFailure(t *testing.T) {
	initControllerAuthTest(t)
	gin.SetMode(gin.TestMode)
	fake := &fakeFileAuditMutationService{err: errors.New("snapshot failed")}
	previous := newFileAuditMutationService
	newFileAuditMutationService = func() fileAuditMutationService { return fake }
	t.Cleanup(func() { newFileAuditMutationService = previous })

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(http.MethodPost, "/admin/v1/system/file/update", strings.NewReader(`{"id":11,"origin_name":"new.txt"}`))
	ctx.Request.Header.Set("Content-Type", "application/json")
	ctx.Set(global.ContextKeyRequestStartTime, time.Now())

	FileResourceController{}.Update(ctx)
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("expected status 500, got %d: %s", recorder.Code, recorder.Body.String())
	}
	if _, exists := ctx.Get(global.ContextKeyAuditChangeDiff); exists {
		t.Fatal("failed mutation must not write audit diff")
	}
}

type fakeFileAuditMutationService struct {
	called string
	err    error
}

func (f *fakeFileAuditMutationService) UpdateFileWithAudit(params *form.FileUpdate) (any, service.FileAuditDiff[[]service.FileAuditSnapshot], error) {
	f.called = "update_file"
	diff := service.FileAuditDiff[[]service.FileAuditSnapshot]{
		Before: []service.FileAuditSnapshot{{ID: params.ID, OriginName: "old.txt"}},
		After:  []service.FileAuditSnapshot{{ID: params.ID, OriginName: params.OriginName}},
	}
	return map[string]any{"id": params.ID}, diff, f.err
}

func (f *fakeFileAuditMutationService) UpdateFolderWithAudit(params *form.FileFolderUpdate, _ uint) (*resources.FileFolderResources, service.FileAuditDiff[*service.FileFolderAuditSnapshot], error) {
	f.called = "update_folder"
	diff := service.FileAuditDiff[*service.FileFolderAuditSnapshot]{
		Before: &service.FileFolderAuditSnapshot{ID: params.ID, Name: "old-folder"},
		After:  &service.FileFolderAuditSnapshot{ID: params.ID, Name: params.Name},
	}
	return &resources.FileFolderResources{ID: params.ID}, diff, f.err
}

func (f *fakeFileAuditMutationService) MoveFolderWithAudit(params *form.FileFolderMove, _ uint) (*resources.FileFolderResources, service.FileAuditDiff[*service.FileFolderAuditSnapshot], error) {
	f.called = "move_folder"
	diff := service.FileAuditDiff[*service.FileFolderAuditSnapshot]{
		Before: &service.FileFolderAuditSnapshot{ID: params.ID, ParentID: 1},
		After:  &service.FileFolderAuditSnapshot{ID: params.ID, ParentID: params.ParentID},
	}
	return &resources.FileFolderResources{ID: params.ID}, diff, f.err
}

func (f *fakeFileAuditMutationService) MoveFilesWithAudit(params *form.FileMove) (*resources.FileMoveResult, service.FileAuditDiff[[]service.FileAuditSnapshot], error) {
	f.called = "move_files"
	diff := service.FileAuditDiff[[]service.FileAuditSnapshot]{
		Before: []service.FileAuditSnapshot{{ID: params.IDs[0], FolderID: 1}},
		After:  []service.FileAuditSnapshot{{ID: params.IDs[0], FolderID: params.FolderID}},
	}
	return &resources.FileMoveResult{Total: 1, Moved: 1}, diff, f.err
}
