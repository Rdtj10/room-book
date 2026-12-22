package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"backend/internal/model"
	"backend/internal/repository"
	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

// UserStore defines the persistence operations required by AuthService.
type UserStore interface {
	Create(ctx context.Context, db repository.DBTX, user model.User) (model.User, error)
	GetByEmail(ctx context.Context, db repository.DBTX, email string) (model.User, error)
	GetByID(ctx context.Context, db repository.DBTX, id uuid.UUID) (model.User, error)
}

// dummyBcryptHash is used when an email is not found so login latency stays uniform.
var dummyBcryptHash = []byte("$2a$12$R9h/cIPz0gi.URNNX3kh2OPST9/PgBkqquzi.Ss7KIUgO2t0jWMUW")

type jwtClaims struct {
	Role model.Role `json:"role"`
	jwt.RegisteredClaims
}

type AuthService struct {
	db         repository.DBTX
	users      UserStore
	jwtSecret  []byte
	jwtTTL     time.Duration
	bcryptCost int
}

func NewAuthService(db repository.DBTX, users UserStore, jwtSecret string, jwtTTL time.Duration) *AuthService {
	return &AuthService{
		db:         db,
		users:      users,
		jwtSecret:  []byte(jwtSecret),
		jwtTTL:     jwtTTL,
		bcryptCost: 12,
	}
}

func (s *AuthService) Register(ctx context.Context, req model.RegisterRequest) (model.AuthResponse, error) {
	email := strings.ToLower(strings.TrimSpace(req.Email))
	fullName := strings.TrimSpace(req.FullName)
	if email == "" || len(fullName) < 2 {
		return model.AuthResponse{}, model.NewAppError(model.ErrValidation, "INVALID_INPUT", "Valid email and full name are required")
	}
	if len(req.Password) < 8 || len([]byte(req.Password)) > 72 {
		return model.AuthResponse{}, model.NewAppError(model.ErrValidation, "INVALID_PASSWORD", "Password must be between 8 and 72 bytes")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), s.bcryptCost)
	if err != nil {
		return model.AuthResponse{}, fmt.Errorf("hash password: %w", err)
	}

	// Public registration always creates a standard active user regardless of any external input.
	newUser := model.User{
		ID:           uuid.New(),
		Email:        email,
		FullName:     fullName,
		PasswordHash: string(hash),
		Role:         model.RoleUser,
		IsActive:     true,
	}

	created, err := s.users.Create(ctx, s.db, newUser)
	if err != nil {
		return model.AuthResponse{}, err
	}

	return s.issueAuthResponse(created)
}

func (s *AuthService) Login(ctx context.Context, req model.LoginRequest) (model.AuthResponse, error) {
	email := strings.ToLower(strings.TrimSpace(req.Email))
	if email == "" || req.Password == "" {
		return model.AuthResponse{}, model.NewAppError(model.ErrUnauthorized, "INVALID_CREDENTIALS", "Invalid email or password")
	}

	user, err := s.users.GetByEmail(ctx, s.db, email)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			_ = bcrypt.CompareHashAndPassword(dummyBcryptHash, []byte(req.Password))
			return model.AuthResponse{}, model.NewAppError(model.ErrUnauthorized, "INVALID_CREDENTIALS", "Invalid email or password")
		}
		return model.AuthResponse{}, err
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)); err != nil {
		return model.AuthResponse{}, model.NewAppError(model.ErrUnauthorized, "INVALID_CREDENTIALS", "Invalid email or password")
	}

	if !user.IsActive {
		return model.AuthResponse{}, model.NewAppError(model.ErrForbidden, "ACCOUNT_DISABLED", "Account is deactivated")
	}

	return s.issueAuthResponse(user)
}

func (s *AuthService) ParseToken(tokenString string) (uuid.UUID, model.Role, error) {
	token, err := jwt.ParseWithClaims(tokenString, &jwtClaims{}, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok || t.Method.Alg() != jwt.SigningMethodHS256.Alg() {
			return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
		}
		return s.jwtSecret, nil
	})
	if err != nil || !token.Valid {
		return uuid.Nil, "", model.NewAppError(model.ErrUnauthorized, "INVALID_TOKEN", "Invalid or expired authentication token")
	}

	claims, ok := token.Claims.(*jwtClaims)
	if !ok {
		return uuid.Nil, "", model.NewAppError(model.ErrUnauthorized, "INVALID_TOKEN", "Invalid authentication token claims")
	}

	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return uuid.Nil, "", model.NewAppError(model.ErrUnauthorized, "INVALID_TOKEN", "Invalid token subject")
	}

	if claims.Role != model.RoleUser && claims.Role != model.RoleAdmin {
		return uuid.Nil, "", model.NewAppError(model.ErrUnauthorized, "INVALID_TOKEN", "Invalid token role")
	}

	return userID, claims.Role, nil
}

func (s *AuthService) GetCurrentUser(ctx context.Context, userID uuid.UUID) (model.AuthUser, error) {
	user, err := s.users.GetByID(ctx, s.db, userID)
	if err != nil {
		if errors.Is(err, model.ErrNotFound) {
			return model.AuthUser{}, model.NewAppError(model.ErrUnauthorized, "INVALID_TOKEN", "User account no longer exists")
		}
		return model.AuthUser{}, err
	}
	if !user.IsActive {
		return model.AuthUser{}, model.NewAppError(model.ErrForbidden, "ACCOUNT_DISABLED", "Account is deactivated")
	}

	return model.AuthUser{
		ID:       user.ID,
		Email:    user.Email,
		FullName: user.FullName,
		Role:     user.Role,
		IsActive: user.IsActive,
	}, nil
}

func (s *AuthService) issueAuthResponse(user model.User) (model.AuthResponse, error) {
	now := time.Now().UTC()
	claims := jwtClaims{
		Role: user.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   user.ID.String(),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(s.jwtTTL)),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(s.jwtSecret)
	if err != nil {
		return model.AuthResponse{}, fmt.Errorf("sign jwt: %w", err)
	}

	return model.AuthResponse{
		AccessToken: signed,
		TokenType:   "Bearer",
		ExpiresIn:   int64(s.jwtTTL.Seconds()),
		User:        user.ToResponse(),
	}, nil
}
