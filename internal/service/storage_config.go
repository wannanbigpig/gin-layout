package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	c "github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/internal/filestorage"
	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/model"
	"github.com/wannanbigpig/gin-layout/internal/pkg/auditdiff"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"github.com/wannanbigpig/gin-layout/internal/security/credential"
	"github.com/wannanbigpig/gin-layout/internal/service/access"
	cryptox "github.com/wannanbigpig/gin-layout/pkg/utils/crypto"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

const (
	// StorageActiveDriverConfigKey 标识存储服务所用驱动的系统配置键。
	StorageActiveDriverConfigKey = "storage.active_driver"
	// StorageConfigConfigKey 标识存储驱动详细设置的系统配置键。
	StorageConfigConfigKey = "storage.config"
	// storageConfigManageTab 将存储设置交由专属配置页管理。
	storageConfigManageTab = "storage"
	// storageEncryptedPrefix 标识存储驱动配置中采用 v1 格式加密的凭据。
	storageEncryptedPrefix = "enc:v1:"
)

// StorageConfigService 管理当前存储驱动、存储配置及其敏感凭据。
type StorageConfigService struct {
	registry *filestorage.Registry // 识别存储驱动及其配置字段的注册表
}

// NewStorageConfigService 使用默认驱动注册表创建存储配置服务。
func NewStorageConfigService() *StorageConfigService {
	return &StorageConfigService{registry: filestorage.DefaultRegistry()}
}

// newStorageConfigServiceWithRegistry 使用指定驱动注册表创建配置服务，未提供时使用默认注册表。
func newStorageConfigServiceWithRegistry(registry *filestorage.Registry) *StorageConfigService {
	if registry == nil {
		registry = filestorage.DefaultRegistry()
	}
	return &StorageConfigService{registry: registry}
}

// driverRegistry 返回当前存储服务使用的驱动注册表。
func (s *StorageConfigService) driverRegistry() *filestorage.Registry {
	if s != nil && s.registry != nil {
		return s.registry
	}
	return filestorage.DefaultRegistry()
}

// StorageSettings 包含当前生效的存储驱动、各驱动配置和文件保留设置。
type StorageSettings struct {
	ActiveDriver string             `json:"active_driver"` // 当前启用的存储驱动标识，内置 local=本地文件，aliyun_oss=阿里云对象存储
	Config       filestorage.Config `json:"config"`        // 各存储驱动的参数和文件保留等系统设置
}

// Get 加载当前存储驱动和文件策略，补齐默认值并按需隐藏凭据。
func (s *StorageConfigService) Get(maskSensitive bool) (StorageSettings, error) {
	settings := StorageSettings{ActiveDriver: model.StorageDriverLocal, Config: filestorage.DefaultConfig()}

	storageConfigModel := model.NewSysStorageConfig()
	record, err := storageConfigModel.GetConfig()
	if err == nil && record != nil {
		if strings.TrimSpace(record.ActiveDriver) != "" {
			settings.ActiveDriver = strings.TrimSpace(record.ActiveDriver)
		}
		if strings.TrimSpace(record.Config) != "" {
			if unmarshalErr := json.Unmarshal([]byte(record.Config), &settings.Config); unmarshalErr != nil {
				return StorageSettings{}, fmt.Errorf("invalid storage configuration: %w", unmarshalErr)
			}
		}
		if record.SignedURLTTLSeconds > 0 {
			settings.Config.SignedURLTTLSeconds = record.SignedURLTTLSeconds
		}
		if record.MaxFileSizeMB > 0 {
			settings.Config.MaxFileSizeMB = record.MaxFileSizeMB
		}
		if strings.TrimSpace(record.AllowedMIMETypes) != "" {
			var mimes []string
			if err := json.Unmarshal([]byte(record.AllowedMIMETypes), &mimes); err == nil {
				settings.Config.AllowedMimeTypes = mimes
			}
		}
		if maskSensitive {
			maskStorageSecretWithRegistry(&settings.Config, s.driverRegistry())
		} else if decryptErr := decryptStorageSecretWithRegistry(&settings.Config, s.driverRegistry()); decryptErr != nil {
			return StorageSettings{}, decryptErr
		}
	} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		if legacy, fbErr := s.getLegacySysConfig(maskSensitive); fbErr == nil {
			return legacy, nil
		}
		return StorageSettings{}, err
	} else {
		if legacy, fbErr := s.getLegacySysConfig(maskSensitive); fbErr == nil {
			return legacy, nil
		}
	}

	if settings.Config.SignedURLTTLSeconds <= 0 {
		settings.Config.SignedURLTTLSeconds = 300
	}
	if settings.Config.MaxFileSizeMB <= 0 {
		settings.Config.MaxFileSizeMB = 10
	}
	applyLocalStorageDefaults(&settings)
	return settings, nil
}

