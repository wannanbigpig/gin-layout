package data

import (
	"net"
	"strings"
	"testing"

	"github.com/wannanbigpig/gin-layout/config"
	"github.com/wannanbigpig/gin-layout/config/autoload"
)

func TestInitDataMongoDBDisabled(t *testing.T) {
	t.Cleanup(config.ReplaceConfigForTesting(&config.Conf{}))
	if err := InitData(); err != nil {
		t.Fatal(err)
	}
	if MongoDB() != nil {
		t.Fatal("disabled MongoDB returned a database handle")
	}
}

func TestInitDataMongoDBFailureLeavesNoHandle(t *testing.T) {
	// The listening socket accepts TCP connections but never answers a MongoDB handshake.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	uri := "mongodb://" + listener.Addr().String() + "/?serverSelectionTimeoutMS=100"
	for _, tc := range []struct {
		name     string
		uri      string
		database string
		field    string
	}{
		{"missing URI", "", "logs", "mongodb.uri"},
		{"missing database", uri, "", "mongodb.database"},
		{"failed handshake", uri, "logs", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(config.ReplaceConfigForTesting(&config.Conf{
				MongoDB: autoload.MongoDBConfig{Enable: true, URI: tc.uri, Database: tc.database},
			}))
			err := InitData()
			if err == nil {
				t.Fatal("expected MongoDB initialization to fail")
			}
			if tc.field != "" && !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("missing configuration should identify %s: %v", tc.field, err)
			}
			if MongoDB() != nil {
				t.Fatal("failed MongoDB initialization published a database handle")
			}
		})
	}
}
