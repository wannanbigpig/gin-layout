package genErrorCodes

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// 默认输入与输出路径，可通过 flag 覆盖。
const (
	// 默认读取错误码声明和中文文案的目录。
	defaultErrorsDir = "internal/pkg/errors"
	// 默认写入分组错误码文档的位置。
	defaultJSONOut = "docs/error_codes.json"
	// 默认写入 TypeScript 错误码定义的位置。
	defaultTSOut = "docs/error_codes.ts"
)

var (
	// errorsDir 指定生成器读取错误码常量及中文文案的源码目录。
	errorsDir string
	// jsonOut 指定分组错误码 JSON 文档的输出文件。
	jsonOut string
	// tsOut 指定前端 TypeScript 错误码定义的输出文件。
	tsOut string

	// Cmd 扫描错误码常量并生成 JSON / TypeScript 文件。
	Cmd = &cobra.Command{
		Use:     "gen-error-codes",
		Short:   "Generate frontend-friendly error code files (JSON & TypeScript) from internal/pkg/errors.",
		Long:    "Scan code_*.go constants and their Chinese messages in zh-cn_*.go; emit docs/error_codes.json and docs/error_codes.ts with common errors first and descriptions for every code.",
		Example: "go-layout command gen-error-codes",
		RunE: func(cmd *cobra.Command, args []string) error {
			return run()
		},
	}
)

// init 注册错误码源码目录和 JSON、TypeScript 输出路径选项。
func init() {
	Cmd.Flags().StringVar(&errorsDir, "src", defaultErrorsDir, "Directory containing error code files (code_*.go) and Chinese messages (zh-cn_*.go)")
	Cmd.Flags().StringVar(&jsonOut, "json", defaultJSONOut, "Output path of the generated JSON file")
	Cmd.Flags().StringVar(&tsOut, "ts", defaultTSOut, "Output path of the generated TypeScript file")
}

// errorCode 单个错误码项。
type errorCode struct {
	// 错误码在 Go 和 TypeScript 中使用的符号名。
	Name string `json:"name"`
	// 返回客户端的整数业务码。
	Code int `json:"code"`
	// 从中文文案表解析的默认描述。
	Description string `json:"description"`
	// 源声明附带的补充说明。
	Comment string `json:"comment,omitempty"`
	// 用于回溯错误码声明的源码位置。
	Source string `json:"source"`
}

// fileGroup 单个 code_*.go 文件中的错误码集合。
type fileGroup struct {
	// 定义这一组错误码的源码文件。
	File string `json:"file"`
	// 该文件的错误码分组说明。
	Comment string `json:"comment,omitempty"`
	// 按组输出的错误码条目。
	Codes []errorCode `json:"codes"`
}

// outputDoc JSON 输出结构。
type outputDoc struct {
	// 生成当前错误码文档的命令标识。
	Generator string `json:"generator"`
	// 扫描错误码声明的来源。
	Source string `json:"source"`
	// 汇总到文档中的错误码总数。
	Total int `json:"total"`
	// 按声明文件归组的错误码。
	Groups []fileGroup `json:"groups"`
}

// run 使用命令行指定的源目录和输出路径生成错误码文件。
func run() error {
	return generate(errorsDir, jsonOut, tsOut)
}

