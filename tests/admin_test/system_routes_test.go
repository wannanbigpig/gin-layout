package admin_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/wannanbigpig/gin-layout/internal/model"
	e "github.com/wannanbigpig/gin-layout/internal/pkg/errors"
)

func TestSystemConfigWriteFlow(t *testing.T) {
	requireWritableDB(t)
	requireSystemModuleTables(t)

	configKeyPrefix := uniqueCompactTestName("cfg")
	configKey := configKeyPrefix + ".key"
	configNameZh := configKeyPrefix + "-zh"
	configNameEn := configKeyPrefix + "-en"
	updatedConfigValue := configKeyPrefix + "-updated"

	cleanupSysConfigsByKeyPrefix(t, configKeyPrefix)
	t.Cleanup(func() {
		cleanupSysConfigsByKeyPrefix(t, configKeyPrefix)
	})

	createBody := map[string]any{
		"config_key": configKey,
		"config_name_i18n": map[string]string{
			"zh-CN": configNameZh,
			"en-US": configNameEn,
		},
		"config_value": "init-value",
		"value_type":   1,
		"group_code":   "test",
		"status":       1,
		"sort":         10,
	}
	createBytes, _ := json.Marshal(createBody)
	createPayload := string(createBytes)
	createResp := postRequest("/admin/v1/system/config/create", &createPayload)
	createResult := decodeResult(t, createResp)
	assert.Equal(t, e.SUCCESS, createResult.Code, createResult.Msg)

	config := findSysConfigByKey(t, configKey)

	listResp := getRequest("/admin/v1/system/config/list", &url.Values{
		"page":       {"1"},
		"per_page":   {"20"},
		"config_key": {configKey},
	})
	listResult := decodeResult(t, listResp)
	assert.Equal(t, e.SUCCESS, listResult.Code, listResult.Msg)
	assert.True(t, collectionContainsFieldValue(listResult.Data, "config_key", configKey))

	detailResp := getRequest("/admin/v1/system/config/detail", &url.Values{
		"id": {strconv.FormatUint(uint64(config.ID), 10)},
	})
	detailResult := decodeResult(t, detailResp)
	assert.Equal(t, e.SUCCESS, detailResult.Code, detailResult.Msg)
	detailData, ok := detailResult.Data.(map[string]any)
	assert.True(t, ok)
	assert.Equal(t, configKey, detailData["config_key"])
	assert.NotEmpty(t, detailData["config_name"])
	configNameI18n, ok := detailData["config_name_i18n"].(map[string]any)
	assert.True(t, ok)
	assert.Equal(t, configNameZh, configNameI18n["zh-CN"])
	assert.Equal(t, configNameEn, configNameI18n["en-US"])

	valueResp := getRequest("/admin/v1/system/config/value", &url.Values{
		"config_key": {configKey},
	})
	valueResult := decodeResult(t, valueResp)
	assert.Equal(t, e.SUCCESS, valueResult.Code, valueResult.Msg)
	valueData, ok := valueResult.Data.(map[string]any)
	assert.True(t, ok)
	assert.Equal(t, configKey, valueData["config_key"])
	assert.Equal(t, "init-value", valueData["config_value"])

	updateBody := map[string]any{
		"id":         config.ID,
		"config_key": configKey,
		"config_name_i18n": map[string]string{
			"en-US": configNameEn + "-u",
		},
		"config_value": updatedConfigValue,
		"value_type":   1,
		"group_code":   "test",
		"status":       1,
		"sort":         20,
	}
	updateBytes, _ := json.Marshal(updateBody)
	updatePayload := string(updateBytes)
	updateResp := postRequest("/admin/v1/system/config/update", &updatePayload)
	updateResult := decodeResult(t, updateResp)
	assert.Equal(t, e.SUCCESS, updateResult.Code, updateResult.Msg)

	refeshBody := `{}`
	refreshResp := postRequest("/admin/v1/system/config/refresh", &refeshBody)
	refreshResult := decodeResult(t, refreshResp)
	assert.Equal(t, e.SUCCESS, refreshResult.Code, refreshResult.Msg)

	updatedDetailResp := getRequest("/admin/v1/system/config/detail", &url.Values{
		"id": {strconv.FormatUint(uint64(config.ID), 10)},
	})
	updatedDetailResult := decodeResult(t, updatedDetailResp)
	assert.Equal(t, e.SUCCESS, updatedDetailResult.Code, updatedDetailResult.Msg)
	updatedDetailData, ok := updatedDetailResult.Data.(map[string]any)
	assert.True(t, ok)
	assert.Equal(t, updatedConfigValue, updatedDetailData["config_value"])
	updatedNameI18n, ok := updatedDetailData["config_name_i18n"].(map[string]any)
	assert.True(t, ok)
	assert.Equal(t, configNameZh, updatedNameI18n["zh-CN"])
	assert.Equal(t, configNameEn+"-u", updatedNameI18n["en-US"])

	deleteBytes, _ := json.Marshal(map[string]any{"id": config.ID})
	deletePayload := string(deleteBytes)
	deleteResp := postRequest("/admin/v1/system/config/delete", &deletePayload)
	deleteResult := decodeResult(t, deleteResp)
	assert.Equal(t, e.SUCCESS, deleteResult.Code, deleteResult.Msg)

	deletedDetailResp := getRequest("/admin/v1/system/config/detail", &url.Values{
		"id": {strconv.FormatUint(uint64(config.ID), 10)},
	})
	deletedDetailResult := decodeResult(t, deletedDetailResp)
	assert.Equal(t, e.NotFound, deletedDetailResult.Code)
}

