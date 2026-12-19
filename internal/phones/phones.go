// Package phones keeps the phones allowed to reach GodCLI through the tunnel,
// and sends them notifications.
package phones

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Error is a refusal the routes turn into an answer with a code.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

var (
	ErrCodeInvalid = &Error{403, "PHONE_CODE_INVALID", "This code is no longer valid. Show a new one on the computer."}
	ErrTooMany     = &Error{429, "PHONE_TOO_MANY_ATTEMPTS", "Too many attempts. Wait a minute and try again."}
	ErrNoAddress   = &Error{409, "PHONE_NO_ADDRESS", "Create an address first."}
	ErrPushInvalid = &Error{400, "PHONE_PUSH_INVALID", "This is not a valid notification address."}
)

const (
	codeLifetime    = 5 * time.Minute
	maxWrongCodes   = 5
	wrongCodesPause = time.Minute
	maxTracked      = 1000
	seenInterval    = time.Minute
	maxNameRunes    = 60
	pushHost        = "fcm.googleapis.com"
	PairScheme      = "godcli://pair"
)

// Phone is a paired phone as the settings show it.
type Phone struct {
	ID               string     `json:"id"`
	Name             string     `json:"name"`
	CreatedAt        time.Time  `json:"createdAt"`
	LastSeenAt       *time.Time `json:"lastSeenAt"`
	HasNotifications bool       `json:"hasNotifications"`
}

// Identity is who a phone's key stands for.
type Identity struct {
	PhoneID string
	UserID  int64
}

type pairing struct {
	code    string
	userID  int64
	expires time.Time
}

type wrong struct {
	count int
	first time.Time
}

// Service is the paired phones. Their keys are stored only as hashes.
type Service struct {
	db  *sql.DB
	now func() time.Time
	// Hostname is the tunnel's address, "" while there is none.
	Hostname func() string

	mu      sync.Mutex
	pairing *pairing
	wrong   map[string]*wrong
	conns   map[string]map[*conn]struct{}
}

type conn struct{ close func() }

// New returns the service.
func New(db *sql.DB, hostname func() string) *Service {
	return &Service{db: db, now: time.Now, Hostname: hostname, wrong: map[string]*wrong{}, conns: map[string]map[*conn]struct{}{}}
}

func hashKey(key string) []byte {
	h := sha256.Sum256([]byte(key))
	return h[:]
}

