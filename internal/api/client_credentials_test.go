package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const ccTokenPath = "/realms/master/protocol/openid-connect/token"

func TestFetchClientTokenSendsClientCredentialsOnly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != ccTokenPath {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatalf("parse form: %v", err)
		}
		if got := r.PostForm.Get("grant_type"); got != "client_credentials" {
			t.Errorf("grant_type = %q, want client_credentials", got)
		}
		if got := r.PostForm.Get("client_id"); got != "kc-cli" {
			t.Errorf("client_id = %q", got)
		}
		if got := r.PostForm.Get("client_secret"); got != "test-secret" {
			t.Errorf("client_secret not sent")
		}
		if r.PostForm.Has("password") || r.PostForm.Has("username") {
			t.Errorf("password or username must not be sent in client-credentials mode")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"tok-123","expires_in":300}`))
	}))
	defer srv.Close()

	tok, err := fetchClientToken(srv.URL, "kc-cli", "test-secret")
	if err != nil {
		t.Fatalf("fetchClientToken: %v", err)
	}
	if tok.AccessToken != "tok-123" {
		t.Errorf("access token = %q", tok.AccessToken)
	}
	if tok.RefreshToken != "" {
		t.Errorf("client credentials must not return a refresh token")
	}
	if !tok.ExpiresAt.After(time.Now()) {
		t.Errorf("expiry should be in the future, got %v", tok.ExpiresAt)
	}
}

func TestFetchClientTokenReportsRejection(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"unauthorized_client"}`))
	}))
	defer srv.Close()

	_, err := fetchClientToken(srv.URL, "kc-cli", "wrong")
	if err == nil {
		t.Fatal("expected an error for a rejected client")
	}
	if !strings.Contains(err.Error(), "401") {
		t.Errorf("error should include the status code, got: %v", err)
	}
}
