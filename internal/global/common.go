package global

const (
	// PerPage 是分页查询未指定每页条数时的默认值。
	PerPage = 10
	// MaxPerPage 限制单页最多返回的记录数。
	MaxPerPage = 200
	// Yes 是“是否”字段中表示“是”的数值 1。
	Yes uint8 = 1
	// No 是“是否”字段中表示“否”的数值 0。
	No uint8 = 0
	// ChinaCountryCode 是管理员手机号未指定国家码时使用的中国区号 86。
	ChinaCountryCode = "86"
)

// Version 是默认版本号；Release 构建可通过 -ldflags 注入 Git Tag。
var Version = "0.12.0"

// BuildCommit 保存构建时的 Git 提交标识，未注入时为 unknown。
var BuildCommit = "unknown"

// BuildTime 保存构建脚本注入的 UTC 构建时间，未注入时为 unknown。
var BuildTime = "unknown"

// BuildDirty 记录构建时工作区是否有未提交改动，true=有，false=无，unknown=未注入。
var BuildDirty = "unknown"
