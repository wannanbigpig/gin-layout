package model

import (
	"context"
	"slices"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model/modelDict"
	"github.com/wannanbigpig/gin-layout/internal/pkg/utils"
)

// 登录操作类型常量
const (
	LoginTypeLogin   uint8 = 1 // 密码登录
	LoginTypeRefresh uint8 = 2 // 刷新token
	LoginTypeSMS     uint8 = 3 // 短信验证码登录
)

// 登录状态常量
const (
	LoginStatusSuccess uint8 = 1 // 登录成功
	LoginStatusFail    uint8 = 0 // 登录失败
)

// 登录状态字典
var LoginStatusDict modelDict.Dict = map[uint8]string{
	LoginStatusFail:    "失败",
	LoginStatusSuccess: "成功",
}

// 登录操作类型字典
var LoginTypeDict modelDict.Dict = map[uint8]string{
	LoginTypeLogin:   "登录操作",
	LoginTypeRefresh: "刷新token",
	LoginTypeSMS:     "短信验证码登录",
}

// 是否被撤销常量（使用 global.Yes/No，这里定义别名以便使用）
const (
	IsRevokedNo  = global.No  // 会话未撤销
	IsRevokedYes = global.Yes // 会话已撤销
)

// 撤销原因码常量
const (
	RevokedCodeUserLogout          uint8 = 1 // 用户主动登出（退出登录）
	RevokedCodeSystemForce         uint8 = 2 // 系统强制登出（账号被封）
	RevokedCodeTokenRefresh        uint8 = 3 // 系统刷新token
	RevokedCodeUserDisable         uint8 = 4 // 用户禁用（针对某个设备下线操作）
	RevokedCodeOther               uint8 = 5 // 其他原因
	RevokedCodePasswordChangeSelf  uint8 = 6 // 用户自行变更登录凭据（密码或手机号）
	RevokedCodePasswordChangeAdmin uint8 = 7 // 管理员修改密码
)

// RevokedCodeDict 撤销原因码字典
var RevokedCodeDict modelDict.Dict = map[uint8]string{
	RevokedCodeUserLogout:          "用户主动登出（退出登录）",
	RevokedCodeSystemForce:         "系统强制登出（账号被封）",
	RevokedCodeTokenRefresh:        "系统刷新token",
	RevokedCodeUserDisable:         "用户禁用（针对某个设备下线操作）",
	RevokedCodeOther:               "其他原因",
	RevokedCodePasswordChangeSelf:  "本人变更登录凭据（密码或手机号）",
	RevokedCodePasswordChangeAdmin: "管理员修改密码",
}

// SessionWindow 保存首次登录时的时限快照，令牌轮换期间只允许用户操作推迟闲置截止时间。
type SessionWindow struct {
	IdleExpiresAt    int64 `json:"idle_expires_at"`    // 闲置截止 Unix 秒，0=未记录
	SessionExpiresAt int64 `json:"session_expires_at"` // 最长登录截止 Unix 秒，0=未记录
	AccessSeconds    int64 `json:"access_seconds"`     // 访问令牌和闲置有效期（秒）
	RefreshSeconds   int64 `json:"refresh_seconds"`    // 刷新令牌有效期（秒）
	WarningSeconds   int64 `json:"warning_seconds"`    // 退出提前提醒秒数，0=关闭
}

// Expired 检查会话是否已到任一截止时间，旧记录的零值由迁移回填。
func (w SessionWindow) Expired(now int64) bool {
	return w.IdleExpiresAt > 0 && now >= w.IdleExpiresAt || w.SessionExpiresAt > 0 && now >= w.SessionExpiresAt
}

