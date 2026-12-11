package utils

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

const (
	// 标识经过 Office 包结构校验的 Excel 工作簿格式。
	MIMEOfficeXLSX = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	// 标识经过 Office 包结构校验的 Word 文档格式。
	MIMEOfficeDOCX = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"

	// 分别约束目录分配、元数据解压和正文 XML，正文使用较大的独立预算。
	maxOfficeZIPEntries = 2048
	// 检查 ZIP 中央目录时允许读取的最大字节数。
	maxOfficeDirectoryBytes = 1 << 20
	// 读取单个 Office 元数据部件时允许的最大解压字节数。
	maxOfficeMetadataBytes = 256 << 10
	// 读取 Office 主文档 XML 时允许的最大解压字节数。
	maxOfficeMainPartBytes = 16 << 20
	// 限制受检 Office XML 的元素嵌套层数。
	maxOfficeXMLDepth = 64

	// Office 包内容类型清单使用的 XML 命名空间。
	officeContentTypesNS = "http://schemas.openxmlformats.org/package/2006/content-types"
	// Office 包部件关系清单使用的 XML 命名空间。
	officeRelationshipsNS = "http://schemas.openxmlformats.org/package/2006/relationships"
)

var (
	// ErrInvalidOfficeArchive 表示待识别的 Office 压缩包损坏或文档结构不一致。
	ErrInvalidOfficeArchive = errors.New("invalid Office archive")
	// ErrOfficeArchiveLimitExceeded 表示 ZIP 目录或 XML 超出检查上限，或包使用了此检查不支持的 ZIP64 格式。
	ErrOfficeArchiveLimitExceeded = errors.New("Office archive inspection limit exceeded")
)

// DetectOfficeMIME 根据包关系、内容类型及主文档 XML 识别 XLSX/DOCX。
// 普通 ZIP 返回空 MIME；损坏/歧义的 Office 包和超出检查预算的 ZIP 返回可识别错误。
// 不解压到目录；底层 I/O 错误保留原值。ZIP64 不在此有界检查支持范围内。
func DetectOfficeMIME(reader io.ReaderAt, size int64) (string, error) {
	if err := checkOfficeZIPDirectory(reader, size); err != nil {
		return "", err
	}
	archive, err := zip.NewReader(reader, size)
	if err != nil {
		return "", officeArchiveError(err)
	}
	files := make(map[string]*zip.File, len(archive.File))
	for _, file := range archive.File {
		files[file.Name] = file
	}
	if files["[Content_Types].xml"] == nil {
		return "", nil
	}
	// OPC 部件名不能靠路径归一化或大小写碰撞指向不同的 ZIP 条目。
	seen := make(map[string]bool, len(archive.File))
	for _, file := range archive.File {
		name := strings.TrimSuffix(file.Name, "/")
		if !validOfficePartName(name) || seen[strings.ToLower(name)] {
			return "", invalidOfficeArchive("invalid or duplicate package part")
		}
		seen[strings.ToLower(name)] = true
	}
	contentTypes, err := readOfficePart(files["[Content_Types].xml"], maxOfficeMetadataBytes)
	if err != nil {
		return "", err
	}
	if err := validateOfficeXML(contentTypes, "Types", officeContentTypesNS); err != nil {
		return "", err
	}
	var types struct {
		// 为特定文档部件单独声明的内容类型。
		Overrides []struct {
			PartName    string `xml:"PartName,attr"`    // 包内文档部件的绝对路径。
			ContentType string `xml:"ContentType,attr"` // 该部件单独声明的 MIME 类型。
		} `xml:"http://schemas.openxmlformats.org/package/2006/content-types Override"`
		// 按扩展名声明的默认内容类型。
		Defaults []struct {
			Extension   string `xml:"Extension,attr"`   // 这个默认类型适用的文件扩展名。
			ContentType string `xml:"ContentType,attr"` // 对应扩展名的默认 MIME 类型。
		} `xml:"http://schemas.openxmlformats.org/package/2006/content-types Default"`
	}
	if err := xml.Unmarshal(contentTypes, &types); err != nil {
		return "", officeArchiveError(err)
	}
	overrides, defaults := make(map[string]string), make(map[string]string)
	for _, item := range types.Overrides {
		name := strings.TrimPrefix(item.PartName, "/")
		if !strings.HasPrefix(item.PartName, "/") || !validOfficePartName(name) || overrides[name] != "" || item.ContentType == "" {
			return "", invalidOfficeArchive("invalid or duplicate content type override")
		}
		overrides[name] = item.ContentType
	}
	for _, item := range types.Defaults {
		if item.Extension == "" || defaults[item.Extension] != "" || item.ContentType == "" {
			return "", invalidOfficeArchive("invalid or duplicate default content type")
		}
		defaults[item.Extension] = item.ContentType
	}
	relationships, err := readOfficePart(files["_rels/.rels"], maxOfficeMetadataBytes)
	if err != nil {
		return "", err
	}
	if err := validateOfficeXML(relationships, "Relationships", officeRelationshipsNS); err != nil {
		return "", err
	}
	var relations struct {
		// 包级关系清单，用于定位主文档。
		Items []struct {
			ID         string `xml:"Id,attr"`         // 当前关系在清单内的标识。
			Type       string `xml:"Type,attr"`       // 关系用途的 URI，用于识别主文档关系。
			Target     string `xml:"Target,attr"`     // 关系所指向的包内部件路径或外部地址。
			TargetMode string `xml:"TargetMode,attr"` // External 表示外部目标，空值或 Internal 表示包内目标。
		} `xml:"http://schemas.openxmlformats.org/package/2006/relationships Relationship"`
	}
	if err := xml.Unmarshal(relationships, &relations); err != nil {
		return "", officeArchiveError(err)
	}
	mainPart := ""
	ids := make(map[string]bool)
	for _, relation := range relations.Items {
		if relation.ID == "" || ids[relation.ID] {
			return "", invalidOfficeArchive("invalid or duplicate relationship id")
		}
		ids[relation.ID] = true
		if relation.Type != "http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" &&
			relation.Type != "http://purl.oclc.org/ooxml/officeDocument/relationships/officeDocument" {
			continue
		}
		if mainPart != "" || (relation.TargetMode != "" && relation.TargetMode != "Internal") {
			return "", invalidOfficeArchive("ambiguous or external main document relationship")
		}
		mainPart = strings.TrimPrefix(relation.Target, "/")
		if !validOfficePartName(mainPart) {
			return "", invalidOfficeArchive("invalid main document target")
		}
	}
	if mainPart == "" {
		return "", invalidOfficeArchive("main document relationship missing")
	}
	contentType := overrides[mainPart]
	if contentType == "" {
		contentType = defaults[strings.TrimPrefix(path.Ext(mainPart), ".")]
	}
	var mimeType, root string
	var namespaces []string
	switch contentType {
	case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml":
		mimeType, root = MIMEOfficeXLSX, "workbook"
		namespaces = []string{
			"http://schemas.openxmlformats.org/spreadsheetml/2006/main",
			"http://purl.oclc.org/ooxml/spreadsheetml/main",
		}
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml":
		mimeType, root = MIMEOfficeDOCX, "document"
		namespaces = []string{
			"http://schemas.openxmlformats.org/wordprocessingml/2006/main",
			"http://purl.oclc.org/ooxml/wordprocessingml/main",
		}
	default:
		if contentType == "" || strings.Contains(strings.ToLower(contentType), "macroenabled") {
			return "", invalidOfficeArchive("missing or macro-enabled main document content type")
		}
		return "", nil
	}
	mainXML, err := readOfficePart(files[mainPart], maxOfficeMainPartBytes)
	if err != nil {
		return "", err
	}
	if err := validateOfficeXML(mainXML, root, namespaces...); err != nil {
		return "", err
	}
	return mimeType, nil
}

