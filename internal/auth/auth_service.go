package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"nihon-no-hikari-api/config"
	"nihon-no-hikari-api/internal/user"
	"nihon-no-hikari-api/pkg/db"
	"nihon-no-hikari-api/pkg/utils"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type Service interface {
	Register(ctx context.Context, req RegisterRequest) error
	SignIn(ctx context.Context, req SignInRequest, userAgent string, clientIP string) (*SignInResponse, error)
	Logout(ctx context.Context, req LogoutRequest) error
	RefreshAccessToken(ctx context.Context, req TokenRequest) (*RefreshTokenResponse, error)
	GoogleSignIn(ctx context.Context, req GoogleSignInRequest, userAgent string, clientIP string) (*SignInResponse, error)
}

const googleProvider = "google"

type service struct {
	tx       db.WithTx
	cfg      *config.Config
	authRepo Repository
	userRepo user.Repository
	google   GoogleVerifier
}

// Logout implements [Service].
func (s *service) Logout(ctx context.Context, req LogoutRequest) error {
	err := s.authRepo.BlockSessionById(ctx, req.ID)
	if err != nil {
		return err
	}
	return nil
}

// RefreshAccessToken implements [Service].
func (s *service) RefreshAccessToken(ctx context.Context, req TokenRequest) (*RefreshTokenResponse, error) {
	refreshPayload, err := utils.VerifyToken(req.Token, s.cfg.JWTRefreshSecretKey)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", utils.ErrInvalidRefreshToken, err)
	}

	var res *RefreshTokenResponse
	rotate := func(authRepo Repository) error {
		session, err := authRepo.GetSession(ctx, req.Token)
		if err != nil {
			if errors.Is(err, utils.ErrSessionNotFound) {
				return utils.ErrSessionBlocked
			}
			return err
		}

		if time.Now().After(session.ExpiresAt) {
			return utils.ErrSessionExpired
		}

		accessToken, accessPayload, err := utils.CreateToken(session.ID, session.UserID, refreshPayload.Email, s.cfg.AccessTokenDuration, s.cfg.JWTSecretKey)
		if err != nil {
			return fmt.Errorf("failed to create access token: %w", err)
		}

		newRefreshToken, newRefreshPayload, err := utils.CreateToken(session.ID, session.UserID, refreshPayload.Email, s.cfg.RefreshTokenDuration, s.cfg.JWTRefreshSecretKey)
		if err != nil {
			return fmt.Errorf("failed to create refresh token: %w", err)
		}

		if err := authRepo.UpdateRefreshToken(ctx, session.ID, newRefreshToken); err != nil {
			return err
		}

		res = &RefreshTokenResponse{
			Success: true,
			Message: "sucessful",
			Data: AuthSession{
				ID:                    session.ID,
				AccessToken:           accessToken,
				AccessTokenExpiresAt:  accessPayload.ExpiresAt.Time,
				RefreshToken:          newRefreshToken,
				RefreshTokenExpiresAt: newRefreshPayload.ExpiresAt.Time,
			},
		}
		return nil
	}

	if s.tx != nil {
		if err := s.tx.Exec(ctx, func(tx pgx.Tx) error {
			return rotate(s.authRepo.UseTx(tx))
		}); err != nil {
			return nil, err
		}
		return res, nil
	}
	if err := rotate(s.authRepo); err != nil {
		return nil, err
	}
	return res, nil
}

// Register implements [Service].
func (s *service) Register(ctx context.Context, req RegisterRequest) error {
	hashPassword, err := utils.HashPassword(req.Password)
	if err != nil {
		return errors.New("failed to hash password")
	}
	req.Password = hashPassword

	_, err = s.userRepo.Create(ctx, user.UserParams{
		DisplayName: req.DisplayName,
		Email:       req.Email,
		Password:    req.Password,
	})
	return err
}

// SignIn implements [Service].
func (s *service) SignIn(ctx context.Context, req SignInRequest, userAgent string, clientIP string) (*SignInResponse, error) {
	userDetail, err := s.userRepo.FindBy(ctx, user.FindUserParam{Email: req.Email})
	if err != nil {
		if errors.Is(err, utils.ErrUserNotFound) {
			return nil, utils.ErrUserNotRegistered
		}
		return nil, err
	}

	isPasswordMatch := utils.CheckPasswordMatch(req.Password, userDetail.Password)
	if !isPasswordMatch {
		return nil, utils.ErrInvalidCredentials
	}

	return s.issueSession(ctx, userDetail, userAgent, clientIP)
}