// AdminLoginLogs 登录日志表
type AdminLoginLogs struct {
	SessionWindow           `json:"-" gorm:"embedded"` // 本次设备登录的时限
	ContainsDeleteBaseModel                            // 记录主键、时间戳和软删除标记
	UID                     uint                       `json:"uid"`                // 登录账号所属管理员 ID，0=未关联管理员
	Username                string                     `json:"username"`           // 登录账号
	JwtID                   string                     `json:"jwt_id"`             // JWT唯一标识(jti claim)
	SessionID               string                     `json:"-"`                  // 同一设备登录期间跨令牌刷新保持不变的会话 ID，空表示无记录
	AccessToken             string                     `json:"access_token"`       // 登录时签发的访问令牌密文
	RefreshToken            string                     `json:"refresh_token"`      // 会话刷新令牌密文
	TokenHash               string                     `json:"token_hash"`         // Token的SHA256哈希值
	RefreshTokenHash        string                     `json:"refresh_token_hash"` // Refresh Token的哈希值
	IP                      string                     `json:"ip"`                 // 登录IP(支持IPv6)
	UserAgent               string                     `json:"user_agent"`         // 用户代理（浏览器/设备信息）
	OS                      string                     `json:"os"`                 // 操作系统
	Browser                 string                     `json:"browser"`            // 浏览器
	ExecutionTime           int                        `json:"execution_time"`     // 登录耗时（毫秒）
	LoginStatus             uint8                      `json:"login_status"`       // 登录结果，0=失败，1=成功
	LoginFailReason         string                     `json:"login_fail_reason"`  // 登录失败原因，成功时为空
	Type                    uint8                      `json:"type"`               // 登录操作，1=密码登录，2=刷新令牌，3=短信验证码登录
	IsRevoked               uint8                      `json:"is_revoked"`         // 会话撤销标志，0=未撤销，1=已撤销
	RevokedCode             uint8                      `json:"revoked_code"`       // 撤销原因，0=未记录，1=主动退出，2=系统强制下线，3=令牌刷新，4=禁用用户或设备，5=其他，6=本人变更登录凭据，7=管理员修改密码
	RevokedReason           string                     `json:"revoked_reason"`     // 撤销原因
	RevokedAt               *utils.FormatDate          `json:"revoked_at"`         // 撤销时间
	TokenExpires            *utils.FormatDate          `json:"token_expires"`      // Token过期时间
	RefreshExpires          *utils.FormatDate          `json:"refresh_expires"`    // Refresh Token过期时间
}

// NewAdminLoginLogs 创建管理员登录日志模型，并将通用模型方法绑定到该实例。
func NewAdminLoginLogs() *AdminLoginLogs {
	return BindModel(&AdminLoginLogs{})
}

// DeviceSessionID 返回跨刷新的设备会话标识，兼容尚未回填的登录记录。
func (m *AdminLoginLogs) DeviceSessionID() string {
	if m.SessionID != "" {
		return m.SessionID
	}
	return m.JwtID
}

// TableName 获取表名
func (m *AdminLoginLogs) TableName() string {
	return "admin_login_logs"
}

// LoginStatusMap 登录状态映射
func (m *AdminLoginLogs) LoginStatusMap() string {
	return LoginStatusDict.Map(m.LoginStatus)
}

// TypeMap 操作类型映射
func (m *AdminLoginLogs) TypeMap() string {
	return LoginTypeDict.Map(m.Type)
}

// IsRevokedMap 是否被撤销映射
func (m *AdminLoginLogs) IsRevokedMap() string {
	return modelDict.IsMap.Map(m.IsRevoked)
}

// RevokedCodeMap 撤销原因码映射
func (m *AdminLoginLogs) RevokedCodeMap() string {
	return RevokedCodeDict.Map(m.RevokedCode)
}

// Create 创建单条登录日志记录。
func (m *AdminLoginLogs) Create() error {
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	return db.Create(m).Error
}

// FindByJwtId 根据 jwtId 查找登录日志。
func (m *AdminLoginLogs) FindByJwtId(jwtId string) error {
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	return db.Where("jwt_id = ? AND deleted_at = 0", jwtId).First(m).Error
}

// ActiveSessionWindow 只读取当前令牌的会话截止时间，已撤销或不存在时返回空结果。
func (m *AdminLoginLogs) ActiveSessionWindow(jwtID string) (*SessionWindow, error) {
	db, err := m.GetDB(m)
	if err != nil {
		return nil, err
	}
	var window SessionWindow
	result := db.Select("idle_expires_at, session_expires_at").Where("jwt_id = ? AND deleted_at = 0 AND login_status = ? AND is_revoked = ?", jwtID, LoginStatusSuccess, IsRevokedNo).Limit(1).Find(&window)
	if result.Error != nil || result.RowsAffected == 0 {
		return nil, result.Error
	}
	return &window, nil
}

