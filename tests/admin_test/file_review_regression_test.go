package admin_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/token"
	"github.com/wannanbigpig/gin-layout/internal/service"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
)

func TestFileHiddenFoldersRequireSeparatePermission(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	roleID := createFallbackRole(t)
	listMenu := findMenuByCode(t, "file:list")
	hiddenMenu := findMenuByCode(t, global.FileShowHiddenPermission)
	require.NoError(t, db.Create(&model.RoleMenuMap{RoleId: roleID, MenuId: listMenu.ID}).Error)
	t.Cleanup(func() { require.NoError(t, db.Where("role_id = ?", roleID).Delete(&model.RoleMenuMap{}).Error) })

	name := uniqueCompactTestName("fileviewer")
	user := model.AdminUser{Username: name, Nickname: name, Status: 1, CountryCode: "86"}
	require.NoError(t, db.Create(&user).Error)
	t.Cleanup(func() {
		require.NoError(t, access.NewPermissionSyncCoordinator().ClearUser(user.ID))
		require.NoError(t, db.Where("uid = ?", user.ID).Delete(&model.AdminUserRoleMap{}).Error)
		require.NoError(t, db.Unscoped().Delete(&user).Error)
	})
	require.NoError(t, db.Create(&model.AdminUserRoleMap{Uid: user.ID, RoleId: roleID}).Error)
	require.NoError(t, access.NewPermissionSyncCoordinator().SyncUser(user.ID))
	claims := token.NewAdminCustomClaims(&user)
	jwt, err := token.Generate(claims)
	require.NoError(t, err)
	session := model.AdminLoginLogs{UID: user.ID, Username: name, JwtID: claims.ID, LoginStatus: model.LoginStatusSuccess, Type: model.LoginTypeLogin, TokenExpires: &utils.FormatDate{Time: claims.ExpiresAt.Time}}
	require.NoError(t, db.Create(&session).Error)
	t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&session).Error) })

	folder := model.UploadFileFolder{Name: name, LogicalPath: "/" + name, IsHidden: 1}
	require.NoError(t, db.Create(&folder).Error)
	t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&folder).Error) })
	child := model.UploadFileFolder{ParentID: folder.ID, Name: "nested-" + name, LogicalPath: folder.LogicalPath + "/nested-" + name}
	require.NoError(t, db.Create(&child).Error)
	t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&child).Error) })
	file := model.UploadFiles{FolderID: child.ID, UUID: strings.ReplaceAll(uuid.NewString(), "-", ""), OriginName: name + ".png", LogicalPath: child.LogicalPath, UploadScene: "avatar"}
	require.NoError(t, db.Create(&file).Error)
	t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&file).Error) })

	const base = "/admin/v1/system/file/"
	get := func(path string, code int) string {
		t.Helper()
		resp := performRequest(http.MethodGet, base+path, nil, "Bearer "+jwt)
		require.Equal(t, code, decodeResult(t, resp).Code, "%s: %s", path, resp.Body.String())
		return resp.Body.String()
	}
	list := fmt.Sprintf("list?folder_id=%d", child.ID)
	require.NotContains(t, get("folder/tree", e.SUCCESS), folder.Name)
	require.NotContains(t, get("folder/tree", e.SUCCESS), child.Name)
	require.NotContains(t, get(list, e.SUCCESS), file.OriginName)
	get("folder/tree?include_hidden=1", e.AuthorizationErr)
	get(list+"&include_hidden=1", e.AuthorizationErr)
	get("trash/list?include_hidden=1", e.AuthorizationErr)
	body := mustJSONBody(t, map[string]any{"include_hidden": 1})
	export := performRequest(http.MethodPost, base+"export", &body, "Bearer "+jwt)
	require.Equal(t, e.AuthorizationErr, decodeResult(t, export).Code, export.Body.String())

	require.NoError(t, db.Create(&model.RoleMenuMap{RoleId: roleID, MenuId: hiddenMenu.ID}).Error)
	require.NoError(t, access.NewPermissionSyncCoordinator().SyncUser(user.ID))
	require.Contains(t, get("folder/tree?include_hidden=1", e.SUCCESS), folder.Name)
	require.Contains(t, get("folder/tree?include_hidden=1", e.SUCCESS), child.Name)
	require.Contains(t, get(list+"&include_hidden=1", e.SUCCESS), file.OriginName)
	require.NotContains(t, get(list, e.SUCCESS), file.OriginName)

	t.Run("article picker and original file list", func(t *testing.T) {
		newFile := func(suffix string, owner uint, public, status uint8, expiresAt utils.FormatDate) model.UploadFiles {
			t.Helper()
			item := model.UploadFiles{UUID: strings.ReplaceAll(uuid.NewString(), "-", ""), OriginName: name + "-" + suffix, UID: owner,
				IsPublic: public, UploadStatus: status, StorageStatus: model.StorageStatusStored, ExpiresAt: expiresAt}
			require.NoError(t, db.Create(&item).Error)
			t.Cleanup(func() { require.NoError(t, db.Unscoped().Delete(&item).Error) })
			return item
		}
		own := newFile("own", user.ID, 0, model.UploadStatusUploaded, utils.FormatDate{})
		public := newFile("public", global.SuperAdminId, 1, model.UploadStatusUploaded, utils.FormatDate{})
		other := newFile("other-private", global.SuperAdminId, 0, model.UploadStatusUploaded, utils.FormatDate{})
		pending := newFile("pending", user.ID, 0, model.UploadStatusPending, utils.FormatDate{})
		expired := newFile("expired", user.ID, 0, model.UploadStatusUploaded, utils.FormatDate{Time: time.Now().Add(-time.Hour)})
		params := "list?origin_name=" + name + "-&per_page=20"
		all := get(params, e.SUCCESS)
		attachable := get(params+"&article_attachable=1", e.SUCCESS)
		for _, item := range []model.UploadFiles{own, public, other, pending, expired} {
			require.Contains(t, all, item.UUID)
		}
		require.Contains(t, attachable, own.UUID)
		require.Contains(t, attachable, public.UUID)
		for _, item := range []model.UploadFiles{other, pending, expired} {
			require.NotContains(t, attachable, item.UUID)
		}
	})
}

