package sys_config

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
	"github.com/wannanbigpig/gin-layout/internal/cache"
	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
)

// ConfigCacheItem 保存系统配置缓存中的值、解析类型及敏感标记。
type ConfigCacheItem struct {
	ConfigKey   string `json:"config_key"`   // 系统参数的唯一配置键
	ConfigValue string `json:"config_value"` // 配置按其值类型解析前的存储文本
	ValueType   string `json:"value_type"`   // 配置值类型，string=字符串，number=数值，bool=布尔，json=JSON 数据
	GroupCode   string `json:"group_code"`   // 参数分组
	IsSensitive uint8  `json:"is_sensitive"` // 敏感标记，0=普通配置，1=敏感配置
}

// configCacheItem 提取系统参数的运行时值、类型和敏感标记。
func configCacheItem(row *model.SysConfig) ConfigCacheItem {
	return ConfigCacheItem{
		ConfigKey: row.ConfigKey, ConfigValue: row.ConfigValue,
		ValueType: row.ValueType, GroupCode: row.GroupCode, IsSensitive: row.IsSensitive,
	}
}

// 即使写入方在提交后失联，其他实例缓存的普通值也会在一个校准周期后回源。
const sharedConfigTTL = 30 * time.Second

// parameterCache 管理普通参数的本机快照或 Redis 共享缓存。敏感值始终回源。
type parameterCache struct {
	store    func() *cache.Cache     // 取得当前配置使用的缓存实例
	newModel func() *model.SysConfig // 创建读取系统配置的模型

	refreshMu sync.Mutex                            // 串行化本机快照刷新与规则应用
	memory    cache.MemorySnapshot[ConfigCacheItem] // 已启用配置的本机快照
	loaded    atomic.Bool                           // 本机参数快照是否已加载
	// 本机观察到 Redis 中断后，在成功重新发布世代前直接回源。
	pending atomic.Bool
}

// processParameters 保存本进程共用的系统参数缓存及刷新状态。
var processParameters = &parameterCache{store: cache.Default, newModel: model.NewSysConfig}

// configEpochKey 返回 Redis 中记录当前配置缓存世代的键。
func configEpochKey() string { return cache.Key("sys_config", "epoch") }

// configValueKey 以世代和参数名构造缓存键，使旧世代的迟到回填与新配置隔离。
func configValueKey(epoch []byte, key string) string {
	return cache.Key("sys_config", "value", string(epoch), key)
}

// value 将回填绑定到查库前看到的世代，已经开始的旧读无法覆盖新世代。
func (p *parameterCache) value(key string) (ConfigCacheItem, error) {
	if config.GetConfig().Cache.Driver != autoload.CacheDriverRedis {
		item, found := p.memory.Get(key)
		if !found {
			return ConfigCacheItem{}, e.NewBusinessError(e.NotFound)
		}
		if item.IsSensitive != 0 {
			return p.databaseValue(key)
		}
		return item, nil
	}

	ctx := context.Background()
	store := p.store()
	var epoch []byte
	if !p.pending.Load() {
		token, found, err := store.Get(ctx, configEpochKey())
		if err == nil && !found {
			token = []byte(uuid.NewString())
			err = store.Set(ctx, configEpochKey(), token, 0)
		}
		if err == nil {
			epoch = token
		} else {
			p.pending.Store(true)
		}
	}
	var entryKey string
	if len(epoch) > 0 {
		entryKey = configValueKey(epoch, key)
		raw, hit, err := store.Get(ctx, entryKey)
		if err != nil {
			p.pending.Store(true)
			entryKey = ""
		}
		if err == nil && hit {
			var item ConfigCacheItem
			if json.Unmarshal(raw, &item) == nil && item.ConfigKey == key && item.IsSensitive == 0 {
				return item, nil
			}
		}
	}
	item, err := p.databaseValue(key)
	if err != nil {
		return ConfigCacheItem{}, err
	}
	if entryKey != "" && item.IsSensitive == 0 {
		raw, err := json.Marshal(item)
		if err == nil {
			_ = store.Set(ctx, entryKey, raw, sharedConfigTTL)
		}
	}
	return item, nil
}

// databaseValue 从数据库读取指定的启用配置，不存在或停用时返回未找到。
func (p *parameterCache) databaseValue(key string) (ConfigCacheItem, error) {
	row := p.newModel()
	if err := row.FindByKey(key); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ConfigCacheItem{}, e.NewBusinessError(e.NotFound)
		}
		return ConfigCacheItem{}, err
	}
	if row.Status != 1 || row.ConfigKey != key {
		return ConfigCacheItem{}, e.NewBusinessError(e.NotFound)
	}
	return configCacheItem(row), nil
}

// refresh 串行重读和应用本机规则。共享世代中只允许查库前已取得该世代的读者回填。
func (p *parameterCache) refresh(force bool) error {
	p.refreshMu.Lock()
	defer p.refreshMu.Unlock()
	shared := config.GetConfig().Cache.Driver == autoload.CacheDriverRedis
	row := p.newModel()
	if shared {
		// 共享普通值按键回源，本机周期协调只需要执行审计规则。
		db, err := row.GetDB()
		if err != nil {
			return err
		}
		row.SetDB(db.Where("config_key = ?", AuditSensitiveFieldsConfigKey))
	}
	configs, err := row.EnabledConfigs()
	if err != nil {
		return err
	}
	if err := applyRuntimeConfig(configs); err != nil {
		return err
	}
	if shared {
		if force || p.pending.Load() {
			err := p.store().Set(context.Background(), configEpochKey(), []byte(uuid.NewString()), 0)
			p.pending.Store(err != nil)
			if err != nil {
				log.Warn("系统参数缓存世代更新失败，将回源并重试", zap.Error(err))
			}
		}
	} else {
		p.publishMemoryConfigs(configs)
		p.pending.Store(false)
	}
	p.loaded.Store(true)
	return nil
}

// publishMemoryConfigs 仅在全部配置校验成功后替换快照。敏感项只记录需要回源的标记。
func (p *parameterCache) publishMemoryConfigs(configs []model.SysConfig) {
	next := make(map[string]ConfigCacheItem, len(configs))
	for i := range configs {
		row := &configs[i]
		if row.IsSensitive != 0 {
			next[row.ConfigKey] = ConfigCacheItem{IsSensitive: row.IsSensitive}
		} else {
			next[row.ConfigKey] = configCacheItem(row)
		}
	}
	p.memory.Replace(next)
}