func TestSystemConfigUpdateOmittedLocaleKeepsExistingTranslation(t *testing.T) {
	requireWritableDB(t)
	requireSystemModuleTables(t)

	configKeyPrefix := uniqueCompactTestName("cfgpatch")
	configKey := configKeyPrefix + ".key"
	configNameZh := configKeyPrefix + "-zh"
	configNameEn := configKeyPrefix + "-en"

	cleanupSysConfigsByKeyPrefix(t, configKeyPrefix)
	t.Cleanup(func() {
		cleanupSysConfigsByKeyPrefix(t, configKeyPrefix)
	})

	createBody := map[string]any{
		"config_key": configKey,
		"config_name_i18n": map[string]string{
			"zh-CN": configNameZh,
			"en-US": configNameEn,
		},
		"config_value": "init-value",
		"value_type":   1,
		"group_code":   "test",
		"status":       1,
		"sort":         10,
	}
	createBytes, _ := json.Marshal(createBody)
	createPayload := string(createBytes)
	createResp := postRequest("/admin/v1/system/config/create", &createPayload)
	createResult := decodeResult(t, createResp)
	assert.Equal(t, e.SUCCESS, createResult.Code, createResult.Msg)

	config := findSysConfigByKey(t, configKey)

	updateBody := map[string]any{
		"id":         config.ID,
		"config_key": configKey,
		"config_name_i18n": map[string]string{
			"en-US": configNameEn + "-patched",
		},
		"config_value": "patched-value",
		"value_type":   1,
		"group_code":   "test",
		"status":       1,
		"sort":         20,
	}
	updateBytes, _ := json.Marshal(updateBody)
	updatePayload := string(updateBytes)
	updateResp := postRequest("/admin/v1/system/config/update", &updatePayload)
	updateResult := decodeResult(t, updateResp)
	assert.Equal(t, e.SUCCESS, updateResult.Code, updateResult.Msg)

	detailResp := getRequest("/admin/v1/system/config/detail", &url.Values{
		"id": {strconv.FormatUint(uint64(config.ID), 10)},
	})
	detailResult := decodeResult(t, detailResp)
	assert.Equal(t, e.SUCCESS, detailResult.Code, detailResult.Msg)
	detailData, ok := detailResult.Data.(map[string]any)
	assert.True(t, ok)
	configNameI18n, ok := detailData["config_name_i18n"].(map[string]any)
	assert.True(t, ok)
	assert.Equal(t, configNameZh, configNameI18n["zh-CN"])
	assert.Equal(t, configNameEn+"-patched", configNameI18n["en-US"])

	stored, err := model.NewSysConfigI18n().LocaleNameMapByConfigID(config.ID)
	assert.NoError(t, err)
	assert.Equal(t, map[string]string{
		"zh-CN": configNameZh,
		"en-US": configNameEn + "-patched",
	}, stored)
}

