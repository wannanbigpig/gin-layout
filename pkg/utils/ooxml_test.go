package utils

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

type officeTestPart struct{ name, body string }

func officeTestParts(kind string) []officeTestPart {
	main, contentType, body := "word/document.xml", "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Test</w:t></w:r></w:p></w:body></w:document>`
	if kind == "xlsx" {
		main, contentType, body = "xl/workbook.xml", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml", `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Sheet1" sheetId="1" r:id="rId1"/></sheets></workbook>`
	}
	parts := []officeTestPart{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/` + main + `" ContentType="` + contentType + `"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="` + main + `"/></Relationships>`},
		{main, body},
	}
	if kind == "xlsx" {
		parts[0].body = strings.Replace(parts[0].body, "</Types>", `<Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/></Types>`, 1)
		parts = append(parts,
			officeTestPart{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/></Relationships>`},
			officeTestPart{"xl/worksheets/sheet1.xml", `<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>Test</t></is></c></row></sheetData></worksheet>`},
		)
	}
	return parts
}

func officeTestZIP(t *testing.T, parts []officeTestPart) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for _, part := range parts {
		method := uint16(zip.Deflate)
		if part.name == "padding.bin" {
			method = zip.Store
		}
		entry, err := writer.CreateHeader(&zip.FileHeader{Name: part.name, Method: method})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, part.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDetectOfficeMIMERecognizesPackageRelationships(t *testing.T) {
	for _, tc := range []struct{ kind, mime string }{{"xlsx", MIMEOfficeXLSX}, {"docx", MIMEOfficeDOCX}} {
		t.Run(tc.kind, func(t *testing.T) {
			parts := officeTestParts(tc.kind)
			// 主文档无需出现在 ZIP 头部；检测不能依赖文件名或前 512 字节。
			parts = append([]officeTestPart{{"padding.bin", strings.Repeat("padding", 300)}}, parts...)
			content := officeTestZIP(t, parts)
			archive, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
			if err != nil {
				t.Fatal(err)
			}
			if offset, err := archive.File[1].DataOffset(); err != nil || offset <= 512 {
				t.Fatalf("metadata must be beyond the MIME sniff prefix: offset=%d err=%v", offset, err)
			}
			got, err := DetectOfficeMIME(bytes.NewReader(content), int64(len(content)))
			if err != nil || got != tc.mime {
				t.Fatalf("detected %q, %v; want %q", got, err, tc.mime)
			}
		})
	}
}

func TestDetectOfficeMIMESupportsStrictNamespaces(t *testing.T) {
	for _, tc := range []struct{ kind, mime string }{{"xlsx", MIMEOfficeXLSX}, {"docx", MIMEOfficeDOCX}} {
		t.Run(tc.kind, func(t *testing.T) {
			parts := officeTestParts(tc.kind)
			for i := range parts {
				parts[i].body = strings.NewReplacer(
					"http://schemas.openxmlformats.org/officeDocument/2006/relationships", "http://purl.oclc.org/ooxml/officeDocument/relationships",
					"http://schemas.openxmlformats.org/spreadsheetml/2006/main", "http://purl.oclc.org/ooxml/spreadsheetml/main",
					"http://schemas.openxmlformats.org/wordprocessingml/2006/main", "http://purl.oclc.org/ooxml/wordprocessingml/main",
				).Replace(parts[i].body)
			}
			content := officeTestZIP(t, parts)
			got, err := DetectOfficeMIME(bytes.NewReader(content), int64(len(content)))
			if err != nil || got != tc.mime {
				t.Fatalf("unexpected strict OOXML type %q, %v", got, err)
			}
		})
	}
}

func TestDetectOfficeMIMESupportsUTF8BOM(t *testing.T) {
	for _, tc := range []struct{ kind, mime string }{{"xlsx", MIMEOfficeXLSX}, {"docx", MIMEOfficeDOCX}} {
		for part := 0; part < 3; part++ {
			for _, declaration := range []string{"", `<?xml version="1.0" encoding="UTF-8"?>`} {
				parts := officeTestParts(tc.kind)
				t.Run(tc.kind+"/"+parts[part].name+"/"+declaration, func(t *testing.T) {
					parts[part].body = "\ufeff" + declaration + parts[part].body
					content := officeTestZIP(t, parts)
					got, err := DetectOfficeMIME(bytes.NewReader(content), int64(len(content)))
					if err != nil || got != tc.mime {
						t.Fatalf("BOM XML rejected: type=%q error=%v", got, err)
					}
				})
			}
		}
	}
}

func TestDetectOfficeMIMELeavesOrdinaryZIPUnclassified(t *testing.T) {
	content := officeTestZIP(t, []officeTestPart{{"word/document.xml", "not an Office document"}, {"xl/workbook.xml", "not a workbook"}})
	got, err := DetectOfficeMIME(bytes.NewReader(content), int64(len(content)))
	if err != nil || got != "" {
		t.Fatalf("ordinary ZIP was classified as Office: %q, %v", got, err)
	}
}

func TestDetectOfficeMIMERejectsInvalidOrAmbiguousPackages(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func([]officeTestPart) []officeTestPart
	}{
		{"missing root relationships", func(p []officeTestPart) []officeTestPart { return append(p[:1], p[2:]...) }},
		{"missing main part", func(p []officeTestPart) []officeTestPart { return p[:2] }},
		{"wrong main namespace", func(p []officeTestPart) []officeTestPart {
			p[2].body = `<document xmlns="urn:fake"/>`
			return p
		}},
		{"wrong main root", func(p []officeTestPart) []officeTestPart {
			p[2].body = strings.ReplaceAll(p[2].body, "w:document", "w:workbook")
			return p
		}},
		{"macro enabled main", func(p []officeTestPart) []officeTestPart {
			p[0].body = strings.ReplaceAll(p[0].body, "application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml", "application/vnd.ms-word.document.macroEnabled.main+xml")
			return p
		}},
		{"external target", func(p []officeTestPart) []officeTestPart {
			p[1].body = strings.Replace(p[1].body, `Target="`, `TargetMode="External" Target="`, 1)
			return p
		}},
		{"target traversal", func(p []officeTestPart) []officeTestPart {
			p[1].body = strings.Replace(p[1].body, "word/document.xml", "../word/document.xml", 1)
			return p
		}},
		{"duplicate critical ZIP entry", func(p []officeTestPart) []officeTestPart { return append(p, p[0]) }},
		{"duplicate content type", func(p []officeTestPart) []officeTestPart {
			p[0].body = strings.Replace(p[0].body, "</Types>", `<Override PartName="/word/document.xml" ContentType="application/xml"/></Types>`, 1)
			return p
		}},
		{"multiple main relationships", func(p []officeTestPart) []officeTestPart {
			p[1].body = strings.Replace(p[1].body, "</Relationships>", `<Relationship Id="rId2" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`, 1)
			return p
		}},
		{"malformed content types", func(p []officeTestPart) []officeTestPart {
			p[0].body += "<broken>"
			return p
		}},
		{"malformed main part", func(p []officeTestPart) []officeTestPart {
			p[2].body += "<broken>"
			return p
		}},
		{"multiple XML roots", func(p []officeTestPart) []officeTestPart {
			p[2].body += p[2].body
			return p
		}},
		{"text before root", func(p []officeTestPart) []officeTestPart {
			p[2].body = "text" + p[2].body
			return p
		}},
		{"text after root", func(p []officeTestPart) []officeTestPart {
			p[2].body += "text"
			return p
		}},
		{"BOM after whitespace", func(p []officeTestPart) []officeTestPart {
			p[2].body = " \ufeff" + p[2].body
			return p
		}},
		{"repeated BOM", func(p []officeTestPart) []officeTestPart {
			p[2].body = "\ufeff\ufeff" + p[2].body
			return p
		}},
		{"BOM after root", func(p []officeTestPart) []officeTestPart {
			p[2].body += "\ufeff"
			return p
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content := officeTestZIP(t, tc.mutate(officeTestParts("docx")))
			got, err := DetectOfficeMIME(bytes.NewReader(content), int64(len(content)))
			if got != "" || !errors.Is(err, ErrInvalidOfficeArchive) {
				t.Fatalf("expected invalid Office archive, got %q, %v", got, err)
			}
		})
	}
}

func TestDetectOfficeMIMEBoundsArchiveAndXMLWork(t *testing.T) {
	t.Run("actual entry count despite forged EOCD", func(t *testing.T) {
		parts := make([]officeTestPart, maxOfficeZIPEntries+1)
		for i := range parts {
			parts[i] = officeTestPart{"a", ""}
		}
		content := officeTestZIP(t, parts)
		end := len(content) - 22
		binary.LittleEndian.PutUint16(content[end+8:], 1)
		binary.LittleEndian.PutUint16(content[end+10:], 1)
		_, err := DetectOfficeMIME(bytes.NewReader(content), int64(len(content)))
		if !errors.Is(err, ErrOfficeArchiveLimitExceeded) {
			t.Fatalf("expected actual entry count limit, got %v", err)
		}
	})
	t.Run("ZIP64 count marker", func(t *testing.T) {
		content := officeTestZIP(t, officeTestParts("docx"))
		binary.LittleEndian.PutUint16(content[len(content)-22+10:], 0xffff)
		_, err := DetectOfficeMIME(bytes.NewReader(content), int64(len(content)))
		if !errors.Is(err, ErrOfficeArchiveLimitExceeded) {
			t.Fatalf("expected bounded ZIP64 rejection, got %v", err)
		}
	})
	for _, tc := range []struct {
		name        string
		part, limit int
	}{{"metadata", 0, maxOfficeMetadataBytes}, {"main XML", 2, maxOfficeMainPartBytes}} {
		t.Run(tc.name, func(t *testing.T) {
			parts := officeTestParts("docx")
			parts[tc.part].body += strings.Repeat(" ", tc.limit)
			content := officeTestZIP(t, parts)
			_, err := DetectOfficeMIME(bytes.NewReader(content), int64(len(content)))
			if !errors.Is(err, ErrOfficeArchiveLimitExceeded) {
				t.Fatalf("expected XML expansion limit, got %v", err)
			}
		})
	}
}

type officeFailingReader struct{ err error }

func (r officeFailingReader) ReadAt([]byte, int64) (int, error) { return 0, r.err }

func TestDetectOfficeMIMEPreservesReadFailure(t *testing.T) {
	want := errors.New("storage read failure")
	_, err := DetectOfficeMIME(officeFailingReader{want}, 100)
	if !errors.Is(err, want) || errors.Is(err, ErrInvalidOfficeArchive) {
		t.Fatalf("expected original I/O failure, got %v", err)
	}
}

func TestSaveUploadedFileDetectsOfficeAndDoesNotTrustFilename(t *testing.T) {
	for _, tc := range []struct{ kind, mime string }{{"xlsx", MIMEOfficeXLSX}, {"docx", MIMEOfficeDOCX}} {
		t.Run(tc.kind, func(t *testing.T) {
			content := officeTestZIP(t, officeTestParts(tc.kind))
			info, err := SaveUploadedFileWithUUID(newUtilsMultipartFileHeader(t, "document."+tc.kind, content), t.TempDir())
			if err != nil || info.MimeType != tc.mime || info.Ext != "."+tc.kind {
				t.Fatalf("unexpected saved Office metadata: %+v, %v", info, err)
			}
		})
	}
	content := officeTestZIP(t, []officeTestPart{{"payload.txt", "ordinary ZIP"}})
	info, err := SaveUploadedFileWithUUID(newUtilsMultipartFileHeader(t, "fake.docx", content), t.TempDir())
	if err != nil || info.MimeType != "application/zip" || info.Ext != ".zip" {
		t.Fatalf("renamed ZIP must remain ZIP: %+v, %v", info, err)
	}
}

func TestSaveUploadedFileKeepsOrdinaryZIPOutsideOfficeInspection(t *testing.T) {
	largeParts := make([]officeTestPart, maxOfficeZIPEntries+1)
	for i := range largeParts {
		largeParts[i] = officeTestPart{"item", ""}
	}
	for _, tc := range []struct {
		name  string
		parts []officeTestPart
	}{
		{"large ZIP", largeParts},
		{"other OPC package", []officeTestPart{{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			content := officeTestZIP(t, tc.parts)
			info, err := SaveUploadedFileWithUUID(newUtilsMultipartFileHeader(t, "archive.zip", content), t.TempDir())
			if err != nil || info.MimeType != "application/zip" || info.Ext != ".zip" {
				t.Fatalf("ordinary ZIP upload changed: %+v, %v", info, err)
			}
		})
	}
}

func TestSaveUploadedFileCleansRejectedOfficeArchive(t *testing.T) {
	parts := officeTestParts("docx")
	parts[2].body = "<broken>"
	dir := t.TempDir()
	_, err := SaveUploadedFileWithUUID(newUtilsMultipartFileHeader(t, "bad.docx", officeTestZIP(t, parts)), dir)
	if !errors.Is(err, ErrInvalidOfficeArchive) {
		t.Fatalf("expected invalid Office error, got %v", err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatalf("rejected upload left files behind: %v, %v", files, err)
	}
}

func TestSaveUploadedFileRejectsUnknownBinaryWithOfficeExtension(t *testing.T) {
	for _, ext := range []string{".xlsx", ".docx"} {
		_, err := SaveUploadedFileWithUUID(newUtilsMultipartFileHeader(t, "fake"+ext, []byte{0, 1, 2, 3}), t.TempDir())
		if !errors.Is(err, ErrInvalidOfficeArchive) {
			t.Errorf("unknown binary %s must not infer Office MIME from its filename: %v", ext, err)
		}
	}
}
