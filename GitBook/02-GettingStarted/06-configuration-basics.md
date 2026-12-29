# Configuration Basics

## Goal

Understand and verify baseline runtime configuration for a local deployment.

## Configuration Files

- `config/config.docker.yaml` -- KC-Core configuration (container mode)
- `KC-Core/config.yaml` -- KC-Core configuration (source dev mode)
- `KC-Gateway/config.yaml` -- KC-Gateway configuration (source dev mode)
- `docker-compose.yml` -- service definitions and port mappings

## Container Mode Defaults

In container mode, KC-Core reads `config/config.docker.yaml`. All service addresses use Docker service DNS names (e.g., `postgres`, `redis`, `mosquitto`). Environment variables in `.env` override the compose defaults.

## Source Dev Mode Defaults

`start-dev.sh` exports environment variables and auto-detects the PostgreSQL port:

- If Docker container `kilocenter-postgres` is running, it uses port `5433`.
- Otherwise, it falls back to `5432` for a host-local PostgreSQL.

## Settings to Verify Before Testing

- **Database**: host, port, credentials (default: `localhost:5433`, user `kilocenter`, password `changeme`)
- **KC-Core health**: port `8086`
- **KC-Gateway gRPC-web**: port `9090` (the documented browser ingress; KC-Core's own gRPC-web multiplexing is off by default and is enabled with `grpc.web.enabled: true` only when a deployment talks to KC-Core directly)
- **KC-Gateway health**: port `8087`
- **BSSCI**: port `5000` in `config/config.docker.yaml`, `5005` in `KC-Core/config.yaml`, TLS certificate paths
- **SCACI**: port `5001`, TLS certificate paths
- **MQTT**: broker host, port, and credentials
- **Dashboard service status**: the rows follow the `general`, `protocol`, `grpc`, `identity` and `mqtt` settings automatically; `status.timeout` is the only status setting

## What Is the Platform Tenant?

`general.tenant_id` (default `1`) names the platform tenant. KiloCenter files
operator and audit events that belong to the whole installation under it:
users being created, changed or deleted, organizations and API keys being
deleted, and server certificates being generated or renewed. Every edition
requires a value greater than zero and refuses to start without one.

Treat the platform tenant as reserved for these events. Only administrators
can read them, and members of an organization that shares the tenant see only
the event categories their roles cover. See
[User Roles and Permissions](../05-Security/04-users-and-roles.md).

## TLS Certificate Paths

BSSCI and SCACI TLS certificate paths are configured under the `protocol` section in `KC-Core/config.yaml` (source dev) or `config/config.docker.yaml` (container):

```yaml
protocol:
  bsci_tls:
    enabled: true
    cert_file: "certificates/server.crt"
    key_file: "certificates/server.key"
    ca_file: "certificates/ca.crt"
    min_version: "1.2"
  scaci_tls:
    enabled: true
    cert_file: "certificates/server.crt"
    key_file: "certificates/server.key"
    ca_file: "certificates/ca.crt"
    min_version: "1.3"
```

Paths in the source dev config are relative to the KC-Core working directory. Container config uses absolute paths (`/app/certificates/`).

- **Docker Compose:** Server certificates are generated automatically on first `docker compose up`. See [Docker Compose Installation](03-installation-docker-compose.md).
- **Linux Host:** Generate server certificates manually with `KC-Core/certgen` before starting KC-Core. See [Linux Host Installation](04-installation-linux-host.md).

## Downlink Lifetime

A downlink waits in the service center queue until the endpoint opens a downlink window. `protocol.downlink_expiry` bounds that wait:

```yaml
protocol:
  downlink_expiry:
    lifetime: "24h"        # how long a queued downlink waits for a window
    sweep_interval: "5s"   # how often overdue downlinks are expired
    batch_size: 100        # downlinks expired per statement
    revoke_not_held_codes: [2]  # dlDataRev refusal codes meaning "not held"
```

A downlink still waiting in the service center queue when `lifetime` has passed, or when the `expiresAt` of the MQTT command that queued it has passed, is never sent. It is marked expired and reported as `expired` to the Application Center that queued it (`dlDataRes`), on the MQTT `downlink_result` topic, and in the downlink results.

A downlink a base station already holds at that moment is not reported yet: only the station knows whether it transmitted it. KiloCenter asks the station to drop it (`dlDataRev`) and shows it as **Revoking**. It ends `expired` when the station confirms the revoke, answers that it does not hold the downlink, or reconnects with a new session that discarded it. When the station reports first that it transmitted the downlink, the result is `sent`. A connected station that has not settled the downlink is asked again once per `sweep_interval`, never while its previous `dlDataRev` still awaits an answer; a station that is offline is asked again when it reconnects. Time passing alone never ends a downlink a connected station holds.

Deleting a base station ends every downlink it held, queued, reserved or **Revoking**, as `expired` at once, whatever its deadline; none returns to the queue. A deleted station that is still powered may still transmit them, so power it off or let its queue empty before you delete it. If the deletion cannot end them, for example because the database was unavailable, the next sweep does.

A station refuses the revoke of a downlink it does not hold with a BSSCI error, whose POSIX code the specification leaves to the manufacturer. `revoke_not_held_codes` lists the codes your stations use for that answer (default `[2]`, ENOENT). Any other refusal, such as an unsupported operation, proves nothing about the downlink, which stays **Revoking** until the station reports a result, answers with a "not held" code or reconnects; a station that keeps refusing with another code keeps it **Revoking** and is asked again each `sweep_interval`. If your stations answer "not held" with another code, add the codes they use; only add a code that your stations use for "not held" alone. The same rule applies to revokes an operator or Application Center requests.

In the Helm chart the keys are `kcCore.config.protocol.downlinkExpiry.lifetime`, `sweepInterval`, `batchSize` and `revokeNotHeldCodes`.

## Station and Traffic Limits

Both limits are off by default: KiloCenter counts and refuses nothing until you set a number.

`general.station_limit_per_company` is the most base stations one company may register (environment variable `KILOCENTER_GENERAL_STATION_LIMIT_PER_COMPANY`). `0` means no limit. Registering a station beyond the limit is refused with "Station limit reached"; the Base Stations page shows how many stations the company holds and the limit (for example "3 base stations of 10"). A company that already holds more stations than a newly set limit keeps all of them and can register no more until it is below the limit again. Two stations registered at the same moment cannot both take the last free place.

`protocol.traffic_limit` budgets, per base station, the operations a station opens, in three classes: `uplink` (uplink data), `attach` (attach and detach) and `report` (ping, downlink results and downlink reception reports). Each class has `per_second` (how fast a station's budget refills) and `burst` (how many operations it may send at once):

```yaml
protocol:
  traffic_limit:
    enforce: false     # true refuses operations over budget; false only counts them
    uplink:
      per_second: 0    # 0 sets no threshold for the class
      burst: 0
    attach:
      per_second: 0
      burst: 0
    report:
      per_second: 0
      burst: 0
```

A class with `per_second` above 0 needs a `burst` of at least 1. While `enforce` is false nothing is refused: the metric `kilocenter_station_frames_total{class,outcome}` counts operations as `admitted`, or `would_refuse` when they exceeded the budget, so you can see what enforcement would refuse before you switch it on. With `enforce` true, an operation over budget is answered with a BSSCI error (POSIX `EAGAIN`) that the station acknowledges as usual, and the connection stays open. The operation is not handled: a refused uplink (`ulData`) is not stored, so that reading is lost unless the station sends it again. Check `would_refuse` before switching `enforce` on. Acknowledgments, completions and errors of operations that are already open are never counted or refused, so the station and the service center never disagree about which operations are open. The environment variables follow the keys, for example `KILOCENTER_PROTOCOL_TRAFFIC_LIMIT_UPLINK_PER_SECOND`.

In the Helm chart the keys are `kcCore.config.stationLimitPerCompany` and `kcCore.config.protocol.trafficLimit`.

## Application Center Session Resumption

When an Application Center loses its SCACI connection, its session stays resumable. Every uplink (`ulData`), endpoint status (`epStat`) and result of a downlink it queued (`dlDataRes`) produced while it is disconnected is kept for that session and sent when the Application Center resumes it (`snResume` true), before anything new, with operation IDs that continue from before the loss. This also holds across a KC-Core restart. An Application Center that starts a new session instead receives none of it.

An Application Center is its `acEui` within its organization. Application Centers of two organizations that use the same `acEui` each keep their own session: neither replaces or resumes the other's, and each receives only the results of the downlinks it queued.

`protocol.scaci_resume_max_pending_operations` bounds what a disconnected session holds:

```yaml
protocol:
  scaci_resume_max_pending_operations: 10000
```

When a session already holds that many operations, the next one ends its resumability: the service center discards the session, and the Application Center starts a new session when it reconnects. Uplinks and downlink results remain available through MQTT and the API. In the Helm chart the key is `kcCore.config.scaci.resumeMaxPendingOperations`.

## Which Base Stations Get a Pre-Attached Endpoint's Permanent Key

On the new endpoint rules (`protocol.new_endpoint_rules: active`), a pre-attached endpoint is sent to base stations with its permanent network key. `protocol.permanent_network_key_scope` says which base stations get it:

```yaml
protocol:
  permanent_network_key_scope: all_stations   # or owner_stations
```

- `all_stations` (default): every connected base station, whichever company owns it.
- `owner_stations`: only the base stations of the company that owns the endpoint. A base station of another company is not sent it, and one that already holds it is sent a detach at its next synchronization.

A change takes effect at each base station's next synchronization, which runs whenever the station connects. After updating KiloCenter, every base station that reconnects with its previous session is sent all its endpoint attachments once, and commands it held for those endpoints wait and are sent again once. The previous rules are not affected by this setting, and an application key is never sent to a base station.

## Default Credentials

These defaults exist for local development convenience. Change them for any non-local deployment:

- PostgreSQL: user `kilocenter`, password `changeme`
- MQTT broker: user `admin`, password `KiloCenter`
- AVA base station factory login: `ubuntu` / `123456`

## MQTT Integration

MQTT is **disabled by default** in `KC-Core/config.yaml`:

```yaml
mqtt:
  enabled: false
  host: "localhost"
  port: 1883
  username: "admin"
  password: "KiloCenter"
```

To enable MQTT, set `enabled: true` and restart KC-Core. The Mosquitto broker must be running (it is included in the Docker Compose stack). See [MQTT First Steps](../04-Integrations/03-mqtt-first-steps.md) for integration details.

## Validation Checklist

- KC-Core starts without errors and `/health` responds on port `8086`
- KC-Identity starts and `/health` responds on port `8088`
- KC-Gateway starts and `/health` responds on port `8087`
- **Container mode**: KC-Web loads at `http://localhost/`
- **Source dev mode**: KC-Web loads at `http://localhost:5173`
- KC-Web can reach KC-Gateway on port `9090` (gRPC-web requests succeed in browser console)
