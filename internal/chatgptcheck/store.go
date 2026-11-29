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

var issuedClientID = regexp.MustCompile(`^oaiapp_[A-Za-z0-9_-]{1,128}$`)

// Store belongs to one local ACTFEX server. Its mutex serializes token rotation.
type Store struct {
	mu sync.Mutex
	path string
	key []byte
	pending *Connection
}

func NewStore(keyDir string, serverKey []byte) *Store {
	derive := hmac.New(sha256.New, serverKey)
	derive.Write([]byte(credentialFormat))
	return &Store{path: filepath.Join(keyDir, "chatgpt-connection.enc"), key: derive.Sum(nil)}
}

func (s *Store) Save(connection *Connection) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.write(connection); err != nil {
		return err
	}
	s.pending = nil
	recoveryPath := filepath.Join(filepath.Dir(s.path), recoveryFilename)
	if seed, err := os.ReadFile(recoveryPath); err == nil && strings.TrimSpace(string(seed)) == connection.ClientID {
		// A saved registration takes precedence even if cleanup cannot remove the seed.
		_ = os.Remove(recoveryPath)
	}
	return nil
}

func (s *Store) Registration() (Registration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	connection, err := s.read()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Registration{}, err
	}
	var registration Registration
	if connection != nil {
		registration = Registration{ClientID: connection.ClientID, Subject: connection.Subject}
	}
	seed, err := os.ReadFile(filepath.Join(filepath.Dir(s.path), recoveryFilename))
	if errors.Is(err, os.ErrNotExist) {
		return registration, nil
	}
	if err != nil {
		return Registration{}, err
	}
	clientID := strings.TrimSpace(string(seed))
	if !issuedClientID.MatchString(clientID) {
		return Registration{}, errors.New("Invalid local ChatGPT recovery client ID.")
	}
	if clientID == registration.ClientID && registration.Subject != "" {
		return registration, nil
	}
	return Registration{ClientID: clientID, RequestConsent: true}, nil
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
