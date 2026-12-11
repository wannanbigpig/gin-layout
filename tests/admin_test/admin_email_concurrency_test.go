package admin_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils/token"
)

func TestAdminEmailClaimsSharePermissionLock(t *testing.T) {
	requireWritableDB(t)
	db, err := model.GetDB()
	require.NoError(t, err)

	const profileRoute = "/admin/v1/admin-user/update-profile"
	for _, tc := range []struct {
		name        string
		secondRoute string
	}{
		{name: "two profiles", secondRoute: profileRoute},
		{name: "profile and admin edit", secondRoute: "/admin/v1/admin-user/update"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first, firstAuth := createEmailClaimActor(t, db)
			second, secondAuth := createEmailClaimActor(t, db)
			email := uniqueTestName("email") + "@example.test"
			firstBody := mustJSONBody(t, map[string]any{"email": email})
			secondFields := map[string]any{"email": strings.ToUpper(email)}
			if tc.secondRoute != profileRoute {
				secondFields["id"] = second.ID
				secondAuth = authorization
			}
			secondBody := mustJSONBody(t, secondFields)

			// 先占住真实的权限版本记录，让两个请求在邮箱仍空闲时同时进入加锁语句。
			guard := db.Begin()
			require.NoError(t, guard.Error)
			var requests sync.WaitGroup
			defer func() {
				guard.Rollback()
				requests.Wait()
			}()
			var version uint64
			row := guard.Raw("SELECT version FROM permission_policy_versions WHERE id = 1 FOR UPDATE").Scan(&version)
			require.NoError(t, row.Error)
			require.EqualValues(t, 1, row.RowsAffected)

			lockAttempts := make(chan struct{}, 2)
			callback := "test:observe_email_permission_lock"
			require.NoError(t, db.Callback().Query().Before("gorm:query").Register(callback, func(tx *gorm.DB) {
				lock, ok := tx.Statement.Clauses["FOR"].Expression.(clause.Locking)
				if tx.Statement.Table == "permission_policy_versions" && ok && lock.Strength == clause.LockingStrengthUpdate {
					select {
					case lockAttempts <- struct{}{}:
					default:
					}
				}
			}))
			t.Cleanup(func() { assert.NoError(t, db.Callback().Query().Remove(callback)) })

			type emailClaimResponse struct {
				userID uint
				reply  *httptest.ResponseRecorder
			}
			replies := make(chan emailClaimResponse, 2)
			requests.Go(func() {
				replies <- emailClaimResponse{first.ID, performRequest(http.MethodPost, profileRoute, &firstBody, firstAuth)}
			})
			requests.Go(func() {
				replies <- emailClaimResponse{second.ID, performRequest(http.MethodPost, tc.secondRoute, &secondBody, secondAuth)}
			})
			deadline := time.NewTimer(8 * time.Second)
			defer deadline.Stop()
			for range 2 {
				select {
				case <-lockAttempts:
				case result := <-replies:
					t.Fatalf("账号 %d 绕过权限版本锁，HTTP=%d body=%s", result.userID, result.reply.Code, result.reply.Body)
				case <-deadline.C:
					t.Fatal("两个写入请求未同时到达权限版本锁")
				}
			}
			require.NoError(t, guard.Commit().Error)

			var winner uint
			var codes []int
			for range 2 {
				select {
				case result := <-replies:
					code := decodeResult(t, result.reply).Code
					codes = append(codes, code)
					if code == e.SUCCESS {
						winner = result.userID
						require.Equal(t, http.StatusOK, result.reply.Code)
					} else {
						require.Equal(t, http.StatusBadRequest, result.reply.Code, result.reply.Body.String())
					}
				case <-deadline.C:
					t.Fatal("释放权限版本锁后请求未返回")
				}
			}
			require.ElementsMatch(t, []int{e.SUCCESS, e.EmailExists}, codes)
			var owners []uint
			require.NoError(t, db.Model(&model.AdminUser{}).Where("email = ? AND deleted_at = 0", email).Pluck("id", &owners).Error)
			require.Equal(t, []uint{winner}, owners)
		})
	}
}

func createEmailClaimActor(t *testing.T, db *gorm.DB) (*model.AdminUser, string) {
	t.Helper()
	user := &model.AdminUser{Username: uniqueCompactTestName("email"), Status: 1}
	require.NoError(t, db.Create(user).Error)
	t.Cleanup(func() { assert.NoError(t, db.Unscoped().Delete(user).Error) })

	claims := token.NewAdminCustomClaims(user)
	jwt, err := token.Generate(claims)
	require.NoError(t, err)
	session := &model.AdminLoginLogs{
		UID:          user.ID,
		Username:     user.Username,
		JwtID:        claims.ID,
		LoginStatus:  model.LoginStatusSuccess,
		Type:         model.LoginTypeLogin,
		IsRevoked:    model.IsRevokedNo,
		TokenExpires: &utils.FormatDate{Time: claims.ExpiresAt.Time},
	}
	require.NoError(t, db.Create(session).Error)
	t.Cleanup(func() { assert.NoError(t, db.Unscoped().Delete(session).Error) })
	return user, "Bearer " + jwt
}
