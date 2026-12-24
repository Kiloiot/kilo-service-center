package devicereport

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadExport_RefusesAnUnknownFormatVersion(t *testing.T) {
	_, err := ReadExport(strings.NewReader(newExport(t, 2).baseline().text(true)))
	require.ErrorIs(t, err, ErrExportVersion)
}

func TestReadExport_AnExportWithoutItsEndLineIsIncomplete(t *testing.T) {
	_, err := ReadExport(strings.NewReader(newExport(t, 1).baseline().text(false)))
	require.ErrorIs(t, err, ErrExportIncomplete)
}

func TestReadExport_AnExportMissingARowIsIncomplete(t *testing.T) {
	b := newExport(t, 1).baseline().endpoint(1, "70b3d5670000000a", nil).endpoint(2, "70b3d5670000000b", nil)
	lines := strings.Split(b.text(true), "\n")
	var kept []string
	for _, line := range lines {
		if !strings.Contains(line, "70b3d5670000000b") {
			kept = append(kept, line)
		}
	}
	_, err := ReadExport(strings.NewReader(strings.Join(kept, "\n")))
	require.ErrorIs(t, err, ErrExportIncomplete)
	require.ErrorContains(t, err, "endpoint")
}

func TestReadExport_RefusesALineThatIsNotJSON(t *testing.T) {
	_, err := ReadExport(strings.NewReader(newExport(t, 1).text(false) + "BEGIN\n"))
	require.ErrorIs(t, err, ErrExportMalformed)
}

func TestReadExport_RefusesAFirstLineThatIsNotTheHeader(t *testing.T) {
	_, err := ReadExport(strings.NewReader(`{"type":"tenant","id":1,"name":"x"}` + "\n"))
	require.ErrorIs(t, err, ErrExportIncomplete)
}

func TestReadExport_RefusesALineAfterTheEnd(t *testing.T) {
	_, err := ReadExport(strings.NewReader(newExport(t, 1).baseline().text(true) + `{"type":"tenant","id":2,"name":"y"}` + "\n"))
	require.ErrorIs(t, err, ErrExportMalformed)
}
