package scaci

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/testutil"
)

// Until the connect completes a read waits at most until establishBy; an
// established session that misses every ping is closed instead of held forever.
func TestReadDeadlineBoundsEveryRead(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	establishBy := now.Add(time.Minute)
	server := &Server{clock: testutil.NewFakeClock(now)}

	assert.Equal(t, establishBy, server.readDeadline(nil, establishBy), "before con")
	assert.Equal(t, establishBy, server.readDeadline(&Session{State: StateConnecting}, establishBy), "before conCmp")
	for _, state := range []SessionState{StateActive, StateReissuing} {
		deadline := server.readDeadline(&Session{State: state}, establishBy)
		assert.False(t, deadline.IsZero(), "an established session reads without a deadline")
		assert.Equal(t, now.Add(establishedIdleReadTimeout), deadline)
	}
}
