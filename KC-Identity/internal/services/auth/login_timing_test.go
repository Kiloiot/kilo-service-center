package auth

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
)

// A refusal that never reaches the password check would answer in
// microseconds against a hash of hundreds of iterations; half is a margin a
// loaded machine cannot cross by noise.
const minRefusalShareOfPasswordCheck = 0.5

// fastestOfEach times the logins in turns, so a burst of load lands on all
// of them alike, and keeps each one's fastest run.
func fastestOfEach(runs int, logins map[string]func()) map[string]time.Duration {
	fastest := make(map[string]time.Duration, len(logins))
	for range runs {
		for name, login := range logins {
			start := time.Now()
			login()
			if took, seen := time.Since(start), fastest[name]; seen == 0 || took < seen {
				fastest[name] = took
			}
		}
	}
	return fastest
}

func TestLogin_RefusalsTakeAsLongAsAWrongPassword(t *testing.T) {
	const runs = 5
	active := newAuthFixture(t, true)
	inactive := newAuthFixture(t, false)
	ctx := testutil.TestContext()

	const wrongPassword = "wrong password"
	took := fastestOfEach(runs, map[string]func(){
		wrongPassword:      func() { _, _ = active.svc.Login(ctx, svcTestEmail, "not-the-password1") },
		"unknown account":  func() { _, _ = active.svc.Login(ctx, "nobody@example.com", svcTestPassword) },
		"disabled account": func() { _, _ = inactive.svc.Login(ctx, svcTestEmail, svcTestPassword) },
	})
	for name, refusal := range took {
		assert.GreaterOrEqual(t, float64(refusal), minRefusalShareOfPasswordCheck*float64(took[wrongPassword]),
			"%s answered in %s, a wrong password in %s", name, refusal, took[wrongPassword])
	}
}

// releaseCountingAttempts admits every attempt and counts the ones handed back.
type releaseCountingAttempts struct {
	allowAllAttempts
	released int
}

func (r *releaseCountingAttempts) ReleaseAttempt(context.Context, string, string) error {
	r.released++
	return nil
}

func TestLogin_EveryRefusalCountsTowardTheLockout(t *testing.T) {
	ctx := testutil.TestContext()
	active := newAuthFixture(t, true)
	inactive := newAuthFixture(t, false)
	passwordless := newAuthFixture(t, true)
	passwordless.user.PasswordHash = nil
	for name, f := range map[string]authFixture{"disabled account": inactive, "account without a password": passwordless, "wrong password": active} {
		attempts := &releaseCountingAttempts{}
		f.svc.lockout = LoginLockout{Attempts: attempts}
		password := svcTestPassword
		if name == "wrong password" {
			password = "not-the-password1"
		}
		_, err := f.svc.Login(ctx, svcTestEmail, password)
		assert.Error(t, err, name)
		assert.Zero(t, attempts.released, "%s handed its attempt back, so it never reaches the lockout an unknown account does", name)
	}
}