// getLegacySysConfig 从旧版系统配置项还原存储驱动和文件设置。
func (s *StorageConfigService) getLegacySysConfig(maskSensitive bool) (StorageSettings, error) {
	settings := StorageSettings{ActiveDriver: model.StorageDriverLocal, Config: filestorage.DefaultConfig()}
	found := false
	if value, err := storageSysConfigValue(StorageActiveDriverConfigKey); err == nil && strings.TrimSpace(value) != "" {
		settings.ActiveDriver = strings.TrimSpace(value)
		found = true
	}
	if value, err := storageSysConfigValue(StorageConfigConfigKey); err == nil && strings.TrimSpace(value) != "" {
		if unmarshalErr := json.Unmarshal([]byte(value), &settings.Config); unmarshalErr != nil {
			return StorageSettings{}, fmt.Errorf("invalid storage configuration: %w", unmarshalErr)
		}
		found = true
		if maskSensitive {
			maskStorageSecretWithRegistry(&settings.Config, s.driverRegistry())
		} else if decryptErr := decryptStorageSecretWithRegistry(&settings.Config, s.driverRegistry()); decryptErr != nil {
			return StorageSettings{}, decryptErr
		}
	}
	if !found {
		return StorageSettings{}, gorm.ErrRecordNotFound
	}
	return settings, nil
}

// Save 校验并持久化存储设置，复用带审计差异的保存流程。
func (s *StorageConfigService) Save(next StorageSettings) error {
	_, err := s.SaveWithAuditDiff(next)
	return err
}

// SaveWithAuditDiff 保存存储设置并生成审计差异，凭据更改只记录变更标记。
func (s *StorageConfigService) SaveWithAuditDiff(next StorageSettings) (string, error) {
	if err := validateStorageDriverWithRegistry(s.driverRegistry(), next.ActiveDriver); err != nil {
		return "", err
	}
	current, err := s.Get(false)
	if err != nil {
		return "", err
	}
	mergeSensitiveStorageConfigWithRegistry(&next.Config, current.Config, s.driverRegistry())
	applyLocalStorageDefaults(&next)
	if err := s.driverRegistry().Validate(next.ActiveDriver, next.Config); err != nil {
		return "", newStorageConfigInputError(err.Error(), err)
	}
	persisted := next.Config
	if err := encryptStorageSecretWithRegistry(&persisted, s.driverRegistry()); err != nil {
		return "", err
	}
	payload, err := json.Marshal(persisted)
	if err != nil {
		return "", err
	}
	allowedMimes, err := json.Marshal(persisted.AllowedMimeTypes)
	if err != nil {
		allowedMimes = []byte("[]")
	}
	db, err := model.GetDB()
	if err != nil {
		return "", err
	}
	err = access.RunInTransaction(db, func(tx *gorm.DB) error {
		storageRecord := model.NewSysStorageConfig()
		storageRecord.ActiveDriver = next.ActiveDriver
		storageRecord.Config = string(payload)
		storageRecord.SignedURLTTLSeconds = persisted.SignedURLTTLSeconds
		storageRecord.MaxFileSizeMB = persisted.MaxFileSizeMB
		storageRecord.AllowedMIMETypes = string(allowedMimes)
		return storageRecord.SaveConfig(tx)
	})
	if err != nil {
		return "", err
	}
	return storageSettingsAuditDiffWithRegistry(current, next, s.driverRegistry()), nil
}

// storageSettingsAuditDiff 生成存储配置变更的审计差异，并隐藏凭据原值。
func storageSettingsAuditDiff(before, after StorageSettings) string {
	return storageSettingsAuditDiffWithRegistry(before, after, filestorage.DefaultRegistry())
}

