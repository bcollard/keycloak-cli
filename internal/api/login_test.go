package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/bcollard/keycloak-cli/internal/config"
)

const testTokenPath = "/realms/master/protocol/openid-connect/token"

// isolateHome points the config directory at a temporary HOME, so tests never
// touch ~/.config/kc.
func isolateHome(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
}

// tokenServer serves the token endpoint and a minimal admin endpoint
// (/admin/realms returns []). Each token request's form is passed to onToken,
// which returns the status and JSON body to send.
func tokenServer(t *testing.T, onToken func(form url.Values) (int, string)) (*httptest.Server, *int) {
	t.Helper()
	tokenCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case testTokenPath:
			tokenCalls++
			if err := r.ParseForm(); err != nil {
				t.Fatalf("parse form: %v", err)
			}
			status, body := onToken(r.PostForm)
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		case "/admin/realms":
			_, _ = w.Write([]byte(`[]`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &tokenCalls
}

const okTokenBody = `{"access_token":"new-access","refresh_token":"new-refresh","expires_in":300,"refresh_expires_in":1800}`

func TestLogin_SavesPasswordSession(t *testing.T) {
	isolateHome(t)
	srv, _ := tokenServer(t, func(form url.Values) (int, string) {
		want := map[string]string{
			"grant_type": "password",
			"client_id":  "admin-cli",
			"username":   "admin",
			"password":   "pw",
		}
		for k, v := range want {
			if got := form.Get(k); got != v {
				t.Errorf("%s = %q, want %q", k, got, v)
			}
		}
		return http.StatusOK, okTokenBody
	})

	if err := Login(srv.URL+"/", "admin", "pw", "x-secret", "s3cret"); err != nil {
		t.Fatalf("Login: %v", err)
	}

	tok, err := config.LoadToken()
	if err != nil {
		t.Fatalf("LoadToken: %v", err)
	}
	if tok.GrantType != config.GrantPassword || tok.ClientID != "admin-cli" {
		t.Errorf("session = %q/%q, want password/admin-cli", tok.GrantType, tok.ClientID)
	}
	if tok.AccessToken != "new-access" || tok.RefreshToken != "new-refresh" {
		t.Errorf("tokens not saved: %+v", tok)
	}
	if d := time.Until(tok.ExpiresAt); d < 290*time.Second || d > 300*time.Second {
		t.Errorf("ExpiresAt is %v away, want about 300s", d)
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.ServerURL != srv.URL {
		t.Errorf("ServerURL = %q, want %q (trailing slash trimmed)", cfg.ServerURL, srv.URL)
	}
	// Admin credentials are kept in config across logins (commit 959688a).
	if cfg.Username != "admin" || cfg.Password != "pw" {
		t.Errorf("admin credentials not kept: %q/%q", cfg.Username, cfg.Password)
	}
	if cfg.AdminSecretHeaderName != "x-secret" || cfg.AdminSecretHeaderValue != "s3cret" {
		t.Errorf("secret header not kept: %q/%q", cfg.AdminSecretHeaderName, cfg.AdminSecretHeaderValue)
	}
}

func TestLogin_RejectedSavesNothing(t *testing.T) {
	isolateHome(t)
	srv, _ := tokenServer(t, func(url.Values) (int, string) {
		return http.StatusUnauthorized, `{"error":"invalid_grant"}`
	})

	err := Login(srv.URL, "admin", "wrong", "", "")
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("want an error with status 401, got %v", err)
	}
	if _, err := config.LoadToken(); err == nil {
		t.Error("a token was saved after a rejected login")
	}
}

// clientWithToken returns a Client for srv whose session is tok.
func clientWithToken(srv *httptest.Server, tok *config.Token) *Client {
	return New(&config.Config{ServerURL: srv.URL}, tok)
}

func expiredPasswordToken() *config.Token {
	return &config.Token{
		AccessToken:      "old-access",
		RefreshToken:     "old-refresh",
		ExpiresAt:        time.Now().Add(-time.Minute),
		RefreshExpiresAt: time.Now().Add(time.Hour),
		GrantType:        config.GrantPassword,
		ClientID:         "admin-cli",
	}
}

func TestRefresh_NotNeededWhileValid(t *testing.T) {
	isolateHome(t)
	srv, calls := tokenServer(t, func(url.Values) (int, string) {
		return http.StatusOK, okTokenBody
	})
	tok := expiredPasswordToken()
	tok.ExpiresAt = time.Now().Add(time.Hour)

	var out []any
	if err := clientWithToken(srv, tok).Get("/admin/realms", &out); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if *calls != 0 {
		t.Errorf("token endpoint called %d times, want 0", *calls)
	}
}

func TestRefresh_PasswordSessionUsesRefreshToken(t *testing.T) {
	isolateHome(t)
	srv, calls := tokenServer(t, func(form url.Values) (int, string) {
		if got := form.Get("grant_type"); got != "refresh_token" {
			t.Errorf("grant_type = %q, want refresh_token", got)
		}
		if got := form.Get("refresh_token"); got != "old-refresh" {
			t.Errorf("refresh_token = %q, want old-refresh", got)
		}
		if got := form.Get("client_id"); got != "admin-cli" {
			t.Errorf("client_id = %q, want admin-cli", got)
		}
		return http.StatusOK, okTokenBody
	})

	var out []any
	if err := clientWithToken(srv, expiredPasswordToken()).Get("/admin/realms", &out); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if *calls != 1 {
		t.Errorf("token endpoint called %d times, want 1", *calls)
	}

	saved, err := config.LoadToken()
	if err != nil {
		t.Fatalf("LoadToken: %v", err)
	}
	if saved.AccessToken != "new-access" || saved.RefreshToken != "new-refresh" {
		t.Errorf("renewed tokens not saved: %+v", saved)
	}
	if saved.GrantType != config.GrantPassword || saved.ClientID != "admin-cli" {
		t.Errorf("session type lost on renewal: %q/%q", saved.GrantType, saved.ClientID)
	}
}

// A token.json written before GrantType existed must keep working.
func TestRefresh_LegacyTokenIsPasswordSession(t *testing.T) {
	isolateHome(t)
	srv, _ := tokenServer(t, func(form url.Values) (int, string) {
		if form.Get("grant_type") != "refresh_token" || form.Get("client_id") != "admin-cli" {
			t.Errorf("legacy token not renewed as admin-cli password session: %v", form)
		}
		return http.StatusOK, okTokenBody
	})

	var legacy config.Token
	raw := `{"access_token":"old-access","refresh_token":"old-refresh",` +
		`"expires_at":"2000-01-01T00:00:00Z","refresh_expires_at":"2999-01-01T00:00:00Z"}`
	if err := json.Unmarshal([]byte(raw), &legacy); err != nil {
		t.Fatalf("unmarshal legacy token: %v", err)
	}

	var out []any
	if err := clientWithToken(srv, &legacy).Get("/admin/realms", &out); err != nil {
		t.Fatalf("Get: %v", err)
	}
	saved, _ := config.LoadToken()
	if saved == nil || saved.GrantType != config.GrantPassword || saved.ClientID != "admin-cli" {
		t.Errorf("legacy token not upgraded on renewal: %+v", saved)
	}
}

func TestRefresh_SessionExpired(t *testing.T) {
	isolateHome(t)
	srv, calls := tokenServer(t, func(url.Values) (int, string) {
		return http.StatusOK, okTokenBody
	})
	tok := expiredPasswordToken()
	tok.RefreshExpiresAt = time.Now().Add(-time.Minute)

	var out []any
	err := clientWithToken(srv, tok).Get("/admin/realms", &out)
	if err == nil || !strings.Contains(err.Error(), "kc login") {
		t.Fatalf("want a 'please run: kc login' error, got %v", err)
	}
	if *calls != 0 {
		t.Errorf("token endpoint called %d times, want 0", *calls)
	}
}

func TestRefresh_Rejected(t *testing.T) {
	isolateHome(t)
	srv, _ := tokenServer(t, func(url.Values) (int, string) {
		return http.StatusBadRequest, `{"error":"invalid_grant"}`
	})

	var out []any
	err := clientWithToken(srv, expiredPasswordToken()).Get("/admin/realms", &out)
	if err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("want an error with status 400, got %v", err)
	}
}

func TestRefresh_UnknownGrantType(t *testing.T) {
	isolateHome(t)
	srv, calls := tokenServer(t, func(url.Values) (int, string) {
		return http.StatusOK, okTokenBody
	})
	tok := expiredPasswordToken()
	tok.GrantType = "something-else"

	var out []any
	err := clientWithToken(srv, tok).Get("/admin/realms", &out)
	if err == nil || !strings.Contains(err.Error(), "something-else") {
		t.Fatalf("want an unknown-session error, got %v", err)
	}
	if *calls != 0 {
		t.Errorf("token endpoint called %d times, want 0", *calls)
	}
}
