// Package queries provides SQL query templates for operation status tracking
package queries

// SQL query templates for operation status repository

const (
	// SQLEndpointOperationEvents retrieves the tenant's events for a specific endpoint EUI
	// Searches across multiple fields (data, title, description) for endpoint reference
	// Parameters: $1=categories array, $2=earliest occurred_at, $3=endpoint_eui, $4=limit, $5=offset, $6=tenant_id
	// Supports OFFSET for pagination
	SQLEndpointOperationEvents = `
		SELECT
			se.event_type,
			se.title,
			COALESCE(se.description, '') AS description,
			se.occurred_at,
			se.data
		FROM system_events se
		WHERE se.tenant_id = $6
		AND se.event_category = ANY($1::text[])
		AND se.occurred_at > $2
		AND (
			se.data::text LIKE '%' || $3 || '%'
			OR se.title LIKE '%' || $3 || '%'
			OR se.description LIKE '%' || $3 || '%'
		)
		ORDER BY se.occurred_at DESC
		LIMIT $4
		OFFSET $5
	`
)
