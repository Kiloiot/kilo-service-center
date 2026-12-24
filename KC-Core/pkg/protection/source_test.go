package protection

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

func TestCheckSource(t *testing.T) {
	center := &models.CommandSource{Type: models.SourceApplicationCenter, Revision: 3}
	own := &models.CommandSource{Type: models.SourceKiloCenter, Revision: 2}
	cases := []struct {
		name    string
		command CommandSource
		current *models.CommandSource
		proven  bool
		want    models.HoldReason
	}{
		{"own source, same revision", CommandSource{models.SourceKiloCenter, 2}, own, false, ""},
		{"no source recorded, command from KiloCenter", CommandSource{models.SourceKiloCenter, 0}, nil, false, ""},
		{"no decision, command from a center", CommandSource{models.SourceApplicationCenter, 0}, nil, false, models.HoldSourceUnverified},
		{"no decision, command from a center proven", CommandSource{models.SourceApplicationCenter, 0}, nil, true, models.HoldSourceUnverified},
		{"source replaced after the command", CommandSource{models.SourceKiloCenter, 1}, own, false, models.HoldSourceChanged},
		{"type replaced after the command", CommandSource{models.SourceKiloCenter, 3}, center, false, models.HoldSourceChanged},
		{"center command proven", CommandSource{models.SourceApplicationCenter, 3}, center, true, ""},
		{"center command not proven", CommandSource{models.SourceApplicationCenter, 3}, center, false, models.HoldSourceUnverified},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, CheckSource(tc.command, tc.current, tc.proven), tc.name)
	}
}
