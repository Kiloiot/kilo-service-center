package bssci

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/propagation"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// testReconcileWait and testReconcilePoll bound the wait for the asynchronous reconciliation.
const (
	testReconcileWait = 2 * time.Second
	testReconcilePoll = 10 * time.Millisecond
)

// stationReconciler records the stations it is asked to reconcile.
type stationReconciler struct {
	noopPropagationService
	mu       sync.Mutex
	stations []propagation.BaseStationSession
	// busy ends every run as one that finds another in progress.
	busy bool
}

func (r *stationReconciler) ReconcileBaseStation(_ context.Context, station propagation.BaseStationSession, _ *models.BaseStation) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stations = append(r.stations, station)
	if r.busy {
		return propagation.ErrReconcileInProgress
	}
	return nil
}

func (r *stationReconciler) reconciled() []propagation.BaseStationSession {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]propagation.BaseStationSession(nil), r.stations...)
}

// Reconciliation is told whether the station resumed its session and which
// stored session its answers belong to, so it can send what the station lacks;
// a new session is reconciled as one that holds nothing.
func TestConnectCompleteTellsReconciliationHowTheStationReconnected(t *testing.T) {
	resumed := newResumeSession(&countingConn{}, nil)
	resumed.DbSessionID = 7
	fresh := newActivationSession("fresh-session", &countingConn{})
	fresh.DbSessionID = 9

	for name, tc := range map[string]struct {
		session    *Session
		resumed    bool
		databaseID int64
	}{
		"resumed session": {session: resumed, resumed: true, databaseID: 7},
		"new session":     {session: fresh, databaseID: 9},
	} {
		t.Run(name, func(t *testing.T) {
			server := newResumeReissueServer(t)
			reconciler := &stationReconciler{}
			server.propagationSvc = reconciler
			t.Cleanup(func() { stopSessionStatus(tc.session) })

			require.NoError(t, server.handleConnectComplete(tc.session, &Message{Command: mioty.CmdConnectComplete}, nil))

			require.Eventually(t, func() bool { return len(reconciler.reconciled()) == 1 }, testReconcileWait, testReconcilePoll)
			station := reconciler.reconciled()[0]
			assert.Equal(t, tc.resumed, station.Resumed)
			assert.Equal(t, tc.databaseID, station.DatabaseSessionID)
		})
	}
}