func TestSystemConfigSensitiveDetailAndMaskedUpdate(t *testing.T) {
	requireWritableDB(t)
	requireSystemModuleTables(t)

	configKeyPrefix := uniqueCompactTestName("cfgsecret")
	configKey := configKeyPrefix + ".key"
	secretValue := configKeyPrefix + "-secret"
	cleanupSysConfigsByKeyPrefix(t, configKeyPrefix)
	t.Cleanup(func() { cleanupSysConfigsByKeyPrefix(t, configKeyPrefix) })

	createBody := map[string]any{
		"config_key": configKey,
		"config_name_i18n": map[string]string{
			"zh-CN": configKeyPrefix,
		},
		"config_value": secretValue,
		"value_type":   1,
		"group_code":   "test",
		"is_sensitive": 1,
		"status":       1,
	}
	createBytes, _ := json.Marshal(createBody)
	createPayload := string(createBytes)
	assert.Equal(t, e.SUCCESS, decodeResult(t, postRequest("/admin/v1/system/config/create", &createPayload)).Code)

	config := findSysConfigByKey(t, configKey)
	detailResult := decodeResult(t, getRequest("/admin/v1/system/config/detail", &url.Values{
		"id": {strconv.FormatUint(uint64(config.ID), 10)},
	}))
	assert.Equal(t, e.SUCCESS, detailResult.Code, detailResult.Msg)
	detailData, ok := detailResult.Data.(map[string]any)
	assert.True(t, ok)
	assert.Equal(t, "******", detailData["config_value"])

	updateBody := map[string]any{
		"id":         config.ID,
		"config_key": configKey,
		"config_name_i18n": map[string]string{
			"zh-CN": configKeyPrefix,
		},
		"config_value": "******",
		"value_type":   1,
		"group_code":   "test",
		"is_sensitive": 1,
		"status":       1,
	}
	updateBytes, _ := json.Marshal(updateBody)
	updatePayload := string(updateBytes)
	assert.Equal(t, e.SUCCESS, decodeResult(t, postRequest("/admin/v1/system/config/update", &updatePayload)).Code)

	stored := findSysConfigByKey(t, configKey)
	assert.Equal(t, secretValue, stored.ConfigValue)
}

func TestSystemConfigGenericUpdateRejectsDedicatedManagedConfig(t *testing.T) {
	requireWritableDB(t)
	requireSystemModuleTables(t)

	// storage.* 已迁到专用表；用仍在 sys_config 中的专属键验证通用 update 拒绝逻辑。
	config := findSysConfigByKey(t, "audit.sensitive_fields")
	updateBody := map[string]any{
		"id":         config.ID,
		"config_key": config.ConfigKey,
		"config_name_i18n": map[string]string{
			"zh-CN": "数据脱敏字段配置",
		},
		"config_value": "******",
		"value_type":   config.ValueType,
		"group_code":   config.GroupCode,
		"is_sensitive": config.IsSensitive,
		"is_visible":   config.IsVisible,
		"manage_tab":   config.ManageTab,
		"status":       config.Status,
		"sort":         config.Sort,
		"remark":       config.Remark,
	}
	updateBytes, _ := json.Marshal(updateBody)
	updatePayload := string(updateBytes)
	result := decodeResult(t, postRequest("/admin/v1/system/config/update", &updatePayload))
	assert.Equal(t, e.AuthorizationErr, result.Code, result.Msg)
}

func TestSystemConfigVisibilityTabsAndHiddenSaveFlags(t *testing.T) {
	requireWritableDB(t)
	requireSystemModuleTables(t)

	// storage.* 已迁移到 sys_storage_config 专用表，不再作为 sys_config 隐藏键初始化。
	hiddenKeys := []string{
		"audit.sensitive_fields",
	}

	listResp := getRequest("/admin/v1/system/config/list", &url.Values{
		"page":     {"1"},
		"per_page": {"50"},
	})
	listResult := decodeResult(t, listResp)
	assert.Equal(t, e.SUCCESS, listResult.Code, listResult.Msg)
	for _, key := range hiddenKeys {
		assert.False(t, collectionContainsFieldValue(listResult.Data, "config_key", key))
	}

	includeHiddenResp := getRequest("/admin/v1/system/config/list", &url.Values{
		"page":           {"1"},
		"per_page":       {"50"},
		"include_hidden": {"1"},
	})
	includeHiddenResult := decodeResult(t, includeHiddenResp)
	assert.Equal(t, e.SUCCESS, includeHiddenResult.Code, includeHiddenResult.Msg)
	for _, key := range hiddenKeys {
		assert.True(t, collectionContainsFieldValue(includeHiddenResult.Data, "config_key", key))
	}

	storageBody := map[string]any{
		"active_driver": "local",
		"config": map[string]any{
			"local": map[string]any{},
			"aliyun_oss": map[string]any{
				"bucket":            "",
				"endpoint":          "",
				"access_key_id":     "",
				"access_key_secret": "",
				"public_url":        "",
				"private_url":       "",
			},
			"s3": map[string]any{
				"bucket":            "",
				"region":            "",
				"endpoint":          "",
				"access_key_id":     "",
				"secret_access_key": "",
				"session_token":     "",
				"public_url":        "",
				"private_url":       "",
			},
			"signed_url_ttl_seconds": 300,
			"max_file_size_mb":       10,
			"allowed_mime_types":     []string{},
		},
	}
	storageBytes, _ := json.Marshal(storageBody)
	storagePayload := string(storageBytes)
	storageResp := postRequest("/admin/v1/system/storage/config", &storagePayload)
	storageResult := decodeResult(t, storageResp)
	assert.Equal(t, e.SUCCESS, storageResult.Code, storageResult.Msg)

	auditBody := map[string]any{
		"common":          []string{"password"},
		"request_header":  []string{"authorization"},
		"request_body":    []string{"secret"},
		"response_header": []string{},
		"response_body":   []string{},
	}
	// 写脱敏配置前保存原值，结束后恢复，避免共享测试库被永久改小。
	prevMaskResp := getRequest("/admin/v1/log/request/mask-config", nil)
	var prevMask any
	if prevMaskResp.Code == http.StatusOK {
		if prevResult := decodeResult(t, prevMaskResp); prevResult.Code == e.SUCCESS {
			prevMask = prevResult.Data
		}
	}
	if prevMask != nil {
		defer func() {
			restoreBytes, _ := json.Marshal(prevMask)
			restorePayload := string(restoreBytes)
			_ = postRequest("/admin/v1/log/request/mask-config", &restorePayload)
		}()
	}
	auditBytes, _ := json.Marshal(auditBody)
	auditPayload := string(auditBytes)
	auditResp := postRequest("/admin/v1/log/request/mask-config", &auditPayload)
	auditResult := decodeResult(t, auditResp)
	assert.Equal(t, e.SUCCESS, auditResult.Code, auditResult.Msg)

	// storage 配置存放在专用表 sys_storage_config，不再断言 sys_config 键。
	storageRow := model.NewSysStorageConfig()
	storageDB, err := storageRow.GetDB()
	if err != nil {
		t.Fatalf("查询存储配置表失败: %v", err)
	}
	if err := storageDB.Where("id = ? AND deleted_at = 0", 1).First(storageRow).Error; err != nil {
		t.Fatalf("测试库缺少 sys_storage_config id=1 初始行，请先 init-system: %v", err)
	}
	assert.Equal(t, "local", storageRow.ActiveDriver)

	auditConfig := findSysConfigByKey(t, "audit.sensitive_fields")
	assert.Equal(t, uint8(0), auditConfig.IsVisible)
	assert.Equal(t, "audit_mask", auditConfig.ManageTab)
}