// storageSettingsAuditDiffWithRegistry 按指定注册表识别变更的敏感字段，生成脱敏的存储配置审计差异。
func storageSettingsAuditDiffWithRegistry(before, after StorageSettings, registry *filestorage.Registry) string {
	// 只留下发生变化的敏感字段名和显示名称，供脱敏审计使用。
	type changedSecret struct {
		field string // 发生变更的敏感配置字段名
		label string // 该敏感配置字段在审计记录中的展示名称
	}
	changedSecrets := make([]changedSecret, 0)
	if registry == nil {
		registry = filestorage.DefaultRegistry()
	}
	for _, driverName := range registry.Names() {
		fields, err := registry.SensitiveFields(driverName)
		if err != nil {
			continue
		}
		for _, field := range fields {
			if field.Get == nil || field.Set == nil {
				continue
			}
			if field.Get(before.Config) != field.Get(after.Config) {
				changedSecrets = append(changedSecrets, changedSecret{field: driverName + "." + field.Name, label: field.Label})
			}
			field.Set(&before.Config, "")
			field.Set(&after.Config, "")
		}
	}
	items := auditdiff.BuildFieldDiff(
		map[string]any{"active_driver": before.ActiveDriver, "config": before.Config},
		map[string]any{"active_driver": after.ActiveDriver, "config": after.Config},
		[]auditdiff.FieldRule{{Field: "active_driver", Label: "存储驱动"}, {Field: "config", Label: "存储参数"}},
	)
	for _, secret := range changedSecrets {
		items = append(items, auditdiff.ChangeDiffItem{Field: secret.field, Label: secret.label, Before: "[REDACTED]", After: "[CHANGED]"})
	}
	return auditdiff.Marshal(items)
}

// storageSysConfigValue 按键读取系统配置中的存储设置值。
func storageSysConfigValue(key string) (string, error) {
	configModel := model.NewSysConfig()
	if err := configModel.FindByKey(key); err != nil {
		return "", err
	}
	if configModel.Status != global.Yes {
		return "", gorm.ErrRecordNotFound
	}
	return configModel.ConfigValue, nil
}

// Test 在选定驱动中写入临时对象，检查其是否存在、能否生成签名地址以及能否删除。
func (s *StorageConfigService) Test(ctx context.Context, settings StorageSettings) error {
	current, err := s.Get(false)
	if err != nil {
		return err
	}
	mergeSensitiveStorageConfigWithRegistry(&settings.Config, current.Config, s.driverRegistry())
	applyLocalStorageDefaults(&settings)
	driver, err := buildStorageDriverWithRegistry(ctx, s.driverRegistry(), settings.ActiveDriver, settings.Config)
	if err != nil {
		return newStorageTestBusinessError("init", err)
	}
	key := "storage-test/" + strings.ReplaceAll(uuid.NewString(), "-", "") + ".txt"
	bucket, err := s.driverRegistry().ResolveBucket(settings.ActiveDriver, settings.Config, true)
	if err != nil {
		return newStorageTestBusinessError("init", err)
	}
	if versioning, ok := driver.(filestorage.BucketVersioningReader); ok {
		logStorageTestVersioning(ctx, versioning, bucket)
	}
	if _, err := driver.Put(ctx, filestorage.PutInput{Bucket: bucket, ObjectKey: key, Reader: strings.NewReader("ok"), Size: 2, ContentType: "text/plain"}); err != nil {
		return newStorageTestBusinessError("upload", err)
	}
	cleanupNeeded := true
	defer func() {
		if cleanupNeeded {
			if cleanupErr := driver.Delete(context.Background(), bucket, key); cleanupErr != nil {
				log.Logger.Warn("清理存储测试文件失败", zap.String("driver", settings.ActiveDriver), zap.String("bucket", bucket), zap.String("object_key", key), zap.Error(cleanupErr))
			}
		}
	}()
	exists, err := driver.Exists(ctx, bucket, key)
	if err != nil {
		return newStorageTestBusinessError("exists", err)
	}
	if !exists {
		return newStorageTestBusinessError("exists", fmt.Errorf("storage object not found after put"))
	}
	if _, err := driver.SignedURL(ctx, bucket, key, time.Minute); err != nil {
		return newStorageTestBusinessError("signed_url", err)
	}
	if err := driver.Delete(ctx, bucket, key); err != nil {
		return newStorageTestBusinessError("delete", err)
	}
	cleanupNeeded = false
	return nil
}

// logStorageTestVersioning 报告桶的版本控制状态。诊断读取失败时继续原有的读写测试。
func logStorageTestVersioning(ctx context.Context, driver filestorage.BucketVersioningReader, bucket string) {
	status, err := driver.BucketVersioningStatus(ctx, bucket)
	if err != nil {
		log.Warn("存储连接测试无法核实桶版本控制状态", zap.String("bucket", bucket), zap.Error(err))
		return
	}
	fields := []zap.Field{zap.String("bucket", bucket), zap.String("versioning", status)}
	switch status {
	case "Enabled", "Suspended":
		log.Warn("存储连接测试发现桶已启用过版本控制，历史版本由存储桶保留策略处理", fields...)
	case "Disabled":
		log.Info("存储连接测试已核实桶版本控制未启用", fields...)
	default:
		log.Warn("存储连接测试收到未知的桶版本控制状态", fields...)
	}
}

