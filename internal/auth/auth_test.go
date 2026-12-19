package auth

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/giorgiomanieri/godcli/internal/store"
)

func newService(t *testing.T) *Service {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return New(db)
}

func TestRegisterOnlyOnce(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	if has, _ := s.HasUser(ctx); has {
		t.Fatal("new database has a user")
	}
	if _, err := s.Register(ctx, "owner", "short"); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("short password: got %v", err)
	}
	if _, err := s.Register(ctx, "owner", "a long password"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Register(ctx, "other", "a long password"); !errors.Is(err, ErrUserExists) {
		t.Fatalf("second user: got %v", err)
	}
}

func TestLoginSessionLogout(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	if _, err := s.Register(ctx, "owner", "a long password"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Login(ctx, "1.2.3.4", "owner", "wrong password", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password: got %v", err)
	}
	if _, _, err := s.Login(ctx, "1.2.3.4", "nobody", "a long password", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong user: got %v", err)
	}
	token, user, err := s.Login(ctx, "1.2.3.4", "owner", "a long password", "test")
	if err != nil || user.Username != "owner" {
		t.Fatalf("login: %v %v", user, err)
	}
	if u, ok := s.Authenticate(ctx, token); !ok || u.Username != "owner" {
		t.Fatal("token does not authenticate")
	}
	if _, ok := s.Authenticate(ctx, token+"x"); ok {
		t.Fatal("altered token authenticates")
	}
	if err := s.Logout(ctx, token); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Authenticate(ctx, token); ok {
		t.Fatal("token works after logout")
	}
}

func TestSessionExpires(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	user, _ := s.Register(ctx, "owner", "a long password")
	token, _ := s.OpenSession(ctx, user.ID, "")
	now := time.Now()
	s.now = func() time.Time { return now.Add(SessionLifetime + time.Minute) }
	if _, ok := s.Authenticate(ctx, token); ok {
		t.Fatal("expired session authenticates")
	}
}

func TestRepeatedFailuresSlowDown(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	s.Register(ctx, "owner", "a long password")
	for i := 0; i < 6; i++ {
		s.Login(ctx, "9.9.9.9", "owner", "wrong", "")
	}
	if _, _, err := s.Login(ctx, "9.9.9.9", "owner", "a long password", ""); !errors.Is(err, ErrTooManyAttempts) {
		t.Fatalf("after 6 failures: got %v", err)
	}
	if _, _, err := s.Login(ctx, "8.8.8.8", "owner", "a long password", ""); err != nil {
		t.Fatalf("another client is not slowed down: %v", err)
	}
}

func TestLaunchTokenIsOneTime(t *testing.T) {
	ctx := context.Background()
	s := newService(t)
	s.Register(ctx, "owner", "a long password")
	launch, _ := s.NewLaunchToken()
	token, err := s.RedeemLaunchToken(ctx, launch)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Authenticate(ctx, token); !ok {
		t.Fatal("launch session does not authenticate")
	}
	if _, err := s.RedeemLaunchToken(ctx, launch); err == nil {
		t.Fatal("launch token works twice")
	}
}
