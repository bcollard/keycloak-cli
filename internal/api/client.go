package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bcollard/keycloak-cli/internal/config"
)

type Client struct {
	httpClient        *http.Client
	serverURL         string
	secretHeaderName  string
	secretHeaderValue string
	clientID          string
	clientSecret      string
	token             *config.Token
}

func New(cfg *config.Config, token *config.Token) *Client {
	return &Client{
		httpClient:        &http.Client{Timeout: 30 * time.Second},
		serverURL:         strings.TrimRight(cfg.ServerURL, "/"),
		secretHeaderName:  cfg.AdminSecretHeaderName,
		secretHeaderValue: cfg.AdminSecretHeaderValue,
		clientID:          cfg.ClientID,
		clientSecret:      cfg.ClientSecret,
		token:             token,
	}
}

// adminCLIClientID is the public client used for password logins.
const adminCLIClientID = "admin-cli"

// tokenURL returns the master realm's token endpoint.
func tokenURL(serverURL string) string {
	return fmt.Sprintf("%s/realms/master/protocol/openid-connect/token", strings.TrimRight(serverURL, "/"))
}

// requestToken posts form to the master realm's token endpoint and returns the
// resulting session. It saves nothing; GrantType and ClientID are left for
// the caller to set.
func requestToken(serverURL string, form url.Values) (*config.Token, error) {
	resp, err := http.PostForm(tokenURL(serverURL), form)
	if err != nil {
		return nil, fmt.Errorf("token request failed: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("token request failed (%d): %s", resp.StatusCode, body)
	}

	var raw struct {
		AccessToken      string `json:"access_token"`
		RefreshToken     string `json:"refresh_token"`
		ExpiresIn        int    `json:"expires_in"`
		RefreshExpiresIn int    `json:"refresh_expires_in"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("failed to parse token response: %w", err)
	}

	now := time.Now()
	return &config.Token{
		AccessToken:      raw.AccessToken,
		RefreshToken:     raw.RefreshToken,
		ExpiresAt:        now.Add(time.Duration(raw.ExpiresIn) * time.Second),
		RefreshExpiresAt: now.Add(time.Duration(raw.RefreshExpiresIn) * time.Second),
	}, nil
}

// fetchClientToken obtains a token with the OAuth2 client-credentials grant.
// It does not save anything; callers decide what to persist.
// Client credentials issue no refresh token, so an expired token is replaced
// by calling this again.
func fetchClientToken(serverURL, clientID, clientSecret string) (*config.Token, error) {
	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", clientID)
	form.Set("client_secret", clientSecret)

	t, err := requestToken(serverURL, form)
	if err != nil {
		return nil, fmt.Errorf("client login failed: %w", err)
	}
	t.RefreshToken = ""
	t.RefreshExpiresAt = t.ExpiresAt // no refresh token; the client secret is used to renew
	t.GrantType = config.GrantClientCredentials
	t.ClientID = clientID
	return t, nil
}

// LoginClient signs in with a client ID and secret (client-credentials grant)
// and saves the server settings and the token. A saved admin username and
// password are kept, so `kc login -u` can switch back without retyping them.
func LoginClient(serverURL, clientID, clientSecret, secretHeaderName, secretHeaderValue string) error {
	serverURL = strings.TrimRight(serverURL, "/")
	t, err := fetchClientToken(serverURL, clientID, clientSecret)
	if err != nil {
		return err
	}

	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = &config.Config{}
	}
	cfg.ServerURL = serverURL
	cfg.ClientID = clientID
	cfg.ClientSecret = clientSecret
	cfg.LoginMethod = config.GrantClientCredentials
	cfg.AdminSecretHeaderName = secretHeaderName
	cfg.AdminSecretHeaderValue = secretHeaderValue
	if err := config.SaveConfig(cfg); err != nil {
		return err
	}
	return config.SaveToken(t)
}

// Login obtains a token via ROPC and saves both config and token.
func Login(serverURL, username, password, secretHeaderName, secretHeaderValue string) error {
	serverURL = strings.TrimRight(serverURL, "/")
	form := url.Values{}
	form.Set("grant_type", "password")
	form.Set("client_id", adminCLIClientID)
	form.Set("username", username)
	form.Set("password", password)

	t, err := requestToken(serverURL, form)
	if err != nil {
		return fmt.Errorf("login failed: %w", err)
	}
	t.GrantType = config.GrantPassword
	t.ClientID = adminCLIClientID

	cfg, err := config.LoadConfig()
	if err != nil {
		cfg = &config.Config{}
	}
	cfg.ServerURL = serverURL
	cfg.Username = username
	cfg.Password = password
	cfg.LoginMethod = config.GrantPassword
	cfg.AdminSecretHeaderName = secretHeaderName
	cfg.AdminSecretHeaderValue = secretHeaderValue
	if err := config.SaveConfig(cfg); err != nil {
		return err
	}
	return config.SaveToken(t)
}

// refreshIfNeeded renews the access token when it is about to expire. The
// renewal method follows the session's GrantType, not the config, so a
// setting changed after login cannot switch it.
func (c *Client) refreshIfNeeded() error {
	if time.Now().Before(c.token.ExpiresAt.Add(-30 * time.Second)) {
		return nil
	}

	switch c.token.GrantType {
	case config.GrantPassword, "": // "" = token.json from before GrantType existed
		return c.renewWithRefreshToken()
	case config.GrantClientCredentials:
		return c.renewWithClientCredentials()
	default:
		return fmt.Errorf("unknown session type %q, please run: kc login", c.token.GrantType)
	}
}

// renewWithClientCredentials requests a new token with the saved client
// secret: client-credentials sessions have no refresh token.
func (c *Client) renewWithClientCredentials() error {
	if c.clientID != c.token.ClientID || c.clientSecret == "" {
		return fmt.Errorf("client credentials for %q not found in config, please run: kc login", c.token.ClientID)
	}
	t, err := fetchClientToken(c.serverURL, c.clientID, c.clientSecret)
	if err != nil {
		return fmt.Errorf("token renewal failed: %w", err)
	}
	*c.token = *t
	return config.SaveToken(c.token)
}

// renewWithRefreshToken uses the refresh token of a password session.
func (c *Client) renewWithRefreshToken() error {
	if time.Now().After(c.token.RefreshExpiresAt) {
		return fmt.Errorf("session expired, please run: kc login")
	}

	clientID := c.token.ClientID
	if clientID == "" {
		clientID = adminCLIClientID
	}
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", clientID)
	form.Set("refresh_token", c.token.RefreshToken)

	t, err := requestToken(c.serverURL, form)
	if err != nil {
		return fmt.Errorf("token refresh failed: %w", err)
	}
	t.GrantType = config.GrantPassword
	t.ClientID = clientID
	*c.token = *t
	return config.SaveToken(c.token)
}

func (c *Client) do(method, path string, body any) ([]byte, int, error) {
	if err := c.refreshIfNeeded(); err != nil {
		return nil, 0, err
	}

	var reqBody io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		reqBody = bytes.NewReader(data)
	}

	req, err := http.NewRequest(method, c.serverURL+path, reqBody)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token.AccessToken)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.secretHeaderName != "" && c.secretHeaderValue != "" {
		req.Header.Set(c.secretHeaderName, c.secretHeaderValue)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	return respBody, resp.StatusCode, nil
}

// checkResponse returns a clear error when the server returns a non-JSON body
// (e.g. an HTML error page from a reverse proxy) or a 4xx/5xx status.
func checkResponse(method, path string, status int, body []byte) error {
	if len(body) > 0 && body[0] == '<' {
		hint := ""
		if status == http.StatusOK {
			// LB returned 200 + HTML — likely a missing or invalid secret header.
			hint = " (the server returned an HTML page instead of JSON — " +
				"you may need to re-run 'kc login' with --secret-header-name and KC_ADMIN_SECRET_HEADER_VALUE)"
		}
		return fmt.Errorf("%s %s failed (%d): server returned HTML instead of JSON%s",
			method, path, status, hint)
	}
	switch {
	case status == http.StatusUnauthorized:
		return fmt.Errorf("%s %s failed (401 Unauthorized): token may be expired — run: kc login", method, path)
	case status == http.StatusForbidden:
		return fmt.Errorf("%s %s failed (403 Forbidden): check your credentials and secret header — run: kc login", method, path)
	case status >= 400:
		return fmt.Errorf("%s %s failed (%d): %s", method, path, status, body)
	}
	return nil
}

func (c *Client) Get(path string, out any) error {
	body, status, err := c.do(http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	if err := checkResponse(http.MethodGet, path, status, body); err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

func (c *Client) Post(path string, payload any) (string, error) {
	body, status, err := c.do(http.MethodPost, path, payload)
	if err != nil {
		return "", err
	}
	if err := checkResponse(http.MethodPost, path, status, body); err != nil {
		return "", err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return "", fmt.Errorf("POST %s failed (%d): %s", path, status, body)
	}
	// Extract ID from Location header is not available here; return body for callers that need it
	var result map[string]any
	if len(body) > 0 {
		_ = json.Unmarshal(body, &result)
		if id, ok := result["id"].(string); ok {
			return id, nil
		}
	}
	return "", nil
}

func (c *Client) PostRaw(path string, payload any) ([]byte, error) {
	body, status, err := c.do(http.MethodPost, path, payload)
	if err != nil {
		return nil, err
	}
	if err := checkResponse(http.MethodPost, path, status, body); err != nil {
		return nil, err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return nil, fmt.Errorf("POST %s failed (%d): %s", path, status, body)
	}
	return body, nil
}

func (c *Client) Put(path string, payload any) error {
	body, status, err := c.do(http.MethodPut, path, payload)
	if err != nil {
		return err
	}
	if err := checkResponse(http.MethodPut, path, status, body); err != nil {
		return err
	}
	if status != http.StatusNoContent && status != http.StatusOK {
		return fmt.Errorf("PUT %s failed (%d): %s", path, status, body)
	}
	return nil
}

func (c *Client) Delete(path string) error {
	body, status, err := c.do(http.MethodDelete, path, nil)
	if err != nil {
		return err
	}
	if err := checkResponse(http.MethodDelete, path, status, body); err != nil {
		return err
	}
	if status != http.StatusNoContent && status != http.StatusOK {
		return fmt.Errorf("DELETE %s failed (%d): %s", path, status, body)
	}
	return nil
}

// PostCreated issues a POST and extracts the created resource ID from the Location header.
func (c *Client) PostCreated(path string, payload any) (string, error) {
	if err := c.refreshIfNeeded(); err != nil {
		return "", err
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	req, err := http.NewRequest(http.MethodPost, c.serverURL+path, bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.token.AccessToken)
	req.Header.Set("Content-Type", "application/json")
	if c.secretHeaderName != "" && c.secretHeaderValue != "" {
		req.Header.Set(c.secretHeaderName, c.secretHeaderValue)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("POST %s failed (%d): %s", path, resp.StatusCode, body)
	}

	// Try Location header first
	if loc := resp.Header.Get("Location"); loc != "" {
		parts := strings.Split(loc, "/")
		return parts[len(parts)-1], nil
	}
	// Fall back to body id field
	var result map[string]any
	if len(body) > 0 {
		if err := json.Unmarshal(body, &result); err == nil {
			if id, ok := result["id"].(string); ok {
				return id, nil
			}
		}
	}
	return "", nil
}
