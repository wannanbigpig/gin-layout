package validator

import (
	"fmt"
	"strings"

	"github.com/go-playground/locales/en"
	"github.com/go-playground/locales/zh"
	ut "github.com/go-playground/universal-translator"
	"github.com/go-playground/validator/v10"
	enTranslations "github.com/go-playground/validator/v10/translations/en"
	zhTranslations "github.com/go-playground/validator/v10/translations/zh"
	"go.uber.org/zap"

	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
)

// initTranslators 初始化中英文翻译器并注册各语言的校验提示。
func initTranslators(validate *validator.Validate) (map[string]ut.Translator, error) {
	zhT := zh.New()
	enT := en.New()
	uni := ut.New(enT, zhT, enT)

	locales := []string{"zh", "en"}
	translators := make(map[string]ut.Translator, len(locales))
	for _, locale := range locales {
		trans, ok := uni.GetTranslator(locale)
		if !ok {
			return nil, fmt.Errorf("validator translator locale not supported: %s", locale)
		}
		if err := registerLocaleTranslations(validate, trans, locale); err != nil {
			return nil, err
		}
		translators[locale] = trans
	}
	return translators, nil
}

// registerLocaleTranslations 为一种语言安装内置规则和自定义规则的提示。
func registerLocaleTranslations(validate *validator.Validate, trans ut.Translator, locale string) error {
	var err error
	switch locale {
	case "en":
		err = enTranslations.RegisterDefaultTranslations(validate, trans)
	case "zh":
		err = zhTranslations.RegisterDefaultTranslations(validate, trans)
	default:
		err = enTranslations.RegisterDefaultTranslations(validate, trans)
	}
	if err != nil {
		return fmt.Errorf("注册默认翻译器失败: %w", err)
	}

	if err := customRegisTranslation(validate, trans, locale); err != nil {
		return fmt.Errorf("注册自定义翻译失败: %w", err)
	}
	return nil
}

// translation 描述一条校验规则文案及其翻译注册和渲染函数。
type translation struct {
	tag             string                             // 需要注册翻译的校验规则标签
	translation     string                             // 校验错误的翻译模板
	override        bool                               // 是否替换已有同名翻译
	customRegisFunc validator.RegisterTranslationsFunc // 可选的翻译模板注册函数
	customTransFunc validator.TranslationFunc          // 可选的字段错误翻译函数
}

// customRegisTranslation 为项目自定义校验规则注册本地化提示。
func customRegisTranslation(validate *validator.Validate, trans ut.Translator, locale string) error {
	return registerTranslation(validate, trans, localeTranslations(locale))
}

// localeTranslations 返回指定语言的自定义校验提示模板。
func localeTranslations(locale string) []translation {
	switch normalizeValidatorLocale(locale) {
	case "en":
		return []translation{
			{tag: "phone_number", translation: "{0} format is invalid", override: false},
			{tag: "required_if_exist", translation: "{0} is required", override: false},
			{tag: "regexp", translation: "{0} format is invalid", override: false},
			{tag: "storage_driver", translation: "{0} is not a registered storage driver", override: false},
			{tag: "storage_direct_driver", translation: "{0} does not support direct upload", override: false},
			{tag: "storage_multipart_driver", translation: "{0} does not support multipart upload", override: false},
		}
	default:
		return []translation{
			{tag: "phone_number", translation: "{0}格式不正确", override: false},
			{tag: "required_if_exist", translation: "{0}字段必填", override: false},
			{tag: "regexp", translation: "{0}字段规则不匹配", override: false},
			{tag: "storage_driver", translation: "{0}不是已注册的存储驱动", override: false},
			{tag: "storage_direct_driver", translation: "{0}不支持直传", override: false},
			{tag: "storage_multipart_driver", translation: "{0}不支持分片上传", override: false},
		}
	}
}

// registerTranslation 逐项为校验标签注册提示模板和翻译回调。
func registerTranslation(validate *validator.Validate, trans ut.Translator, translations []translation) error {
	for _, t := range translations {
		regFunc := t.customRegisFunc
		if regFunc == nil {
			regFunc = registrationFunc(t.tag, t.translation, t.override)
		}

		transFunc := t.customTransFunc
		if transFunc == nil {
			transFunc = translateFunc
		}

		if err := validate.RegisterTranslation(t.tag, trans, regFunc, transFunc); err != nil {
			return err
		}
	}
	return nil
}

// registrationFunc 返回把校验标签的提示模板写入翻译器的回调。
func registrationFunc(tag string, translation string, override bool) validator.RegisterTranslationsFunc {
	return func(ut ut.Translator) (err error) {
		if err = ut.Add(tag, translation, override); err != nil {
			return
		}
		return
	}
}

// translateFunc 将错误字段名填入校验提示，翻译失败时返回原始错误。
func translateFunc(ut ut.Translator, fe validator.FieldError) string {
	t, err := ut.T(fe.Tag(), fe.Field())
	if err != nil {
		log.Logger.Warn("警告: 翻译字段错误", zap.Any("Error reason", fe))
		return fe.Error()
	}
	return t
}

// normalizeValidatorLocale 将应用语言标识转换为校验器使用的语言代码。
func normalizeValidatorLocale(locale string) string {
	normalized := strings.ToLower(strings.TrimSpace(locale))
	switch {
	case strings.HasPrefix(normalized, "en"):
		return "en"
	default:
		return "zh"
	}
}
