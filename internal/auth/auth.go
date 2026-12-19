// Package auth holds the single GodCLI user, logins and the sessions they open.
//
// Sessions are opaque random tokens: the client keeps the token (an HttpOnly
// cookie in the browser, a bearer token in the phone app) and the database
// keeps only its SHA-256, so a copy of the database opens no session.
// Passwords are hashed with Argon2id.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"
)

// SessionLifetime is how long a session lasts without being used; each use extends it.
const SessionLifetime = 30 * 24 * time.Hour

var (
	// ErrUserExists is returned by Register once the single user has been created.
	ErrUserExists = errors.New("the user already exists")
	// ErrInvalidCredentials is returned for a wrong username or password, without saying which.
	ErrInvalidCredentials = errors.New("wrong username or password")
	// ErrTooManyAttempts is returned while logins from one client are being slowed down.
	ErrTooManyAttempts = errors.New("too many attempts: wait and try again")
	// ErrWeakPassword is returned for a password shorter than MinPasswordLength.
	ErrWeakPassword = errors.New("the password is too short")
)

// MinPasswordLength is the shortest password Register accepts.
const MinPasswordLength = 8

// User is the account a session belongs to.
type User struct {
	ID       int64
	Username string
}

// Service checks credentials and sessions against the database.
type Service struct {
	db  *sql.DB
	now func() time.Time

	mu       sync.Mutex
	failures map[string]*attempts

	launchMu sync.Mutex
	launch   map[string]time.Time
}

type attempts struct {
	count int
	until time.Time
}

// New returns a Service on db (opened by store.Open).
func New(db *sql.DB) *Service {
	return &Service{db: db, now: time.Now, failures: map[string]*attempts{}, launch: map[string]time.Time{}}
}

// HasUser reports whether the single user has been created.
func (s *Service) HasUser(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&n)
	return n > 0, err
}

