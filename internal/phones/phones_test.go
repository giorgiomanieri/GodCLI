package phones

import (
	"context"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/store"
)

func TestPairingRules(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("INSERT INTO users (id, username, password_hash, created_at) VALUES (1, 'u', 'x', 0)"); err != nil {
		t.Skip("users table differs:", err)
	}
	host := ""
	s := New(db, func() string { return host })
	now := time.Unix(1_800_000_000, 0)
	s.now = func() time.Time { return now }
	if _, _, err := s.CreatePairing(1); err != ErrNoAddress {
		t.Fatal("pairing without an address")
	}
	host = "godcli.example.com"
	uri, _, _ := s.CreatePairing(1)
	code := uri[len(uri)-22:]
	// Five wrong codes from one address, then a pause; the right code always works.
	for i := 0; i < 5; i++ {
		if _, _, err := s.Claim(context.Background(), "nope", "", "1.1.1.1"); err != ErrCodeInvalid {
			t.Fatal(i, err)
		}
	}
	if _, _, err := s.Claim(context.Background(), "nope", "", "1.1.1.1"); err != ErrTooMany {
		t.Fatal("no pause", err)
	}
	key, _, err := s.Claim(context.Background(), code, "", "1.1.1.1")
	if err != nil {
		t.Fatal(err)
	}
	if id, ok := s.FindByKey(context.Background(), key); !ok || id.UserID != 1 {
		t.Fatal("key not found")
	}
	// Expired codes do not work.
	uri, _, _ = s.CreatePairing(1)
	now = now.Add(6 * time.Minute)
	if _, _, err := s.Claim(context.Background(), uri[len(uri)-22:], "", "3.3.3.3"); err != ErrCodeInvalid {
		t.Fatal("expired code accepted")
	}
	list, _ := s.List(context.Background(), 1)
	if len(list) != 1 || list[0].Name != "Android" {
		t.Fatalf("%+v", list)
	}
}
