package devicereport

import (
	specs "github.com/Kiloiot/kilo-service-center/KC-Core/pkg/blueprint"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// correctionOf is the dry run for a record that says the device joins over the air while it holds a
// permanent network key. It writes nothing: it shows the change and the findings before and after.
// A device that has attached over the air proves the record right, so the correction is not offered.
func correctionOf(row EndpointRow, endpoint *models.EndPoint, spec *specs.Spec, device DeviceReport) *Correction {
	if row.PreAttach || !row.NetworkKeyStored {
		return nil
	}
	correction := &Correction{
		CompanyID: row.TenantID, EUI: row.EUI, Name: row.Name, Change: changeSetPermKey,
		FindingsBefore: device.Findings,
	}
	if row.RadioAttach {
		correction.Reason = reasonRadioProven
		correction.FindingsAfter = device.Findings
		return correction
	}
	corrected := *endpoint
	corrected.PreAttach = true
	correction.Applies = true
	correction.Reason = reasonNoRadio
	correction.FindingsAfter = findingsOf(row, &corrected, spec)
	return correction
}
