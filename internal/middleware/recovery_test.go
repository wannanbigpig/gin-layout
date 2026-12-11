package middleware

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/wannanbigpig/gin-layout/internal/pkg/logger"
)

func TestRecoveryLogOmitsRequestCredentials(t *testing.T) {
	previousMode := gin.Mode()
	t.Cleanup(func() { gin.SetMode(previousMode) })
	for _, mode := range []string{gin.DebugMode, gin.ReleaseMode} {
		t.Run(mode, func(t *testing.T) {
			gin.SetMode(mode)
			core, logs := observer.New(zap.DebugLevel)
			defer logger.ReplaceLoggerForTesting(zap.New(core))()
			engine := gin.New()
			engine.Use(CustomRecovery())
			engine.POST("/example", func(c *gin.Context) {
				cacheRequestBody(c)
				panic("test panic")
			})
			req := httptest.NewRequest(http.MethodPost, "/example?token=query-credential", bytes.NewBufferString(`{"password":"body-credential"}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Cookie", "session=header-credential")
			rec := httptest.NewRecorder()
			engine.ServeHTTP(rec, req)
			if rec.Code != http.StatusInternalServerError || logs.FilterMessage(panicRecoveredMsg).Len() != 1 {
				t.Fatalf("status %d, panic log count %d", rec.Code, logs.FilterMessage(panicRecoveredMsg).Len())
			}
			for _, entry := range logs.All() {
				fields, err := json.Marshal(entry.ContextMap())
				if err != nil {
					t.Fatal(err)
				}
				for _, secret := range []string{"query-credential", "body-credential", "header-credential"} {
					if strings.Contains(entry.Message+string(fields), secret) {
						t.Fatalf("unmasked credential in recovery log")
					}
				}
			}
		})
	}
}
