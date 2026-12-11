package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/wannanbigpig/gin-layout/config/autoload"
)

func TestLoadMongoDBConfig(t *testing.T) {
	previousV := V
	t.Cleanup(func() { V = previousV })
	uri := "mongodb://localhost:27018"
	t.Setenv("MONGODB_URI", uri)

	for _, tc := range []struct {
		name string
		yaml string
		want autoload.MongoDBConfig
	}{
		{name: "existing config without mongodb", yaml: "mysql:\n  enable: false\n"},
		{
			name: "configured with environment URI",
			yaml: "mongodb:\n  enable: true\n  uri: ${MONGODB_URI}\n  database: request_logs\n",
			want: autoload.MongoDBConfig{Enable: true, URI: uri, Database: "request_logs"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(path, []byte(tc.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := load(path)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.MongoDB.Enable != tc.want.Enable {
				t.Fatalf("MongoDB enabled = %v, want %v", cfg.MongoDB.Enable, tc.want.Enable)
			}
			if tc.want.Enable && cfg.MongoDB != tc.want {
				t.Fatal("MongoDB URI or database did not match the configuration")
			}
		})
	}
}

func TestMongoDBChangesRequireRestart(t *testing.T) {
	current := &Conf{MongoDB: autoload.MongoDBConfig{
		Enable: true, URI: "mongodb://localhost:27017", Database: "logs",
	}}
	for _, tc := range []struct {
		name   string
		change func(*autoload.MongoDBConfig)
	}{
		{"enable", func(m *autoload.MongoDBConfig) { m.Enable = false }},
		{"uri", func(m *autoload.MongoDBConfig) { m.URI = "mongodb://localhost:27018" }},
		{"database", func(m *autoload.MongoDBConfig) { m.Database = "new_logs" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := CloneConf(current)
			tc.change(&next.MongoDB)
			diff := BuildConfigDiff(current, next)
			if !slices.Contains(diff.ChangedFields, "mongodb.*") || !slices.Contains(diff.RestartRequiredFields, "mongodb.*") {
				t.Fatalf("missing MongoDB restart requirement: %+v", diff)
			}
			applied := BuildAppliedConfig(current, next, diff)
			if applied.MongoDB != current.MongoDB {
				t.Fatal("reload published MongoDB settings before restart")
			}
		})
	}
}