// newStorageTestBusinessError 将存储连通性测试的底层错误转为带失败步骤的业务错误。
func newStorageTestBusinessError(step string, err error) error {
	if err == nil {
		return nil
	}

	stepLabel, permissionLabel, defaultReason := storageTestStepMeta(step)
	message := fmt.Sprintf("%s失败，请检查存储配置、权限和网络连通性", stepLabel)
	if isStoragePermissionDenied(err) {
		message = fmt.Sprintf("%s失败：当前存储凭证没有%s权限，请检查 Bucket ACL、RAM Policy、Bucket Policy 或对象权限", stepLabel, permissionLabel)
	} else if defaultReason != "" {
		message = fmt.Sprintf("%s失败：%s", stepLabel, defaultReason)
	}

	businessErr := e.NewBusinessError(e.StorageTestFailed, message)
	businessErr.AppendContextErr(err)
	return businessErr
}

// storageTestStepMeta 返回存储连通性测试步骤对应的名称、所需权限和默认失败原因。
func storageTestStepMeta(step string) (stepLabel string, permissionLabel string, defaultReason string) {
	switch step {
	case "init":
		return "初始化存储驱动", "访问存储配置", "请检查驱动类型、Endpoint、Bucket 和密钥配置"
	case "upload":
		return "上传测试文件", "上传对象", "请检查 Bucket 写入权限、Endpoint 和网络连通性"
	case "exists":
		return "校验测试文件", "读取对象", "请检查 Bucket 读取权限和对象可见性"
	case "signed_url":
		return "生成测试访问链接", "读取对象", "请检查签名配置、Bucket 读取权限和 Endpoint"
	case "delete":
		return "删除测试文件", "删除对象", "请检查 Bucket 删除权限和对象归属"
	default:
		return "测试存储配置", "访问对象", "请检查存储配置、权限和网络连通性"
	}
}

// isStoragePermissionDenied 识别存储驱动返回的权限不足错误。
func isStoragePermissionDenied(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "accessdenied") ||
		strings.Contains(msg, "access denied") ||
		strings.Contains(msg, "permission denied") ||
		strings.Contains(msg, "forbidden") ||
		strings.Contains(msg, "no right") ||
		strings.Contains(msg, "no permission")
}

// NewActiveStorageDriver 按已保存的活动驱动创建实例，并返回实际使用的配置和驱动名。
func NewActiveStorageDriver(ctx context.Context) (filestorage.Driver, filestorage.Config, string, error) {
	settings, err := NewStorageConfigService().Get(false)
	if err != nil {
		return nil, filestorage.Config{}, "", err
	}
	driver, err := buildStorageDriver(ctx, settings.ActiveDriver, settings.Config)
	return driver, settings.Config, settings.ActiveDriver, err
}

// NewStorageDriverByName 根据指定驱动名和已保存的配置构建存储实例。
func NewStorageDriverByName(ctx context.Context, driverName string) (filestorage.Driver, filestorage.Config, error) {
	settings, err := NewStorageConfigService().Get(false)
	if err != nil {
		return nil, filestorage.Config{}, err
	}
	driver, err := buildStorageDriver(ctx, driverName, settings.Config)
	return driver, settings.Config, err
}

// buildStorageDriver 使用默认注册表按驱动名称和给定配置创建存储实例。
func buildStorageDriver(ctx context.Context, driverName string, config filestorage.Config) (filestorage.Driver, error) {
	return buildStorageDriverWithRegistry(ctx, filestorage.DefaultRegistry(), driverName, config)
}

// buildStorageDriverWithRegistry 从指定注册表校验并构建驱动，未提供注册表时使用默认值。
func buildStorageDriverWithRegistry(ctx context.Context, registry *filestorage.Registry, driverName string, config filestorage.Config) (filestorage.Driver, error) {
	if registry == nil {
		registry = filestorage.DefaultRegistry()
	}
	return registry.Build(ctx, driverName, config)
}

// bucketForDriver 使用默认驱动注册表按文件可见性选择存储桶。
func bucketForDriver(driverName string, config filestorage.Config, isPublic uint8) string {
	bucket, _ := filestorage.DefaultRegistry().ResolveBucket(driverName, config, isPublic == global.Yes)
	return bucket
}

