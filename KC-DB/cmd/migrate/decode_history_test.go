package main

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/postgres"
	"github.com/Kiloiot/kilo-service-center/pkg/testutil"
)

const (
	printedActiveCount   = 12
	printedArchivedCount = 3
)

type historyStub struct {
	tenant int64
	counts []models.DecodeHistoryCount
}

func (s *historyStub) CountDecodeHistory(_ context.Context, tenantID int64) ([]models.DecodeHistoryCount, error) {
	s.tenant = tenantID
	return s.counts, nil
}

func TestDecodeHistory_RequiresAnOwnerTenantBeforeConnecting(t *testing.T) {
	for _, tenant := range []int64{0, -1} {
		err := printDecodeHistory(testutil.TestContext(), &postgres.Config{}, tenant, &strings.Builder{})
		assert.ErrorIs(t, err, errTenantRequired)
	}
}

func TestDecodeHistory_PrintsOneRowPerOutcome(t *testing.T) {
	format := int16(1)
	reader := &historyStub{counts: []models.DecodeHistoryCount{
		{Source: models.DecodeHistoryMessages, Status: "success", Format: &format, HasVersion: true, Count: printedActiveCount},
		{Source: models.DecodeHistoryArchive, Count: printedArchivedCount},
	}}
	var out strings.Builder

	require.NoError(t, writeDecodeHistory(testutil.TestContext(), reader, 7, &out))

	assert.Equal(t, int64(7), reader.tenant)
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	require.Len(t, lines, 3)
	assert.Equal(t, []string{"messages", "-", "success", "1", "true", "12"}, strings.Fields(lines[1]))
	assert.Equal(t, []string{"messages_archive", "-", "-", "-", "false", "3"}, strings.Fields(lines[2]))
}
