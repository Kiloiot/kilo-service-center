package blueprint

import (
	"fmt"

	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
)

// detailFmtFormulaFormat names the uplink format a refused formula belongs to.
const detailFmtFormulaFormat = "format %d: %w"

// CheckForSave is the one check every path that stores a specification runs
// before it stores it, so a definition the decoder would refuse, or one whose
// formulas can never be calculated, is never kept. The message of a refused
// formula names its format and field.
func CheckForSave(specJSON []byte) (*blueprint.Spec, error) {
	parsed, err := blueprint.CheckStructure(specJSON)
	if err != nil {
		return nil, err
	}
	for i := range parsed.Uplink {
		if _, err := compileFormat(&parsed.Uplink[i]); err != nil {
			return nil, fmt.Errorf("%w: %w", blueprint.ErrSpecRefused, fmt.Errorf(detailFmtFormulaFormat, parsed.Uplink[i].FormatID, err))
		}
	}
	return parsed, nil
}
