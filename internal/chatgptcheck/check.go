package chatgptcheck

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	issuer       = "https://auth.openai.com"
	resource     = "https://api.openai.com/v1"
	CallbackPath = "/auth/callback"
	planScope    = "chatgpt.tokens.use.direct"
)

var client = &http.Client{
	Timeout: 60 * time.Second,
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

const DynamicClientID = "dynamic_agent_client"
const registrationName = "ACTFEX"

type Registration struct {
	ClientID       string
	Subject        string
	RequestConsent bool
}

func Begin(hostID, redirect string, registration Registration) (authURL, state, nonce, verifier string) {
	state, nonce, verifier = randomValue(), randomValue(), randomValue()
	challenge := sha256.Sum256([]byte(verifier))
	params := url.Values{
		"client_id":             {registration.ClientID},
		"ext_agent_host_id":     {hostID},
		"response_type":         {"code"},
		"redirect_uri":          {redirect},
		"scope":                 {"openid profile email offline_access resource.invoke " + planScope},
		"resource":              {resource},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge_method": {"S256"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
	}
	if registration.ClientID == "" {
		params.Set("client_id", DynamicClientID)
		params.Set("agent_name_hint", registrationName)
	}
	if registration.RequestConsent {
		params.Set("prompt", "consent")
	}
	return issuer + "/api/accounts/authorize?" + params.Encode(), state, nonce, verifier
}

func LocalHostID(dataDir string) (string, error) {
	dir := filepath.Join(dataDir, "chatgpt-check")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "host-id")
	id, err := os.ReadFile(path)
	if err == nil {
		if _, err := uuid.Parse(string(id)); err != nil {
			return "", errors.New("invalid saved host ID")
		}
		return "urn:uuid:" + string(id), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	value := uuid.NewString()
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, err = file.WriteString(value)
	closeErr := file.Close()
	if err := errors.Join(err, closeErr); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return "urn:uuid:" + value, nil
}

func randomValue() string {
	var data [32]byte
	rand.Read(data[:])
	return base64.RawURLEncoding.EncodeToString(data[:])
}

type Model struct {
	Slug        string `json:"slug"`
	DisplayName string `json:"display_name"`
	Visibility  string `json:"visibility"`
}

type Connection struct {
	AccessToken    string
	RefreshToken   string
	ClientID       string
	Subject        string
	Expires        time.Time
	RefreshExpires time.Time
	Models         []Model
}

const refreshTokenLifetime = 30 * 24 * time.Hour

type tokenResponse struct {
	Access    string `json:"access_token"`
	Refresh   string `json:"refresh_token"`
	Identity  string `json:"id_token"`
	Scope     string `json:"scope"`
	ExpiresIn int    `json:"expires_in"`
}

var ErrSignInRequired = errors.New("ChatGPT authorization expired or was revoked. Sign in again.")

func Connect(code, clientID, redirect, verifier, nonce, expectedSubject string) (*Connection, error) {
	form := url.Values{
		"grant_type": {"authorization_code"}, "client_id": {clientID}, "code": {code},
		"redirect_uri": {redirect}, "code_verifier": {verifier}, "resource": {resource},
	}
	var tokens tokenResponse
	if err := readJSON(http.MethodPost, issuer+"/api/accounts/oauth/token", "", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()), &tokens); err != nil {
		return nil, fmt.Errorf("OAuth token exchange failed: %w", err)
	}
	issued := time.Now()
	expires := issued.Add(time.Duration(tokens.ExpiresIn) * time.Second)
	subject, err := verifyIdentity(tokens.Identity, clientID, nonce)
	if err != nil {
		return nil, err
	}
	if expectedSubject != "" && subject != expectedSubject {
		return nil, errors.New("Sign in with the ChatGPT account associated with this registration.")
	}
	scopes := strings.Fields(tokens.Scope)
	if tokens.Access == "" || tokens.Refresh == "" || !slices.Contains(scopes, planScope) || !slices.Contains(scopes, "resource.invoke") {
		return nil, errors.New("ChatGPT plan usage was not granted")
	}
	if !time.Now().Before(expires) {
		return nil, errors.New("ChatGPT returned an expired access token")
	}

	var catalog struct {
		Models []Model
	}
	// An unavailable catalog must not discard a validated connection. The UI
	// also supports entering a model ID manually.
	_ = readJSON(http.MethodGet, resource+"/models", tokens.Access, "", nil, &catalog)
	connection := &Connection{
		AccessToken: tokens.Access, RefreshToken: tokens.Refresh, ClientID: clientID, Subject: subject,
		Expires: expires, RefreshExpires: issued.Add(refreshTokenLifetime),
	}
	for _, item := range catalog.Models {
		if item.Visibility == "list" && item.Slug != "" {
			connection.Models = append(connection.Models, item)
		}
	}
	return connection, nil
}

