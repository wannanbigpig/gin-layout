// Package aiprovider 管理模型供应商配置及后台写作服务使用的默认凭据。
package aiprovider

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	"github.com/wannanbigpig/gin-layout/internal/resources"
	"github.com/wannanbigpig/gin-layout/internal/security/credential"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	"github.com/wannanbigpig/gin-layout/internal/validator/form"
	cryptox "github.com/wannanbigpig/gin-layout/pkg/utils/crypto"
)

const (
	// ProtocolOpenAI 使用 OpenAI 兼容的 Chat Completions API。
	ProtocolOpenAI uint8 = 1
	// ProtocolAnthropic 使用 Anthropic Messages API。
	ProtocolAnthropic uint8 = 2
	// ciphertextPrefix 标识以 AI 专用派生密钥加密的第一版凭据格式。
	ciphertextPrefix = "enc:v1:"
)

// RuntimeConfig 仅供服务端调用默认模型时使用。
type RuntimeConfig struct {
	Protocol uint8  // 1=OpenAI 兼容 Chat Completions，2=Anthropic Messages
	BaseURL  string // 已规范化的 HTTPS API 根地址
	Model    string // 调用目标模型
	APIKey   string `json:"-"` // 已解密的供应商凭据
}

// Default 从主库加载启用的默认配置，在调用前解密其 API 凭据。
func Default(ctx context.Context) (*RuntimeConfig, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	var provider model.AIProvider
	err = db.WithContext(ctx).Joins("JOIN ai_provider_default AS d ON d.id = 1 AND d.provider_id = ai_provider.id").
		Where("ai_provider.enabled = 1").Take(&provider).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, e.NewDependencyNotReadyError("请先在 AI 供应商管理中设置启用的默认供应商")
	}
	if err != nil {
		return nil, err
	}
	key, err := credential.DeriveKey(credential.PurposeAIProvider)
	if err != nil {
		return nil, err
	}
	ciphertext, ok := strings.CutPrefix(provider.APIKeyCiphertext, ciphertextPrefix)
	if !ok || ciphertext == "" {
		return nil, e.NewDependencyNotReadyError("默认 AI 供应商的凭据不可用，请重新保存密钥")
	}
	secret, err := cryptox.Decrypt(key, ciphertext)
	if err != nil || secret == "" {
		return nil, e.NewDependencyNotReadyError("默认 AI 供应商的凭据不可用，请核对部署加密配置")
	}
	return &RuntimeConfig{Protocol: provider.Protocol, Model: provider.Model, BaseURL: provider.BaseURL, APIKey: secret}, nil
}

// List 分页读取供应商配置，SQL 仅投影凭据是否存在。
func List(ctx context.Context, page *form.Paginate) (*resources.Collection, error) {
	db, err := model.GetDB()
	if err != nil {
		return nil, err
	}
	q := db.WithContext(ctx).Model(&model.AIProvider{})
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, err
	}
	var rows []resources.AIProviderItem
	err = q.Joins("LEFT JOIN ai_provider_default AS d ON d.id = 1 AND d.provider_id = ai_provider.id").
		Select("ai_provider.id, name, protocol, base_url, model, enabled, d.id IS NOT NULL AS is_default, api_key_ciphertext <> '' AS has_api_key").
		Order("is_default DESC, ai_provider.id DESC").Scopes((&model.BaseModel{}).Paginate(page.Page, page.PerPage)).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	return resources.ToRawCollection(page.Page, page.PerPage, total, rows), nil
}

// write 在供应商变动所在事务复核操作权限版本。
func write(ctx context.Context, action func(*gorm.DB) error) error {
	db, err := model.GetDB()
	if err != nil {
		return err
	}
	return access.RunInTransaction(db.WithContext(ctx), func(tx *gorm.DB) error {
		if err := access.VerifyOperationForWrite(ctx, tx); err != nil {
			return err
		}
		return action(tx)
	})
}

// lockProvider 在修改前锁定目标供应商，与同时启停、删除或选择默认项的操作互斥。
func lockProvider(tx *gorm.DB, id uint) (*model.AIProvider, error) {
	var provider model.AIProvider
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&provider, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, e.NewBusinessError(e.NotFound)
	}
	return &provider, err
}

// httpsPort 返回端点的有效端口，省略为 443，超出 TCP 端口范围返回 0。
func httpsPort(u *url.URL) int {
	if u.Port() == "" {
		return 443
	}
	p, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil {
		return 0
	}
	return int(p)
}

