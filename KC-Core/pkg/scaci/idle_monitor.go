package scaci

import (
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	dbconfig "github.com/Kiloiot/kilo-service-center/KC-DB/common/config"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

func (s *Server) startIdleMonitor() {
	s.wg.Add(1)
	go s.monitorIdleSessions()
}

// monitorIdleSessions pings every connected session that has been silent for
// longer than PingInterval (SCACI §3.4), until the server shuts down.
func (s *Server) monitorIdleSessions() {
	defer s.wg.Done()

	ticker := time.NewTicker(dbconfig.PingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-s.shutdown:
			return
		case <-ticker.C:
			s.pingIdleSessions(s.clock.Now())
		}
	}
}

// pingIdleSessions starts a keepalive for each connected session idle at now.
// A reissuing session is pinged too: its idle time counts toward the
// established read deadline like any other, and the ping waits on the issue
// gate, so it goes out right after the reissued operations (§1, §3.2). Each
// ping runs on its own, so a session that is reissuing or slow to write never
// delays the pings of the others.
func (s *Server) pingIdleSessions(now time.Time) {
	idle := s.registry.connectedWhere(func(session *Session) bool {
		return session.IdleFor(now) > dbconfig.PingInterval
	})
	for _, target := range idle {
		if !target.session.pingPending.CompareAndSwap(false, true) {
			continue
		}
		s.runTracked(func() {
			defer target.session.pingPending.Store(false)
			s.sendKeepalive(target)
		})
	}
}

func (s *Server) sendKeepalive(target sessionTarget) {
	if err := s.initiatePing(target.conn, target.session); err != nil {
		s.logger.WarnContext(s.sessionContext(target.session), LogSCACISendKeepaliveFailed,
			logger.FieldAcEui, mioty.FormatEUI64(target.session.AcEui),
			logger.FieldError, err)
	}
}