func TestCommonImageUploadResolvesNamesAndReturnsStoredPath(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	base := t.TempDir()
	previous := config.Config.BasePath
	config.Config.BasePath = base
	t.Cleanup(func() { config.Config.BasePath = previous })
	folder := model.UploadFileFolder{Name: uniqueTestName("avatars"), LogicalPath: "/system_avatars"}
	require.NoError(t, db.Create(&folder).Error)
	t.Cleanup(func() {
		var objectIDs []uint
		db.Model(&model.UploadFiles{}).Where("folder_id = ?", folder.ID).Pluck("file_object_id", &objectIDs)
		db.Unscoped().Where("folder_id = ?", folder.ID).Delete(&model.UploadFiles{})
		if len(objectIDs) > 0 {
			db.Where("id IN ?", objectIDs).Delete(&model.UploadFileObject{})
		}
		db.Unscoped().Delete(&folder)
	})
	makeImage := func(shade uint8) *multipart.FileHeader {
		var content, body bytes.Buffer
		img := image.NewRGBA(image.Rect(0, 0, 2, 2))
		img.Set(0, 0, color.RGBA{R: shade, A: 255})
		require.NoError(t, png.Encode(&content, img))
		writer := multipart.NewWriter(&body)
		part, err := writer.CreateFormFile("file", "avatar.png")
		require.NoError(t, err)
		_, err = part.Write(content.Bytes())
		require.NoError(t, err)
		require.NoError(t, writer.Close())
		form, err := multipart.NewReader(&body, writer.Boundary()).ReadForm(1 << 20)
		require.NoError(t, err)
		t.Cleanup(func() { _ = form.RemoveAll() })
		return form.File["file"][0]
	}
	svc := service.NewCommonService().SetDB(db)
	first, err := svc.UploadImageEx(makeImage(17), false, "avatars", folder.ID, "avatar")
	require.NoError(t, err)
	second, err := svc.UploadImageEx(makeImage(29), false, "avatars", folder.ID, "avatar")
	require.NoError(t, err)
	repeated, err := svc.UploadImageEx(makeImage(17), false, "avatars", folder.ID, "avatar")
	require.NoError(t, err)
	require.Equal(t, "avatar (1).png", second.OriginName)
	require.Equal(t, first.UUID, repeated.UUID)
	require.Equal(t, first.Path, repeated.Path)
	require.Equal(t, first.Name, repeated.Name)
	_, err = os.Stat(filepath.Join(base, "storage/private", repeated.Path))
	require.NoError(t, err)
	var files []model.UploadFiles
	require.NoError(t, db.Where("folder_id = ?", folder.ID).Find(&files).Error)
	require.Len(t, files, 2)
	for _, file := range files {
		require.Equal(t, folder.LogicalPath, file.LogicalPath)
	}
}

