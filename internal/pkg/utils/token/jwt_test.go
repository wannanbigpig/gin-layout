package token

import (
	"errors"
	"testing"

	"github.com/golang-jwt/jwt/v5"
)

func TestParseWithSecretAcceptsOnlySigningAlgorithm(t *testing.T) {
	secret := []byte("test-signing-key")
	opts := []jwt.ParserOption{jwt.WithValidMethods([]string{"HS256", "HS384", "HS512"})}
	for _, method := range []*jwt.SigningMethodHMAC{jwt.SigningMethodHS256, jwt.SigningMethodHS384, jwt.SigningMethodHS512} {
		signed, err := jwt.NewWithClaims(method, jwt.MapClaims{"test": true}).SignedString(secret)
		if err != nil {
			t.Fatal(err)
		}
		err = ParseWithSecret(signed, jwt.MapClaims{}, secret, opts...)
		if method == jwt.SigningMethodHS256 && err != nil || method != jwt.SigningMethodHS256 && !errors.Is(err, jwt.ErrTokenSignatureInvalid) {
			t.Fatalf("unexpected result for %s: %v", method.Alg(), err)
		}
	}
}

func TestGenerate(t *testing.T) {
	claims := jwt.MapClaims{
		"Id": 1,
	}
	_, err := Generate(claims)
	if err != nil {
		t.Error("生成Token失败")
	}
}

func TestParse(t *testing.T) {
	tokenString := "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJJZCI6MX0.JGVOAsonk7CoOaTS-b6dW86LLEOt8Z6kHhsFxIvqaCE"
	claims := jwt.MapClaims{}
	err := Parse(tokenString, claims)
	if err != nil {
		t.Error("解析Token失败")
	}
}

func TestGetAccessToken(t *testing.T) {
	authorization := "Bearer eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJJZCI6MX0.JGVOAsonk7CoOaTS-b6dW86LLEOt8Z6kHhsFxIvqaCE"

	_, err := GetAccessToken(authorization)
	if err != nil {
		t.Error("获取Token失败")
	}
}
