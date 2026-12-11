package auth

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/pkg/query_builder"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
	"go.uber.org/zap"
)

// defaultSessionRevokeReason 是管理员主动终止会话时的默认原因。
const defaultSessionRevokeReason = "管理员强制下线"

// ListSessions 分页查询在线会话列表。
func (s *LoginService) ListSessions(params *form.SessionList) (*resources.Collection, error) {
	query := query_builder.New().
		AddEq("login_status", model.LoginStatusSuccess).
		AddLike("username", params.Username).
		AddLike("ip", params.IP).
		AddEq("is_revoked", params.IsRevoked)
	if params.UID > 0 {
		query.AddEq("uid", params.UID)
	}
	if t, ok := utils.ParseTimeBoundary(params.StartTime); ok {
		query.AddCondition("created_at >= ?", t)
	}
	if t, ok := utils.ParseTimeBoundary(params.EndTime); ok {
		query.AddCondition("created_at <= ?", t)
	}
	condition, args := query.Build()

	loginLog := model.NewAdminLoginLogs()
	listOptionalParams := model.ListOptionalParams{
		SelectFields: []string{
			"id",
			"uid",
			"username",
			"jwt_id",
			"ip",
			"os",
			"browser",
			"is_revoked",
			"revoked_reason",
			"revoked_at",
			"token_expires",
			"created_at",
		},
		OrderBy: query_builder.ResolveListOrder(params.SortBy, params.SortOrder, "created_at DESC, id DESC", "uid", "token_expires", "created_at"),
	}

	transformer := resources.NewSessionTransformer()
	total, collection, err := model.ListPageE(loginLog, params.Page, params.PerPage, condition, args, listOptionalParams)
	if err != nil {
		log.Logger.Error("查询在线会话列表失败", zap.Error(err))
		return nil, err
	}
	return transformer.ToCollection(params.Page, params.PerPage, total, collection), nil
}

// RevokeSession 撤销指定设备的活跃会话，包括同一登录在并发刷新中签发的后续令牌。
func (s *LoginService) RevokeSession(ctx context.Context, id uint, reason string) error {
	s.ensureRuntimeDeps()
	db := s.loginLogDB
	if db == nil {
		var err error
		db, err = model.GetDB()
		if err != nil {
			return err
		}
	}
	db = db.WithContext(ctx)
	_, nested := db.Statement.ConnPool.(gorm.TxCommitter)
	anchor, err := loadRevocableSession(db, id)
	if err != nil {
		return err
	}

	revokeReason := strings.TrimSpace(reason)
	if revokeReason == "" {
		revokeReason = defaultSessionRevokeReason
	}
	var sessions []model.AdminLoginLogs
	err = db.Transaction(func(tx *gorm.DB) error {
		// 与刷新、禁用账号统一按账号 -> 会话主键取锁，首次一致读等待刷新提交后才开始。
		if _, err := loadAdminUserForAuthentication(tx, anchor.UID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) && anchor.IsRevoked == model.IsRevokedYes {
				return e.NewBusinessError(e.InvalidParameter, "会话已撤销")
			}
			return err
		}
		now := time.Now().UTC()
		store := model.NewAdminLoginLogs()
		store.SetDB(tx)
		var err error
		sessions, err = store.LockActiveDeviceSessions(anchor, now, nested)
		if err != nil {
			return err
		}
		if len(sessions) == 0 {
			var entry model.AdminLoginLogs
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id, is_revoked").Take(&entry, id).Error; err != nil {
				return err
			}
			if entry.IsRevoked == model.IsRevokedYes {
				return e.NewBusinessError(e.InvalidParameter, "会话已撤销")
			}
			return e.NewBusinessError(e.InvalidParameter, "会话已过期")
		}
		return store.RevokeLockedAccountSessionsByID(ctx, collectLoginLogIDs(sessions), anchor.UID, model.RevokedCodeSystemForce, revokeReason, utils.FormatDate{Time: now})
	})
	if err != nil {
		return err
	}

	anchorKicked := false
	for _, session := range sessions {
		if session.JwtID == "" {
			continue
		}
		if session.TokenExpires != nil {
			remainingTime := time.Until(session.TokenExpires.Time)
			if remainingTime > 0 {
				if err := s.writeTokenToBlacklistFn(session.JwtID, remainingTime); err != nil {
					log.Logger.Warn("Redis 黑名单写入失败，保留数据库撤销状态作为兜底", zap.Error(err), zap.Uint("id", session.ID))
				}
			}
		}
		s.kickSession(anchor.UID, session.JwtID, SessionControlCodeKicked, revokeReason)
		anchorKicked = anchorKicked || session.JwtID == anchor.JwtID
	}
	if !anchorKicked {
		// 刷新后的请求仍可能持有列表中旧一代令牌建立的 WebSocket 连接。
		s.kickSession(anchor.UID, anchor.JwtID, SessionControlCodeKicked, revokeReason)
	}
	return nil
}

// loadRevocableSession 读取成功签发的设备会话锚点，允许以已轮换的令牌定位现有设备会话。
func loadRevocableSession(db *gorm.DB, id uint) (*model.AdminLoginLogs, error) {
	loginLog := model.NewAdminLoginLogs()
	loginLog.SetDB(db)
	if err := loginLog.GetById(id); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, e.NewBusinessError(e.NotFound)
		}
		log.Logger.Error("查询在线会话失败", zap.Error(err), zap.Uint("id", id))
		return nil, err
	}
	if loginLog.ID == 0 {
		return nil, e.NewBusinessError(e.NotFound)
	}
	if loginLog.LoginStatus != model.LoginStatusSuccess {
		return nil, e.NewBusinessError(e.InvalidParameter, "仅成功登录会话允许撤销")
	}
	if loginLog.JwtID == "" {
		return nil, e.NewBusinessError(e.InvalidParameter, "会话缺少 jwt_id")
	}
	return loginLog, nil
}
