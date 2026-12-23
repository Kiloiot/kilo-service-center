# Register an Endpoint

## Goal

Create an endpoint in KiloCenter so it can be attached by a base station and exchange traffic.

## Prerequisites

- KC-Core, KC-Gateway, and KC-Web running
- At least one base station connected (see [Connect a Base Station](01-connect-a-base-station.md))

## Required Fields

| Field | Format | Description |
|-------|--------|-------------|
| `epEui` | 16-character hex string (8 bytes) | Unique endpoint identifier. Must match the hardware EUI. |
| `name` | Free text | Human-readable label for the endpoint. |
| `nwkSnKey` | 32-character hex string (16 bytes) | Network session key for frame authentication. |
| `shAddr` | Integer | Short address assigned to the endpoint. |

These values come from the endpoint provisioning process. The EUI and network session key must match what is programmed into the endpoint hardware.

## Register Through KC-Web

1. Open KC-Web at `http://localhost/` (container) or `http://localhost:5173` (source dev).
2. Navigate to **Endpoints** in the sidebar.
3. Click **Add End Point**.
4. Fill in the required fields:
   - **EUI**: the 16-character hex EUI (e.g., `0011223344556677`)
   - **Name**: a descriptive label
   - **Network Session Key**: the 32-character hex key
   - **Short Address**: the assigned short address
5. If the endpoint supports bidirectional communication, enable the **Bidirectional** flag.
6. To attach the endpoint right away, enable **Pre-Attachment**. Unidirectional endpoints need it, because they cannot attach over the air.
7. Save the endpoint.

## Validate Endpoint State

A new endpoint appears in the **Endpoints** list as detached. It becomes attached when you create it with **Pre-Attachment**, when you attach it (the endpoint's **Attach** action or the `AttachEndPoint` API), when an application center registers it with `preAttach`, or when the endpoint attaches over the air.

KiloCenter sends an attached endpoint to every connected base station and to every base station that connects later. An endpoint you detach, one an application center deregisters, and one that detaches over the air is detached at every connected base station. A base station that was away and resumes its session is sent the detachment when it reconnects; one that starts a new session is not sent the endpoint at all. Only a base station of your own organization can detach an endpoint over the air: a detach reported by another organization's base station leaves the endpoint attached and shows in its events as ignored.

## How Do I Decode an Endpoint's Uplinks with a Blueprint?

1. Under **Blueprints**, upload a blueprint for the device's manufacturer and model.
2. Open the endpoint and click **Assign Blueprint** under **Blueprint Configuration** (or the **Edit** icon).
3. In **Blueprint Configuration**, pick the manufacturer and the model, then click **Save Changes**.

The model's default blueprint decodes every uplink received from then on; earlier uplinks keep the decode status they were stored with. Each uplink in the endpoint's **Activity** tab shows its decoded values, or why it was not decoded, below its payload.

KiloCenter reads blueprints as the MIOTY Application Layer Specification 1.1.0 defines them:

- Component types are `int` and `uint` (up to 64 bits), `float` (16, 32 or 64 bits), `bool`, `string` and `binary`. The last `string` or `binary` can have the size `-1` and takes the rest of the payload.
- A component whose `condition` is not met takes no bits of the payload. The variable `size` in a condition is the payload size in bytes.
- `func` and `condition` use the values as they were sent, before any `func` is applied. `log` is the natural logarithm, the same as `ln`.
- `hidden` components are not shown, but functions, conditions and virtual values can use them.
- A value without a result, such as a division by zero, is left out.
- The payload must be exactly as long as the blueprint describes. A longer or shorter payload is reported as not decoded.
- A payload the blueprint marks as protected (`crypto` other than `0`) is decoded with the endpoint's application key, in every mode section 3 of the specification defines; the forward secrecy modes need an endpoint attached over the air. A payload whose application signature does not verify, or whose packet counter was already used, is reported as not decoded: `blueprint.error.network_counter_reused` for the modes that count with the network packet counter (`crypto` 1, 17, 33 and 49), `blueprint.error.application_counter_not_advanced` for the agnosticity modes (65 and 81). Base stations of other organizations relay your endpoints too, so a station that replays an old telegram gets no decoded values from it; the receptions of one telegram by several stations decode as usual. The payload is delivered unchanged either way, so your application center can decode it too.
- On a shared network, use the authenticity modes (`crypto` 17 and 49) or the agnosticity modes (65 and 81). The confidentiality-only modes (1 and 33) carry no signature, so a wrong key, whether a wrong application key or a forward secrecy chain that started at a different attach than the device's, cannot be detected and decodes into wrong values. The forward secrecy chain starts at the first over-the-air attach KiloCenter sees, so register the endpoint before its first attach. In the confidentiality-only modes a base station can also report a forged, very high packet counter and block the endpoint until it attaches again, and a pre-attached endpoint, which never attaches, until its key is provisioned again: another reason to use the signed modes on a shared network. In every mode, a base station can repeat the latest decoded telegram within the duplicate window, because the same telegram heard by several stations decodes at each of them; an older telegram is refused.
- A forward secrecy endpoint whose 24-bit attach counter wraps, and an agnosticity endpoint that restarts its application packet counter, are refused until you give the device a new application key: the specification never reuses either counter while the same application key is in use.

An uplink carries up to 245 bytes of payload.

When an administrator has turned on snapshot-only decoding for your tenant, an endpoint decodes only with the blueprint pinned to it. Registering an endpoint, or changing its model, then needs a model with a default blueprint, or a blueprint of that model chosen explicitly; see [Snapshot-only decoding](../04-Integrations/02-api.md#what-does-snapshot-only-decoding-change).

## Optional MIOTY Profile Fields (Enterprise Edition)

The MIOTY specification defines additional endpoint profile fields that control radio behavior. These fields are available in the Enterprise Edition:

| Field | Type | Description |
|-------|------|-------------|
| `dualChan` | Boolean | Dual channel mode |
| `repetition` | Boolean | Downlink repetition |
| `wideCarrOff` | Boolean | Wide carrier offset |
| `longBlkDist` | Boolean | Long downlink interblock distance |

In the Community Edition, these fields use default values and are managed automatically by KC-Core during the attach process.

## Carrier Offset (Device Metadata)

The **Carrier Offset (informational, Hz)** field under **Device Metadata** records a measured or datasheet carrier offset for your own reference. It is a whole number of Hz between -2147483648 and 2147483647, it is never sent to a base station, and it has no effect on reception. Clearing the field in **Edit** removes the recorded value.

The carrier offset range a base station tolerates is set by the `wideCarrOff` profile flag above (radio protocol specification §3.5.4), not by this field.

## Common Failures

| Symptom | Likely Cause |
|---------|-------------|
| "Invalid EUI" error | EUI is not exactly 16 hex characters |
| "Duplicate endpoint" error | An endpoint with this EUI already exists |
| Endpoint stays detached | It was created without Pre-Attachment and has not been attached or attached over the air |
| Uplinks not appearing | Network session key mismatch between endpoint hardware and KiloCenter |