func TestTaskRunStatusOptionsUseSeededNumericCodes(t *testing.T) {
	resp := getRequest("/admin/v1/system/dict/options", &url.Values{"type_code": {"task_run_status"}})
	var result struct {
		Code int
		Data struct {
			Result []struct {
				Value uint8
				Tag   string `json:"tag_type"`
			}
		}
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if resp.Code != http.StatusOK || result.Code != e.SUCCESS {
		t.Fatalf("dictionary options: HTTP %d, code %d", resp.Code, result.Code)
	}
	if len(result.Data.Result) != int(model.TaskRunStatusCanceling) {
		t.Fatalf("dictionary status options = %+v, want 1 through %d", result.Data.Result, model.TaskRunStatusCanceling)
	}
	tags := make(map[uint8]string, len(result.Data.Result))
	for _, item := range result.Data.Result {
		tags[item.Value] = item.Tag
	}
	for status := model.TaskRunStatusPending; status <= model.TaskRunStatusCanceling; status++ {
		if _, ok := tags[status]; !ok {
			t.Fatalf("missing task run status %d", status)
		}
	}
	if tags[model.TaskRunStatusSuccess] != "success" || tags[model.TaskRunStatusCanceling] != "warning" {
		t.Fatalf("unexpected status tags: %+v", tags)
	}
}

func TestSystemDictBuiltinValueFlow(t *testing.T) {
	requireWritableDB(t)
	query := url.Values{"type_code": {"yes_no"}, "value": {"0"}, "sort_by": {"value"}, "sort_order": {"1"}}
	reply := decodeResult(t, getRequest("/admin/v1/system/dict/item/list", &query))
	if reply.Code != e.SUCCESS || !collectionContainsFieldValue(reply.Data, "value", float64(0)) ||
		collectionContainsFieldValue(reply.Data, "value", float64(1)) {
		t.Fatalf("zero-valued item filter: %+v", reply)
	}
	options := decodeResult(t, getRequest("/admin/v1/system/dict/options", &url.Values{"type_code": {"yes_no"}}))
	if options.Code != e.SUCCESS || !plainListContainsFieldValue(options.Data, "value", float64(0)) {
		t.Fatalf("zero-valued option: %+v", options)
	}
	row := reply.Data.(map[string]any)["data"].([]any)[0].(map[string]any)
	for _, tc := range []struct {
		value any
		code  int
	}{
		{0, e.SUCCESS}, // 编辑回填同一个数字零是合法的，也保留该内置项的其他属性。
		{"0", e.InvalidParameter},
		{1, e.InvalidParameter}, // 内置项的实际编号受保护。
		{99, e.InvalidParameter},
		{nil, e.InvalidParameter},
	} {
		row["value"] = tc.value
		body, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		payload := string(body)
		got := decodeResult(t, postRequest("/admin/v1/system/dict/item/update", &payload))
		if got.Code != tc.code {
			t.Fatalf("update value %#v: got %d (%s), want %d", tc.value, got.Code, got.Msg, tc.code)
		}
	}
}

func TestSystemDictWriteFlow(t *testing.T) {
	requireWritableDB(t)
	requireSystemModuleTables(t)

	typeCodePrefix := uniqueCompactTestName("dict")
	typeCode := typeCodePrefix + "_type"
	typeNameZh := typeCodePrefix + "-zh"
	typeNameEn := typeCodePrefix + "-en"
	itemValue := "001"
	itemLabelZh := typeCodePrefix + "-label-zh"
	itemLabelEn := typeCodePrefix + "-label-en"

	cleanupSysDictByTypeCodePrefix(t, typeCodePrefix)
	t.Cleanup(func() {
		cleanupSysDictByTypeCodePrefix(t, typeCodePrefix)
	})

	createTypeBody := map[string]any{
		"type_code": typeCode,
		"type_name_i18n": map[string]string{
			"zh-CN": typeNameZh,
			"en-US": typeNameEn,
		},
		"status": 1,
		"sort":   10,
	}
	createTypeBytes, _ := json.Marshal(createTypeBody)
	createTypePayload := string(createTypeBytes)
	createTypeResp := postRequest("/admin/v1/system/dict/type/create", &createTypePayload)
	createTypeResult := decodeResult(t, createTypeResp)
	assert.Equal(t, e.SUCCESS, createTypeResult.Code, createTypeResult.Msg)

	dictType := findSysDictTypeByCode(t, typeCode)

	typeListResp := getRequest("/admin/v1/system/dict/type/list", &url.Values{
		"page":      {"1"},
		"per_page":  {"20"},
		"type_code": {typeCode},
	})
	typeListResult := decodeResult(t, typeListResp)
	assert.Equal(t, e.SUCCESS, typeListResult.Code, typeListResult.Msg)
	assert.True(t, collectionContainsFieldValue(typeListResult.Data, "type_code", typeCode))

	typeDetailResp := getRequest("/admin/v1/system/dict/type/detail", &url.Values{
		"id": {strconv.FormatUint(uint64(dictType.ID), 10)},
	})
	typeDetailResult := decodeResult(t, typeDetailResp)
	assert.Equal(t, e.SUCCESS, typeDetailResult.Code, typeDetailResult.Msg)
	typeDetailData, ok := typeDetailResult.Data.(map[string]any)
	assert.True(t, ok)
	typeNameI18n, ok := typeDetailData["type_name_i18n"].(map[string]any)
	assert.True(t, ok)
	assert.Equal(t, typeNameZh, typeNameI18n["zh-CN"])
	assert.Equal(t, typeNameEn, typeNameI18n["en-US"])

	rejectTypeCodeUpdateBody := map[string]any{
		"id":        dictType.ID,
		"type_code": typeCode + "_new",
		"type_name_i18n": map[string]string{
			"en-US": typeNameEn + "-rejected",
		},
		"status": 1,
		"sort":   20,
	}
	rejectTypeCodeUpdateBytes, _ := json.Marshal(rejectTypeCodeUpdateBody)
	rejectTypeCodeUpdatePayload := string(rejectTypeCodeUpdateBytes)
	rejectTypeCodeUpdateResp := postRequest("/admin/v1/system/dict/type/update", &rejectTypeCodeUpdatePayload)
	rejectTypeCodeUpdateResult := decodeResult(t, rejectTypeCodeUpdateResp)
	assert.Equal(t, e.InvalidParameter, rejectTypeCodeUpdateResult.Code, rejectTypeCodeUpdateResult.Msg)

	dictType = findSysDictTypeByCode(t, typeCode)
	assert.Equal(t, typeCode, dictType.TypeCode)

	updateTypeBody := map[string]any{
		"id": dictType.ID,
		"type_name_i18n": map[string]string{
			"en-US": typeNameEn + "-u",
		},
		"status": 1,
		"sort":   20,
	}
	updateTypeBytes, _ := json.Marshal(updateTypeBody)
	updateTypePayload := string(updateTypeBytes)
	updateTypeResp := postRequest("/admin/v1/system/dict/type/update", &updateTypePayload)
	updateTypeResult := decodeResult(t, updateTypeResp)
	assert.Equal(t, e.SUCCESS, updateTypeResult.Code, updateTypeResult.Msg)

	createItemBody := map[string]any{
		"type_code": typeCode,
		"label_i18n": map[string]string{
			"zh-CN": itemLabelZh,
			"en-US": itemLabelEn,
		},
		"value":      itemValue,
		"color":      "success",
		"tag_type":   "success",
		"is_default": 1,
		"status":     1,
		"sort":       10,
	}
	createItemBody["value"] = 1
	wrongBytes, _ := json.Marshal(createItemBody)
	wrongPayload := string(wrongBytes)
	wrongResult := decodeResult(t, postRequest("/admin/v1/system/dict/item/create", &wrongPayload))
	assert.Equal(t, e.InvalidParameter, wrongResult.Code, wrongResult.Msg)
	createItemBody["value"] = itemValue
	createItemBytes, _ := json.Marshal(createItemBody)
	createItemPayload := string(createItemBytes)
	createItemResp := postRequest("/admin/v1/system/dict/item/create", &createItemPayload)
	createItemResult := decodeResult(t, createItemResp)
	assert.Equal(t, e.SUCCESS, createItemResult.Code, createItemResult.Msg)

	item := findSysDictItemByTypeAndValue(t, typeCode, itemValue)

	if item.TextValue == nil || *item.TextValue != itemValue || item.NumberValue != nil {
		t.Fatalf("custom dictionary stored value %#v, number_value %#v", item.TextValue, item.NumberValue)
	}

	itemListResp := getRequest("/admin/v1/system/dict/item/list", &url.Values{
		"page":      {"1"},
		"per_page":  {"20"},
		"type_code": {typeCode},
	})
	itemListResult := decodeResult(t, itemListResp)
	assert.Equal(t, e.SUCCESS, itemListResult.Code, itemListResult.Msg)
	assert.True(t, collectionContainsFieldValue(itemListResult.Data, "value", itemValue))

	optionsResp := getRequest("/admin/v1/system/dict/options", &url.Values{
		"type_code": {typeCode},
	})
	optionsResult := decodeResult(t, optionsResp)
	assert.Equal(t, e.SUCCESS, optionsResult.Code, optionsResult.Msg)
	assert.True(t, plainListContainsFieldValue(optionsResult.Data, "value", itemValue))

	updateItemBody := map[string]any{
		"id":        item.ID,
		"type_code": typeCode,
		"label_i18n": map[string]string{
			"en-US": itemLabelEn + "-u",
		},
		"value":      itemValue,
		"color":      "info",
		"tag_type":   "warning",
		"is_default": 1,
		"status":     1,
		"sort":       15,
	}
	updateItemBytes, _ := json.Marshal(updateItemBody)
	updateItemPayload := string(updateItemBytes)
	updateItemResp := postRequest("/admin/v1/system/dict/item/update", &updateItemPayload)
	updateItemResult := decodeResult(t, updateItemResp)
	assert.Equal(t, e.SUCCESS, updateItemResult.Code, updateItemResult.Msg)

	deleteItemBytes, _ := json.Marshal(map[string]any{"id": item.ID})
	deleteItemPayload := string(deleteItemBytes)
	deleteItemResp := postRequest("/admin/v1/system/dict/item/delete", &deleteItemPayload)
	deleteItemResult := decodeResult(t, deleteItemResp)
	assert.Equal(t, e.SUCCESS, deleteItemResult.Code, deleteItemResult.Msg)

	deleteTypeBytes, _ := json.Marshal(map[string]any{"id": dictType.ID})
	deleteTypePayload := string(deleteTypeBytes)
	deleteTypeResp := postRequest("/admin/v1/system/dict/type/delete", &deleteTypePayload)
	deleteTypeResult := decodeResult(t, deleteTypeResp)
	assert.Equal(t, e.SUCCESS, deleteTypeResult.Code, deleteTypeResult.Msg)

	deletedTypeDetailResp := getRequest("/admin/v1/system/dict/type/detail", &url.Values{
		"id": {strconv.FormatUint(uint64(dictType.ID), 10)},
	})
	deletedTypeDetailResult := decodeResult(t, deletedTypeDetailResp)
	assert.Equal(t, e.NotFound, deletedTypeDetailResult.Code)
}

func TestSystemDictUpdateOmittedLocaleKeepsExistingTranslations(t *testing.T) {
	requireWritableDB(t)
	requireSystemModuleTables(t)

	typeCodePrefix := uniqueCompactTestName("dictpatch")
	typeCode := typeCodePrefix + "_type"
	typeNameZh := typeCodePrefix + "-zh"
	typeNameEn := typeCodePrefix + "-en"
	itemValue := "v1"
	itemLabelZh := typeCodePrefix + "-label-zh"
	itemLabelEn := typeCodePrefix + "-label-en"

	cleanupSysDictByTypeCodePrefix(t, typeCodePrefix)
	t.Cleanup(func() {
		cleanupSysDictByTypeCodePrefix(t, typeCodePrefix)
	})

	createTypeBody := map[string]any{
		"type_code": typeCode,
		"type_name_i18n": map[string]string{
			"zh-CN": typeNameZh,
			"en-US": typeNameEn,
		},
		"status": 1,
		"sort":   10,
	}
	createTypeBytes, _ := json.Marshal(createTypeBody)
	createTypePayload := string(createTypeBytes)
	createTypeResp := postRequest("/admin/v1/system/dict/type/create", &createTypePayload)
	createTypeResult := decodeResult(t, createTypeResp)
	assert.Equal(t, e.SUCCESS, createTypeResult.Code, createTypeResult.Msg)

	dictType := findSysDictTypeByCode(t, typeCode)

	updateTypeBody := map[string]any{
		"id": dictType.ID,
		"type_name_i18n": map[string]string{
			"en-US": typeNameEn + "-patched",
		},
		"status": 1,
		"sort":   20,
	}
	updateTypeBytes, _ := json.Marshal(updateTypeBody)
	updateTypePayload := string(updateTypeBytes)
	updateTypeResp := postRequest("/admin/v1/system/dict/type/update", &updateTypePayload)
	updateTypeResult := decodeResult(t, updateTypeResp)
	assert.Equal(t, e.SUCCESS, updateTypeResult.Code, updateTypeResult.Msg)

	typeDetailResp := getRequest("/admin/v1/system/dict/type/detail", &url.Values{
		"id": {strconv.FormatUint(uint64(dictType.ID), 10)},
	})
	typeDetailResult := decodeResult(t, typeDetailResp)
	assert.Equal(t, e.SUCCESS, typeDetailResult.Code, typeDetailResult.Msg)
	typeDetailData, ok := typeDetailResult.Data.(map[string]any)
	assert.True(t, ok)
	typeNameI18n, ok := typeDetailData["type_name_i18n"].(map[string]any)
	assert.True(t, ok)
	assert.Equal(t, typeNameZh, typeNameI18n["zh-CN"])
	assert.Equal(t, typeNameEn+"-patched", typeNameI18n["en-US"])

	storedTypeNames, err := model.NewSysDictTypeI18n().LocaleNameMapByTypeID(dictType.ID)
	assert.NoError(t, err)
	assert.Equal(t, map[string]string{
		"zh-CN": typeNameZh,
		"en-US": typeNameEn + "-patched",
	}, storedTypeNames)

	createItemBody := map[string]any{
		"type_code": typeCode,
		"label_i18n": map[string]string{
			"zh-CN": itemLabelZh,
			"en-US": itemLabelEn,
		},
		"value":      itemValue,
		"color":      "success",
		"tag_type":   "success",
		"is_default": 1,
		"status":     1,
		"sort":       10,
	}
	createItemBytes, _ := json.Marshal(createItemBody)
	createItemPayload := string(createItemBytes)
	createItemResp := postRequest("/admin/v1/system/dict/item/create", &createItemPayload)
	createItemResult := decodeResult(t, createItemResp)
	assert.Equal(t, e.SUCCESS, createItemResult.Code, createItemResult.Msg)

	item := findSysDictItemByTypeAndValue(t, typeCode, itemValue)

	updateItemBody := map[string]any{
		"id":        item.ID,
		"type_code": typeCode,
		"label_i18n": map[string]string{
			"en-US": itemLabelEn + "-patched",
		},
		"value":      itemValue,
		"color":      "info",
		"tag_type":   "warning",
		"is_default": 1,
		"status":     1,
		"sort":       15,
	}
	updateItemBytes, _ := json.Marshal(updateItemBody)
	updateItemPayload := string(updateItemBytes)
	updateItemResp := postRequest("/admin/v1/system/dict/item/update", &updateItemPayload)
	updateItemResult := decodeResult(t, updateItemResp)
	assert.Equal(t, e.SUCCESS, updateItemResult.Code, updateItemResult.Msg)

	storedLabels, err := model.NewSysDictItemI18n().LocaleLabelMapByItemID(item.ID)
	assert.NoError(t, err)
	assert.Equal(t, map[string]string{
		"zh-CN": itemLabelZh,
		"en-US": itemLabelEn + "-patched",
	}, storedLabels)
}

func TestSystemConfigProtectedRoutesRequireLogin(t *testing.T) {
	postCases := []struct {
		name  string
		route string
		body  string
	}{
		{name: "系统参数创建需要登录", route: "/admin/v1/system/config/create", body: `{}`},
		{name: "系统参数更新需要登录", route: "/admin/v1/system/config/update", body: `{}`},
		{name: "系统参数删除需要登录", route: "/admin/v1/system/config/delete", body: `{}`},
		{name: "系统参数刷新缓存需要登录", route: "/admin/v1/system/config/refresh", body: `{}`},
	}
	for _, tc := range postCases {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.body
			resp := anonymousPostRequest(tc.route, &body)

			assert.Equal(t, http.StatusUnauthorized, resp.Code)
			result := decodeResult(t, resp)
			assert.Equal(t, e.NotLogin, result.Code)
		})
	}

	getCases := []struct {
		name  string
		route string
		query *url.Values
	}{
		{name: "系统参数列表需要登录", route: "/admin/v1/system/config/list", query: &url.Values{"page": {"1"}}},
		{name: "系统参数详情需要登录", route: "/admin/v1/system/config/detail", query: &url.Values{"id": {"1"}}},
		{name: "系统参数值需要登录", route: "/admin/v1/system/config/value", query: &url.Values{"config_key": {"auth.login_lock_enabled"}}},
	}
	for _, tc := range getCases {
		t.Run(tc.name, func(t *testing.T) {
			resp := anonymousGetRequest(tc.route, tc.query)

			assert.Equal(t, http.StatusUnauthorized, resp.Code)
			result := decodeResult(t, resp)
			assert.Equal(t, e.NotLogin, result.Code)
		})
	}
}

