package gen

import (
	"bytes"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"text/template"
)

func TestBuildBindingTagKeepsNumericEnumConstraint(t *testing.T) {
	got := buildBindingTag(FieldSchema{
		ColumnName: "status",
		GoType:     "uint8",
		EnumValues: "0 1",
		DefaultVal: "0",
	})
	if got != "gte=0,oneof=0 1" {
		t.Fatalf("unexpected binding tag: %q", got)
	}
}

func TestExtractEnumValuesOnlyInfersBooleanTinyint(t *testing.T) {
	if got := extractEnumValues("tinyint(1)"); got != "0 1" {
		t.Fatalf("expected boolean enum, got %q", got)
	}
	if got := extractEnumValues("tinyint unsigned"); got != "" {
		t.Fatalf("must not restrict a general tinyint to 0/1, got %q", got)
	}
}

func TestTemplatesDoNotAssumeOptionalOwnershipOrNameColumns(t *testing.T) {
	data := buildTemplateData(&TableSchema{
		TableName: "article",
		Module:    "article",
		MenuTitle: "文章",
		Fields: []FieldSchema{
			{Name: "Content", ColumnName: "content", ColumnType: "json", GoType: "datatypes.JSON", GoTag: "column:content;type:json"},
			{Name: "PublishedAt", ColumnName: "published_at", ColumnType: "datetime", GoType: "utils.FormatDate", GoTag: "column:published_at;type:datetime"},
		},
	}, "example.com/project")

	modelSource := renderGeneratorTemplate(t, "model.go.tmpl", data)
	for _, expected := range []string{`utils.JSONValue`, `"example.com/project/internal/pkg/utils"`} {
		if !strings.Contains(modelSource, expected) {
			t.Fatalf("model template missing %s:\n%s", expected, modelSource)
		}
	}
	if strings.Contains(modelSource, "modelDict") {
		t.Fatalf("model template imported unused status dictionary:\n%s", modelSource)
	}

	serviceSource := renderGeneratorTemplate(t, "service.go.tmpl", data)
	for _, unexpected := range []string{".CreatedBy", ".DeptId", `"dept_id"`, `"created_by"`, "func (s *ArticleService) Options"} {
		if strings.Contains(serviceSource, unexpected) {
			t.Fatalf("service template assumed absent field %q:\n%s", unexpected, serviceSource)
		}
	}

	resourceSource := renderGeneratorTemplate(t, "resource.go.tmpl", data)
	if strings.Contains(resourceSource, "item.Name") || strings.Contains(resourceSource, "ArticleOptionResources") {
		t.Fatalf("resource template assumed absent name field:\n%s", resourceSource)
	}

	for name, source := range map[string]string{
		"model.go":      modelSource,
		"service.go":    serviceSource,
		"resource.go":   resourceSource,
		"form.go":       renderGeneratorTemplate(t, "form.go.tmpl", data),
		"controller.go": renderGeneratorTemplate(t, "controller.go.tmpl", data),
	} {
		if _, err := parser.ParseFile(token.NewFileSet(), name, source, parser.AllErrors); err != nil {
			t.Fatalf("generated %s is not valid Go: %v\n%s", name, err, source)
		}
	}
	migrationSource := renderGeneratorTemplate(t, "migration.up.sql.tmpl", struct {
		*TemplateData
		Comment string
	}{TemplateData: data, Comment: "文章"})
	if !strings.Contains(migrationSource, "`content` json") || !strings.Contains(migrationSource, "`published_at` datetime") {
		t.Fatalf("migration template lost database column metadata:\n%s", migrationSource)
	}
}

func TestFrontendListTemplateUsesNormalizedRequestContract(t *testing.T) {
	data := buildTemplateData(&TableSchema{
		TableName: "article",
		Module:    "article",
		MenuTitle: "文章",
		Fields: []FieldSchema{
			{Name: "Name", ColumnName: "name", ColumnType: "varchar(60)", GoType: "string", GoTag: "column:name", MaxLength: 60},
		},
	}, "example.com/project")

	source := renderGeneratorTemplate(t, "index.vue.tmpl", data)
	if !strings.Contains(source, "tableData.value = res.list") || !strings.Contains(source, "total.value = res.total") {
		t.Fatalf("frontend template does not use normalized pagination contract:\n%s", source)
	}
	if strings.Contains(source, "res.data.data") || strings.Contains(source, "res.data.total") {
		t.Fatalf("frontend template still expects Axios response nesting:\n%s", source)
	}

	apiSource := renderGeneratorTemplate(t, "api.ts.tmpl", data)
	if !strings.Contains(apiSource, "import { get, post } from '@/utils/request'") {
		t.Fatalf("frontend API template does not use normalized request helpers:\n%s", apiSource)
	}
	if !strings.Contains(apiSource, "return get<ArticleListResult>('/v1/article/list', { ...params })") {
		t.Fatalf("frontend API template does not return normalized list data:\n%s", apiSource)
	}
	if strings.Contains(apiSource, "request.get") || strings.Contains(apiSource, "'/admin/v1/") {
		t.Fatalf("frontend API template still uses Axios response contract or duplicated admin prefix:\n%s", apiSource)
	}
}