// generate 从 Go 声明和中文文案汇集错误码，并写出 JSON 文档和 TypeScript 定义。
func generate(src, jsonPath, tsPath string) error {
	files, err := filepath.Glob(filepath.Join(src, "code_*.go"))
	if err != nil {
		return fmt.Errorf("glob error code files: %w", err)
	}
	if len(files) == 0 {
		return fmt.Errorf("no code_*.go files found in %s", src)
	}
	sort.SliceStable(files, func(i, j int) bool {
		iCommon, jCommon := filepath.Base(files[i]) == "code_common.go", filepath.Base(files[j]) == "code_common.go"
		if iCommon != jCommon {
			return iCommon
		}
		return files[i] < files[j]
	})

	var (
		groups []fileGroup
		all    []errorCode
		seen   = make(map[string]string)
	)

	fset := token.NewFileSet()
	descriptions, err := readDescriptions(fset, src)
	if err != nil {
		return err
	}
	for _, file := range files {
		// 跳过测试文件。
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		group, err := parseFile(fset, file)
		if err != nil {
			return err
		}
		if len(group.Codes) == 0 {
			continue
		}
		// 同名常量校验，避免出现重复。
		for i := range group.Codes {
			c := &group.Codes[i]
			if origin, ok := seen[c.Name]; ok {
				return fmt.Errorf("duplicate error code constant %q in %s and %s", c.Name, origin, file)
			}
			seen[c.Name] = file
			message := descriptions[c.Name]
			if strings.TrimSpace(message) == "" {
				return fmt.Errorf("missing Chinese description for %s (%d) in zh-cn_*.go", c.Name, c.Code)
			}
			// 通用成功/失败响应保留 OK/FAIL，文档另提供中文含义。
			if c.Name == "SUCCESS" && message == "OK" {
				message = "成功"
			} else if c.Name == "FAILURE" && message == "FAIL" {
				message = "失败"
			}
			c.Description = message
		}
		groups = append(groups, group)
		all = append(all, group.Codes...)
	}

	// 按 code 升序汇总，方便阅读。
	sort.SliceStable(all, func(i, j int) bool { return all[i].Code < all[j].Code })

	doc := outputDoc{
		Generator: "go-layout command gen-error-codes",
		Source:    src,
		Total:     len(all),
		Groups:    groups,
	}

	if err := writeJSON(jsonPath, doc); err != nil {
		return err
	}
	if err := writeTS(tsPath, all); err != nil {
		return err
	}

	fmt.Printf("Generated %d error codes from %d files.\n", len(all), len(groups))
	fmt.Printf("  - %s\n", jsonPath)
	fmt.Printf("  - %s\n", tsPath)
	return nil
}

// readDescriptions 从所选源码读取文案，避免自定义 --src 时误用编译进工具的其他版本。
func readDescriptions(fset *token.FileSet, src string) (map[string]string, error) {
	files, err := filepath.Glob(filepath.Join(src, "zh-cn_*.go"))
	if err != nil {
		return nil, fmt.Errorf("glob Chinese error text files: %w", err)
	}
	messages := make(map[string]string)
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", file, err)
		}
		var parseErr error
		ast.Inspect(f, func(node ast.Node) bool {
			if parseErr != nil {
				return false
			}
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			fn, ok := call.Fun.(*ast.Ident)
			if !ok || fn.Name != "mergeZhCNText" {
				return true
			}
			if len(call.Args) != 1 {
				parseErr = fmt.Errorf("unsupported mergeZhCNText call in %s", file)
				return false
			}
			entries, ok := call.Args[0].(*ast.CompositeLit)
			if !ok {
				parseErr = fmt.Errorf("mergeZhCNText must use a map literal in %s", file)
				return false
			}
			for _, entry := range entries.Elts {
				pair, ok := entry.(*ast.KeyValueExpr)
				if !ok {
					parseErr = fmt.Errorf("unsupported Chinese error text entry in %s", file)
					return false
				}
				name, nameOK := pair.Key.(*ast.Ident)
				value, valueOK := pair.Value.(*ast.BasicLit)
				if !nameOK || !valueOK || value.Kind != token.STRING {
					parseErr = fmt.Errorf("Chinese error text must map constants to string literals in %s", file)
					return false
				}
				message, err := strconv.Unquote(value.Value)
				if err != nil {
					parseErr = fmt.Errorf("parse Chinese error text in %s: %w", file, err)
					return false
				}
				if _, exists := messages[name.Name]; exists {
					parseErr = fmt.Errorf("duplicate Chinese error text for %s in %s", name.Name, file)
					return false
				}
				messages[name.Name] = message
			}
			return false
		})
		if parseErr != nil {
			return nil, parseErr
		}
	}
	return messages, nil
}

