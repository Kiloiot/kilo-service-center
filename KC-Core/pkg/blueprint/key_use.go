package blueprint

import "slices"

// KeyUse tells which kinds of application key a definition's formats need.
type KeyUse struct {
	// Known is true when a definition was read; without one nothing is known about the keys it needs.
	Known bool
	// Rolling is true when a format keys its data with the forward secret key.
	Rolling bool
	// Fixed is true when a format keys its data with the key derived from the original application key.
	Fixed bool
}

// KeyUse reads the cryptography of every format; a format whose mode cannot be read counts as unprotected.
func (s *Spec) KeyUse() KeyUse {
	use := KeyUse{Known: true}
	for _, format := range slices.Concat(s.Uplink, s.Downlink) {
		mode, err := format.CryptoMode()
		if err != nil {
			mode = CryptoModeNone
		}
		description := mode.Describe()
		use.Rolling = use.Rolling || description.ForwardSecret
		use.Fixed = use.Fixed || (description.Encrypted && !description.ForwardSecret)
	}
	return use
}

// Mixed reports whether one application key would serve both a rolling and a fixed format.
func (u KeyUse) Mixed() bool { return u.Rolling && u.Fixed }
