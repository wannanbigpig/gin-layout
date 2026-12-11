package sms

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
)

type smsResponseBody struct {
	io.Reader
	closed bool
}

func (b *smsResponseBody) Close() error {
	b.closed = true
	return nil
}

func TestAliyunProviderClosesIncompleteResponse(t *testing.T) {
	for _, tc := range []struct {
		name string
		body io.Reader
	}{
		{"empty", strings.NewReader("")},
		{"read-error", iotest.ErrReader(io.ErrUnexpectedEOF)},
		{"too-large", strings.NewReader(strings.Repeat(" ", aliyunSMSResponseLimit+1))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &smsResponseBody{Reader: tc.body}
			provider := testAliyunProvider(t, &http.Client{Transport: smsTestTransport(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
			})})
			result, err := provider.Send(t.Context(), SendInput{})
			if err == nil || result.State != SendStateUnknown || !body.closed {
				t.Fatalf("state=%d closed=%v err=%v", result.State, body.closed, err)
			}
		})
	}
}

func TestAliyunProviderSendsSignedRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			t.Errorf("SMS parameters must not be placed in URL query: %s", r.URL.RawQuery)
		}
		if got := r.Header.Get("Content-Type"); !strings.HasPrefix(got, "application/x-www-form-urlencoded") {
			t.Errorf("unexpected content type %q", got)
		}
		if err := r.ParseForm(); err != nil {
			t.Error(err)
			return
		}
		if r.Header.Get("X-Acs-Action") != "SendSms" || !strings.HasPrefix(r.Header.Get("Authorization"), "ACS3-HMAC-SHA256 ") {
			t.Errorf("expected the signed SendSms RPC")
		}
		for _, key := range []string{"PhoneNumbers", "SignName", "TemplateCode", "TemplateParam"} {
			if r.Form.Get(key) == "" {
				t.Errorf("missing form field %s", key)
			}
		}
		if got := r.Form.Get("PhoneNumbers"); got != "13800138000" {
			t.Errorf("unexpected phone %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Code":"OK","RequestId":"request-1","BizId":"message-1"}`))
	}))
	defer server.Close()

	provider := testAliyunProvider(t, redirectAliyunRequest(t, server))
	result, err := provider.Send(context.Background(), SendInput{
		PhoneNumber: "+8613800138000", SignName: "GinLayout", TemplateCode: "SMS_LOGIN", Variables: map[string]string{"code": "123456"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.State != SendStateAccepted || result.ProviderRequestID != "request-1" || result.ProviderMessageID != "message-1" {
		t.Fatalf("unexpected result: %#v", result)
	}
}

type leakingRoundTripper struct{}

func (leakingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(req.Body)
	return nil, errors.New("transport failed url=" + req.URL.String() + " body=" + string(body))
}

func TestAliyunProviderTransportErrorDoesNotExposeRequestOrSensitiveParams(t *testing.T) {
	calls := 0
	provider := testAliyunProvider(t, &http.Client{Transport: smsTestTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		return (leakingRoundTripper{}).RoundTrip(req)
	})})
	result, err := provider.Send(context.Background(), SendInput{
		PhoneNumber: "+8613800138000", SignName: "GinLayout", TemplateCode: "SMS_LOGIN", Variables: map[string]string{"code": "123456"},
	})
	if err == nil || result.State != SendStateUnknown {
		t.Fatalf("expected sanitized unknown error, result=%#v err=%v", result, err)
	}
	if calls != 1 {
		t.Fatalf("non-idempotent request made %d attempts", calls)
	}
	for _, sensitive := range []string{
		"sms.example.invalid", "13800138000", "123456", "sensitive-ak", "sensitive-secret", "sensitive-nonce", "Signature=",
	} {
		if strings.Contains(err.Error(), sensitive) {
			t.Fatalf("transport error leaked %q: %v", sensitive, err)
		}
	}
}

func TestAliyunProviderClassifiesStructuredHTTPErrors(t *testing.T) {
	const providerCode = "MOBILE_13800138000_CODE_123456"
	for _, tc := range []struct {
		name   string
		status int
		state  SendState
	}{
		{"rejected", http.StatusBadRequest, SendStateFailed},
		{"internal_error", http.StatusInternalServerError, SendStateUnknown},
		{"bad_gateway", http.StatusBadGateway, SendStateUnknown},
		{"upstream_timeout", 599, SendStateUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				attempts.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"Code":"` + providerCode + `","Message":"raw provider response","RequestId":"req-failed","BizId":"msg-status"}`))
			}))
			defer server.Close()
			provider := testAliyunProvider(t, redirectAliyunRequest(t, server))
			result, err := provider.Send(t.Context(), SendInput{
				PhoneNumber: "+8613800138000", SignName: "GinLayout", TemplateCode: "SMS_LOGIN", Variables: map[string]string{"code": "123456"},
			})
			if err == nil || result.State != tc.state || result.ProviderRequestID != "req-failed" ||
				result.ProviderMessageID != "msg-status" || result.ProviderCode != providerCode {
				t.Fatalf("unexpected send result: %#v err=%v", result, err)
			}
			if count := attempts.Load(); count != 1 {
				t.Fatalf("non-idempotent request made %d attempts", count)
			}
			if strings.Contains(err.Error(), "13800138000") || strings.Contains(err.Error(), "123456") || strings.Contains(err.Error(), "raw provider response") {
				t.Fatalf("provider error leaked response payload: %v", err)
			}
		})
	}
}

type smsTestTransport func(*http.Request) (*http.Response, error)

func (transport smsTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func redirectAliyunRequest(t *testing.T, server *httptest.Server) *http.Client {
	t.Helper()
	endpoint, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: smsTestTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != aliyunSMSEndpoint+"/" {
			t.Error("unexpected SDK endpoint")
		}
		local := req.Clone(req.Context())
		local.URL.Scheme, local.URL.Host, local.Host = endpoint.Scheme, endpoint.Host, endpoint.Host
		return server.Client().Transport.RoundTrip(local)
	})}
}

func testAliyunProvider(t *testing.T, client *http.Client) *AliyunProvider {
	t.Helper()
	provider, err := newAliyunProvider([]byte(`{"enabled":true,"access_key_id":"sensitive-ak","access_key_secret":"sensitive-secret"}`), aliyunSMSHTTPClient{client: client})
	if err != nil {
		t.Fatal(err)
	}
	return provider
}
