package bssci

import (
	"context"
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/basestation"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// admitStation finds the registered base station a connect names and admits
// it only when its tenant settles and the client certificate belongs to that
// station, in every edition. A refusal reads like an unregistered station, so
// it never reveals that the EUI is registered. The tenant settles before the
// certificate is bound, so a certificate of another tenant never pins itself
// to the station; the approval is read again after the bind, so it is never an
// approval that storing a newer certificate already withdrew. Every read
// follows the admission epoch, so a change that lands in between keeps the
// session from going live.
func (s *Server) admitStation(ctx context.Context, session *Session) (*basestation.BaseStation, bool) {
	session.admissionEpoch = s.sessions.admissionEpoch(session.BaseStationEUI)
	registered, found := s.registeredStation(ctx, session)
	if !found || !s.settleStationTenant(ctx, session, registered) {
		return nil, false
	}
	claim := StationCertificateClaim{
		BaseStationEUI: session.BaseStationEUI,
		StationID:      registered.ID,
		Certificate:    session.ClientCert,
		SubjectEUI:     session.certSubjectEUI,
	}
	if err := s.stationCertificates.BindStationCertificate(ctx, claim); err != nil {
		s.logger.WarnContext(ctx, LogBSSCIStationCertificateRefused,
			logger.FieldEui, session.BaseStationEUI,
			logger.FieldError, err)
		return nil, false
	}
	bound, found := s.registeredStation(ctx, session)
	if !found || bound.ID != registered.ID {
		return nil, false
	}
	session.NetworkApproved = bound.NetworkApproved
	return bound, true
}

// registeredStation reads the base station registered under the connect's EUI.
func (s *Server) registeredStation(ctx context.Context, session *Session) (*basestation.BaseStation, bool) {
	euiBytes := mioty.EUI64(session.BaseStationEUI).ToBytes()
	baseStation, err := s.connectionRegistry.GetBaseStationGlobal(ctx, euiBytes)
	if err != nil || baseStation == nil {
		s.logger.ErrorContext(ctx, LogBSSCIBaseStationNotFoundInDatabase,
			logger.FieldEui, session.BaseStationEUI,
			logger.FieldEuiHex, fmt.Sprintf("%X", euiBytes),
			logger.FieldError, err)
		return nil, false
	}
	return baseStation, true
}

// settleStationTenant applies the organization policy: under organization
// enforcement the tenant the certificate resolved to must be the station's
// registered tenant; without it the session adopts the registered tenant and
// its default organization.
func (s *Server) settleStationTenant(ctx context.Context, session *Session, baseStation *basestation.BaseStation) bool {
	if s.config.OrgEnforcementEnabled {
		if session.ResolvedTenantID == baseStation.TenantID {
			return true
		}
		s.logger.WarnContext(ctx, LogBSSCIBaseStationNotFoundInDatabase,
			logger.FieldEui, session.BaseStationEUI,
			logger.FieldCertTenant, session.ResolvedTenantID)
		return false
	}
	if baseStation.TenantID > 0 {
		session.ResolvedTenantID = baseStation.TenantID
		if orgID, err := s.orgResolver.GetDefaultOrgForTenant(ctx, baseStation.TenantID); err == nil {
			session.OrganizationID = orgID
		}
	}
	return true
}
