package auth

import (
	"context"
	"time"

	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
)

// revokeLogAsyncTimeout 限定异步会话撤销记录操作的等待时长。
const revokeLogAsyncTimeout = 5 * time.Second

// isTokenRevokedInLog 检查登录会话是否已撤销、缺失或超时。
func (s *LoginService) isTokenRevokedInLog(jwtId string) (bool, error) {
	if jwtId == "" {
		return false, gorm.ErrRecordNotFound
	}

	loginLog := model.NewAdminLoginLogs()
	if s.loginLogDB != nil {
		loginLog.SetDB(s.loginLogDB)
	}
	window, err := loginLog.ActiveSessionWindow(jwtId)
	return window == nil || window.Expired(time.Now().Unix()), err
}

// markTokensRevoked 根据 JWT 标识在登录记录中批量写入撤销时间和原因。
func (s *LoginService) markTokensRevoked(ctx context.Context, jwtIds []string, revokedCode uint8, revokedReason string) error {
	now := time.Now().UTC()
	revokedAt := utils.FormatDate{Time: now}

	loginLog := model.NewAdminLoginLogs()
	db := s.loginLogDB
	if db == nil {
		var err error
		db, err = loginLog.GetDB()
		if err != nil {
			return err
		}
	}
	if ctx != nil {
		db = db.WithContext(ctx)
	}
	loginLog.SetDB(db)
	return loginLog.UpdateRevokedStatusByJwtIds(jwtIds, revokedCode, revokedReason, revokedAt)
}

// markLoginLogRowsRevoked 按登录记录 ID 更新撤销状态，并在有事务时复用该事务。
func (s *LoginService) markLoginLogRowsRevoked(ctx context.Context, ids []uint, revokedCode uint8, revokedReason string, tx ...*gorm.DB) error {
	if len(ids) == 0 {
		return nil
	}
	revokedAt := utils.FormatDate{Time: time.Now().UTC()}
	loginLog := model.NewAdminLoginLogs()
	db := s.loginLogDB
	if existingTx := access.FirstTx(tx); existingTx != nil {
		db = existingTx
	}
	if db == nil {
		var err error
		db, err = loginLog.GetDB()
		if err != nil {
			return err
		}
	}
	if ctx != nil {
		db = db.WithContext(ctx)
	}
	loginLog.SetDB(db)
	return loginLog.UpdateRevokedStatusByIds(ids, revokedCode, revokedReason, revokedAt)
}