func TestSystemDictProtectedRoutesRequireLogin(t *testing.T) {
	postCases := []struct {
		name  string
		route string
		body  string
	}{
		{name: "字典类型创建需要登录", route: "/admin/v1/system/dict/type/create", body: `{}`},
		{name: "字典类型更新需要登录", route: "/admin/v1/system/dict/type/update", body: `{}`},
		{name: "字典类型删除需要登录", route: "/admin/v1/system/dict/type/delete", body: `{}`},
		{name: "字典项创建需要登录", route: "/admin/v1/system/dict/item/create", body: `{}`},
		{name: "字典项更新需要登录", route: "/admin/v1/system/dict/item/update", body: `{}`},
		{name: "字典项删除需要登录", route: "/admin/v1/system/dict/item/delete", body: `{}`},
	}
	for _, tc := range postCases {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.body
			resp := anonymousPostRequest(tc.route, &body)

			assert.Equal(t, http.StatusUnauthorized, resp.Code)
			result := decodeResult(t, resp)
			assert.Equal(t, e.NotLogin, result.Code)
		})
	}

	getCases := []struct {
		name  string
		route string
		query *url.Values
	}{
		{name: "字典类型列表需要登录", route: "/admin/v1/system/dict/type/list", query: &url.Values{"page": {"1"}}},
		{name: "字典类型详情需要登录", route: "/admin/v1/system/dict/type/detail", query: &url.Values{"id": {"1"}}},
		{name: "字典项列表需要登录", route: "/admin/v1/system/dict/item/list", query: &url.Values{"type_code": {"common_status"}}},
		{name: "字典选项需要登录", route: "/admin/v1/system/dict/options", query: &url.Values{"type_code": {"common_status"}}},
	}
	for _, tc := range getCases {
		t.Run(tc.name, func(t *testing.T) {
			resp := anonymousGetRequest(tc.route, tc.query)

			assert.Equal(t, http.StatusUnauthorized, resp.Code)
			result := decodeResult(t, resp)
			assert.Equal(t, e.NotLogin, result.Code)
		})
	}
}