func TestRouteGroupTemplateInheritsPermissionGroupAuthMode(t *testing.T) {
	data := buildTemplateData(&TableSchema{
		TableName: "article",
		Module:    "article",
		MenuTitle: "文章",
		Fields: []FieldSchema{
			{Name: "Name", ColumnName: "name", ColumnType: "varchar(60)", GoType: "string", GoTag: "column:name", MaxLength: 60},
		},
	}, "example.com/project")

	source := renderGeneratorTemplate(t, "route_group.go.tmpl", data)
	if strings.Contains(source, "AuthModeAuth") {
		t.Fatalf("route template still passes the removed per-route auth argument:\n%s", source)
	}
	if !strings.Contains(source, `GET("list", "文章列表", deps.ArticleController.List)`) {
		t.Fatalf("route template does not use the current route constructor contract:\n%s", source)
	}
}

func TestRenderMenuSQLMatchesCurrentMenuSchema(t *testing.T) {
	data := buildTemplateData(&TableSchema{
		TableName: "article",
		Module:    "article",
		MenuTitle: "文章",
		MenuPID:   10,
	}, "example.com/project")

	sql := renderMenuSQL(data)
	if strings.Contains(sql, "`title_i18n`") || strings.Contains(sql, "`is_cache`") {
		t.Fatalf("menu SQL contains removed menu columns:\n%s", sql)
	}
	if !strings.Contains(sql, "INSERT INTO `menu_i18n`") || !strings.Contains(sql, "`component_key`") {
		t.Fatalf("menu SQL does not write current menu and i18n tables:\n%s", sql)
	}
}

func TestGeneratedUpdateAndMenuMatchFrontendContract(t *testing.T) {
	data := buildTemplateData(&TableSchema{
		Module: "article", Fields: []FieldSchema{
			{Name: "Name", ColumnName: "name", GoType: "string", MaxLength: 200},
			{Name: "Sort", ColumnName: "sort", GoType: "uint", DefaultVal: "0"},
		},
	}, "example.com/project")
	if data.ComponentKey != "article" {
		t.Fatalf("component key %q does not match views/article/index.vue", data.ComponentKey)
	}
	for name, fields := range map[string][]string{
		"form.go.tmpl":    {"Name string", `binding:"required,max=200"`, "Sort *uint", `binding:"omitempty,gte=0"`},
		"types.d.ts.tmpl": {"name: string", "sort?: number", "ArticleUpdateParams extends ArticleCreateParams"},
		"index.vue.tmpl":  {"name: [", "{ required: true", "{ max: 200"},
		"service.go.tmpl": {"if params.Sort != nil", `changes["sort"] = *params.Sort`},
	} {
		source := renderGeneratorTemplate(t, name, data)
		for _, field := range fields {
			if !strings.Contains(source, field) {
				t.Fatalf("%s missing %q", name, field)
			}
		}
	}
}

