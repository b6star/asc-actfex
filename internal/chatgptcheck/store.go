package chatgptcheck

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const credentialFormat = "ACTFEX ChatGPT connection v1"
const recoveryFilename = "chatgpt-recovery-client-id"
const pendingRegistrationFilename = "chatgpt-actfex-pending-client-id"

var issuedClientID = regexp.MustCompile(`^oaiapp_[A-Za-z0-9_-]{1,128}$`)

// Store belongs to one local ACTFEX server. Its mutex serializes token rotation.
type Store struct {
	mu      sync.Mutex
	path    string
	key     []byte
	pending *Connection
}

func NewStore(keyDir string, serverKey []byte) *Store {
	derive := hmac.New(sha256.New, serverKey)
	derive.Write([]byte(credentialFormat))
	return &Store{path: filepath.Join(keyDir, "chatgpt-connection.enc"), key: derive.Sum(nil)}
}

// NewNamedStore keeps the original connection at the legacy path. Additional
// connections use UUID names, so neither credentials nor registrations collide.
func NewNamedStore(keyDir string, serverKey []byte, id string) *Store {
	s := NewStore(keyDir, serverKey)
	if id != "" && id != "default" {
		dir := filepath.Join(keyDir, "chatgpt-accounts", id)
		s.path = filepath.Join(dir, "chatgpt-connection.enc")
	}
	return s
}

func (s *Store) Save(connection *Connection, replaceRegistration bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	if err := s.write(connection); err != nil {
		return err
	}
	s.pending = nil
	pendingPath := filepath.Join(filepath.Dir(s.path), pendingRegistrationFilename)
	if pending, err := os.ReadFile(pendingPath); err == nil && string(pending) == connection.ClientID {
		_ = os.Remove(pendingPath)
	}
	recoveryPath := filepath.Join(filepath.Dir(s.path), recoveryFilename)
	if seed, err := os.ReadFile(recoveryPath); err == nil && (replaceRegistration || strings.TrimSpace(string(seed)) == connection.ClientID) {
		// A saved registration takes precedence even if cleanup cannot remove the seed.
		_ = os.Remove(recoveryPath)
	}
	return nil
}

// RememberRegistration retains the issued client ID before token exchange so
// an interrupted sign-in can retry without registering another client.
func (s *Store) RememberRegistration(clientID string) error {
	if !issuedClientID.MatchString(clientID) {
		return errors.New("OpenAI returned an invalid ChatGPT registration ID.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	path := filepath.Join(filepath.Dir(s.path), pendingRegistrationFilename)
	file, err := os.CreateTemp(filepath.Dir(path), ".chatgpt-registration-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.WriteString(clientID)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (s *Store) Registration(replaceRegistration bool) (Registration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	connection, err := s.read()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Registration{}, err
	}
	pending, err := os.ReadFile(filepath.Join(filepath.Dir(s.path), pendingRegistrationFilename))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Registration{}, err
	}
	if issuedClientID.Match(pending) && (connection == nil || string(pending) != connection.ClientID) {
		// The previous connection's subject belongs to a different client.
		// Connect validates the new token against this client and its nonce.
		return Registration{ClientID: string(pending), RequestConsent: true}, nil
	}
	if connection == nil {
		return Registration{}, nil
	}
	if replaceRegistration {
		return Registration{Subject: connection.Subject}, nil
	}
	return Registration{ClientID: connection.ClientID, Subject: connection.Subject}, nil
}

// Current restores the connection and refreshes an expired token before use.
func (s *Store) Current() (*Connection, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending != nil {
		if err := s.write(s.pending); err != nil {
			return nil, err
		}
		s.pending = nil
	}
	connection, err := s.read()
	if err != nil {
		return nil, err
	}
	if connection.AccessToken == "" || connection.RefreshToken == "" {
		return nil, ErrSignInRequired
	}
	if time.Now().Before(connection.Expires) {
		return connection, nil
	}
	refreshed, err := connection.Refresh()
	if err != nil {
		if errors.Is(err, ErrSignInRequired) {
			registration := &Connection{ClientID: connection.ClientID, Subject: connection.Subject}
			if saveErr := s.write(registration); saveErr != nil {
				s.pending = registration
				return nil, saveErr
			}
		}
		return nil, err
	}
	if err := s.write(&refreshed); err != nil {
		// A rotated refresh token must not be reused after a failed disk write.
		s.pending = &refreshed
		return nil, err
	}
	return &refreshed, nil
}

// AccessToken returns the currently valid OAuth access token, refreshing it when
// it has expired. It is the credential an OAuth-backed LLM profile injects on
// every outbound request; Current already serializes token rotation and persists
// the refreshed token. The context is accepted for the provider token-source
// signature but the underlying refresh has its own timeout.
func (s *Store) AccessToken(_ context.Context) (string, error) {
	connection, err := s.Current()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", ErrSignInRequired
		}
		return "", err
	}
	if connection.AccessToken == "" {
		return "", ErrSignInRequired
	}
	return connection.AccessToken, nil
}

func (s *Store) encryption() (cipher.AEAD, error) {
	block, err := aes.NewCipher(s.key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (s *Store) read() (*Connection, error) {
	encrypted, err := os.ReadFile(s.path)
	if err != nil {
		return nil, err
	}
	aead, err := s.encryption()
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, nil, encrypted, []byte(credentialFormat))
	if err != nil {
		return nil, err
	}
	var connection Connection
	if err := json.Unmarshal(plain, &connection); err != nil {
		return nil, err
	}
	return &connection, nil
}

func (s *Store) write(connection *Connection) error {
	plain, err := json.Marshal(connection)
	if err != nil {
		return err
	}
	aead, err := s.encryption()
	if err != nil {
		return err
	}
	encrypted := aead.Seal(nil, nil, plain, []byte(credentialFormat))
	file, err := os.CreateTemp(filepath.Dir(s.path), ".chatgpt-connection-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(encrypted); err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(file.Name(), s.path)
}
