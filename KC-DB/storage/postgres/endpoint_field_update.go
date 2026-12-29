package postgres

import (
	"context"
	"database/sql"

	"github.com/jmoiron/sqlx"
	"github.com/lib/pq/hstore"

	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/mioty"
	"github.com/Kiloiot/kilo-service-center/KC-DB/storage/models"
)

// sqlUpdateEndpointFields rewrites the caller-editable columns of one tenant's
// endpoint and the time an edit last changed its station profile. ep_status
// and the propagation columns are server-owned attachment state that only the
// attachment transitions change; a nil blueprint snapshot keeps the stored
// one. The keys and the application key status are the ones the locked setup
// ends up with. A profile change time other than the stored one records the change on
// the database clock, the clock attachment decisions are compared on.
const sqlUpdateEndpointFields = `
	UPDATE endpoints SET
		ep_eui = $3,
		name = $4,
		description = $5,
		nwk_key = $6,
		app_key = $7,
		crypto_mode = $8,
		battery_level = $9,
		tags = $10,
		sh_addr = $11,
		carrier_offset = $12,
		bidi = $13,
		endpoint_class = $14,
		pre_attach = $15,
		dual_chan = $16,
		repetition = $17,
		wide_carr_off = $18,
		long_blk_dist = $19,
		device_model_id = $20,
		attach_cnt = $21,
		last_packet_cnt = $22,
		type_eui = $23,
		blueprint_snapshot = COALESCE($24, blueprint_snapshot),
		profile_changed_at = CASE
			WHEN $25::timestamptz IS NOT NULL AND $25::timestamptz IS DISTINCT FROM profile_changed_at
			THEN clock_timestamp() ELSE profile_changed_at END,
		setup_number = $26,
		application_key_status = $27,
		app_key_changed_at = CASE WHEN $28 THEN clock_timestamp() ELSE app_key_changed_at END
	WHERE id = $1 AND tenant_id = $2
	RETURNING updated_at, profile_changed_at`

// updateEndpointFields writes the caller-editable columns of endpoint row id
// under eui and hands back the stored class, which follows bidi. The row error
// is returned as the driver reported it. q must be a transaction: the setup
// is read and written under the endpoint's row lock.
func (r *EndPointRepository) updateEndpointFields(ctx context.Context, q sqlx.ExtContext, id, tenantID int64, eui []byte, endpoint *models.EndPoint) error {
	setup, err := r.changeEndpointSetup(ctx, q, tenantID, id, models.EndpointSetupEdit{
		EUI: models.EUI(eui), PreAttach: endpoint.PreAttach, Bidi: endpoint.Bidi,
		NwkSnKey: endpoint.NwkSnKey, NwkSnKeyEdit: endpoint.NwkSnKeyEdit,
		AppKey: endpoint.AppKey, AppKeyEdit: endpoint.AppKeyEdit, AppKeyCheck: endpoint.AppKeyCheck,
	})
	if err != nil {
		return err
	}
	nwkSnKey, appKey, err := r.sealedEndpointKeys(setup)
	if err != nil {
		return err
	}
	var typeEUI interface{}
	if endpoint.TypeEUI != nil {
		typeEUI = endpoint.TypeEUI[:]
	}
	var blueprintSnapshot interface{}
	if len(endpoint.BlueprintSnapshot) > 0 {
		blueprintSnapshot = []byte(endpoint.BlueprintSnapshot)
	}
	class := mioty.EndpointClass(endpoint.Bidi)

	err = q.QueryRowxContext(ctx, sqlUpdateEndpointFields,
		id, tenantID, eui,
		endpoint.Name, endpoint.Description,
		nwkSnKey, appKey,
		endpoint.CryptoMode, endpoint.BatteryLevel, endpointTags(endpoint.Tags),
		endpoint.ShAddr, endpoint.CarrierOffset,
		endpoint.Bidi, class, endpoint.PreAttach,
		endpoint.DualChan, endpoint.Repetition, endpoint.WideCarrOff, endpoint.LongBlkDist,
		endpoint.DeviceModelID, endpoint.AttachCnt, endpoint.LastPacketCnt,
		typeEUI, blueprintSnapshot, endpoint.ProfileChangedAt,
		setup.SetupNumber, setup.ApplicationKeyStatus,
		setup.AppKeyOutcome == models.KeySaved || setup.AppKeyOutcome == models.KeyRemoved,
	).Scan(&endpoint.UpdatedAt, &endpoint.ProfileChangedAt)
	if err != nil {
		return err
	}
	endpoint.EPClass = class
	endpoint.NwkSnKey, endpoint.AppKey = setup.NwkSnKey, setup.AppKey
	endpoint.SetupNumber, endpoint.SessionNumber, endpoint.HasSession = setup.SetupNumber, setup.SessionNumber, setup.HasSession
	endpoint.ApplicationKeyStatus, endpoint.RulesStatus = setup.ApplicationKeyStatus, setup.RulesStatus
	endpoint.NwkSnKeyOutcome, endpoint.AppKeyOutcome = setup.NwkSnKeyOutcome, setup.AppKeyOutcome
	return nil
}

// endpointTags converts endpoint tags into the hstore column value.
func endpointTags(tags map[string]string) hstore.Hstore {
	values := make(map[string]sql.NullString, len(tags))
	for k, v := range tags {
		values[k] = sql.NullString{String: v, Valid: true}
	}
	return hstore.Hstore{Map: values}
}
