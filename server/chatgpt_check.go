package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/internal/chatgptcheck"
	"github.com/google/uuid"
)

const (
	chatGPTCallbackPath = chatgptcheck.CallbackPath
	chatGPTCheckTTL     = 5 * time.Minute
	maxChatGPTChecks    = 16
)

type chatGPTCheckState struct {
	dataDir   string
	store     *chatgptcheck.Store
	keyDir    string
	serverKey []byte
	stores    sync.Map
	mu        sync.Mutex
	attempts  map[string]*chatGPTAttempt
}

type chatGPTAttempt struct {
	accountID                        string
	store                            *chatgptcheck.Store
	owner                            [32]byte
	state, nonce, verifier, redirect string
	expires                          time.Time
	result                           chatGPTCheckResult
	registration                     chatgptcheck.Registration
}

type chatGPTCheckResult struct {
	AccountID        string               `json:"account_id,omitempty"`
	Status           string               `json:"status"`
	AuthorizationURL string               `json:"authorization_url,omitempty"`
	Model            string               `json:"model,omitempty"`
	Error            string               `json:"error,omitempty"`
	Models           []chatgptcheck.Model `json:"models,omitempty"`
	ExpiresAt        *time.Time           `json:"expires_at,omitempty"`
	RefreshExpiresAt *time.Time           `json:"refresh_expires_at,omitempty"`
}

func (c *chatGPTCheckState) accountStore(id string) *chatgptcheck.Store {
	if id == "" || id == "default" {
		return c.store
	}
	if _, err := uuid.Parse(id); err != nil {
		return nil
	}
	if v, ok := c.stores.Load(id); ok {
		return v.(*chatgptcheck.Store)
	}
	v, _ := c.stores.LoadOrStore(id, chatgptcheck.NewNamedStore(c.keyDir, c.serverKey, id))
	return v.(*chatgptcheck.Store)
}

func (s *Server) listChatGPTAccounts(w http.ResponseWriter, r *http.Request) {
	if _, ok := chatGPTLocalOrigin(r); !ok {
		writeErr(w, 403, "Open ACTFEX locally.")
		return
	}
	type account struct {
		ID        string `json:"id"`
		Connected bool   `json:"connected"`
	}
	out := []account{}
	if _, err := s.chatGPTCheck.store.Current(); err == nil {
		out = append(out, account{"default", true})
	}
	entries, _ := os.ReadDir(filepath.Join(s.chatGPTCheck.keyDir, "chatgpt-accounts"))
	for _, entry := range entries {
		if !entry.IsDir() || s.chatGPTCheck.accountStore(entry.Name()) == nil {
			continue
		}
		_, err := s.chatGPTCheck.accountStore(entry.Name()).Current()
		out = append(out, account{entry.Name(), err == nil})
	}
	writeJSON(w, 200, out)
}

func chatGPTLocalOrigin(r *http.Request) (string, bool) {
	host, port, err := net.SplitHostPort(r.Host)
	n, portErr := strconv.Atoi(port)
	if err != nil || host != "127.0.0.1" || portErr != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
		return "", false
	}
	return "http://" + r.Host, true
}

