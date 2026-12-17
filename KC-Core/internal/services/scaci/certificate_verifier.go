// Package scaciservices implements the SCACI (Service Center Application Center Interface) protocol server.
//
// certificate_verifier.go implements CertificateVerifier interface.
//
// Extracted Logic:
//   - Certificate expiry validation (NotBefore/NotAfter checks)
//   - Extended key usage validation (ClientAuth requirement for mutual TLS)
//   - Subject validation (basic presence checks)
//   - Base station identity refusal (CN that is a base station EUI)
//
// Dependencies (injected):
//   - logger.Logger: Structured logging
//
// Error Handling:
//   - Returns error tokens from errors_catalog.go (package-private constants)
//   - NO Go errors returned from public methods
//   - Transport layer resolves tokens → POSIX codes
//
// Infrastructure Reuse:
//   - errors_catalog.go: All error tokens (err*)
//   - log_messages.go: All log constants (Log*)
package scaciservices

import (
	"context"
	"crypto/x509"
	"time"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/scaci"
	"github.com/Kiloiot/kilo-service-center/KC-DB/common/validation"
)

// certificateVerifier implements CertificateVerifier interface
//
// This service provides defense-in-depth certificate validation beyond TLS handshake.
// It ensures client certificates meet KiloCenter security requirements before tenant
// resolution and session establishment.
//
// Validation Flow:
//  1. Check certificate expiry (NotBefore/NotAfter)
//  2. Verify extended key usage (must include ClientAuth)
//  3. Validate subject presence
//  4. Refuse a base station certificate
//
// Used by HandshakeService.ValidateConnect() as first security gate.
type certificateVerifier struct {
	logger logger.Logger
}

// NewCertificateVerifier creates a new certificate verifier service
//
// Parameters:
//   - logger: Structured logger
//
// Returns:
//   - CertificateVerifier: Service instance implementing interface
func NewCertificateVerifier(
	log logger.Logger) scaci.CertificateVerifier {
	return &certificateVerifier{
		logger: log,
	}
}

// VerifyCertificate implements CertificateVerifier.VerifyCertificate
//
// Validates client certificate security properties:
//  1. Certificate expiry: NotBefore <= now <= NotAfter
//  2. Key usage: ExtKeyUsageClientAuth present (required for mutual TLS)
//  3. Subject: Has valid subject (CommonName or Organization)
//  4. Identity: CN is not a base station EUI
//
// Parameters:
//   - cert: Client certificate from TLS handshake
//
// Returns:
//   - string: Error token if validation fails, "" on success
func (cv *certificateVerifier) VerifyCertificate(ctx context.Context, cert *x509.Certificate) string {
	if cert == nil {
		cv.logger.ErrorContext(ctx, scaci.LogSCACINoClientCertificate)
		return scaci.ErrNilCertificate
	}

	now := time.Now()

	// Check 1: Certificate expiry validation
	if now.Before(cert.NotBefore) {
		cv.logger.ErrorContext(ctx, scaci.LogSCACICertNotYetValid,
			logger.FieldNotBefore, cert.NotBefore,
			logger.FieldNow, now,
			logger.FieldSubject, cert.Subject.String())
		return scaci.ErrCertNotYetValid
	}

	if now.After(cert.NotAfter) {
		cv.logger.ErrorContext(ctx, scaci.LogSCACICertExpired,
			logger.FieldNotAfter, cert.NotAfter,
			logger.FieldNow, now,
			logger.FieldSubject, cert.Subject.String())
		return scaci.ErrCertExpired
	}

	// Check 2: Extended key usage validation (ClientAuth required for mutual TLS)
	hasClientAuth := false
	for _, usage := range cert.ExtKeyUsage {
		if usage == x509.ExtKeyUsageClientAuth {
			hasClientAuth = true
			break
		}
	}

	if !hasClientAuth {
		cv.logger.ErrorContext(ctx, scaci.LogSCACICertMissingClientAuth,
			logger.FieldSubject, cert.Subject.String(),
			logger.FieldExtKeyUsage, cert.ExtKeyUsage)
		return scaci.ErrCertMissingClientAuth
	}

	// Check 3: Subject validation (basic presence check)
	if cert.Subject.CommonName == "" && len(cert.Subject.Organization) == 0 {
		cv.logger.ErrorContext(ctx, scaci.LogSCACICertInvalidSubject,
			logger.FieldSubject, cert.Subject.String())
		return scaci.ErrCertInvalidSubject
	}

	// Check 4: refuse a base station certificate (EUI CN); in CE both listeners trust one CA.
	if _, err := validation.ParseEUI(cert.Subject.CommonName); err == nil {
		cv.logger.ErrorContext(ctx, scaci.LogSCACICertBaseStationIdentity,
			logger.FieldCertCN, cert.Subject.CommonName)
		return scaci.ErrCertBaseStationIdentity
	}

	cv.logger.DebugContext(ctx, scaci.LogSCACICertValidationPassed,
		logger.FieldSubject, cert.Subject.String(),
		logger.FieldCn, cert.Subject.CommonName,
		logger.FieldNotBefore, cert.NotBefore,
		logger.FieldNotAfter, cert.NotAfter)

	return ""
}