func (c Connection) Refresh() (Connection, error) {
	form := url.Values{
		"grant_type": {"refresh_token"}, "client_id": {c.ClientID},
		"refresh_token": {c.RefreshToken}, "resource": {resource},
	}
	req, err := http.NewRequest(http.MethodPost, issuer+"/api/accounts/oauth/token", strings.NewReader(form.Encode()))
	if err != nil {
		return Connection{}, errors.New("Could not prepare ChatGPT token refresh.")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := client.Do(req)
	if err != nil {
		return Connection{}, errors.New("Could not reach OpenAI to refresh the ChatGPT connection.")
	}
	defer res.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(res.Body, 2<<20))
	if res.StatusCode != http.StatusOK {
		var rejection struct{ Error string }
		if decoder.Decode(&rejection) == nil {
			switch rejection.Error {
			case "invalid_grant", "invalid_refresh_token", "token_expired", "refresh_token_expired", "refresh_token_invalidated", "refresh_token_reused":
				return Connection{}, ErrSignInRequired
			}
		}
		return Connection{}, fmt.Errorf("ChatGPT token refresh failed (HTTP %d).", res.StatusCode)
	}
	var tokens tokenResponse
	if err := decoder.Decode(&tokens); err != nil || tokens.Access == "" || tokens.Refresh == "" || tokens.ExpiresIn <= 0 {
		return Connection{}, errors.New("OpenAI returned an incomplete ChatGPT token refresh.")
	}
	if tokens.Scope != "" {
		scopes := strings.Fields(tokens.Scope)
		if !slices.Contains(scopes, planScope) || !slices.Contains(scopes, "resource.invoke") {
			return Connection{}, ErrSignInRequired
		}
	}
	c.AccessToken, c.RefreshToken = tokens.Access, tokens.Refresh
	issued := time.Now()
	c.Expires = issued.Add(time.Duration(tokens.ExpiresIn) * time.Second)
	c.RefreshExpires = issued.Add(refreshTokenLifetime)
	return c, nil
}

func (c *Connection) HasModel(slug string) bool {
	return slices.ContainsFunc(c.Models, func(model Model) bool { return model.Slug == slug })
}

var modelIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,255}$`)

func ValidModelID(model string) bool {
	return modelIDPattern.MatchString(model)
}

func (c *Connection) CheckModel(slug, accessProgram string) error {
	if !time.Now().Before(c.Expires) {
		return errors.New("ChatGPT connection expired. Sign in again.")
	}
	return probe(c.AccessToken, slug, accessProgram)
}

func verifyIdentity(identity, clientID, nonce string) (string, error) {
	var claims struct {
		jwt.RegisteredClaims
		Nonce string `json:"nonce"`
	}
	key := func(token *jwt.Token) (any, error) {
		var jwks struct {
			Keys []struct{ Kid, Kty, N, E string }
		}
		if err := readJSON(http.MethodGet, issuer+"/.well-known/jwks.json", "", "", nil, &jwks); err != nil {
			return nil, err
		}
		kid, _ := token.Header["kid"].(string)
		for _, key := range jwks.Keys {
			if kid == "" || key.Kid != kid || key.Kty != "RSA" {
				continue
			}
			n, nErr := base64.RawURLEncoding.DecodeString(key.N)
			e, eErr := base64.RawURLEncoding.DecodeString(key.E)
			exponent := new(big.Int).SetBytes(e)
			if nErr != nil || eErr != nil || len(n) < 256 || !exponent.IsInt64() ||
				exponent.Int64() < 3 || exponent.Int64() > 1<<31-1 {
				break
			}
			return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(exponent.Int64())}, nil
		}
		return nil, errors.New("OpenAI signing key unavailable")
	}
	_, err := jwt.ParseWithClaims(identity, &claims, key,
		jwt.WithValidMethods([]string{"RS256"}),
		jwt.WithIssuer(issuer), jwt.WithAudience(clientID),
		jwt.WithExpirationRequired(), jwt.WithIssuedAt(),
	)
	if err != nil || claims.Subject == "" || claims.IssuedAt == nil || claims.Nonce != nonce {
		return "", errors.New("could not verify the OpenAI identity token")
	}
	return claims.Subject, nil
}

func probe(token, model, accessProgram string) error {
	body := map[string]any{
		"model": model, "store": false, "stream": true,
		"input": []map[string]string{{"role": "user", "content": "Say exactly: Hello, world!"}},
	}
	if accessProgram != "" {
		body["access_programs"] = map[string]string{"cyber": accessProgram}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	resp, err := request(http.MethodPost, resource+"/responses", token, "application/json", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	scanner := bufio.NewScanner(io.LimitReader(resp.Body, 2<<20))
	scanner.Buffer(make([]byte, 4096), 1<<20)
	sawText := false
	for scanner.Scan() {
		data, ok := strings.CutPrefix(scanner.Text(), "data:")
		if !ok {
			continue
		}
		var event struct{ Type, Delta string }
		if json.Unmarshal([]byte(data), &event) != nil {
			continue
		}
		switch event.Type {
		case "response.output_text.delta":
			sawText = sawText || strings.TrimSpace(event.Delta) != ""
		case "response.completed":
			if sawText {
				return nil
			}
			return errors.New("OpenAI completed the request without text")
		case "error", "response.failed", "response.incomplete":
			return errors.New("OpenAI did not complete the text request")
		}
	}
	return errors.New("OpenAI stream ended before completion")
}

func readJSON(method, endpoint, token, contentType string, body io.Reader, output any) error {
	resp, err := request(method, endpoint, token, contentType, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(output); err != nil {
		return errors.New("invalid OpenAI response")
	}
	return nil
}

func request(method, endpoint, token, contentType string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequest(method, endpoint, body)
	if err != nil {
		return nil, errors.New("could not prepare OpenAI request")
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("could not reach OpenAI")
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("OpenAI returned HTTP %d", resp.StatusCode)
	}
	return resp, nil
}
