package admin

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/config"
	"github.com/Kiloiot/kilo-service-center/KC-Identity/internal/services/auth"
)

const changeTestWeakPassword = "short"

// A wrong current password counts as a failed sign-in from that address, in
// the same budget as sign-in, so a stolen session cannot guess the password.
func TestChangePassword_WrongCurrentPasswordsShareTheSignInLimit(t *testing.T) {
	users, userID := oneUserStore(t)
	login := sessionAuthService(users, newRefreshTokenMemory(users))
	attacker := fromClient(sessionTestAttacker)

	for i := 0; i < config.DefaultAuthLoginLockoutMaxFailures-1; i++ {
		_, err := login.Login(attacker, sessionTestEmail, sessionTestWrongPassword)
		require.ErrorIs(t, err, auth.ErrInvalidCredentials)
	}
	require.ErrorIs(t, login.ChangePassword(attacker, userID, sessionTestWrongPassword, sessionTestNewPassword), auth.ErrInvalidCredentials)

	require.ErrorIs(t, login.ChangePassword(attacker, userID, sessionTestOldPassword, sessionTestNewPassword), auth.ErrTooManyLoginAttempts,
		"the right current password is refused once the address spent its attempts")
	_, err := login.Login(attacker, sessionTestEmail, sessionTestOldPassword)
	require.ErrorIs(t, err, auth.ErrTooManyLoginAttempts)
}

// Wrong current passwords from many addresses spend the account-wide budget,
// which then stops every unknown address but not the owner's.
func TestChangePassword_WrongCurrentPasswordsSpendTheAccountBudget(t *testing.T) {
	users, userID := oneUserStore(t)
	login := sessionAuthService(users, newRefreshTokenMemory(users))
	_, err := login.Login(fromClient(sessionTestOwner), sessionTestEmail, sessionTestOldPassword)
	require.NoError(t, err)

	for i := 0; i < config.DefaultAuthLoginLockoutAccountMaxFailures; i++ {
		attacker := fromClient(fmt.Sprintf("2001:db8:%x::/64", i))
		require.ErrorIs(t, login.ChangePassword(attacker, userID, sessionTestWrongPassword, sessionTestNewPassword), auth.ErrInvalidCredentials)
	}

	require.ErrorIs(t, login.ChangePassword(fromClient("2001:db8:ffff::/64"), userID, sessionTestOldPassword, sessionTestNewPassword),
		auth.ErrTooManyLoginAttempts)
	require.NoError(t, login.ChangePassword(fromClient(sessionTestOwner), userID, sessionTestOldPassword, sessionTestNewPassword))
}

// Someone who signed in with a stolen password is a known address; once the
// owner changes the password that address is unknown again, so a later
// distributed attack stops it like any other.
func TestChangePassword_ForgetsTheAccountsKnownAddresses(t *testing.T) {
	users, userID := oneUserStore(t)
	login := sessionAuthService(users, newRefreshTokenMemory(users))
	_, err := login.Login(fromClient(sessionTestAttacker), sessionTestEmail, sessionTestOldPassword)
	require.NoError(t, err, "the thief signs in with the stolen password")

	require.NoError(t, login.ChangePassword(fromClient(sessionTestOwner), userID, sessionTestOldPassword, sessionTestNewPassword))

	for i := 0; i < config.DefaultAuthLoginLockoutAccountMaxFailures; i++ {
		_, err := login.Login(fromClient(fmt.Sprintf("2001:db8:%x::/64", i)), sessionTestEmail, sessionTestWrongPassword)
		require.ErrorIs(t, err, auth.ErrInvalidCredentials)
	}
	_, err = login.Login(fromClient(sessionTestAttacker), sessionTestEmail, sessionTestNewPassword)
	require.ErrorIs(t, err, auth.ErrTooManyLoginAttempts, "the thief's address is no longer known")
}

// The address that changed the password stays known: a distributed attack
// right after the change does not lock the owner out of the new password.
func TestChangePassword_KeepsTheOwnersAddressKnown(t *testing.T) {
	users, userID := oneUserStore(t)
	login := sessionAuthService(users, newRefreshTokenMemory(users))

	require.NoError(t, login.ChangePassword(fromClient(sessionTestOwner), userID, sessionTestOldPassword, sessionTestNewPassword))

	for i := 0; i < config.DefaultAuthLoginLockoutAccountMaxFailures; i++ {
		_, err := login.Login(fromClient(fmt.Sprintf("2001:db8:%x::/64", i)), sessionTestEmail, sessionTestWrongPassword)
		require.ErrorIs(t, err, auth.ErrInvalidCredentials)
	}
	_, err := login.Login(fromClient(sessionTestOwner), sessionTestEmail, sessionTestNewPassword)
	require.NoError(t, err, "the owner signs in with the new password")
}

// A password change clears the attempts the account collected, as an
// administrator's reset does.
func TestChangePassword_ClearsTheAccountsAttempts(t *testing.T) {
	users, userID := oneUserStore(t)
	login := sessionAuthService(users, newRefreshTokenMemory(users))
	for i := 0; i < config.DefaultAuthLoginLockoutMaxFailures; i++ {
		_, _ = login.Login(fromClient(sessionTestAttacker), sessionTestEmail, sessionTestWrongPassword)
	}

	require.NoError(t, login.ChangePassword(fromClient(sessionTestOwner), userID, sessionTestOldPassword, sessionTestNewPassword))

	_, err := login.Login(fromClient(sessionTestAttacker), sessionTestEmail, sessionTestWrongPassword)
	require.ErrorIs(t, err, auth.ErrInvalidCredentials, "the address locked under the old password starts over")
}

// A right current password does not use up an attempt when the change is
// refused for its new password.
func TestChangePassword_ARefusedNewPasswordGivesTheAttemptBack(t *testing.T) {
	users, userID := oneUserStore(t)
	login := sessionAuthService(users, newRefreshTokenMemory(users))
	owner := fromClient(sessionTestOwner)
	for i := 0; i < config.DefaultAuthLoginLockoutMaxFailures-1; i++ {
		_, _ = login.Login(owner, sessionTestEmail, sessionTestWrongPassword)
	}

	require.ErrorIs(t, login.ChangePassword(owner, userID, sessionTestOldPassword, changeTestWeakPassword), auth.ErrUserPasswordWeak)

	_, err := login.Login(owner, sessionTestEmail, sessionTestOldPassword)
	require.NoError(t, err)
}

func TestChangePassword_RefusedWhenTheAttemptStoreIsDown(t *testing.T) {
	users, userID := oneUserStore(t)
	login := sessionAuthServiceWith(users, newRefreshTokenMemory(users), unavailableAttempts{})

	err := login.ChangePassword(fromClient(sessionTestOwner), userID, sessionTestOldPassword, sessionTestNewPassword)
	require.ErrorIs(t, err, errAttemptStoreUnavailable, "without its counters the current password is not checked")
}
