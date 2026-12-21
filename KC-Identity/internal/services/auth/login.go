package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/clientaddr"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-Identity/internal/services/grpcservices"
	pkgcontext "github.com/Kiloiot/kilo-service-center/pkg/context"
)

// Login authenticates user and returns tokens with user profile.
func (s *Service) Login(ctx context.Context, email, password string) (*grpcservices.AuthLoginResult, error) {
	email = NormalizeEmail(email)
	s.logger.InfoContext(ctx, logAuthLoginAttempt)

	if !s.localLoginEnabled {
		s.logger.WarnContext(ctx, logAuthLoginFailed, logger.FieldEmail, email, logger.FieldReason, reasonLocalLoginDisabled)
		return nil, ErrLocalLoginDisabled
	}

	// Defensive nil check: tokenIssuer may be nil when token generation is disabled
	if s.tokenIssuer == nil {
		s.logger.WarnContext(ctx, logAuthLoginFailed, logger.FieldEmail, email, logger.FieldReason, reasonTokenGenDisabled)
		return nil, ErrTokenGenerationDisabled
	}

	client := clientOf(ctx)
	if err := s.reserveLoginAttempt(ctx, email, client); err != nil {
		return nil, err
	}
	// Every refusal counts alike, so the lockout cannot tell a disabled or
	// password-less account from an unknown one.
	user, err := s.verifiedUser(ctx, email, password)
	if err != nil {
		return nil, err
	}
	s.recordLoginSuccess(ctx, email, client)

	memberships, err := s.loginMemberships(ctx, user, email)
	if err != nil {
		return nil, err
	}
	defaultOrgID := memberships[0].OrgID

	// Signed before the session is stored, so a signing failure leaves no session behind.
	accessToken, err := s.tokenIssuer.IssueAccessToken(user.ID, &defaultOrgID)
	if err != nil {
		s.logger.ErrorContext(ctx, logAuthLoginFailed, logger.FieldEmail, email, logger.FieldError, err)
		return nil, err
	}
	refreshToken, err := s.openRefreshSession(ctx, user, email)
	if err != nil {
		return nil, err
	}

	s.logger.InfoContext(ctx, logAuthLoginSuccess, logger.FieldEmail, email, logger.FieldUserIDSnake, user.ID)
	return &grpcservices.AuthLoginResult{
		Tokens: &grpcservices.AuthTokens{
			AccessToken:      accessToken,
			RefreshToken:     refreshToken,
			AccessExpiresIn:  s.tokenIssuer.GetAccessTTL(),
			RefreshExpiresIn: s.tokenIssuer.GetRefreshTTL(),
		},
		Profile: newLoginProfile(user, memberships, defaultOrgID),
	}, nil
}

// clientOf names the client a sign-in is counted under; without one every such sign-in shares a single budget.
func clientOf(ctx context.Context) string {
	client, err := pkgcontext.GetClientAddress(ctx)
	if err != nil {
		return clientaddr.Unknown
	}
	return client
}

// reserveLoginAttempt counts the attempt before the password is hashed, so
// parallel guesses cannot pass the limits, and refuses it once the client, or
// an unknown client of an account that reached its own limit, is locked. A
// store that cannot answer refuses the sign-in.
func (s *Service) reserveLoginAttempt(ctx context.Context, email, client string) error {
	allowed, err := s.lockout.Attempts.ReserveAttempt(ctx, email, client, s.lockout.Limits)
	if err != nil {
		s.logger.ErrorContext(ctx, logAuthLoginFailed, logger.FieldEmail, email, logger.FieldError, err)
		return fmt.Errorf("%s: %w", errPrefixLoginFailureLookup, err)
	}
	if !allowed {
		s.logger.WarnContext(ctx, logAuthLoginFailed, logger.FieldEmail, email, logger.FieldReason, reasonTooManyAttempts)
		return ErrTooManyLoginAttempts
	}
	return nil
}

func (s *Service) releaseLoginAttempt(ctx context.Context, email, client string) {
	if err := s.lockout.Attempts.ReleaseAttempt(ctx, email, client); err != nil {
		s.logger.WarnContext(ctx, logAuthLoginAttemptReleaseFailed, logger.FieldEmail, email, logger.FieldError, err)
	}
}

func (s *Service) recordLoginSuccess(ctx context.Context, email, client string) {
	if err := s.lockout.Attempts.RecordSuccess(ctx, email, client); err != nil {
		s.logger.WarnContext(ctx, logAuthLoginSuccessRecordFailed, logger.FieldEmail, email, logger.FieldError, err)
	}
}