// applyFields 校验端点、规范化普通字段，凭据仅可在同一 HTTPS 源内沿用。
func applyFields(provider *model.AIProvider, p *form.AIProviderFields) error {
	provider.Name, provider.Model = strings.TrimSpace(p.Name), strings.TrimSpace(p.Model)
	if provider.Name == "" || provider.Model == "" {
		return e.NewBusinessError(e.InvalidParameter, "请填写供应商名称和模型标识")
	}
	raw := strings.TrimSpace(p.BaseURL)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || httpsPort(u) == 0 || u.User != nil || strings.ContainsAny(raw, "?#") {
		return e.NewBusinessError(e.InvalidParameter, "请输入 HTTPS API 根地址，不可携带凭据、查询参数或片段")
	}
	secret := strings.TrimSpace(p.APIKey)
	if secret == "" && provider.APIKeyCiphertext != "" {
		previous, err := url.Parse(provider.BaseURL)
		// 更换主机或端口时不得把已有密钥交给另一个服务。
		// DNS 的 ASCII 部分忽略大小写；对非 ASCII 字符保守要求原值相同，避免把不同国际化域名折叠成同一源。
		if err != nil || previous.Scheme != u.Scheme || !strings.EqualFold(url.PathEscape(previous.Hostname()), url.PathEscape(u.Hostname())) || httpsPort(previous) != httpsPort(u) {
			return e.NewBusinessError(e.InvalidParameter, "更换 AI 供应商主机或端口时请重新填写 API 密钥")
		}
	}
	provider.BaseURL, provider.Protocol = strings.TrimRight(u.String(), "/"), p.Protocol
	if p.Enabled != nil {
		provider.Enabled = *p.Enabled
	}
	if secret == "" {
		if provider.APIKeyCiphertext == "" {
			return e.NewBusinessError(e.InvalidParameter, "请填写 API 密钥")
		}
		return nil
	}
	if strings.IndexFunc(secret, unicode.IsControl) >= 0 {
		return e.NewBusinessError(e.InvalidParameter, "API 密钥含有无效字符")
	}
	key, err := credential.DeriveKey(credential.PurposeAIProvider)
	if err != nil {
		return err
	}
	ciphertext, err := cryptox.Encrypt(key, secret)
	if err != nil {
		return err
	}
	provider.APIKeyCiphertext = ciphertextPrefix + ciphertext
	return nil
}

// Create 新建供应商，默认启用，须由管理员另行选择为默认项。
func Create(ctx context.Context, p *form.AIProviderFields) (uint, error) {
	provider := model.AIProvider{Enabled: 1}
	if err := applyFields(&provider, p); err != nil {
		return 0, err
	}
	err := write(ctx, func(tx *gorm.DB) error { return tx.Create(&provider).Error })
	return provider.ID, err
}

// Update 更新供应商，停用时在同一事务清除其默认项。
func Update(ctx context.Context, p *form.AIProviderUpdate) error {
	return write(ctx, func(tx *gorm.DB) error {
		provider, err := lockProvider(tx, p.ID)
		if err != nil {
			return err
		}
		if err := applyFields(provider, &p.AIProviderFields); err != nil {
			return err
		}
		if provider.Enabled == 0 {
			if err := clearDefaultForProvider(tx, p.ID); err != nil {
				return err
			}
		}
		return tx.Save(provider).Error
	})
}

// Delete 在同一事务清除指向该供应商的默认设置，再删除供应商及加密凭据。
func Delete(ctx context.Context, id uint) error {
	return write(ctx, func(tx *gorm.DB) error {
		provider, err := lockProvider(tx, id)
		if err != nil {
			return err
		}
		// 首次普通读在供应商锁之后。其他事务切换到该供应商前也要先获取这把锁。
		var defaultID uint
		if err := tx.Raw("SELECT provider_id FROM ai_provider_default WHERE id = 1").Scan(&defaultID).Error; err != nil {
			return err
		}
		if defaultID == id {
			if err := clearDefaultForProvider(tx, id); err != nil {
				return err
			}
		}
		return tx.Delete(provider).Error
	})
}

// clearDefaultForProvider 按默认记录主键删除仍指向该供应商的设置，保留并发切换后的新指向。
func clearDefaultForProvider(tx *gorm.DB, id uint) error {
	if tx.Dialector.Name() == "mysql" {
		// 与 SetDefault 一样先锁默认记录主键，再维护供应商外键索引。
		return tx.Exec("DELETE ai_provider_default FROM ai_provider_default FORCE INDEX (PRIMARY) WHERE id = 1 AND provider_id = ?", id).Error
	}
	return tx.Exec("DELETE FROM ai_provider_default WHERE id = 1 AND provider_id = ?", id).Error
}

// SetDefault 在持有启用项行锁时原子替换全局唯一的默认指向。
func SetDefault(ctx context.Context, id uint) error {
	return write(ctx, func(tx *gorm.DB) error {
		provider, err := lockProvider(tx, id)
		if err != nil {
			return err
		}
		if provider.Enabled == 0 {
			return e.NewBusinessError(e.InvalidParameter, "请先启用此供应商")
		}
		return tx.Exec("INSERT INTO ai_provider_default (id, provider_id) VALUES (1, ?) ON DUPLICATE KEY UPDATE provider_id = ?", id, id).Error
	})
}
