package blueprint

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pkgblueprint "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
)

const (
	formulaSpecFmt   = `{"version":"1.0","typeEui":"70B3D59CD0000095","uplink":[{"id":7,"payload":[{"name":"temp","size":8,"type":"uint","func":%q}]}]}`
	formulaVirtualFn = `{"version":"1.0","typeEui":"70B3D59CD0000095","uplink":[{"id":7,"payload":[{"name":"a","size":8,"type":"uint"}],"virtual":[{"name":"v","func":"$a *"}]}]}`
)

func TestCheckForSave_RefusesAFormulaThatCanNeverBeCalculatedAndNamesFormatAndField(t *testing.T) {
	for name, spec := range map[string]string{
		"dangling operator": specWithFunc("$+"),
		"unbalanced group":  specWithFunc("($*2"),
		"virtual value":     formulaVirtualFn,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := CheckForSave([]byte(spec))

			require.Error(t, err)
			assert.True(t, errors.Is(err, pkgblueprint.ErrSpecRefused))
			assert.Contains(t, err.Error(), "format 7")
		})
	}
	_, err := CheckForSave([]byte(specWithFunc("$+")))
	assert.Contains(t, err.Error(), "temp", "the field is named")
}

func TestCheckForSave_KeepsAFormulaThatCanBeCalculated(t *testing.T) {
	parsed, err := CheckForSave([]byte(specWithFunc("$*0.5-20")))

	require.NoError(t, err)
	assert.Len(t, parsed.Uplink, 1)
}

func specWithFunc(function string) string {
	return fmt.Sprintf(formulaSpecFmt, function)
}
