package phones

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The example of RFC 8291, section 5.
func TestEncryptMatchesRFC8291(t *testing.T) {
	d := base64.RawURLEncoding
	asPriv, _ := d.DecodeString("yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw")
	local, err := ecdh.P256().NewPrivateKey(asPriv)
	if err != nil {
		t.Fatal(err)
	}
	salt, _ := d.DecodeString("DGv6ra1nlYgDCS1FRnbzlw")
	out, err := encrypt([]byte("When I grow up, I want to be a watermelon"),
		"BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4",
		"BTBZMqHH6r4Tts7J_aSIgg", salt, local)
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if got := d.EncodeToString(out); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

// A message the phone side can open again, with fresh keys.
func TestEncryptRoundTrip(t *testing.T) {
	ua, _ := ecdh.P256().GenerateKey(nil)
	auth := make([]byte, 16)
	enc := base64.RawURLEncoding
	out, err := encrypt([]byte(`{"title":"ciao"}`), enc.EncodeToString(ua.PublicKey().Bytes()), enc.EncodeToString(auth), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	salt, rs, idlen := out[:16], binary.BigEndian.Uint32(out[16:20]), int(out[20])
	if rs != recordSize || idlen != 65 {
		t.Fatalf("header rs=%d idlen=%d", rs, idlen)
	}
	asPub, _ := ecdh.P256().NewPublicKey(out[21 : 21+idlen])
	shared, _ := ua.ECDH(asPub)
	info := append(append([]byte("WebPush: info\x00"), ua.PublicKey().Bytes()...), asPub.Bytes()...)
	ikm, _ := hkdf.Key(sha256.New, shared, auth, string(info), 32)
	cek, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, out[21+idlen:], nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(plain) != `{"title":"ciao"}`+"\x02" {
		t.Fatalf("%q", plain)
	}
}

func TestVAPIDHeaderVerifies(t *testing.T) {
	v, err := LoadVAPID(filepath.Join(t.TempDir(), "vapid.pem"))
	if err != nil {
		t.Fatal(err)
	}
	h, err := v.header("https://fcm.googleapis.com/fcm/send/abc", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.SplitN(strings.TrimPrefix(h, "vapid t="), ", k=", 2)
	jwt := strings.Split(parts[0], ".")
	if len(jwt) != 3 || parts[1] != v.PublicKey() {
		t.Fatalf("header %q", h)
	}
	sig, _ := base64.RawURLEncoding.DecodeString(jwt[2])
	digest := sha256.Sum256([]byte(jwt[0] + "." + jwt[1]))
	pub, _ := base64.RawURLEncoding.DecodeString(v.PublicKey())
	x, y := elliptic.Unmarshal(elliptic.P256(), pub) //nolint:staticcheck // only to verify in a test
	if !ecdsa.Verify(&ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}, digest[:], bigFromBytes(sig[:32]), bigFromBytes(sig[32:])) {
		t.Fatal("signature does not verify")
	}
	claims, _ := base64.RawURLEncoding.DecodeString(jwt[1])
	if !strings.Contains(string(claims), `"aud":"https://fcm.googleapis.com"`) {
		t.Fatalf("claims %s", claims)
	}
}
