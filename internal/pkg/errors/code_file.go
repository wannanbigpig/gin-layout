package errors

// 本组中英文响应文案分别在 zh-cn_file.go 和 en-us_file.go 中按常量名维护。

// 文件相关错误码（11000-11999）。
const (
	FileIdentifierInvalid            = 11001 // 读取文件时传入的文件标识格式不正确。
	FilePrivateAuthNeeded            = 11002 // 读取私有文件需要有效的登录身份。
	FileAccessDenied                 = 11003 // 当前请求无权读取该文件，或文件已过期。
	FileUploadPartialFail            = 11004 // 同批图片中既有上传成功项也有失败项。
	FileReferenced                   = 11005 // 文件仍有关联业务引用，常规删除被阻止。
	StorageTestFailed                = 11006 // 使用给定存储配置执行连通性测试失败。
	FolderNameExists                 = 11007 // 目标目录下已有同名文件夹。
	FolderNotEmpty                   = 11008 // 待删除的文件夹仍包含文件或子文件夹。
	FolderMoveInvalid                = 11009 // 目标文件夹位于当前文件夹自身或其子目录中。
	FolderNameInvalid                = 11010 // 提交的文件夹名称不符合命名规则。
	LocalStorageMultipartUnsupported = 11011 // 请求对本地存储使用分片上传。
	FileTooLarge                     = 11012 // 上传文件大小超过允许上限。
	FileMimeTypeNotAllowed           = 11013 // 上传文件的 MIME 类型不在允许范围内。
	FileNameExists                   = 11014 // 目标目录下已有同名文件。
	FileNameInvalid                  = 11015 // 提交的文件名称不符合命名规则。
	FileNotInTrash                   = 11016 // 回收站操作的目标文件未处于已删除状态。
)