func (s *Server) startChatGPTCheck(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	origin, local := chatGPTLocalOrigin(r)
	if !local || r.Header.Get("Origin") != origin {
		writeErr(w, http.StatusForbidden, "Open ACTFEX using its local http://127.0.0.1 address.")
		return
	}
	check := &s.chatGPTCheck
	check.mu.Lock()
	defer check.mu.Unlock()
	now := time.Now()
	owner := sha256.Sum256([]byte(extractToken(r)))
	for id, attempt := range check.attempts {
		if !now.Before(attempt.expires) {
			delete(check.attempts, id)
		} else if attempt.owner == owner && (attempt.result.Status == "waiting" || attempt.result.Status == "checking") {
			writeJSON(w, http.StatusOK, map[string]string{"id": id, "authorization_url": attempt.result.AuthorizationURL})
			return
		}
	}
	if len(check.attempts) >= maxChatGPTChecks {
		writeErr(w, http.StatusTooManyRequests, "Too many ChatGPT connection checks. Try again in a few minutes.")
		return
	}
	hostID, err := chatgptcheck.LocalHostID(check.dataDir)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "Could not prepare the local ChatGPT installation ID.")
		return
	}
	id := uuid.NewString()
	redirect := origin + chatGPTCallbackPath
	accountID := "default"
	if r.URL.Query().Get("add") == "1" {
		accountID = uuid.NewString()
	} else if requested := r.URL.Query().Get("account_id"); requested != "" {
		accountID = requested
	}
	accountStore := check.accountStore(accountID)
	if accountStore == nil {
		writeErr(w, 400, "Invalid account ID.")
		return
	}
	replaceRegistration := r.URL.Query().Get("registration") == "new"
	registration, err := accountStore.Registration(replaceRegistration)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "Could not load the local ChatGPT registration.")
		return
	}
	authURL, state, nonce, verifier := chatgptcheck.Begin(hostID, redirect, registration)
	if check.attempts == nil {
		check.attempts = make(map[string]*chatGPTAttempt)
	}
	check.attempts[id] = &chatGPTAttempt{
		accountID: accountID, store: accountStore,
		owner: owner,
		state: state, nonce: nonce, verifier: verifier, redirect: redirect,
		expires:      now.Add(chatGPTCheckTTL),
		result:       chatGPTCheckResult{Status: "waiting", AuthorizationURL: authURL},
		registration: registration,
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id, "authorization_url": authURL})
}

func (s *Server) chatGPTCheckStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	check := &s.chatGPTCheck
	id := r.PathValue("id")
	owner := sha256.Sum256([]byte(extractToken(r)))
	check.mu.Lock()
	attempt := check.attempts[id]
	if attempt == nil || attempt.owner != owner {
		check.mu.Unlock()
		writeErr(w, http.StatusNotFound, "ChatGPT connection check not found.")
		return
	}
	if !time.Now().Before(attempt.expires) {
		delete(check.attempts, id)
		check.mu.Unlock()
		writeErr(w, http.StatusGone, "ChatGPT connection check expired. Start a new check.")
		return
	}
	result := attempt.result
	check.mu.Unlock()
	writeJSON(w, http.StatusOK, result)
}

func chatGPTConnected(connection *chatgptcheck.Connection) chatGPTCheckResult {
	result := chatGPTCheckResult{Status: "connected", Models: connection.Models, ExpiresAt: &connection.Expires}
	if !connection.RefreshExpires.IsZero() {
		result.RefreshExpiresAt = &connection.RefreshExpires
	}
	return result
}

func (s *Server) savedChatGPTConnection(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if _, local := chatGPTLocalOrigin(r); !local {
		writeErr(w, http.StatusForbidden, "Open ACTFEX using its local http://127.0.0.1 address.")
		return
	}
	accountID := r.URL.Query().Get("account_id")
	accountStore := s.chatGPTCheck.accountStore(accountID)
	if accountStore == nil {
		writeErr(w, 400, "Invalid account ID.")
		return
	}
	connection, err := accountStore.Current()
	switch {
	case errors.Is(err, chatgptcheck.ErrSignInRequired):
		writeJSON(w, http.StatusOK, chatGPTCheckResult{Status: "failed", Error: err.Error()})
	case errors.Is(err, os.ErrNotExist):
		writeJSON(w, http.StatusOK, chatGPTCheckResult{Status: "disconnected"})
	case err != nil:
		writeErr(w, http.StatusBadGateway, "Could not restore or refresh the saved ChatGPT connection. Try again.")
	default:
		result := chatGPTConnected(connection)
		result.AccountID = accountID
		if result.AccountID == "" {
			result.AccountID = "default"
		}
		writeJSON(w, http.StatusOK, result)
	}
}

