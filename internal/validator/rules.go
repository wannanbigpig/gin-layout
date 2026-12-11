package validator

import (
	"errors"
	"reflect"
	"regexp"
	"strconv"
	"sync"

	"github.com/go-playground/validator/v10"
	"github.com/wannanbigpig/gin-layout/internal/filestorage"
)

var (
	// phoneNumberRegex 校验中国大陆手机号的 11 位本地号码，首位为 1，第二位为 3 至 9。
	phoneNumberRegex = regexp.MustCompile(`^1[3456789]\d{9}$`)
	regexCache       sync.Map // 按校验标签中的模式串复用已编译的正则表达式
)

// RegexpValidator 通用正则表达式验证器。
func RegexpValidator(fl validator.FieldLevel) bool {
	param := fl.Param()
	if param == "" {
		return false
	}

	value := fl.Field().String()
	if cached, ok := regexCache.Load(param); ok {
		return cached.(*regexp.Regexp).MatchString(value)
	}

	reg, err := regexp.Compile(param)
	if err != nil {
		return false
	}
	regexCache.Store(param, reg)
	return reg.MatchString(value)
}

// initCustomRules 向校验器注册手机号、鉴权模式、文件类型和存储驱动等业务规则。
func initCustomRules(validate *validator.Validate) error {
	err := validate.RegisterValidation("phone_number", func(fl validator.FieldLevel) bool {
		return phoneNumberRegex.MatchString(fl.Field().String())
	})
	if err != nil {
		return errors.New("注册 phone_number 校验规则失败")
	}

	err = validate.RegisterValidation("required_if_exist", requiredIf)
	if err != nil {
		return errors.New("注册 required_if_exist 校验规则失败")
	}

	err = validate.RegisterValidation("regexp", RegexpValidator)
	if err != nil {
		return errors.New("注册 regexp 校验规则失败")
	}

	err = validate.RegisterValidation("api_auth_mode", apiAuthModeValidator)
	if err != nil {
		return errors.New("注册 api_auth_mode 校验规则失败")
	}

	err = validate.RegisterValidation("storage_driver", func(fl validator.FieldLevel) bool {
		_, ok := filestorage.DefaultRegistry().Definition(fl.Field().String())
		return ok
	})
	if err != nil {
		return errors.New("注册 storage_driver 校验规则失败")
	}
	err = validate.RegisterValidation("storage_direct_driver", func(fl validator.FieldLevel) bool {
		definition, ok := filestorage.DefaultRegistry().Definition(fl.Field().String())
		return ok && definition.Capabilities.DirectUpload
	})
	if err != nil {
		return errors.New("注册 storage_direct_driver 校验规则失败")
	}
	err = validate.RegisterValidation("storage_multipart_driver", func(fl validator.FieldLevel) bool {
		definition, ok := filestorage.DefaultRegistry().Definition(fl.Field().String())
		return ok && definition.Capabilities.MultipartUpload
	})
	if err != nil {
		return errors.New("注册 storage_multipart_driver 校验规则失败")
	}
	return nil
}

// apiAuthModeValidator 校验 API 鉴权模式是否为 0 到 2 之间的整数，允许空指针。
func apiAuthModeValidator(fl validator.FieldLevel) bool {
	field := fl.Field()
	for field.Kind() == reflect.Ptr {
		if field.IsNil() {
			return true
		}
		field = field.Elem()
	}

	switch field.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		value := field.Int()
		return value >= 0 && value <= 2
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		value := field.Uint()
		return value <= 2
	default:
		return false
	}
}

// requiredIf 字段B存在时，字段A必填。
func requiredIf(fl validator.FieldLevel) bool {
	param := fl.Param()
	if param == "" {
		return false
	}

	params := make([]string, 0, 4)
	start := 0
	for i := 0; i < len(param); i++ {
		if param[i] == ' ' || param[i] == '\t' {
			if start < i {
				params = append(params, param[start:i])
			}
			start = i + 1
		}
	}
	if start < len(param) {
		params = append(params, param[start:])
	}

	if len(params) < 2 {
		return false
	}

	targetField := params[0]
	validValues := params[1:]
	fieldValue := fl.Field().String()

	targetFieldValue := fl.Parent().FieldByName(targetField)
	if !targetFieldValue.IsValid() {
		return true
	}

	switch targetFieldValue.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		targetInt := targetFieldValue.Int()
		for _, val := range validValues {
			if intVal, err := strconv.ParseInt(val, 10, 64); err == nil && targetInt == intVal {
				return fieldValue != ""
			}
		}
	case reflect.String:
		targetStr := targetFieldValue.String()
		for _, val := range validValues {
			if targetStr == val {
				return fieldValue != ""
			}
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		targetUint := targetFieldValue.Uint()
		for _, val := range validValues {
			if uintVal, err := strconv.ParseUint(val, 10, 64); err == nil && targetUint == uintVal {
				return fieldValue != ""
			}
		}
	case reflect.Float32, reflect.Float64:
		targetFloat := targetFieldValue.Float()
		for _, val := range validValues {
			if floatVal, err := strconv.ParseFloat(val, 64); err == nil && targetFloat == floatVal {
				return fieldValue != ""
			}
		}
	default:
		return false
	}

	return true
}
