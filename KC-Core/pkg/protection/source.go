package protection

import "github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"

// CommandSource is who protected a command and under which revision of the endpoint's source it was queued.
type CommandSource struct {
	Type     models.SourceType
	Revision int64
}

// CheckSource returns why a command may not be sent, empty when it may. The origin, the length and a
// dependency counter of a command from an application center prove nothing: only proven says KiloCenter
// verified the command's protection itself. A command of an application center that nobody decided about
// is unverified, not changed.
func CheckSource(command CommandSource, current *models.CommandSource, proven bool) models.HoldReason {
	if current == nil {
		if command.Type == models.SourceApplicationCenter {
			return models.HoldSourceUnverified
		}
		current = &models.CommandSource{Type: models.SourceKiloCenter}
	}
	if command.Type != current.Type || command.Revision != current.Revision {
		return models.HoldSourceChanged
	}
	if command.Type == models.SourceApplicationCenter && !proven {
		return models.HoldSourceUnverified
	}
	return ""
}
