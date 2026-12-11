package middleware

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/wannanbigpig/gin-layout/config"
)

func TestRequestBodyReadTimeoutUsesRouteBudget(t *testing.T) {
	t.Cleanup(config.UpdateConfigForTesting(func(cfg *config.Conf) {
		cfg.RequestBodyReadTimeout = 40 * time.Millisecond
		cfg.UploadBodyReadTimeout = 3 * time.Second
	}))
	router := gin.New()
	router.Use(RequestBodyLimitHandler(func(_, path string) bool { return path == "/upload" }))
	readError := make(chan error, 2)
	started := make(chan struct{}, 2)
	readBody := func(c *gin.Context) {
		started <- struct{}{}
		_, err := io.ReadAll(c.Request.Body)
		readError <- err
		c.Status(http.StatusNoContent)
	}
	router.POST("/upload", readBody)
	router.POST("/api", readBody)
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)

	begin := func(route string) (*io.PipeWriter, <-chan error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		t.Cleanup(cancel)
		body, writer := io.Pipe()
		t.Cleanup(func() { _ = writer.Close() })
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+route, body)
		if err != nil {
			t.Fatal(err)
		}
		result := make(chan error, 1)
		go func() {
			resp, err := server.Client().Do(req)
			if resp != nil {
				_ = resp.Body.Close()
			}
			result <- err
		}()
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		return writer, result
	}
	waitForRead := func() error {
		t.Helper()
		select {
		case err := <-readError:
			return err
		case <-time.After(time.Second):
			t.Fatal("request body read exceeded its deadline")
			return nil
		}
	}

	upload, uploaded := begin("/upload")
	ordinary, completed := begin("/api")
	err := waitForRead()
	var timeout net.Error
	if !errors.As(err, &timeout) || !timeout.Timeout() {
		t.Fatalf("expected a socket read timeout, got %v", err)
	}
	_ = ordinary.Close()
	<-completed
	if _, err := upload.Write([]byte("upload")); err != nil {
		t.Fatal(err)
	}
	_ = upload.Close()
	if err := waitForRead(); err != nil {
		t.Fatalf("upload used the ordinary timeout: %v", err)
	}
	if err := <-uploaded; err != nil {
		t.Fatal(err)
	}
}

func TestRequestBodyLimitCoversKnownAndChunkedBodies(t *testing.T) {
	restore := config.UpdateConfigForTesting(func(cfg *config.Conf) { cfg.MaxRequestBodyMB = 1 })
	defer restore()
	for _, chunked := range []bool{false, true} {
		router := gin.New()
		router.Use(RequestBodyLimitHandler(nil))
		router.POST("/payload", func(c *gin.Context) {
			_, err := io.ReadAll(c.Request.Body)
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				c.Status(http.StatusRequestEntityTooLarge)
				return
			}
			c.Status(http.StatusOK)
		})
		request := httptest.NewRequest(http.MethodPost, "/payload", bytes.NewReader(make([]byte, (1<<20)+1)))
		if chunked {
			request.ContentLength = -1
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("chunked=%v status=%d", chunked, recorder.Code)
		}
	}
}
