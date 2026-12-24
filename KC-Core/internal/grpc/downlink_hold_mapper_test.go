package grpc

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/stationview"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

func TestDownlinkQueueEntry_ShowsWhyACommandWaitsAndWhoProtectsIt(t *testing.T) {
	held := &storage.DownlinkMessage{QueID: 7, HoldReason: string(models.HoldNoDefinition), SourceType: string(models.SourceApplicationCenter)}
	free := &storage.DownlinkMessage{QueID: 8, SourceType: string(models.SourceKiloCenter)}

	heldProto := downlinkQueueEntryToProto(held, stationview.Sight{})
	freeProto := downlinkQueueEntryToProto(free, stationview.Sight{})

	assert.Equal(t, "no_definition", heldProto.HoldReason)
	assert.Equal(t, "application_center", heldProto.SourceType)
	assert.Empty(t, freeProto.HoldReason, "nothing holds this command")
	assert.Equal(t, "kilocenter", freeProto.SourceType)
}
