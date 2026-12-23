package adapters

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Kiloiot/kilo-service-center/KC-Core/internal/services/grpcservices"
)

func TestConvertMessageFilter_CarriesWhoseViewAnswersTheDuplicateFlag(t *testing.T) {
	yes, tenant := true, int64(9)

	filter := convertMessageFilter(9, &grpcservices.MessageFilters{Duplicate: &yes, DuplicateSeenBy: &tenant}, 10, 0)

	assert.Equal(t, &yes, filter.Duplicate)
	assert.Equal(t, &tenant, filter.DuplicateSeenBy)
}