// verifiedUser returns the active user with email whose password matches.
func (s *Service) verifiedUser(ctx context.Context, email, password string) (*models.User, error) {
	user, err := s.userStore.GetByEmail(ctx, email)
	if err != nil {
		// Don't reveal whether email exists
		hashAsLong(password)
		s.logger.WarnContext(ctx, logAuthLoginFailed, logger.FieldEmail, email, logger.FieldReason, reasonUserNotFound)
		return nil, ErrInvalidCredentials
	}
	if err := requireActive(user); err != nil {
		hashAsLong(password)
		s.logger.WarnContext(ctx, logAuthLoginFailed, logger.FieldEmail, email, logger.FieldReason, reasonUserInactive)
		return nil, err
	}
	if user.PasswordHash == nil || *user.PasswordHash == "" {
		hashAsLong(password)
		s.logger.WarnContext(ctx, logAuthLoginFailed, logger.FieldEmail, email, logger.FieldReason, reasonNoPasswordSet)
		return nil, ErrNoPasswordSet
	}
	if err := VerifyPassword(password, *user.PasswordHash); err != nil {
		s.logger.WarnContext(ctx, logAuthLoginFailed, logger.FieldEmail, email, logger.FieldReason, reasonInvalidPassword)
		return nil, ErrInvalidCredentials
	}
	return user, nil
}

// loginMemberships returns the user's memberships, first the default one; CE
// synthesizes its default organization for a user without any.
func (s *Service) loginMemberships(ctx context.Context, user *models.User, email string) ([]*models.OrganizationMembershipWithOrg, error) {
	memberships, err := s.membershipStore.ListUserMemberships(ctx, user.ID)
	if err != nil {
		s.logger.ErrorContext(ctx, logAuthLoginFailed, logger.FieldEmail, email, logger.FieldError, err)
		return nil, err
	}
	if len(memberships) > 0 {
		return memberships, nil
	}
	if s.ceProvider == nil {
		s.logger.WarnContext(ctx, logAuthLoginFailed, logger.FieldEmail, email, logger.FieldReason, reasonNoMemberships)
		return nil, ErrMembershipRequired
	}
	ceMembership, err := s.ceProvider.SynthesizeMembership(ctx, user)
	if err != nil {
		s.logger.ErrorContext(ctx, logAuthLoginFailed, logger.FieldEmail, email, logger.FieldError, err)
		return nil, err
	}
	return []*models.OrganizationMembershipWithOrg{{
		OrgID:              ceMembership.OrgID,
		OrgName:            ceMembership.OrgName,
		Role:               ceMembership.Role,
		IsOrgAdmin:         ceMembership.IsOrgAdmin,
		IsBaseStationAdmin: ceMembership.IsBaseStationAdmin,
		IsEndpointAdmin:    ceMembership.IsEndpointAdmin,
	}}, nil
}

// openRefreshSession issues and stores a refresh token for the verified user;
// it returns no token when refresh tokens are off.
func (s *Service) openRefreshSession(ctx context.Context, user *models.User, email string) (string, error) {
	if !s.refreshTokenEnabled {
		return "", nil
	}
	refreshToken, err := s.tokenIssuer.IssueRefreshToken(user.ID)
	if err != nil {
		s.logger.ErrorContext(ctx, logAuthLoginFailed, logger.FieldEmail, email, logger.FieldError, err)
		return "", err
	}
	rt := &models.RefreshToken{
		ID:        uuid.New(),
		UserID:    user.ID,
		TokenHash: HashRefreshToken(refreshToken),
		IssuedAt:  time.Now().UTC(),
		ExpiresAt: s.tokenIssuer.GetRefreshExpiresAt(),
	}
	if err := s.refreshTokenStore.CreateForPassword(ctx, rt, *user.PasswordHash); err != nil {
		return "", s.sessionRefused(ctx, email, err)
	}
	return refreshToken, nil
}

// sessionRefused maps a refused session to the error the caller sees: the
// user was deactivated, or their password changed, after it was verified.
func (s *Service) sessionRefused(ctx context.Context, email string, err error) error {
	switch {
	case errors.Is(err, storage.ErrUserInactive):
		s.logger.WarnContext(ctx, logAuthLoginFailed, logger.FieldEmail, email, logger.FieldReason, reasonUserInactive)
		return ErrUserNotActive
	case errors.Is(err, storage.ErrUserCredentialsChanged):
		s.logger.WarnContext(ctx, logAuthLoginFailed, logger.FieldEmail, email, logger.FieldReason, reasonCredentialsChanged)
		return ErrInvalidCredentials
	default:
		s.logger.ErrorContext(ctx, logAuthLoginFailed, logger.FieldEmail, email, logger.FieldError, err)
		return fmt.Errorf("%s: %w", errPrefixOpenRefreshSession, err)
	}
}