func (s *Server) testChatGPTModel(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	origin, local := chatGPTLocalOrigin(r)
	if !local || r.Header.Get("Origin") != origin {
		writeErr(w, http.StatusForbidden, "Open ACTFEX using its local http://127.0.0.1 address.")
		return
	}
	var input struct {
		AccountID     string `json:"account_id"`
		Model         string `json:"model"`
		Manual        bool   `json:"manual"`
		AccessProgram string `json:"access_program"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&input); err != nil {
		writeErr(w, http.StatusBadRequest, "Select a ChatGPT model.")
		return
	}
	input.Model = strings.TrimSpace(input.Model)
	if input.Model == "" || (input.Manual && !chatgptcheck.ValidModelID(input.Model)) {
		writeErr(w, http.StatusBadRequest, "Enter a valid ChatGPT model ID.")
		return
	}
	accessProgram, valid := agent.NormalizeAccessProgram(input.AccessProgram)
	if !valid {
		writeErr(w, http.StatusBadRequest, "Select a valid Daybreak access program.")
		return
	}
	accountStore := s.chatGPTCheck.accountStore(input.AccountID)
	if accountStore == nil {
		writeErr(w, 400, "Invalid account ID.")
		return
	}
	connection, err := accountStore.Current()
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, chatgptcheck.ErrSignInRequired) {
		writeErr(w, http.StatusGone, "ChatGPT connection expired or unavailable. Sign in again.")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadGateway, "Could not restore or refresh the saved ChatGPT connection. Try again.")
		return
	}
	if !input.Manual && !connection.HasModel(input.Model) {
		writeErr(w, http.StatusBadRequest, "Select a model available to the connected account.")
		return
	}
	if err := connection.CheckModel(input.Model, accessProgram); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, chatGPTCheckResult{Status: "passed", Model: input.Model, ExpiresAt: &connection.Expires})
}

func (s *Server) finishChatGPTCheck(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	origin, local := chatGPTLocalOrigin(r)
	if !local {
		http.NotFound(w, r)
		return
	}
	if r.URL.RawQuery == "" {
		fmt.Fprintln(w, "Return to the ACTFEX model settings tab for the connection check result. You can close this tab.")
		return
	}
	query := r.URL.Query()
	returnedState := query.Get("state")
	check := &s.chatGPTCheck
	check.mu.Lock()
	for _, attempt := range check.attempts {
		if attempt.result.Status != "waiting" || !time.Now().Before(attempt.expires) ||
			attempt.redirect != origin+chatGPTCallbackPath ||
			subtle.ConstantTimeCompare([]byte(attempt.state), []byte(returnedState)) != 1 {
			continue
		}
		code, clientID := query.Get("code"), query.Get("client_id")
		registration := attempt.registration
		if clientID == "" {
			clientID = registration.ClientID
		}
		nonce, verifier, redirect := attempt.nonce, attempt.verifier, attempt.redirect
		attempt.state, attempt.nonce, attempt.verifier = "", "", ""
		attempt.expires = time.Now().Add(chatGPTCheckTTL)
		if registration.ClientID != "" && clientID != registration.ClientID {
			attempt.result = chatGPTCheckResult{Status: "failed", Error: "OpenAI returned a different ChatGPT registration."}
		} else if query.Get("error") != "" || code == "" || clientID == "" || clientID == chatgptcheck.DynamicClientID {
			attempt.result = chatGPTCheckResult{Status: "failed", Error: "ChatGPT sign-in was declined or incomplete."}
		} else if registration.ClientID == "" {
			if err := attempt.store.RememberRegistration(clientID); err != nil {
				attempt.result = chatGPTCheckResult{Status: "failed", Error: "Could not retain the issued ChatGPT registration locally."}
			}
		}
		if attempt.result.Status == "waiting" {
			attempt.result = chatGPTCheckResult{Status: "checking"}
			go func() {
				connection, err := chatgptcheck.Connect(code, clientID, redirect, verifier, nonce, registration.Subject)
				if err == nil {
					if saveErr := attempt.store.Save(connection, registration.ClientID == ""); saveErr != nil {
						err = errors.New("Could not save the encrypted ChatGPT connection locally.")
					}
				}
				check.mu.Lock()
				if err != nil {
					attempt.result = chatGPTCheckResult{Status: "failed", Error: err.Error()}
				} else {
					attempt.result = chatGPTConnected(connection)
					attempt.result.AccountID = attempt.accountID
				}
				check.mu.Unlock()
			}()
		}
		check.mu.Unlock()
		http.Redirect(w, r, chatGPTCallbackPath, http.StatusSeeOther)
		return
	}
	check.mu.Unlock()
	http.Error(w, "This ChatGPT sign-in expired or is invalid. Start again from ACTFEX model settings.", http.StatusBadRequest)
}
