package validator

import (
	"errors"
	"reflect"
	"sync"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	ut "github.com/go-playground/universal-translator"
	"github.com/go-playground/validator/v10"
	"go.uber.org/zap"

	"github.com/wannanbigpig/gin-layout/internal/global"
	"github.com/wannanbigpig/gin-layout/internal/pkg/i18n"
	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
)

// validatorRuntime 复用 Gin 校验引擎、自定义规则及按语言选择的翻译器。
var validatorRuntime = newValidatorRuntime()

// validatorRuntimeState 保存校验器、各语言翻译器以及规则初始化状态。
type validatorRuntimeState struct {
	once             sync.Once                // 保证 Gin 校验引擎的配置只初始化一次
	validate         *validator.Validate      // Gin 绑定请求时使用的校验引擎
	translators      map[string]ut.Translator // 按语言索引的字段错误翻译器
	translatorLocale string                   // 初始化时确定的默认校验语言
	rulesReady       bool                     // 是否已在引擎上注册自定义规则
	tagNameReady     bool                     // 是否已注册字段显示名解析函数
	initErr          error                    // 首次初始化的结果，后续调用复用
}

// newValidatorRuntime 创建尚未初始化的校验器运行状态。
func newValidatorRuntime() *validatorRuntimeState {
	return &validatorRuntimeState{}
}

// InitValidatorTrans 初始化验证器和翻译器。
func InitValidatorTrans(locale string) error {
	err := validatorRuntime.initOnce(locale)
	if err != nil && log.Logger != nil {
		log.Logger.Error("初始化 validator 失败", zap.String("locale", locale), zap.Error(err))
	}
	return err
}

// initOnce 首次调用时初始化校验规则和翻译器，后续调用复用初始化结果。
func (s *validatorRuntimeState) initOnce(locale string) error {
	s.once.Do(func() {
		s.initErr = s.init(locale)
	})
	return s.initErr
}

// init 取得 Gin 的校验引擎，并配置业务规则、字段显示名及多语言提示。
func (s *validatorRuntimeState) init(locale string) error {
	engine, ok := getValidatorEngine()
	if !ok {
		return errors.New("初始化 validator 失败")
	}
	s.validate = engine

	if err := s.ensureRules(); err != nil {
		return err
	}
	s.ensureTagNameFunc()

	translators, err := initTranslators(s.validate)
	if err != nil {
		return err
	}
	s.translators = translators
	s.translatorLocale = normalizeValidatorLocale(locale)
	return nil
}

// ensureRules 为当前校验引擎注册一次业务规则。
func (s *validatorRuntimeState) ensureRules() error {
	if s.rulesReady {
		return nil
	}
	if err := initCustomRules(s.validate); err != nil {
		return err
	}
	s.rulesReady = true
	return nil
}

// ensureTagNameFunc 为当前校验引擎注册一次字段显示名解析函数。
func (s *validatorRuntimeState) ensureTagNameFunc() {
	if s.tagNameReady {
		return
	}
	registerTagNameFunc(s.validate)
	s.tagNameReady = true
}

// getValidatorEngine 从 Gin 的绑定组件取得 go-playground 校验引擎。
func getValidatorEngine() (*validator.Validate, bool) {
	engine := binding.Validator.Engine()
	if engine == nil {
		return nil, false
	}
	validate, ok := engine.(*validator.Validate)
	return validate, ok
}

// registerTagNameFunc 配置校验错误中的字段名，优先使用 label，其次使用 JSON 或表单标签。
func registerTagNameFunc(validate *validator.Validate) {
	validate.RegisterTagNameFunc(func(field reflect.StructField) string {
		if label := field.Tag.Get("label"); label != "" && label != "-" {
			return label
		}
		if json := field.Tag.Get("json"); json != "" && json != "-" {
			return json
		}
		if form := field.Tag.Get("form"); form != "" && form != "-" {
			return form
		}
		return field.Name
	})
}

// translatorForRequest 根据请求语言选取校验错误的翻译器。
func (s *validatorRuntimeState) translatorForRequest(c *gin.Context) ut.Translator {
	if s == nil {
		return nil
	}

	locale := s.translatorLocale
	if c != nil {
		if localeValue, exists := c.Get(global.ContextKeyLocale); exists {
			if localeText, ok := localeValue.(string); ok {
				locale = normalizeValidatorLocale(i18n.ToErrorLanguage(localeText))
			}
		}
	}

	if trans := s.translators[locale]; trans != nil {
		return trans
	}
	if trans := s.translators[s.translatorLocale]; trans != nil {
		return trans
	}
	if trans := s.translators["zh"]; trans != nil {
		return trans
	}
	return s.translators["en"]
}

// fallbackTranslator 为字段校验提示选择区别于首选语言的备用翻译器。
func (s *validatorRuntimeState) fallbackTranslator(primary ut.Translator) ut.Translator {
	if s == nil {
		return nil
	}
	defaultTrans := s.translators[s.translatorLocale]
	if primary != nil && defaultTrans != nil && primary != defaultTrans {
		return defaultTrans
	}
	if primary != nil && s.translators["zh"] != nil && primary != s.translators["zh"] {
		return s.translators["zh"]
	}
	if primary != nil && s.translators["en"] != nil && primary != s.translators["en"] {
		return s.translators["en"]
	}
	return nil
}