func random(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// CreatePairing makes the link of the QR code; the one before stops working.
func (s *Service) CreatePairing(userID int64) (string, time.Time, error) {
	return s.CreatePairingAt(userID, s.Hostname())
}

// CreatePairingAt is CreatePairing for another address of this computer (Tailscale's).
func (s *Service) CreatePairingAt(userID int64, host string) (string, time.Time, error) {
	if host == "" {
		return "", time.Time{}, ErrNoAddress
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := &pairing{code: random(16), userID: userID, expires: s.now().Add(codeLifetime)}
	s.pairing = p
	return PairScheme + "?host=" + url.QueryEscape(host) + "&code=" + p.code, p.expires, nil
}

// Claim trades the code for the phone's key, which is never shown again.
// address is the caller as Cloudflare saw it, to slow down guessing.
func (s *Service) Claim(ctx context.Context, code, name, address string) (key, phoneID string, err error) {
	s.mu.Lock()
	p := s.pairing
	now := s.now()
	if p == nil || !now.Before(p.expires) || subtle.ConstantTimeCompare([]byte(code), []byte(p.code)) != 1 {
		w := s.wrong[address]
		recent := w != nil && now.Sub(w.first) < wrongCodesPause
		if recent && w.count >= maxWrongCodes {
			s.mu.Unlock()
			return "", "", ErrTooMany
		}
		if len(s.wrong) >= maxTracked {
			for k := range s.wrong {
				delete(s.wrong, k)
				break
			}
		}
		if recent {
			w.count++
		} else {
			s.wrong[address] = &wrong{count: 1, first: now}
		}
		s.mu.Unlock()
		return "", "", ErrCodeInvalid
	}
	s.pairing = nil
	delete(s.wrong, address)
	s.mu.Unlock()

	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) > maxNameRunes {
		name = string([]rune(name)[:maxNameRunes])
	}
	if name == "" {
		name = "Android"
	}
	key = random(32)
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	phoneID = hex.EncodeToString(b)
	_, err = s.db.ExecContext(ctx, "INSERT INTO paired_phones (id, user_id, name, key_hash, created_at) VALUES (?, ?, ?, ?, ?)",
		phoneID, p.userID, name, hashKey(key), now.Unix())
	if err != nil {
		return "", "", err
	}
	return key, phoneID, nil
}

// FindByKey is the phone a key belongs to; it also notes when it was seen.
func (s *Service) FindByKey(ctx context.Context, key string) (Identity, bool) {
	if len(key) < 20 || len(key) > 100 {
		return Identity{}, false
	}
	var id Identity
	var seen sql.NullInt64
	err := s.db.QueryRowContext(ctx, "SELECT id, user_id, last_seen_at FROM paired_phones WHERE key_hash = ?", hashKey(key)).Scan(&id.PhoneID, &id.UserID, &seen)
	if err != nil {
		return Identity{}, false
	}
	now := s.now()
	if !seen.Valid || now.Sub(time.Unix(seen.Int64, 0)) >= seenInterval {
		_, _ = s.db.ExecContext(ctx, "UPDATE paired_phones SET last_seen_at = ? WHERE id = ?", now.Unix(), id.PhoneID)
	}
	return id, true
}

// List is the user's phones, newest first.
func (s *Service) List(ctx context.Context, userID int64) ([]Phone, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, name, created_at, last_seen_at, push_endpoint IS NOT NULL FROM paired_phones WHERE user_id = ? ORDER BY created_at DESC", userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Phone{}
	for rows.Next() {
		var p Phone
		var created int64
		var seen sql.NullInt64
		if err := rows.Scan(&p.ID, &p.Name, &created, &seen, &p.HasNotifications); err != nil {
			return nil, err
		}
		p.CreatedAt = time.Unix(created, 0).UTC()
		if seen.Valid {
			t := time.Unix(seen.Int64, 0).UTC()
			p.LastSeenAt = &t
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Disconnect ends a phone's access, also where it is connected right now.
func (s *Service) Disconnect(ctx context.Context, userID int64, phoneID string) error {
	if _, err := s.db.ExecContext(ctx, "DELETE FROM paired_phones WHERE id = ? AND user_id = ?", phoneID, userID); err != nil {
		return err
	}
	s.closeConns(phoneID)
	return nil
}

// DisconnectAll ends every phone's access and the code on screen: the address is gone.
func (s *Service) DisconnectAll(ctx context.Context) error {
	s.mu.Lock()
	s.pairing = nil
	ids := make([]string, 0, len(s.conns))
	for id := range s.conns {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	if _, err := s.db.ExecContext(ctx, "DELETE FROM paired_phones"); err != nil {
		return err
	}
	for _, id := range ids {
		s.closeConns(id)
	}
	return nil
}

// Track remembers an open connection of a phone, to close it when the phone is
// disconnected; call the returned function when it ends.
func (s *Service) Track(phoneID string, closeFn func()) func() {
	c := &conn{close: closeFn}
	s.mu.Lock()
	set := s.conns[phoneID]
	if set == nil {
		set = map[*conn]struct{}{}
		s.conns[phoneID] = set
	}
	set[c] = struct{}{}
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(set, c)
		if len(set) == 0 && s.conns[phoneID] != nil && len(s.conns[phoneID]) == 0 {
			delete(s.conns, phoneID)
		}
		s.mu.Unlock()
	}
}

func (s *Service) closeConns(phoneID string) {
	s.mu.Lock()
	set := s.conns[phoneID]
	delete(s.conns, phoneID)
	s.mu.Unlock()
	for c := range set {
		c.close()
	}
}

// SavePush keeps where the push service delivers this phone's notifications.
// The server calls that address, so no other host is accepted.
func (s *Service) SavePush(ctx context.Context, phoneID, endpoint, p256dh, auth string, canDismiss bool) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host != pushHost || u.User != nil || len(endpoint) > 1024 ||
		len(p256dh) < 80 || len(p256dh) > 100 || len(auth) < 16 || len(auth) > 32 {
		return ErrPushInvalid
	}
	if _, err := encrypt([]byte("x"), p256dh, auth, nil, nil); err != nil {
		return ErrPushInvalid
	}
	_, err = s.db.ExecContext(ctx, "UPDATE paired_phones SET push_endpoint = ?, push_p256dh = ?, push_auth = ?, can_dismiss = ? WHERE id = ?",
		u.String(), p256dh, auth, canDismiss, phoneID)
	return err
}

// target is a phone that receives notifications.
type target struct {
	id         string
	sub        Subscription
	canDismiss bool
}

func (s *Service) targets(ctx context.Context) ([]target, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, push_endpoint, push_p256dh, push_auth, can_dismiss FROM paired_phones WHERE push_endpoint IS NOT NULL")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.id, &t.sub.Endpoint, &t.sub.P256dh, &t.sub.Auth, &t.canDismiss); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Service) dropPush(ctx context.Context, phoneID string) {
	_, _ = s.db.ExecContext(ctx, "UPDATE paired_phones SET push_endpoint = NULL, push_p256dh = NULL, push_auth = NULL WHERE id = ?", phoneID)
}

// AsError returns the service's refusal inside err, if it is one.
func AsError(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}