func TestDryRunStillValidatesTemplates(t *testing.T) {
	root := t.TempDir()
	templateDir := filepath.Join(root, "internal", "console", "gen", "templates")
	if err := os.MkdirAll(templateDir, 0o755); err != nil {
		t.Fatalf("create template dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(templateDir, "broken.tmpl"), []byte("{{"), 0o644); err != nil {
		t.Fatalf("write template: %v", err)
	}

	generator := NewGenerator(&TableSchema{}, "example.com/project", root, true, false, "")
	if err := generator.renderAndWrite("broken.tmpl", "internal/model/generated.go", struct{}{}); err == nil {
		t.Fatal("dry-run must report invalid templates")
	}
	if err := os.WriteFile(filepath.Join(templateDir, "api.ts.tmpl"), []byte("{{"), 0o644); err != nil {
		t.Fatalf("write frontend template: %v", err)
	}
	frontendGenerator := NewGenerator(&TableSchema{}, "example.com/project", root, true, true, filepath.Join(root, "frontend"))
	if err := frontendGenerator.generateFrontend(&TemplateData{ModuleSnake: "generated"}); err == nil {
		t.Fatal("frontend dry-run must report invalid templates")
	}
}

func renderGeneratorTemplate(t *testing.T, name string, data any) string {
	t.Helper()
	content, err := os.ReadFile("templates/" + name)
	if err != nil {
		t.Fatalf("read template: %v", err)
	}
	tmpl, err := template.New(name).Funcs(template.FuncMap{"tsType": mapGoToTsType}).Parse(string(content))
	if err != nil {
		t.Fatalf("parse template: %v", err)
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, data); err != nil {
		t.Fatalf("render template: %v", err)
	}
	return out.String()
}

func TestServiceTemplatePreservesResourceAndDatabaseErrorContracts(t *testing.T) {
	data := buildTemplateData(&TableSchema{TableName: "article", Module: "article", MenuTitle: "文章"}, "example.com/project")
	source := renderGeneratorTemplate(t, "service.go.tmpl", data)
	for _, want := range []string{
		"resources.NewArticleTransformer().ToCollection",
		"errors.Is(err, gorm.ErrRecordNotFound)",
		"access.RunInTransaction(db",
		`clause.Locking{Strength: "UPDATE"}`,
		"return tx.Delete(article).Error",
	} {
		if !strings.Contains(source, want) {
			t.Fatalf("generated service is missing %q:\n%s", want, source)
		}
	}
	for _, unwanted := range []string{"resources.ToRawCollection", "e.FAILURE", "err != nil || article.ID == 0"} {
		if strings.Contains(source, unwanted) {
			t.Fatalf("generated service retains %q:\n%s", unwanted, source)
		}
	}
	if _, err := parser.ParseFile(token.NewFileSet(), "service.go", source, parser.AllErrors); err != nil {
		t.Fatalf("generated service is not valid Go: %v", err)
	}
}

func TestGenerateMigrationReusesVersionAndSkipsExistingTable(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "data", "migrations")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	templates := filepath.Join(root, "internal", "console", "gen", "templates")
	if err := os.MkdirAll(templates, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"migration.up.sql.tmpl", "migration.down.sql.tmpl"} {
		contents, err := os.ReadFile(filepath.Join("templates", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(templates, name), contents, 0644); err != nil {
			t.Fatal(err)
		}
	}
	schema := &TableSchema{TableName: "article", Module: "article"}
	generator := NewGenerator(schema, "example.com/project", root, false, false, "")
	data := buildTemplateData(schema, "example.com/project")
	// 模拟上次生成中断，一份多年以前的 up 已经提交。
	up := filepath.Join(dir, "20200101000000_create_article.up.sql")
	if err := os.WriteFile(up, []byte("-- preserved"), 0644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := generator.generateMigration(data); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 || entries[0].Name() != "20200101000000_create_article.down.sql" {
		t.Fatalf("unexpected migrations: %v err=%v", entries, err)
	}
	if contents, err := os.ReadFile(up); err != nil || string(contents) != "-- preserved" {
		t.Fatalf("existing migration changed: %s err=%v", contents, err)
	}
	generator.existingTable = true
	data.TableName = "preexisting"
	if err := generator.generateMigration(data); err != nil {
		t.Fatal(err)
	}
	entries, err = os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("reverse generation added migrations: %v err=%v", entries, err)
	}
}

func TestOptionsTemplateEnforcesSameDataScopeAsList(t *testing.T) {
	for _, scoped := range []bool{false, true} {
		schema := &TableSchema{
			TableName: "article",
			Module:    "article",
			Fields:    []FieldSchema{{Name: "Name", ColumnName: "name", GoType: "string"}},
		}
		if scoped {
			schema.Fields = append(schema.Fields,
				FieldSchema{Name: "DeptId", ColumnName: "dept_id", GoType: "uint"},
				FieldSchema{Name: "CreatedBy", ColumnName: "created_by", GoType: "uint"},
			)
		}
		source := renderGeneratorTemplate(t, "service.go.tmpl", buildTemplateData(schema, "example.com/project"))
		_, body, found := strings.Cut(source, "func (s *ArticleService) Options(")
		if !found {
			t.Fatal("generated service has no Options method")
		}
		options, _, _ := strings.Cut(body, "\n}")
		if strings.Contains(options, "s.buildDataScopeCondition()") != scoped ||
			strings.Contains(options, "qb.AddCondition(scope, scopeArgs...)") != scoped {
			t.Fatalf("scoped=%t, generated options: %s", scoped, options)
		}
	}
}

func TestGenerateUsesSourceTableDeletionMode(t *testing.T) {
	baseFields := []FieldSchema{
		{ColumnName: "id", ColumnType: "int unsigned", IsPrimary: true, AutoIncrement: true},
		{ColumnName: "created_at", ColumnType: "datetime"},
		{ColumnName: "updated_at", ColumnType: "timestamp"},
	}
	for _, tc := range []struct {
		name          string
		existing      bool
		hasSoftDelete bool
		physical      bool
	}{
		{name: "YAML defaults to soft delete"},
		{name: "existing table with deleted_at", existing: true, hasSoftDelete: true},
		{name: "existing table without deleted_at", existing: true, physical: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fields := append([]FieldSchema(nil), baseFields...)
			if tc.hasSoftDelete {
				fields = append(fields, FieldSchema{ColumnName: "deleted_at", ColumnType: "int unsigned"})
			}
			root := t.TempDir()
			if err := os.CopyFS(filepath.Join(root, "internal", "console", "gen", "templates"), os.DirFS("templates")); err != nil {
				t.Fatal(err)
			}
			schema := &TableSchema{TableName: "example", Module: "example", Fields: fields}
			generator := NewGenerator(schema, "example.com/project", root, false, true, filepath.Join(root, "frontend"))
			generator.existingTable = tc.existing
			if err := generator.Generate(); err != nil {
				t.Fatal(err)
			}
			model, err := os.ReadFile(filepath.Join(root, "internal/model/example.go"))
			if err != nil {
				t.Fatal(err)
			}
			page, err := os.ReadFile(filepath.Join(root, "frontend/src/views/example/index.vue"))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(model), "ContainsDeleteBaseModel") == tc.physical ||
				strings.Contains(string(page), "删除后不可恢复") != tc.physical {
				t.Fatalf("generated deletion mode does not match source table: %s", model)
			}
		})
	}
}

func TestReverseSchemaRejectsMissingCRUDBaseColumns(t *testing.T) {
	schema := &TableSchema{TableName: "example", Fields: []FieldSchema{
		{ColumnName: "id", ColumnType: "int unsigned", IsPrimary: true, AutoIncrement: true},
		{ColumnName: "created_at", ColumnType: "datetime"},
	}}
	if _, err := existingTableDeleteColumn(schema); err == nil || !strings.Contains(err.Error(), "updated_at") {
		t.Fatalf("expected missing updated_at, got %v", err)
	}
	schema.Fields[0].AutoIncrement = false
	if _, err := existingTableDeleteColumn(schema); err == nil || !strings.Contains(err.Error(), "auto-increment") {
		t.Fatalf("expected incompatible id, got %v", err)
	}
}

func TestBundledExampleGeneratesJSONWithoutExtraDependency(t *testing.T) {
	schema, err := LoadSchemaFromYAML("../../../docs/examples/scaffold-product.yml")
	if err != nil {
		t.Fatal(err)
	}
	data := buildTemplateData(schema, "example.com/project")
	checks := map[string][]string{
		"model.go.tmpl":   {"utils.JSONValue", "ContainsDeleteBaseModel"},
		"form.go.tmpl":    {"utils.JSONValue"},
		"service.go.tmpl": {`if params.Attributes != nil`, `changes["attributes"] = params.Attributes`},
		"types.d.ts.tmpl": {"attributes?: JSONValue"},
		"index.vue.tmpl":  {"attributes: ''", "JSON.stringify(value, null, 2)", "JSON.parse(text) as JSONValue", "delete payload[key]"},
	}
	for template, expected := range checks {
		source := renderGeneratorTemplate(t, template, data)
		if strings.Contains(source, "gorm.io/datatypes") {
			t.Fatalf("%s uses an undeclared dependency", template)
		}
		for _, item := range expected {
			if !strings.Contains(source, item) {
				t.Fatalf("%s misses %q", template, item)
			}
		}
	}
}
