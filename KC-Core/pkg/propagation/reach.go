package propagation

// Reach is the set of endpoints a base station session is sent attachments
// for, and so network session keys: every tenant's when a system
// administrator approved the station for the shared network, otherwise only
// its own tenant's. It is the one place this decision is made.
type Reach struct {
	networkWide bool
	tenantID    int64
}

// NewReach is the reach of a station of tenantID, approved for the shared
// network or not.
func NewReach(networkApproved bool, tenantID int64) Reach {
	return Reach{networkWide: networkApproved, tenantID: tenantID}
}

// Includes reports whether the station may be sent the attachment of an
// endpoint the tenant owns. An endpoint without an owner is in no unapproved
// station's reach.
func (r Reach) Includes(endpointTenantID int64) bool {
	return r.networkWide || (r.tenantID > 0 && r.tenantID == endpointTenantID)
}

// IncludesDetachment reports whether the station may be sent the detachment
// of an endpoint the tenant owns. A detachment carries no key, so that of an
// endpoint no tenant owns any longer is sent to every station, which revokes
// the key wherever it is held.
func (r Reach) IncludesDetachment(endpointTenantID int64) bool {
	return endpointTenantID <= 0 || r.Includes(endpointTenantID)
}

// OwnTenant returns the only tenant whose endpoints the station may be sent,
// and false when the station is approved for every tenant's.
func (r Reach) OwnTenant() (int64, bool) {
	return r.tenantID, !r.networkWide
}