// validateStorageDriver 在默认注册表中检查存储驱动名是否可用。
func validateStorageDriver(driverName string) error {
	return validateStorageDriverWithRegistry(filestorage.DefaultRegistry(), driverName)
}

// validateStorageDriverWithRegistry 在指定注册表中检查存储驱动是否已注册。
func validateStorageDriverWithRegistry(registry *filestorage.Registry, driverName string) error {
	if registry == nil {
		registry = filestorage.DefaultRegistry()
	}
	if _, ok := registry.Definition(driverName); !ok {
		return newStorageConfigInputError("不支持的存储驱动: "+strings.TrimSpace(driverName), nil)
	}
	return nil
}

// upsertStorageSysConfig 在同一事务中保存存储系统配置项及其多语言名称。
func upsertStorageSysConfig(tx *gorm.DB, key, value string, valueType uint8, sensitive uint8, remark string, names map[string]string) error {
	configModel := model.NewSysConfig()
	configModel.SetDB(tx)
	err := configModel.FindByKey(key)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		configModel.ConfigKey = key
	}
	configModel.ConfigValue = value
	configModel.ValueType = valueType
	configModel.GroupCode = "storage"
	configModel.IsSystem = 1
	configModel.IsSensitive = sensitive
	configModel.IsVisible = 0
	configModel.ManageTab = storageConfigManageTab
	configModel.Status = 1
	configModel.Sort = 90
	configModel.Remark = remark
	if err := tx.Save(configModel).Error; err != nil {
		return err
	}
	return model.NewSysConfigI18n().UpsertConfigNames(configModel.ID, names, tx)
}

// mergeSensitiveStorageConfig 用现有存储凭据补全待保存设置中的掩码字段。
func mergeSensitiveStorageConfig(next *filestorage.Config, current filestorage.Config) {
	mergeSensitiveStorageConfigWithRegistry(next, current, filestorage.DefaultRegistry())
}

// mergeSensitiveStorageConfigWithRegistry 遍历驱动声明的敏感字段，只将提交为掩码的值还原为现有凭据。
func mergeSensitiveStorageConfigWithRegistry(next *filestorage.Config, current filestorage.Config, registry *filestorage.Registry) {
	if next == nil {
		return
	}
	if registry == nil {
		registry = filestorage.DefaultRegistry()
	}
	for _, driverName := range registry.Names() {
		fields, err := registry.SensitiveFields(driverName)
		if err != nil {
			continue
		}
		for _, field := range fields {
			if field.Get != nil && field.Set != nil && strings.TrimSpace(field.Get(*next)) == filestorage.MaskPlaceholder {
				field.Set(next, field.Get(current))
			}
		}
	}
}

// encryptStorageSecret 按默认注册表的敏感字段定义加密存储凭据。
func encryptStorageSecret(storageConfig *filestorage.Config) error {
	return encryptStorageSecretWithRegistry(storageConfig, filestorage.DefaultRegistry())
}

// encryptStorageSecretWithRegistry 按驱动注册表声明的敏感字段加密存储凭据。
func encryptStorageSecretWithRegistry(storageConfig *filestorage.Config, registry *filestorage.Registry) error {
	return transformStorageSecretsWithRegistry(storageConfig, registry, func(driverName, secret string) (string, error) {
		if strings.TrimSpace(secret) == "" {
			return "", nil
		}
		key, err := storageCredentialSecretKey(driverName)
		if err != nil {
			return "", err
		}
		encrypted, err := cryptox.Encrypt(key, secret)
		if err != nil {
			return "", err
		}
		return storageEncryptedPrefix + encrypted, nil
	})
}

// decryptStorageSecret 按默认注册表的敏感字段定义解密存储凭据。
func decryptStorageSecret(storageConfig *filestorage.Config) error {
	return decryptStorageSecretWithRegistry(storageConfig, filestorage.DefaultRegistry())
}

// decryptStorageSecretWithRegistry 按驱动注册表声明的敏感字段解密存储凭据。
func decryptStorageSecretWithRegistry(storageConfig *filestorage.Config, registry *filestorage.Registry) error {
	return transformStorageSecretsWithRegistry(storageConfig, registry, func(driverName, secret string) (string, error) {
		if strings.TrimSpace(secret) == "" {
			return "", nil
		}
		if !strings.HasPrefix(secret, storageEncryptedPrefix) {
			return "", errors.New("对象存储凭据不是受支持的加密格式")
		}
		key, err := storageCredentialSecretKey(driverName)
		if err != nil {
			return "", err
		}
		return cryptox.Decrypt(key, strings.TrimPrefix(secret, storageEncryptedPrefix))
	})
}