// validOfficePartName 判断 Office 包内的部件路径是否合法，避免歧义和越出包内目录。
func validOfficePartName(name string) bool {
	return name != "" && name != "." && !strings.HasPrefix(name, "/") && path.Clean(name) == name &&
		!strings.HasPrefix(name, "../") && !strings.ContainsAny(name, "\\:%?#\x00")
}

// readOfficePart 在给定解压上限内读取指定的 Office 部件，并拒绝缺失或加密的条目。
func readOfficePart(file *zip.File, limit int) ([]byte, error) {
	if file == nil || file.FileInfo().IsDir() || file.Flags&1 != 0 {
		return nil, invalidOfficeArchive("required package part missing or encrypted")
	}
	if file.UncompressedSize64 > uint64(limit) {
		return nil, fmt.Errorf("%w: XML part too large", ErrOfficeArchiveLimitExceeded)
	}
	reader, err := file.Open()
	if err != nil {
		return nil, officeArchiveError(err)
	}
	defer reader.Close()
	content, err := io.ReadAll(io.LimitReader(reader, int64(limit)+1))
	if err != nil {
		return nil, officeArchiveError(err)
	}
	if len(content) > limit {
		return nil, fmt.Errorf("%w: XML expansion too large", ErrOfficeArchiveLimitExceeded)
	}
	return content, nil
}

