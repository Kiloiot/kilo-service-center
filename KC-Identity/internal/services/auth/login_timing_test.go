package auth

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
)

// A refusal that never reaches the password check would answer in
// microseconds against a hash of hundreds of iterations; half is a margin a
// loaded machine cannot cross by noise.
const minRefusalShareOfPasswordCheck = 0.5

func fastestOf(runs int, login func()) time.Duration {
	fastest := time.Duration(1<<63 - 1)
	for range runs {
		start := time.Now()
		login()
		if took := time.Since(start); took < fastest {
			fastest = took
		}
	}
	return fastest
}

func TestLogin_RefusalsTakeAsLongAsAWrongPassword(t *testing.T) {
	const runs = 3
	active := newAuthFixture(t, true)
	inactive := newAuthFixture(t, false)
	ctx := testutil.TestContext()

	wrongPassword := fastestOf(runs, func() { _, _ = active.svc.Login(ctx, svcTestEmail, "not-the-password1") })
	for name, refuse := range map[string]func(){
		"unknown account":  func() { _, _ = active.svc.Login(ctx, "nobody@example.com", svcTestPassword) },
		"disabled account": func() { _, _ = inactive.svc.Login(ctx, svcTestEmail, svcTestPassword) },
	} {
		took := fastestOf(runs, refuse)
		assert.GreaterOrEqual(t, float64(took), minRefusalShareOfPasswordCheck*float64(wrongPassword),
			"%s answered in %s, a wrong password in %s", name, took, wrongPassword)
	}
}