// GoogleSignIn implements [Service].
func (s *service) GoogleSignIn(ctx context.Context, req GoogleSignInRequest, userAgent string, clientIP string) (*SignInResponse, error) {
	claims, err := s.google.Verify(ctx, req.IDToken)
	if err != nil {
		return nil, err
	}
	if !claims.EmailVerified {
		return nil, utils.ErrGoogleEmailNotVerified
	}

	var userDetail user.User
	err = s.tx.Exec(ctx, func(tx pgx.Tx) error {
		authRepo := s.authRepo.UseTx(tx)
		userRepo := s.userRepo.UseTx(tx)

		userID, err := authRepo.FindIdentityUserID(ctx, googleProvider, claims.Sub)
		if err == nil {
			userDetail, err = userRepo.FindBy(ctx, user.FindUserParam{ID: userID})
			return err
		}
		if !errors.Is(err, utils.ErrUserNotFound) {
			return err
		}

		// Existing account with the same email must link Google explicitly from Profile Settings.
		_, err = userRepo.FindBy(ctx, user.FindUserParam{Email: claims.Email})
		if err == nil {
			return utils.ErrGoogleAccountNotLinked
		}
		if !errors.Is(err, utils.ErrUserNotFound) && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		var avatar *string
		if claims.Picture != "" {
			avatar = &claims.Picture
		}
		displayName := claims.Name
		if displayName == "" {
			displayName = claims.Email
		}
		userDetail, err = userRepo.CreateOAuth(ctx, user.OAuthUserParams{
			DisplayName: displayName,
			Email:       claims.Email,
			AvatarURL:   avatar,
		})
		if err != nil {
			return err
		}

		return authRepo.CreateIdentity(ctx, userDetail.ID, googleProvider, claims.Sub, claims.Email)
	})
	if err != nil {
		return nil, err
	}

	return s.issueSession(ctx, userDetail, userAgent, clientIP)
}

// issueSession creates the access/refresh tokens and persists the session for userDetail.
func (s *service) issueSession(ctx context.Context, userDetail user.User, userAgent string, clientIP string) (*SignInResponse, error) {
	accessTokenID, err := uuid.NewRandom()
	if err != nil {
		return nil, fmt.Errorf("failed to create access token id: %w", err)
	}
	accessToken, accessPayload, err := utils.CreateToken(accessTokenID, userDetail.ID, userDetail.Email, s.cfg.AccessTokenDuration, s.cfg.JWTSecretKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create access token: %w", err)
	}

	refreshTokenID, err := uuid.NewRandom()
	if err != nil {
		return nil, fmt.Errorf("failed to create refresh token id: %w", err)
	}
	refreshToken, refreshPayload, err := utils.CreateToken(refreshTokenID, userDetail.ID, userDetail.Email, s.cfg.RefreshTokenDuration, s.cfg.JWTRefreshSecretKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create refresh token: %w", err)
	}

	session := UserSession{
		ID:           accessPayload.ID,
		UserID:       userDetail.ID,
		RefreshToken: refreshToken,
		UserAgent:    userAgent,
		ClientIP:     clientIP,
		isBlocked:    false,
		ExpiresAt:    refreshPayload.ExpiresAt.Time,
	}

	err = s.authRepo.CreateSession(ctx, session)
	if err != nil {
		return nil, fmt.Errorf("failed to create user session: %w", err)
	}

	res := &SignInResponse{
		Success: true,
		Message: "successful",
		Data: SignInData{
			ID:          userDetail.ID,
			DisplayName: userDetail.DisplayName,
			Email:       userDetail.Email,
			AvatarURL:   userDetail.AvatarURL,
			Role:        userDetail.Role,
			Session: AuthSession{
				ID:                    session.ID,
				AccessToken:           accessToken,
				AccessTokenExpiresAt:  accessPayload.ExpiresAt.Time,
				RefreshToken:          refreshToken,
				RefreshTokenExpiresAt: refreshPayload.ExpiresAt.Time,
			},
		},
	}

	return res, nil
}

func NewService(tx db.WithTx, cfg *config.Config, authRepo Repository, userRepo user.Repository, google GoogleVerifier) Service {
	return &service{
		tx:       tx,
		cfg:      cfg,
		authRepo: authRepo,
		userRepo: userRepo,
		google:   google,
	}
}