func collectionContainsFieldValue(collectionData any, field string, target any) bool {
	collectionMap, ok := collectionData.(map[string]any)
	if !ok {
		return false
	}
	rows, ok := collectionMap["data"].([]any)
	if !ok {
		return false
	}
	for _, row := range rows {
		rowMap, ok := row.(map[string]any)
		if !ok {
			continue
		}
		if rowMap[field] == target {
			return true
		}
	}
	return false
}

func plainListContainsFieldValue(data any, field string, target any) bool {
	rows, ok := data.([]any)
	if !ok {
		// 全局 response.WithData 对非 object 数据会包装为 data.result。
		if wrapper, ok := data.(map[string]any); ok {
			if result, exists := wrapper["result"]; exists {
				rows, ok = result.([]any)
				if !ok {
					return false
				}
			} else {
				return false
			}
		} else {
			return false
		}
	}
	for _, row := range rows {
		rowMap, ok := row.(map[string]any)
		if !ok {
			continue
		}
		if rowMap[field] == target {
			return true
		}
	}
	return false
}

// requireSystemModuleTables 确认系统参数/字典相关表已迁移。
func requireSystemModuleTables(t *testing.T) {
	t.Helper()
	db, err := model.GetDB()
	if err != nil {
		t.Fatalf("测试配置中的数据库不可用: %v", err)
	}
	requiredTables := []string{
		"sys_config",
		"sys_config_i18n",
		"sys_dict_type",
		"sys_dict_type_i18n",
		"sys_dict_item",
		"sys_dict_item_i18n",
	}
	for _, table := range requiredTables {
		if !db.Migrator().HasTable(table) {
			t.Fatalf("测试配置中的数据库缺少表 %s，请先执行 migrate up 或 init-system", table)
		}
	}
}
