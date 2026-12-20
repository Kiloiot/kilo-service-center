package blueprint

// Format ID ranges (AL 1.1.0 Table 1).
const (
	formatIDDefault           uint8 = 0x00
	formatIDMBus              uint8 = 0x80
	formatIDMBusAPL           uint8 = 0x81
	formatIDIOLink            uint8 = 0x82
	formatIDMBusAdaptation    uint8 = 0x83
	formatIDMiotyReservedFrom uint8 = 0xA0
	formatIDCustomFrom        uint8 = 0xC0
)

const (
	formatNameDefault        = "default"
	formatNameReserved       = "reserved"
	formatNameMBus           = "M-Bus"
	formatNameMBusAPL        = "M-Bus (APL only)"
	formatNameIOLink         = "IO-Link"
	formatNameMBusAdaptation = "M-Bus Adaptation Layer"
	formatNameMiotyReserved  = "reserved for mioty technology"
	formatNameCustom         = "custom"
)

// FormatName names the assignment of a format ID, so a message without a matching description can be explained.
func FormatName(id uint8) string {
	switch {
	case id == formatIDDefault:
		return formatNameDefault
	case id == formatIDMBus:
		return formatNameMBus
	case id == formatIDMBusAPL:
		return formatNameMBusAPL
	case id == formatIDIOLink:
		return formatNameIOLink
	case id == formatIDMBusAdaptation:
		return formatNameMBusAdaptation
	case id >= formatIDCustomFrom:
		return formatNameCustom
	case id >= formatIDMiotyReservedFrom:
		return formatNameMiotyReserved
	default:
		return formatNameReserved
	}
}