// parseFile 解析单个 code_*.go 文件，提取所有 int 类型常量。
func parseFile(fset *token.FileSet, path string) (fileGroup, error) {
	group := fileGroup{File: filepath.ToSlash(path)}

	f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		return group, fmt.Errorf("parse %s: %w", path, err)
	}

	// 文件级 doc 注释作为 group 注释（去掉 package 行注释，仅取文件顶部 // 注释段）。
	if f.Doc != nil {
		group.Comment = trimComment(f.Doc.Text())
	}

	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		// const 块上方的注释（如 // 通用错误码（0-10999）。）
		blockComment := ""
		if gen.Doc != nil {
			blockComment = trimComment(gen.Doc.Text())
		}
		if group.Comment == "" {
			group.Comment = blockComment
		}

		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			// 忽略带显式类型且非数字字面量的常量（如字符串常量）。
			for i, name := range vs.Names {
				if i >= len(vs.Values) {
					continue
				}
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.INT {
					continue
				}
				code, err := strconv.Atoi(lit.Value)
				if err != nil {
					continue
				}
				comment := ""
				if vs.Doc != nil {
					comment = trimComment(vs.Doc.Text())
				} else if vs.Comment != nil {
					comment = trimComment(vs.Comment.Text())
				}
				group.Codes = append(group.Codes, errorCode{
					Name:    name.Name,
					Code:    code,
					Comment: comment,
					Source:  filepath.ToSlash(path),
				})
			}
		}
	}

	// 文件内同样按 code 升序。
	sort.SliceStable(group.Codes, func(i, j int) bool { return group.Codes[i].Code < group.Codes[j].Code })
	return group, nil
}

// trimComment 去掉注释首尾空白，并将 Windows 换行符转换为 LF。
func trimComment(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	// 去除单行末尾的句号变体。
	return strings.TrimRight(s, "\n")
}

// writeJSON 将分组后的错误码文档写成带缩进的 JSON 文件。
func writeJSON(path string, doc outputDoc) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
	}
	buf, err := json.MarshalIndent(doc, "", "    ")
	if err != nil {
		return fmt.Errorf("marshal json: %w", err)
	}
	buf = append(buf, '\n')
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// writeTS 将错误码、中文说明和派生类型写为可导入的 TypeScript 定义。
func writeTS(path string, codes []errorCode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", filepath.Dir(path), err)
	}

	var b strings.Builder
	b.WriteString("// Code generated by `go-layout command gen-error-codes`. DO NOT EDIT.\n")
	b.WriteString("// Source: internal/pkg/errors/code_*.go\n\n")
	b.WriteString("export const ErrorCode = {\n")

	// 按业务模块的常量名字典序输出比较稳定，但同时希望 SUCCESS=0 排前；
	// 这里按 (code asc, name asc) 排，符合直觉。
	sorted := make([]errorCode, len(codes))
	copy(sorted, codes)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Code != sorted[j].Code {
			return sorted[i].Code < sorted[j].Code
		}
		return sorted[i].Name < sorted[j].Name
	})

	for _, c := range sorted {
		comment := c.Description
		if comment == "" {
			comment = c.Comment
		}
		if comment != "" {
			// 单行展开为 // 注释，多行则裁成首行避免破坏代码块。
			line := strings.SplitN(comment, "\n", 2)[0]
			line = strings.TrimSpace(line)
			line = strings.ReplaceAll(line, "*/", "* /")
			if line != "" {
				fmt.Fprintf(&b, "    /** %s */\n", line)
			}
		}
		fmt.Fprintf(&b, "    %s: %d,\n", c.Name, c.Code)
	}

	b.WriteString("} as const\n\n")
	b.WriteString("export type ErrorCodeName = keyof typeof ErrorCode\n")
	b.WriteString("export type ErrorCodeType = (typeof ErrorCode)[ErrorCodeName]\n")

	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
