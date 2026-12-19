package phones

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"
)

// Subscription is where a push service delivers a phone's notifications, and
// the phone's keys to encrypt them with (RFC 8291).
type Subscription struct {
	Endpoint string
	P256dh   string // the phone's public key, base64url
	Auth     string // the shared authentication secret, base64url
}

// ErrGone means the push service no longer knows the subscription.
var ErrGone = errors.New("push subscription gone")

// VAPID is this server's key for Web Push (RFC 8292): push services accept
// notifications signed with the key the phone subscribed with.
type VAPID struct {
	key *ecdsa.PrivateKey
}

// LoadVAPID reads the key from path, creating it the first time.
func LoadVAPID(path string) (*VAPID, error) {
	if data, err := os.ReadFile(path); err == nil {
		block, _ := pem.Decode(data)
		if block == nil {
			return nil, fmt.Errorf("%s is not a PEM file", path)
		}
		key, err := x509.ParseECPrivateKey(block.Bytes)
		if err != nil {
			return nil, err
		}
		return &VAPID{key: key}, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		return nil, err
	}
	return &VAPID{key: key}, nil
}

// PublicKey is the uncompressed public key, base64url, as subscribers need it.
func (v *VAPID) PublicKey() string {
	pub, _ := v.key.PublicKey.ECDH()
	return base64.RawURLEncoding.EncodeToString(pub.Bytes())
}

// header is the Authorization header for an endpoint: a JWT signed with ES256.
func (v *VAPID) header(endpoint string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	head := enc.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, _ := json.Marshal(map[string]any{
		"aud": u.Scheme + "://" + u.Host,
		"exp": now.Add(12 * time.Hour).Unix(),
		"sub": "https://github.com/giorgiomanieri/godcli",
	})
	unsigned := head + "." + enc.EncodeToString(claims)
	digest := sha256.Sum256([]byte(unsigned))
	r, s, err := ecdsa.Sign(rand.Reader, v.key, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + unsigned + "." + enc.EncodeToString(sig) + ", k=" + v.PublicKey(), nil
}

// recordSize is the one record a notification is sent in.
const recordSize = 4096

// encrypt seals a payload for a subscriber with aes128gcm (RFC 8188 / 8291).
// salt and the local key are fresh for every message; tests pass their own.
func encrypt(payload []byte, p256dh, authSecret string, salt []byte, local *ecdh.PrivateKey) ([]byte, error) {
	dec := base64.RawURLEncoding
	uaPub, err := dec.DecodeString(trimPad(p256dh))
	if err != nil {
		return nil, fmt.Errorf("p256dh: %w", err)
	}
	auth, err := dec.DecodeString(trimPad(authSecret))
	if err != nil || len(auth) < 16 {
		return nil, errors.New("invalid auth secret")
	}
	ua, err := ecdh.P256().NewPublicKey(uaPub)
	if err != nil {
		return nil, fmt.Errorf("p256dh: %w", err)
	}
	if local == nil {
		if local, err = ecdh.P256().GenerateKey(rand.Reader); err != nil {
			return nil, err
		}
	}
	if salt == nil {
		salt = make([]byte, 16)
		if _, err := rand.Read(salt); err != nil {
			return nil, err
		}
	}
	shared, err := local.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPub := local.PublicKey().Bytes()
	info := append(append([]byte("WebPush: info\x00"), uaPub...), asPub...)
	ikm, err := hkdf.Key(sha256.New, shared, auth, string(info), 32)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	if len(payload)+1+16+86 > recordSize {
		return nil, errors.New("notification too long")
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	// One record: the payload, then the last-record delimiter.
	sealed := gcm.Seal(nil, nonce, append(append([]byte{}, payload...), 2), nil)
	var out bytes.Buffer
	out.Write(salt)
	_ = binary.Write(&out, binary.BigEndian, uint32(recordSize))
	out.WriteByte(byte(len(asPub)))
	out.Write(asPub)
	out.Write(sealed)
	return out.Bytes(), nil
}

func trimPad(s string) string {
	for len(s) > 0 && s[len(s)-1] == '=' {
		s = s[:len(s)-1]
	}
	return s
}

// Push delivers one encrypted notification.
func (v *VAPID) Push(ctx context.Context, client *http.Client, sub Subscription, payload []byte, ttl time.Duration) error {
	body, err := encrypt(payload, sub.P256dh, sub.Auth, nil, nil)
	if err != nil {
		return err
	}
	authz, err := v.header(sub.Endpoint, time.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", authz)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(int(ttl.Seconds())))
	req.Header.Set("Urgency", "high")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return ErrGone
	case resp.StatusCode >= 300:
		return fmt.Errorf("push service answered %d", resp.StatusCode)
	}
	return nil
}

// bigFromBytes is used by the tests to rebuild keys.
func bigFromBytes(b []byte) *big.Int { return new(big.Int).SetBytes(b) }
