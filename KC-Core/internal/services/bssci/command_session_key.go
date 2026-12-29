package bssciservices

import (
	"errors"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/applayer"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// commandSessionKey is the application session key a command is sealed with: the application key while
// pre-attached, the key of the over-the-air attachment in force, or its forward secret key.
func commandSessionKey(
	endpoint *models.EndPoint, overTheAir, forwardSecret bool, reached *models.ApplicationSessionKey, keyCheck []byte,
) ([]byte, error) {
	switch {
	case !overTheAir && forwardSecret:
		return nil, errForwardSecrecyNeedsAttach
	case len(endpoint.AppKey) == 0 && (!overTheAir || !forwardSecret):
		return nil, errApplicationKeyErased
	case !overTheAir:
		return endpoint.AppKey, nil
	}
	attachCnt := endpoint.OverTheAirAttachCounter()
	if attachCnt == nil {
		return nil, errSessionWithoutAttachCounter
	}
	if forwardSecret {
		return nextForwardKey(endpoint, reached, *attachCnt, keyCheck)
	}
	return applayer.OverTheAirSessionKey(endpoint.AppKey, endpoint.EUI.ToUint64(), *attachCnt, endpoint.Nonce, endpoint.Sign)
}

// keyNotReady tells a key the endpoint's attachment cannot give from a failure to read it.
func keyNotReady(err error) bool {
	return errors.Is(err, errForwardSecrecyNeedsAttach) || errors.Is(err, errApplicationKeyErased) || errors.Is(err, errSessionWithoutAttachCounter) ||
		errors.Is(err, applayer.ErrNonceMismatch) || errors.Is(err, applayer.ErrAttachCounterOrder) || errors.Is(err, applayer.ErrTooManySteps)
}