// validateOfficeXML 校验 Office 部件的 XML 根节点、命名空间、文档结构和嵌套深度。
func validateOfficeXML(content []byte, root string, namespaces ...string) error {
	// encoding/xml 将 UTF-8 BOM 暴露为 CharData；只允许文档 byte 0 的一个 BOM。
	content = bytes.TrimPrefix(content, []byte("\xef\xbb\xbf"))
	decoder := xml.NewDecoder(bytes.NewReader(content))
	depth, roots := 0, 0
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return officeArchiveError(err)
		}
		switch element := token.(type) {
		case xml.StartElement:
			if depth == 0 {
				roots++
				validNamespace := false
				for _, namespace := range namespaces {
					validNamespace = validNamespace || element.Name.Space == namespace
				}
				if roots != 1 || element.Name.Local != root || !validNamespace {
					return invalidOfficeArchive("unexpected XML document root")
				}
			}
			attributes := make(map[xml.Name]bool, len(element.Attr))
			for _, attribute := range element.Attr {
				if attributes[attribute.Name] {
					return invalidOfficeArchive("duplicate XML attribute")
				}
				attributes[attribute.Name] = true
			}
			depth++
			if depth > maxOfficeXMLDepth {
				return fmt.Errorf("%w: XML nesting too deep", ErrOfficeArchiveLimitExceeded)
			}
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(element)) != "" {
				return invalidOfficeArchive("text outside XML document")
			}
		case xml.Directive:
			return invalidOfficeArchive("XML directives are not supported")
		}
	}
	if roots != 1 || depth != 0 {
		return invalidOfficeArchive("incomplete XML document")
	}
	return nil
}

// checkOfficeZIPDirectory 在标准库分配目录项内存前检查 ZIP 中央目录记录的实际数量和长度。
func checkOfficeZIPDirectory(reader io.ReaderAt, size int64) error {
	if reader == nil || size < 22 {
		return invalidOfficeArchive("ZIP end record missing")
	}
	tailSize := min(size, 22+65535)
	tail := make([]byte, int(tailSize))
	if _, err := reader.ReadAt(tail, size-tailSize); err != nil {
		return officeArchiveError(err)
	}
	end := -1
	for i := len(tail) - 22; i >= 0; i-- {
		if binary.LittleEndian.Uint32(tail[i:]) == 0x06054b50 && i+22+int(binary.LittleEndian.Uint16(tail[i+20:])) <= len(tail) {
			end = i
			break
		}
	}
	if end < 0 || end+22+int(binary.LittleEndian.Uint16(tail[end+20:])) != len(tail) {
		return invalidOfficeArchive("invalid ZIP end record")
	}
	header := tail[end:]
	count := int(binary.LittleEndian.Uint16(header[10:]))
	directorySize := int64(binary.LittleEndian.Uint32(header[12:]))
	directoryOffset := int64(binary.LittleEndian.Uint32(header[16:]))
	if count > maxOfficeZIPEntries || directorySize > maxOfficeDirectoryBytes || directoryOffset == 0xffffffff {
		return fmt.Errorf("%w: ZIP directory or ZIP64 exceeds inspection budget", ErrOfficeArchiveLimitExceeded)
	}
	diskNumber := binary.LittleEndian.Uint16(header[4:])
	directoryDisk := binary.LittleEndian.Uint16(header[6:])
	entriesOnDisk := int(binary.LittleEndian.Uint16(header[8:]))
	if diskNumber != 0 || directoryDisk != 0 || entriesOnDisk != count ||
		directoryOffset+directorySize != size-tailSize+int64(end) {
		return invalidOfficeArchive("unsupported or inconsistent ZIP directory")
	}
	directory := make([]byte, int(directorySize))
	if _, err := reader.ReadAt(directory, directoryOffset); err != nil {
		return officeArchiveError(err)
	}
	actual := 0
	for offset := 0; offset < len(directory); {
		if len(directory)-offset < 46 || binary.LittleEndian.Uint32(directory[offset:]) != 0x02014b50 {
			return invalidOfficeArchive("invalid ZIP directory entry")
		}
		actual++
		if actual > maxOfficeZIPEntries {
			return fmt.Errorf("%w: too many ZIP entries", ErrOfficeArchiveLimitExceeded)
		}
		entry := directory[offset:]
		nameLength := int(binary.LittleEndian.Uint16(entry[28:]))
		extraLength := int(binary.LittleEndian.Uint16(entry[30:]))
		commentLength := int(binary.LittleEndian.Uint16(entry[32:]))
		next := offset + 46 + nameLength + extraLength + commentLength
		if next > len(directory) {
			return invalidOfficeArchive("truncated ZIP directory entry")
		}
		offset = next
	}
	if actual != count {
		return invalidOfficeArchive("ZIP entry count mismatch")
	}
	return nil
}

// invalidOfficeArchive 将具体的包结构错误封装为可识别的无效 Office 文件错误。
func invalidOfficeArchive(reason string) error {
	return fmt.Errorf("%w: %s", ErrInvalidOfficeArchive, reason)
}

// officeArchiveError 将损坏压缩包或 XML 的读取错误归为无效 Office 文件，并保留其他 I/O 错误。
func officeArchiveError(err error) error {
	var syntaxError *xml.SyntaxError
	var corruptDeflate flate.CorruptInputError
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, zip.ErrFormat) || errors.Is(err, zip.ErrChecksum) ||
		errors.Is(err, zip.ErrAlgorithm) || errors.Is(err, zip.ErrInsecurePath) ||
		errors.As(err, &syntaxError) || errors.As(err, &corruptDeflate) {
		return fmt.Errorf("%w: %w", ErrInvalidOfficeArchive, err)
	}
	return err
}
