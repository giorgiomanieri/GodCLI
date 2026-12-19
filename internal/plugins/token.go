package plugins

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"time"
)

// TokenLifetime is how long a frame's address works.
const TokenLifetime = 12 * time.Hour

// signer makes the tokens in the frame's address: the sandboxed frame sends
// no cookie, so its files are reached with a token bound to the plugin. The
// key lives only in memory: a restart ends every token.
type signer struct {
	key []byte
	now func() time.Time
}

func newSigner() *signer {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		panic(err)
	}
	return &signer{key: k, now: time.Now}
}

func (s *signer) mac(name string, exp int64) string {
	h := hmac.New(sha256.New, s.key)
	h.Write([]byte("godcli-plugin-ui\x00" + name + "\x00" + strconv.FormatInt(exp, 10)))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

// Sign is a token for name, valid TokenLifetime.
func (s *signer) Sign(name string) string {
	exp := s.now().Add(TokenLifetime).Unix()
	return strconv.FormatInt(exp, 36) + "." + s.mac(name, exp)
}

// Verify reports whether token was made for name and has not expired.
func (s *signer) Verify(name, token string) bool {
	expText, sig, ok := strings.Cut(token, ".")
	if !ok || len(token) > 80 {
		return false
	}
	exp, err := strconv.ParseInt(expText, 36, 64)
	if err != nil {
		return false
	}
	now := s.now()
	if now.Unix() >= exp || exp > now.Add(TokenLifetime+time.Minute).Unix() {
		return false
	}
	return hmac.Equal([]byte(sig), []byte(s.mac(name, exp)))
}