// FindActiveByRefreshTokenHashForUpdate 根据 refresh token hash 查找活跃会话并加行锁。
func (m *AdminLoginLogs) FindActiveByRefreshTokenHashForUpdate(refreshTokenHash string, now time.Time) error {
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	// 刷新事务持有会话行锁直到旧令牌撤销，使并发刷新只能有一次认领成功。
	return db.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("refresh_token_hash = ? AND deleted_at = 0 AND is_revoked = ? AND login_status = ? AND refresh_expires IS NOT NULL AND refresh_expires > ?",
			refreshTokenHash, IsRevokedNo, LoginStatusSuccess, now).First(m).Error
}

// LockRefreshSessionRowsByID 按主键顺序锁定同一刷新令牌的会话，选出首条当前可刷新的记录。
// 调用方应先取得账号锁，候选查询应使用自持事务的首个普通快照。
func (m *AdminLoginLogs) LockRefreshSessionRowsByID(refreshTokenHash string, now time.Time) ([]uint, error) {
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	var ids []uint
	if err := unrevokedSessionRows(db).Where("refresh_token_hash = ?", refreshTokenHash).Order("id ASC").Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	var found bool
	for _, id := range ids {
		var row struct {
			ID            uint   // 登录会话 ID
			UID           uint   // 会话所属管理员 ID
			JwtID         string // 旧访问令牌标识
			SessionID     string // 设备会话标识，空时以旧访问令牌标识为起点
			SessionWindow        // 当前设备的登录时限
			Refreshable   bool   // 当前会话已登录成功且刷新令牌未到期
		}
		result := sessionRowByPrimaryKey(db, id).
			Select("id, uid, jwt_id, session_id, idle_expires_at, session_expires_at, access_seconds, refresh_seconds, warning_seconds, (login_status = ? AND refresh_expires IS NOT NULL AND refresh_expires > ?) AS refreshable", LoginStatusSuccess, now).
			Where("refresh_token_hash = ?", refreshTokenHash).Clauses(clause.Locking{Strength: "UPDATE"}).Find(&row)
		if result.Error != nil {
			return nil, result.Error
		}
		if !found && result.RowsAffected > 0 && row.Refreshable {
			m.SessionWindow = row.SessionWindow
			m.ID, m.UID, m.JwtID, m.SessionID = row.ID, row.UID, row.JwtID, row.SessionID
			found = true
		}
	}
	if !found {
		return nil, gorm.ErrRecordNotFound
	}
	return ids, nil
}

// UpdateRevokedStatusByJwtIds 批量更新 token 撤销状态。
func (m *AdminLoginLogs) UpdateRevokedStatusByJwtIds(jwtIds []string, revokedCode uint8, revokedReason string, revokedAt utils.FormatDate) error {
	if len(jwtIds) == 0 {
		return nil
	}
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	_, err = revokeSessionMatches(db, "jwt_id IN ?", jwtIds, sessionRevocationValues(revokedCode, revokedReason, revokedAt))
	return err
}

// UpdateRevokedStatusByIds 按登录日志行批量撤销会话。
//
// 双 Token 下，access token 可能已经过期，但 refresh token 仍然有效；用户禁用、
// 强制下线这类“撤销会话”动作必须以登录日志行本身为准，不能只依赖 jwt_id。
func (m *AdminLoginLogs) UpdateRevokedStatusByIds(ids []uint, revokedCode uint8, revokedReason string, revokedAt utils.FormatDate) error {
	if len(ids) == 0 {
		return nil
	}
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	return db.Model(&AdminLoginLogs{}).Where("id IN ? AND deleted_at = 0 AND is_revoked = ?", ids, IsRevokedNo).
		Updates(map[string]interface{}{
			"is_revoked":     IsRevokedYes,
			"revoked_code":   revokedCode,
			"revoked_reason": revokedReason,
			"revoked_at":     revokedAt,
		}).Error
}

// RevokeActiveByRefreshTokenHash 撤销指定 refresh token hash 对应的活跃会话。
func (m *AdminLoginLogs) RevokeActiveByRefreshTokenHash(refreshTokenHash string, revokedCode uint8, revokedReason string, revokedAt utils.FormatDate) (int64, error) {
	if refreshTokenHash == "" {
		return 0, nil
	}
	db, err := m.GetDB()
	if err != nil {
		return 0, err
	}
	return revokeSessionMatches(db, "refresh_token_hash = ?", refreshTokenHash, sessionRevocationValues(revokedCode, revokedReason, revokedAt))
}

