package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"backend/internal/model"
	"backend/internal/repository"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

type memUserStore struct {
	byEmail map[string]model.User
	byID    map[uuid.UUID]model.User
}

func newMemUserStore() *memUserStore {
	return &memUserStore{
		byEmail: make(map[string]model.User),
		byID:    make(map[uuid.UUID]model.User),
	}
}

func (m *memUserStore) Create(_ context.Context, _ repository.DBTX, user model.User) (model.User, error) {
	lower := strings.ToLower(user.Email)
	if _, exists := m.byEmail[lower]; exists {
		return model.User{}, model.NewAppError(model.ErrConflict, "EMAIL_ALREADY_EXISTS", "duplicate")
	}
	now := time.Now().UTC()
	user.CreatedAt = now
	user.UpdatedAt = now
	m.byEmail[lower] = user
	m.byID[user.ID] = user
	return user, nil
}

func (m *memUserStore) GetByEmail(_ context.Context, _ repository.DBTX, email string) (model.User, error) {
	u, ok := m.byEmail[strings.ToLower(email)]
	if !ok {
		return model.User{}, model.NewAppError(model.ErrNotFound, "USER_NOT_FOUND", "not found")
	}
	return u, nil
}

func (m *memUserStore) GetByID(_ context.Context, _ repository.DBTX, id uuid.UUID) (model.User, error) {
	u, ok := m.byID[id]
	if !ok {
		return model.User{}, model.NewAppError(model.ErrNotFound, "USER_NOT_FOUND", "not found")
	}
	return u, nil
}

func TestAuthServiceRegisterLoginAndToken(t *testing.T) {
	store := newMemUserStore()
	svc := NewAuthService(nil, store, "test-secret-key-at-least-32-characters-long", time.Hour)
	svc.bcryptCost = bcrypt.MinCost

	ctx := context.Background()
	reg, err := svc.Register(ctx, model.RegisterRequest{
		Email:    "  Alice@Example.com ",
		FullName: "  Alice Chen ",
		Password: "StrongPassword123!",
	})
	if err != nil {
		t.Fatalf("register failed: %v", err)
	}

	if reg.User.Email != "alice@example.com" {
		t.Fatalf("expected normalized email, got %q", reg.User.Email)
	}
	if reg.User.Role != model.RoleUser {
		t.Fatalf("expected role user, got %q", reg.User.Role)
	}
	if reg.AccessToken == "" {
		t.Fatal("expected non-empty JWT")
	}

	// Duplicate registration must fail with conflict.
	if _, err := svc.Register(ctx, model.RegisterRequest{
		Email:    "alice@example.com",
		FullName: "Alice Duplicate",
		Password: "StrongPassword123!",
	}); err == nil {
		t.Fatal("expected conflict on duplicate email")
	}

	// Login succeeds with case-insensitive email.
	loginResp, err := svc.Login(ctx, model.LoginRequest{
		Email:    "ALICE@example.com",
		Password: "StrongPassword123!",
	})
	if err != nil {
		t.Fatalf("login failed: %v", err)
	}

	// Token parses to correct subject and role.
	uid, role, err := svc.ParseToken(loginResp.AccessToken)
	if err != nil {
		t.Fatalf("parse token failed: %v", err)
	}
	if uid != reg.User.ID || role != model.RoleUser {
		t.Fatalf("unexpected token claims: uid=%v role=%v", uid, role)
	}

	// Tampered token fails.
	if _, _, err := svc.ParseToken(loginResp.AccessToken + "tamper"); err == nil {
		t.Fatal("expected tampered token to fail")
	}

	// Wrong password fails.
	if _, err := svc.Login(ctx, model.LoginRequest{
		Email:    "alice@example.com",
		Password: "WrongPassword",
	}); err == nil {
		t.Fatal("expected wrong password to fail")
	}

	// Deactivated user fails login and GetCurrentUser.
	stored := store.byID[reg.User.ID]
	stored.IsActive = false
	store.byID[reg.User.ID] = stored
	store.byEmail[stored.Email] = stored

	if _, err := svc.Login(ctx, model.LoginRequest{
		Email:    "alice@example.com",
		Password: "StrongPassword123!",
	}); err == nil {
		t.Fatal("expected inactive user login to fail")
	}
	if _, err := svc.GetCurrentUser(ctx, reg.User.ID); err == nil {
		t.Fatal("expected inactive user GetCurrentUser to fail")
	}
}