// Register creates the single user. It fails once a user exists.
func (s *Service) Register(ctx context.Context, username, password string) (User, error) {
	username = strings.TrimSpace(username)
	if username == "" || len(username) > 64 {
		return User{}, fmt.Errorf("the username must be 1 to 64 characters")
	}
	if len(password) < MinPasswordLength {
		return User{}, ErrWeakPassword
	}
	hash, err := hashPassword(password)
	if err != nil {
		return User{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&n); err != nil {
		return User{}, err
	}
	if n > 0 {
		return User{}, ErrUserExists
	}
	res, err := tx.ExecContext(ctx, "INSERT INTO users (username, password_hash, created_at) VALUES (?, ?, ?)", username, hash, s.now().Unix())
	if err != nil {
		return User{}, err
	}
	id, _ := res.LastInsertId()
	return User{ID: id, Username: username}, tx.Commit()
}

// Login checks the credentials of client (an IP address, for the slowdown) and opens a session.
func (s *Service) Login(ctx context.Context, client, username, password, label string) (string, User, error) {
	if err := s.checkSlowdown(client); err != nil {
		return "", User{}, err
	}
	var user User
	var hash string
	err := s.db.QueryRowContext(ctx, "SELECT id, username, password_hash FROM users WHERE username = ?", strings.TrimSpace(username)).Scan(&user.ID, &user.Username, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		// Hash anyway, so a wrong username takes as long as a wrong password.
		_, _ = hashPassword(password)
		s.recordFailure(client)
		return "", User{}, ErrInvalidCredentials
	}
	if err != nil {
		return "", User{}, err
	}
	if !verifyPassword(hash, password) {
		s.recordFailure(client)
		return "", User{}, ErrInvalidCredentials
	}
	s.clearFailures(client)
	token, err := s.OpenSession(ctx, user.ID, label)
	return token, user, err
}

// OpenSession creates a session for userID and returns its token.
func (s *Service) OpenSession(ctx context.Context, userID int64, label string) (string, error) {
	token, err := randomToken()
	if err != nil {
		return "", err
	}
	now := s.now()
	_, err = s.db.ExecContext(ctx, "INSERT INTO auth_sessions (token_hash, user_id, created_at, expires_at, label) VALUES (?, ?, ?, ?, ?)",
		tokenHash(token), userID, now.Unix(), now.Add(SessionLifetime).Unix(), label)
	return token, err
}

// Authenticate returns the user of a live session token and extends the session.
func (s *Service) Authenticate(ctx context.Context, token string) (User, bool) {
	if token == "" || len(token) > 128 {
		return User{}, false
	}
	now := s.now()
	var user User
	err := s.db.QueryRowContext(ctx, `SELECT u.id, u.username FROM auth_sessions a JOIN users u ON u.id = a.user_id
		WHERE a.token_hash = ? AND a.expires_at > ?`, tokenHash(token), now.Unix()).Scan(&user.ID, &user.Username)
	if err != nil {
		return User{}, false
	}
	_, _ = s.db.ExecContext(ctx, "UPDATE auth_sessions SET expires_at = ? WHERE token_hash = ?", now.Add(SessionLifetime).Unix(), tokenHash(token))
	return user, true
}

// UserByID is the user with that id (a paired phone stands for one).
func (s *Service) UserByID(ctx context.Context, id int64) (User, bool) {
	u := User{ID: id}
	if err := s.db.QueryRowContext(ctx, "SELECT username FROM users WHERE id = ?", id).Scan(&u.Username); err != nil {
		return User{}, false
	}
	return u, true
}

// Logout ends the session of token.
func (s *Service) Logout(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM auth_sessions WHERE token_hash = ?", tokenHash(token))
	return err
}

// PruneExpired deletes the sessions past their expiry.
func (s *Service) PruneExpired(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM auth_sessions WHERE expires_at <= ?", s.now().Unix())
	return err
}

// NewLaunchToken returns a one-time token, valid for a minute, that the window
// started by this process trades for a session without typing the password.
func (s *Service) NewLaunchToken() (string, error) {
	token, err := randomToken()
	if err != nil {
		return "", err
	}
	s.launchMu.Lock()
	defer s.launchMu.Unlock()
	s.launch[token] = s.now().Add(time.Minute)
	return token, nil
}

// RedeemLaunchToken consumes a launch token and opens a session for the single user.
func (s *Service) RedeemLaunchToken(ctx context.Context, token string) (string, error) {
	s.launchMu.Lock()
	var found bool
	for t, until := range s.launch {
		if subtle.ConstantTimeCompare([]byte(t), []byte(token)) == 1 && s.now().Before(until) {
			found = true
		}
		if subtle.ConstantTimeCompare([]byte(t), []byte(token)) == 1 || !s.now().Before(until) {
			delete(s.launch, t)
		}
	}
	s.launchMu.Unlock()
	if !found {
		return "", ErrInvalidCredentials
	}
	var id int64
	if err := s.db.QueryRowContext(ctx, "SELECT id FROM users ORDER BY id LIMIT 1").Scan(&id); err != nil {
		return "", err
	}
	return s.OpenSession(ctx, id, "window")
}

// The slowdown doubles the wait after each failure past the fifth, up to 15 minutes.
func (s *Service) checkSlowdown(client string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.failures[client]; a != nil && s.now().Before(a.until) {
		return ErrTooManyAttempts
	}
	return nil
}

func (s *Service) recordFailure(client string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.failures[client]
	if a == nil {
		if len(s.failures) > 10000 {
			s.failures = map[string]*attempts{}
		}
		a = &attempts{}
		s.failures[client] = a
	}
	a.count++
	if a.count > 5 {
		wait := time.Second << min(a.count-6, 10)
		a.until = s.now().Add(min(wait, 15*time.Minute))
	}
}

func (s *Service) clearFailures(client string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.failures, client)
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func tokenHash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// Argon2id parameters (OWASP: m=19 MiB, t=2, p=1).
const (
	argonTime    = 2
	argonMemory  = 19 * 1024
	argonThreads = 1
	argonKeyLen  = 32
)

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("argon2id$%d$%d$%d$%s$%s", argonTime, argonMemory, argonThreads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}

func verifyPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[0] != "argon2id" {
		return false
	}
	var t, m uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[1]+" "+parts[2]+" "+parts[3], "%d %d %d", &t, &m, &p); err != nil {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[4])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[5])
	if err1 != nil || err2 != nil {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}
