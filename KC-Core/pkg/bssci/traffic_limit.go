package bssci

import (
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/logger"
	"github.com/Kiloiot/kilo-service-center/KC-Core/pkg/trafficlimit"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
)

// FrameLimiter decides whether a station may open one more operation of a frame class.
type FrameLimiter interface {
	Admit(station uint64, class trafficlimit.Class) bool
}

// Frame classes that carry a budget.
const (
	FrameClassUplink = trafficlimit.Class("uplink")
	FrameClassAttach = trafficlimit.Class("attach")
	FrameClassReport = trafficlimit.Class("report")
)

// chargedFrameClass maps the operations a station opens to their budget. Only
// opening frames are charged: the acknowledgments, completions and errors of
// operations already open (BSSCI §5.17 error acknowledgement included) are
// never held back, so the operation sequence of the station stays consistent.
var chargedFrameClass = map[string]trafficlimit.Class{
	mioty.CmdULData:       FrameClassUplink,
	mioty.CmdAttach:       FrameClassAttach,
	mioty.CmdDetach:       FrameClassAttach,
	mioty.CmdPing:         FrameClassReport,
	mioty.CmdDLDataResult: FrameClassReport,
	mioty.CmdDLRxStatus:   FrameClassReport,
}

// admitFrame charges an operation a station opens against its budget; a
// refused operation is answered with an error that the station acknowledges.
func (s *Server) admitFrame(session *Session, msg *Message) bool {
	class, charged := chargedFrameClass[msg.Command]
	if !charged || s.traffic == nil || !session.HandshakeComplete {
		return true
	}
	if s.traffic.Admit(session.BaseStationEUI, class) {
		return true
	}
	s.logger.WarnContext(s.sessionContext(session), LogBSSCITrafficLimited,
		logger.FieldBsEui, session.BaseStationEUI,
		logger.FieldCommand, msg.Command,
		logger.FieldOpID, msg.OpId)
	s.sendCatalogError(session, msg.OpId, NewCatalogError(errTrafficLimited, POSIX_EAGAIN))
	return false
}
