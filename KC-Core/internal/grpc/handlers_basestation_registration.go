package grpc

import (
	"context"
	"errors"
	"unicode"

	"google.golang.org/grpc/status"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/authz"
	grpcerrors "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/grpc"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// hasVisibleCharacter tells whether a name shows something: a letter, digit,
// mark, punctuation or symbol, not only spaces, control or invisible format characters.
func hasVisibleCharacter(name string) bool {
	for _, r := range name {
		if !unicode.IsSpace(r) && !unicode.IsControl(r) && !unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

// takenEUIError answers a station number that is taken. The company that
// holds it is told it already has it; any other company is only told the
// number is not available, and only a system administrator is told another
// company holds it.
func (s *BaseStationHandlers) takenEUIError(ctx context.Context, tenantID int64, eui models.EUI) error {
	token := grpcerrors.ErrTokenBaseStationEUIUnavailable
	if authz.FromContext(ctx).Admin {
		token = grpcerrors.ErrTokenBaseStationEUIOtherCompany
	}
	_, err := s.basestationSvc.GetByEUI(ctx, eui[:], tenantID)
	switch {
	case err == nil:
		token = grpcerrors.ErrTokenBaseStationEUIExists
	case !errors.Is(err, storage.ErrNotFound):
		s.log.WarnContext(ctx, LogFailedToFetchBaseStationForUpdate, logger.FieldError, err)
	}
	return status.Error(grpcerrors.GetGRPCCode(token), grpcerrors.ResolveErrorMessage(token))
}
