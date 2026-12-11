package filestorage

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	log "github.com/wannanbigpig/gin-layout/internal/pkg/logger"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestOSSDeleteMarkerReportsPhysicalRetention(t *testing.T) {
	core, observed := observer.New(zap.WarnLevel)
	previous := log.Logger
	log.Logger = zap.New(core)
	t.Cleanup(func() { log.Logger = previous })
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.RawQuery != "" {
			t.Errorf("expected a regular delete request, got %s %s", r.Method, r.URL.RequestURI())
		}
		if !strings.HasPrefix(r.URL.Path, "/plain/") {
			w.Header().Set("x-oss-delete-marker", "true")
			w.Header().Set("x-oss-version-id", "test-marker")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	d := NewAliyunOSSDriver(AliyunOSSConfig{
		Region: "cn-hangzhou", Endpoint: server.URL, Bucket: "versioned",
		ForcePathStyle: true, AccessKeyID: "test-key", AccessKeySecret: "test-secret",
	})
	if err := d.Delete(t.Context(), "plain", "object.txt"); err != nil || observed.Len() != 0 {
		t.Fatalf("expected a plain deletion without a retention warning, got %v, %v", err, observed.All())
	}
	for _, bucket := range []string{"", "versioned", "another-versioned"} {
		if err := d.Delete(t.Context(), bucket, "object.txt"); err != nil {
			t.Fatalf("delete marker should preserve logical deletion, got %v", err)
		}
	}
	if len(observed.FilterField(zap.String("bucket", "versioned")).All()) != 1 ||
		len(observed.FilterField(zap.String("bucket", "another-versioned")).All()) != 1 {
		t.Fatalf("expected one historical-retention warning per bucket, got %v", observed.All())
	}
}

func TestOSSBucketVersioningStatus(t *testing.T) {
	for _, scenario := range []struct {
		name, response, expected string
		status                   int
	}{
		{name: "never configured", response: "<VersioningConfiguration/>", expected: "Disabled", status: http.StatusOK},
		{name: "enabled", response: "<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>", expected: "Enabled", status: http.StatusOK},
		{name: "suspended", response: "<VersioningConfiguration><Status>Suspended</Status></VersioningConfiguration>", expected: "Suspended", status: http.StatusOK},
		{name: "permission missing", response: "<Error><Code>AccessDenied</Code><Message>Denied</Message></Error>", status: http.StatusForbidden},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || !r.URL.Query().Has("versioning") {
					t.Errorf("expected a get-bucket-versioning request, got %s %s", r.Method, r.URL.RequestURI())
				}
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(scenario.status)
				_, _ = w.Write([]byte(scenario.response))
			}))
			t.Cleanup(server.Close)
			driver := NewAliyunOSSDriver(AliyunOSSConfig{
				Region: "cn-hangzhou", Endpoint: server.URL, Bucket: "test",
				ForcePathStyle: true, AccessKeyID: "test-key", AccessKeySecret: "test-secret",
			})
			status, err := driver.BucketVersioningStatus(t.Context(), "")
			if status != scenario.expected || (err != nil) != (scenario.status == http.StatusForbidden) {
				t.Fatalf("unexpected versioning read result: %q, %v", status, err)
			}
		})
	}
}

// TestMultipartLayoutUsesOSSLimits 覆盖供应商约束、末片特例和不指定单片大小的旧调用方式。
func TestMultipartLayoutUsesOSSLimits(t *testing.T) {
	driver := new(AliyunOSSDriver)
	for _, tt := range []struct {
		name        string
		size, chunk int64
		count       int
		valid       bool
	}{
		{name: "official part limit", size: 9_999*100*1024 + 1, count: 10_000, valid: true},
		{name: "past official part limit", size: 10_000*100*1024 + 1, count: 10_001},
		{name: "only part may be small", size: 1, count: 1, valid: true},
		{name: "only final part may be small", size: 100*1024 + 1, chunk: 100 * 1024, count: 2, valid: true},
		{name: "first part too small", size: 100 * 1024, chunk: 100*1024 - 1, count: 2},
		{name: "single part over 5 GiB", size: 5*1024*1024*1024 + 1, count: 1},
		{name: "legacy quantity only", size: 3 * 1024 * 1024, count: 3, valid: true},
		{name: "legacy quantity does not leave room for final part", size: 2 * 100 * 1024, count: 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := driver.ValidateMultipartLayout(tt.size, tt.chunk, tt.count); (err == nil) != tt.valid {
				t.Fatalf("unexpected validation result %v", err)
			}
		})
	}
}

// TestMultipartPresignUsesSessionDeadline 从 OSS Go SDK 生成的 URL 反解签名的绝对到期时间。
func TestMultipartPresignUsesSessionDeadline(t *testing.T) {
	driver := NewAliyunOSSDriver(AliyunOSSConfig{Region: "cn-hangzhou", Endpoint: "https://oss-cn-hangzhou.aliyuncs.com", Bucket: "test-bucket", AccessKeyID: "test-key", AccessKeySecret: "test-secret"})
	deadline := time.Now().Add(2 * time.Minute).Truncate(time.Second)
	part, err := driver.PresignMultipartPart(context.Background(), MultipartPartInput{ObjectKey: "report.txt", UploadID: "upload-id", PartNumber: 1, ExpiresAt: deadline})
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(part.UploadURL)
	if err != nil {
		t.Fatal(err)
	}
	issued, err := time.Parse("20060102T150405Z", u.Query().Get("x-oss-date"))
	if err != nil {
		t.Fatal(err)
	}
	seconds, err := strconv.Atoi(u.Query().Get("x-oss-expires"))
	if err != nil {
		t.Fatal(err)
	}
	if expires := issued.Add(time.Duration(seconds) * time.Second); !expires.Equal(deadline) {
		t.Fatalf("signature expires at %s, session expires at %s", expires, deadline)
	}
}