// maskStorageSecret 按默认驱动注册表对存储配置中的敏感字段进行掩码处理。
func maskStorageSecret(storageConfig *filestorage.Config) {
	maskStorageSecretWithRegistry(storageConfig, filestorage.DefaultRegistry())
}

// maskStorageSecretWithRegistry 按驱动注册表声明的敏感字段对配置做掩码处理。
func maskStorageSecretWithRegistry(storageConfig *filestorage.Config, registry *filestorage.Registry) {
	_ = transformStorageSecretsWithRegistry(storageConfig, registry, func(_ string, secret string) (string, error) {
		if strings.TrimSpace(secret) == "" {
			return "", nil
		}
		return filestorage.MaskPlaceholder, nil
	})
}

// transformStorageSecrets 按默认注册表遍历存储凭据并应用转换函数。
func transformStorageSecrets(storageConfig *filestorage.Config, transform func(driverName, secret string) (string, error)) error {
	return transformStorageSecretsWithRegistry(storageConfig, filestorage.DefaultRegistry(), transform)
}

// transformStorageSecretsWithRegistry 使用指定注册表遍历各驱动的敏感字段，仅写回转换后的值。
func transformStorageSecretsWithRegistry(storageConfig *filestorage.Config, registry *filestorage.Registry, transform func(driverName, secret string) (string, error)) error {
	if storageConfig == nil || transform == nil {
		return nil
	}
	if registry == nil {
		registry = filestorage.DefaultRegistry()
	}
	for _, driverName := range registry.Names() {
		fields, err := registry.SensitiveFields(driverName)
		if err != nil {
			return err
		}
		for _, field := range fields {
			if field.Get == nil || field.Set == nil {
				continue
			}
			value, err := transform(driverName, field.Get(*storageConfig))
			if err != nil {
				return err
			}
			field.Set(storageConfig, value)
		}
	}
	return nil
}

// storageCredentialSecretKey 按驱动名称派生专属的存储凭据加密密钥。
func storageCredentialSecretKey(driverName string) (string, error) {
	purposeName := strings.ReplaceAll(strings.TrimSpace(driverName), "_", "-")
	return credential.DeriveKey(credential.Purpose("storage-" + purposeName + "-credentials:v1"))
}

// newStorageConfigInputError 创建带底层原因的存储配置参数错误。
func newStorageConfigInputError(message string, cause error) *e.BusinessError {
	businessErr := e.NewBusinessError(e.InvalidParameter, message)
	if cause != nil {
		businessErr.AppendContextErr(cause)
	}
	return businessErr
}

// applyLocalStorageDefaults 根据应用的存储根目录补齐本地驱动的公开与私有目录配置。
func applyLocalStorageDefaults(settings *StorageSettings) {
	if settings == nil {
		return
	}
	cfg := c.GetConfig()
	if cfg == nil {
		return
	}
	basePath := filepath.Join(cfg.BasePath, "storage")
	if strings.TrimSpace(settings.Config.Local.BasePath) == "" {
		settings.Config.Local.BasePath = basePath
	}
	if strings.TrimSpace(settings.Config.Local.PublicBasePath) == "" {
		settings.Config.Local.PublicBasePath = filepath.Join(basePath, "public")
	}
	if strings.TrimSpace(settings.Config.Local.PrivateBasePath) == "" {
		settings.Config.Local.PrivateBasePath = filepath.Join(basePath, "private")
	}
}

// firstNonEmpty 按传入顺序取第一个含非空白内容的字符串。
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// firstUint 按传入顺序取第一个大于零的 ID，均无有效值时返回零。
func firstUint(values ...uint) uint {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

// GetSensitiveValue 按驱动及已注册的敏感字段名读取存储配置原值。
func (s *StorageConfigService) GetSensitiveValue(driverName, field string) (string, error) {
	settings, err := s.Get(false)
	if err != nil {
		return "", err
	}
	fields, err := s.driverRegistry().SensitiveFields(driverName)
	if err != nil {
		return "", newStorageConfigInputError(err.Error(), err)
	}
	for _, definition := range fields {
		if definition.Name == strings.TrimSpace(field) && definition.Get != nil {
			return definition.Get(settings.Config), nil
		}
	}
	return "", newStorageConfigInputError("不支持的存储敏感字段: "+strings.TrimSpace(field), nil)
}