// RevokeRefreshSessionsByID 在刷新事务内撤销已按主键锁定的同令牌会话。
func (m *AdminLoginLogs) RevokeRefreshSessionsByID(ids []uint, hash string, reason string, at utils.FormatDate) (int64, error) {
	db, err := m.GetDB()
	if err != nil {
		return 0, err
	}
	return revokeSessionRowsByID(db, ids, "refresh_token_hash = ?", hash, sessionRevocationValues(RevokedCodeTokenRefresh, reason, at))
}

// unrevokedSessionRows 限定撤销操作只处理未软删且未撤销的会话。
func unrevokedSessionRows(db *gorm.DB) *gorm.DB {
	return db.Model(&AdminLoginLogs{}).Where("deleted_at = 0 AND is_revoked = ?", IsRevokedNo)
}

// sessionRowByPrimaryKey 按会话主键取得单条待校验或待撤销记录，避免先锁凭据二级索引。
func sessionRowByPrimaryKey(db *gorm.DB, id uint) *gorm.DB {
	return sessionPrimaryIndex(unrevokedSessionRows(db).Where("id = ?", id))
}

// sessionPrimaryIndex 让 MySQL 通过会话主键取锁，避免使用待维护的二级索引定位记录。
func sessionPrimaryIndex(query *gorm.DB) *gorm.DB {
	if query.Dialector.Name() == "mysql" {
		return query.Table("`admin_login_logs` FORCE INDEX (`PRIMARY`)")
	}
	return query
}

// sessionRevocationValues 生成一次会话撤销共用的状态、原因及时间字段。
func sessionRevocationValues(code uint8, reason string, at utils.FormatDate) map[string]any {
	return map[string]any{"is_revoked": IsRevokedYes, "revoked_code": code, "revoked_reason": reason, "revoked_at": at}
}

// revokeSessionMatches 按凭据枚举候选后在同一事务内按主键重检并撤销。
func revokeSessionMatches(db *gorm.DB, predicate string, credential any, updates map[string]any) (int64, error) {
	if _, nested := db.Statement.ConnPool.(gorm.TxCommitter); nested {
		// 外层事务可能已经固定旧快照，保留能命中快照之后提交记录的当前写入。
		result := unrevokedSessionRows(db).Where(predicate, credential).Updates(updates)
		return result.RowsAffected, result.Error
	}
	var affected int64
	err := db.Transaction(func(tx *gorm.DB) error {
		var ids []uint
		if err := unrevokedSessionRows(tx).Where(predicate, credential).Order("id ASC").Pluck("id", &ids).Error; err != nil {
			return err
		}
		var err error
		affected, err = revokeSessionRowsByID(tx, ids, predicate, credential, updates)
		return err
	})
	return affected, err
}

// revokeSessionRowsByID 按候选主键升序执行条件更新，凭据和撤销状态均以当前记录为准。
func revokeSessionRowsByID(tx *gorm.DB, ids []uint, predicate string, credential any, updates map[string]any) (int64, error) {
	var affected int64
	for _, id := range ids {
		result := sessionRowByPrimaryKey(tx, id).Where(predicate, credential).Updates(updates)
		if result.Error != nil {
			return 0, result.Error
		}
		affected += result.RowsAffected
	}
	return affected, nil
}

// FindActiveTokensByUserId 查询用户未过期的活跃 token 列表。
func (m *AdminLoginLogs) FindActiveTokensByUserId(userId uint, now time.Time) ([]AdminLoginLogs, error) {
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	var loginLogs []AdminLoginLogs
	err = db.Where("uid = ? AND deleted_at = 0 AND is_revoked = ? AND login_status = ? AND ((token_expires IS NOT NULL AND token_expires > ?) OR (refresh_expires IS NOT NULL AND refresh_expires > ?))",
		userId, IsRevokedNo, LoginStatusSuccess, now, now).Find(&loginLogs).Error
	return loginLogs, err
}