// TestAbortMultipartUploadIsIdempotentForMissingUpload 验证取消分片上传时仅将供应商返回的上传不存在视为成功，权限错误仍向上传递。
func TestAbortMultipartUploadIsIdempotentForMissingUpload(t *testing.T) {
	for _, code := range []string{"NoSuchUpload", "AccessDenied"} {
		t.Run(code, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte("<Error><Code>" + code + "</Code><Message>test</Message><RequestId>test</RequestId></Error>"))
			}))
			defer server.Close()
			driver := NewAliyunOSSDriver(AliyunOSSConfig{
				Region:          "cn-hangzhou",
				Endpoint:        server.URL,
				ForcePathStyle:  true,
				Bucket:          "test",
				AccessKeyID:     "test-key",
				AccessKeySecret: "test-secret",
			})
			err := driver.AbortMultipartUpload(context.Background(), "test", "object", "upload")
			if (err == nil) != (code == "NoSuchUpload") {
				t.Fatalf("unexpected abort result for %s: %v", code, err)
			}
		})
	}
}

// TestBrowserSignaturesUsePublicEndpoint 验证浏览器下载、缩略图、直传和分片上传的签名地址均使用公网端点。
func TestBrowserSignaturesUsePublicEndpoint(t *testing.T) {
	d := NewAliyunOSSDriver(AliyunOSSConfig{Region: "cn-hangzhou", Endpoint: "https://oss-cn-hangzhou.aliyuncs.com", InternalEndpoint: "https://oss-cn-hangzhou-internal.aliyuncs.com", Bucket: "test-bucket", AccessKeyID: "test-key", AccessKeySecret: "test-secret"})
	ctx := context.Background()
	calls := map[string]func() (string, error){
		"download":  func() (string, error) { return d.SignedURL(ctx, "", "test.txt", time.Minute) },
		"thumbnail": func() (string, error) { return d.SignedImageThumbnailURL(ctx, "", "test.png", time.Minute) },
		"upload":    func() (string, error) { return d.PresignPutObject(ctx, "", "test.txt", "text/plain", time.Minute) },
		"part": func() (string, error) {
			v, e := d.PresignMultipartPart(ctx, MultipartPartInput{ObjectKey: "test.txt", UploadID: "upload-id", PartNumber: 1})
			return v.UploadURL, e
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			signed, err := call()
			if err != nil {
				t.Fatal(err)
			}
			u, err := url.Parse(signed)
			if err != nil {
				t.Fatal(err)
			}
			if u.Host != "test-bucket.oss-cn-hangzhou.aliyuncs.com" {
				t.Fatalf("wrong browser endpoint: %s", u.Host)
			}
		})
	}
}

// TestPresignUploadReturnsCompleteBrowserRequest 验证预签名直传返回 PUT 地址、内容类型和禁止覆盖的请求头。
func TestPresignUploadReturnsCompleteBrowserRequest(t *testing.T) {
	d := NewAliyunOSSDriver(AliyunOSSConfig{Region: "cn-hangzhou", Endpoint: "https://oss-cn-hangzhou.aliyuncs.com", Bucket: "test-bucket", AccessKeyID: "test-key", AccessKeySecret: "test-secret"})
	result, err := d.PresignUpload(context.Background(), "", "test.txt", "text/plain", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if result.Method != "PUT" || result.URL == "" {
		t.Fatalf("unexpected direct upload request: %#v", result)
	}
	if result.Headers["X-Oss-Forbid-Overwrite"] != "true" || result.Headers["Content-Type"] != "text/plain" {
		t.Fatalf("missing signed upload headers: %#v", result.Headers)
	}
}

func TestForcePathStyleChangesSignedURLAddressing(t *testing.T) {
	d := NewAliyunOSSDriver(AliyunOSSConfig{Region: "cn-hangzhou", Endpoint: "https://oss-cn-hangzhou.aliyuncs.com", Bucket: "test-bucket", AccessKeyID: "test-key", AccessKeySecret: "test-secret", ForcePathStyle: true})
	signed, err := d.SignedURL(context.Background(), "", "test.txt", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(signed)
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "oss-cn-hangzhou.aliyuncs.com" || u.Path != "/test-bucket/test.txt" {
		t.Fatalf("path-style configuration was not applied: %s", signed)
	}
}

func TestOSSResolutionReusesConnectionsAndRotatesSettings(t *testing.T) {
	peers := make(chan string, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { peers <- r.RemoteAddr; w.WriteHeader(http.StatusOK) }))
	defer server.Close()
	registry := newDefaultRegistry()
	config := DefaultConfig()
	config.AliyunOSS = AliyunOSSConfig{Region: "cn-hangzhou", Endpoint: server.URL, Bucket: "test", ForcePathStyle: true, AccessKeyID: "test-key", AccessKeySecret: "test-secret"}
	resolve := func() Driver {
		driver, err := registry.Build(context.Background(), DriverAliyunOSS, config)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := driver.Exists(context.Background(), "", "image.jpg"); err != nil {
			t.Fatal(err)
		}
		return driver
	}
	first := resolve()
	if again := resolve(); again != first {
		t.Fatal("unchanged settings rebuilt OSS clients")
	}
	if before, after := <-peers, <-peers; before != after {
		t.Fatal("consecutive operations did not reuse the HTTP connection")
	}
	config.AliyunOSS.AccessKeySecret = "rotated-test-secret"
	if rotated := resolve(); rotated == first {
		t.Fatal("rotated settings reused old client")
	}
}