func TestFileForceDeletePreservesReferenceAndDestroyDetails(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)
	for _, batch := range []bool{false, true} {
		t.Run(map[bool]string{false: "single", true: "batch"}[batch], func(t *testing.T) {
			file := model.UploadFiles{
				OriginName: uniqueTestName("referenced"),
				UUID:       strings.ReplaceAll(uuid.NewString(), "-", ""),
			}
			require.NoError(t, db.Create(&file).Error)
			ref := model.UploadFileReference{
				FileID:     file.ID,
				UUID:       file.UUID,
				OwnerType:  "admin_user",
				OwnerID:    1,
				OwnerField: "avatar",
			}
			require.NoError(t, db.Create(&ref).Error)
			t.Cleanup(func() {
				db.Delete(&ref)
				db.Unscoped().Delete(&file)
			})
			payload := map[string]any{"id": file.ID}
			route := "/admin/v1/system/file/delete"
			if batch {
				payload = map[string]any{"ids": []uint{file.ID}}
				route = "/admin/v1/system/file/batch-delete"
			}
			body := mustJSONBody(t, payload)
			resp := postRequest(route, &body)
			result := decodeResult(t, resp)
			if batch {
				require.Equal(t, float64(1), result.Data.(map[string]any)["failed"])
			} else {
				require.Equal(t, e.FileReferenced, result.Code)
			}
			payload["force"] = 2
			body = mustJSONBody(t, payload)
			resp = postRequest(route, &body)
			require.Equal(t, e.InvalidParameter, decodeResult(t, resp).Code)
			payload["force"] = 1
			body = mustJSONBody(t, payload)
			resp = postRequest(route, &body)
			require.Equal(t, http.StatusOK, resp.Code, resp.Body.String())
			require.Equal(t, e.SUCCESS, decodeResult(t, resp).Code)
			require.NoError(t, db.Unscoped().First(&file, file.ID).Error)
			require.NotZero(t, file.DeletedAt)
			require.NoError(t, db.First(&ref, ref.ID).Error)
			body = mustJSONBody(t, map[string]any{"id": file.ID})
			resp = postRequest("/admin/v1/system/file/trash/destroy", &body)
			result = decodeResult(t, resp)
			require.Equal(t, e.FileReferenced, result.Code)
			require.Len(t, result.Data.(map[string]any)["references"], 1)
			body = mustJSONBody(t, map[string]any{"ids": []uint{file.ID}})
			resp = postRequest("/admin/v1/system/file/trash/batch-destroy", &body)
			result = decodeResult(t, resp)
			failures := result.Data.(map[string]any)["failures"].([]any)
			require.Len(t, failures[0].(map[string]any)["references"], 1)
		})
	}
}