// FindActiveTokensByUserIdForUpdate 在账户变更事务内锁定尚有效的会话。
func (m *AdminLoginLogs) FindActiveTokensByUserIdForUpdate(userID uint, now time.Time) ([]AdminLoginLogs, error) {
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	var sessions []AdminLoginLogs
	err = activeSessionsForUser(unrevokedSessionRows(db), userID, now).
		Select("id", "jwt_id", "token_expires", "refresh_expires").
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Find(&sessions).Error
	return sessions, err
}

// LockActiveSessionsByID 依主键顺序读取当前仍有效的会话，调用方须在建立读取快照前锁定账号主键。
func (m *AdminLoginLogs) LockActiveSessionsByID(userID uint, now time.Time) ([]AdminLoginLogs, error) {
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	return lockSessionRows(db, false, func(q *gorm.DB) *gorm.DB { return activeSessionsForUser(q, userID, now) })
}

// LockActiveDeviceSessions 锁定同一设备的活跃令牌。自管事务在首次普通读前锁定账号，已建立外层快照时使用当前读枚举。
func (m *AdminLoginLogs) LockActiveDeviceSessions(anchor *AdminLoginLogs, now time.Time, currentCandidates bool) ([]AdminLoginLogs, error) {
	db, err := m.GetDB()
	if err != nil {
		return nil, err
	}
	sessions, err := lockSessionRows(db, currentCandidates, func(q *gorm.DB) *gorm.DB {
		q = q.Where("uid = ? AND login_status = ?", anchor.UID, LoginStatusSuccess)
		if anchor.SessionID == "" {
			// 旧行以 JWT ID 识别，保留同一 JWT 历史重复记录及从它轮换的新行。
			return q.Where("(session_id = ? OR (session_id = '' AND jwt_id = ?))", anchor.JwtID, anchor.JwtID)
		}
		return q.Where("session_id = ?", anchor.SessionID)
	})
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(sessions, func(session AdminLoginLogs) bool {
		accessExpired := session.TokenExpires == nil || !session.TokenExpires.Time.After(now)
		refreshExpired := session.RefreshExpires == nil || !session.RefreshExpires.Time.After(now)
		return accessExpired && refreshExpired
	}), nil
}

// lockSessionRows 枚举未撤销记录候选主键后逐条加锁，普通入口避免按会话二级索引持锁。
func lockSessionRows(db *gorm.DB, currentCandidates bool, scope func(*gorm.DB) *gorm.DB) ([]AdminLoginLogs, error) {
	var ids []uint
	candidates := scope(unrevokedSessionRows(db)).Order("id ASC")
	if currentCandidates {
		// 调用方的既有快照可能早于最新轮换，候选以当前已提交记录为准。
		candidates = candidates.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	if err := candidates.Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	sessions := make([]AdminLoginLogs, 0, len(ids))
	for _, id := range ids {
		var session AdminLoginLogs
		result := scope(sessionRowByPrimaryKey(db, id)).
			Select("id", "jwt_id", "token_expires", "refresh_expires").
			Clauses(clause.Locking{Strength: "UPDATE"}).Find(&session)
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected > 0 {
			sessions = append(sessions, session)
		}
	}
	return sessions, nil
}

// RevokeLockedAccountSessionsByID 按已锁定的会话主键批量撤销，避免写入时改走二级索引。
func (m *AdminLoginLogs) RevokeLockedAccountSessionsByID(ctx context.Context, ids []uint, userID uint, code uint8, reason string, revokedAt utils.FormatDate) error {
	db, err := m.GetDB()
	if err != nil {
		return err
	}
	return sessionPrimaryIndex(unrevokedSessionRows(db.WithContext(ctx))).
		Where("id IN ? AND uid = ?", ids, userID).
		Updates(sessionRevocationValues(code, reason, revokedAt)).Error
}

// activeSessionsForUser 限定成功登录且仍有有效访问令牌或刷新令牌的未撤销会话。
func activeSessionsForUser(query *gorm.DB, userID uint, now time.Time) *gorm.DB {
	return query.Where("uid = ? AND login_status = ? AND ((token_expires IS NOT NULL AND token_expires > ?) OR (refresh_expires IS NOT NULL AND refresh_expires > ?))", userID, LoginStatusSuccess, now, now)
}
