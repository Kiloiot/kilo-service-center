# Security Basics

## Goal

Review the [installation safety notice](02-installation-safety.md) before starting a deployment. This page explains the existing mechanisms; it does not certify the default examples as production-safe.

## Default Credentials

Local development includes convenience credentials that must be changed for any shared or production environment:

| Service | Default | Notes |
|---------|---------|-------|
| PostgreSQL | user `kilocenter`, password `changeme` | Change in `config.yaml` and Docker Compose |
| MQTT broker | user `admin`, password `KiloCenter` | Change in Mosquitto config and `config.yaml` |

## TLS for Base Station and Application Center Communication

BSSCI requires TLS 1.2 or higher. SCACI requires TLS 1.3 or higher. These statements apply to the BSSCI and SCACI listeners. They do not establish encryption for internal gRPC, database, cache or web traffic.

### CA Trust Model

KiloCenter uses a self-signed Certificate Authority (CA) to issue all certificates:

| Certificate | Purpose | Default Validity | Location |
|-------------|---------|-----------------|----------|
| CA certificate | Root of trust; distributed to base stations | 20 years | `certificates/ca.crt` |
| CA private key | Signs server and client certificates | -- | `certificates/ca.key` |
| Server certificate | KC-Core BSSCI/SCACI TLS listeners | 1 year | `certificates/server.crt` |
| Server private key | TLS handshake | -- | `certificates/server.key` |
| Client certificate | Per-base-station mutual TLS | 1 year | Generated on demand |

Base stations trust the **CA certificate**, not individual server certificates. This means server certificates can be renewed without touching base stations, as long as the same CA signs them.

A base station's client certificate is bound to that station in every edition. A certificate whose common name is a station EUI (`70-B3-D5-9C-D0-00-09-E6`) connects only as that station. The service center pins the fingerprint of the certificate it issued for a station, or, for a station registered without one, of the first certificate that names it; a later certificate with another fingerprint is refused as if the station were not registered. Replacing a station's certificate therefore means issuing the new one through KiloCenter, which stores its fingerprint.

If you regenerate the CA, all existing server and client certificates become invalid and must be reissued. Back up `ca.key` securely.

### Generating Certificates

#### Docker Compose Deployments

Server certificates are generated automatically on first `docker compose up`.
To use a custom hostname, set `KILOCENTER_TLS_SERVER_NAME` in `.env` before the first start.

For a later hostname change, follow [certificate-only renewal](03-certificate-renewal.md). Do not delete data volumes or regenerate the CA for a routine server renewal.

#### Linux-Host Deployments

Build the certificate generator and create certificates before starting KC-Core:

```bash
go build -o KC-Core/certgen KC-Core/cmd/certgen/main.go
KC-Core/certgen -dir KC-Core/certificates -days 365 -server your-hostname.example.com
```

Renew server certificate only (CA already exists):

```bash
KC-Core/certgen -dir KC-Core/certificates -days 365 -server your-hostname.example.com -server-only
```

#### Client Certificate Generation

**Docker Compose:**

```bash
docker compose run --rm --no-deps --entrypoint certgen certgen \
    -dir /app/certificates -client-only -client 70-B3-D5-9C-D0-00-09-E6
```

**Linux Host:**

```bash
KC-Core/certgen -dir KC-Core/certificates -client-only -client 70-B3-D5-9C-D0-00-09-E6
```

#### certgen Reference

| Flag | Default | Description |
|------|---------|-------------|
| `-dir` | `certs` | Output directory for certificate files |
| `-server` | `localhost` | Server hostname (used as CN and SAN) |
| `-days` | `365` | Server/client certificate validity in days |
| `-ca-years` | `20` | CA certificate validity in years |
| `-ca-only` | `false` | Generate only the CA certificate |
| `-server-only` | `false` | Generate only the server certificate (CA must already exist) |
| `-client-only` | `false` | Generate only a client certificate (CA must already exist) |
| `-client` | (empty) | Client name for client certificate (e.g., base station EUI) |
| `-ca-cert` | `<dir>/ca.crt` | CA certificate file, written with the CA and read by `-server-only` and `-client-only` |
| `-ca-key` | `<dir>/ca.key` | CA private key file, read in place; it is never copied into the output directory |

### Certificate Rotation

**Docker Compose:** Follow [certificate-only renewal](03-certificate-renewal.md), including the backup, verification and failure steps.

**Linux Host:** Renew the server certificate:

```bash
KC-Core/certgen -dir KC-Core/certificates -days 365 -server your-hostname.example.com -server-only
```

Then restart KC-Core.

**Via GUI** (post-install renewal):

1. Open KC-Web and navigate to **Certificates**.
2. Click **Renew Server Certificates** and confirm.
3. Restart KC-Core to load the new certificates.

**After rotation:**

1. Restart KC-Core to load the new certificates.
2. Verify base station reconnections succeed.
3. If the CA was changed, redistribute `ca.crt` to all base stations.

### Certificate Configuration

KC-Core loads certificates from paths configured in `config.yaml` (source dev) or `config/config.docker.yaml` (container):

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

Paths in source dev mode are relative to the KC-Core working directory. KC-Core will fail to start if these files are missing.

## Network Exposure

Limit which ports are accessible from outside your local network:

| Port | Service | Exposure Recommendation |
|------|---------|------------------------|
| 5000 | BSSCI | Only base station networks |
| 5001 | SCACI | Only application center hosts |
| 9090 | KC-Gateway (gRPC-web) | Operator and API consumer networks |
| 80   | KC-Web (container) | Operator networks only |
| 50051 | KC-Core internal gRPC | Loopback only, never expose externally |
| 5433 | PostgreSQL | Loopback only |
| 6379 | Redis | Loopback only |
| 1883 | MQTT | Only MQTT consumer networks |

### Connections before their connect completes

The BSSCI and SCACI ports must accept any TCP connection, because a base station or
Application Center proves who it is only during the TLS handshake. Someone who can reach the
port can therefore open connections that never finish TLS. KiloCenter bounds what such
connections cost:

- `protocol.tls_handshake_timeout` (default 10000 ms) closes a connection that has not
  completed its TLS handshake in time.
- `protocol.connection_establishment_timeout` (default 30000 ms) then closes a connection that
  has completed TLS but not its connect operation (BSSCI and SCACI §3.3: the peer sends `con`
  immediately after the connection is established).
- `protocol.max_pending_connections` (default 512 per listener) bounds the connections in either
  stage, and `protocol.max_pending_per_source` (default 16) bounds those of one client address;
  an IPv6 client counts per /64. A new connection is always accepted: one over its address's share
  closes that address's oldest connection, and a full table closes the oldest connection of the
  address holding the most, whether it is still in its TLS handshake or already awaiting its
  connect.
- Behind a load balancer every connection comes from the balancer's address, so the per-address
  share needs the client's address. `protocol.proxy_trusted_proxies` lists the CIDRs the balancer
  connects from; a connection from them must open with a PROXY protocol header (v1 or v2) naming
  the client, and is counted under that client. One without it is closed, so a client that reaches the service center over the balancer's network
  cannot name a client of its own. Set the list in the same change that turns on the balancer's
  PROXY setting, and remove both together. A malformed header closes the connection. The list is empty by default: no header is read, and none is accepted
  from anywhere else.
- A connection that completes TLS closes the connections of the same client certificate that have
  awaited their connect for longer than `protocol.tls_handshake_timeout`: a live peer sends `con`
  at once, so a station that reconnects does not leave its abandoned attempt holding a slot.
  Stations that share one certificate and connect within that time keep their connections. A
  certificate is identified by the SHA-256 fingerprint of its leaf, the same fingerprint the base
  station registry stores.
- Before it reads `con`, KC-Core closes a base station connection whose client certificate names a
  station that is not registered, or names a station whose current certificate is a different one
  (it was replaced or regenerated). This holds in every edition. Certificates on the denied
  fingerprint list are refused during the TLS handshake already.
- Closed and timed-out connections are logged once when they start and then once a minute with a
  count, so a flood does not flood the log.

A closed connection loses no message: both specifications have the peer reestablish a lost
connection.

**Why the oldest of the busiest address goes.** A base station completes TLS and its connect in
well under a second: about 16 ms on a local network and about half a second over a link with
100 ms of delay each way. One host that opens connections it never completes fills only its own
share, and pushes out only its own connections; a station from another address keeps its slot. A
flood from many addresses empties the busiest one first, and a connecting station is always among
the youngest connections of its own address. A connection that completed TLS gets no precedence: every tenant can register a base
station and download its certificate, so a completed handshake proves little.

**Limits.**

- One address alone can no longer keep a station of another address out. Many addresses can: a
  station can be kept out by more than `max_pending_connections` connections from more addresses
  than the table has slots, during its handshake: about 1000 connections per second at the
  defaults (512 slots, half a second per station). In tests, 20 stations with half-second handshakes all connected while 512
  certificate holders kept the table full of idle connections and reopened every closed one at
  about 470 per second, and 30 stations sharing one certificate all connected during a flood of
  300 stalled handshakes per second. Above about 1000 per second a station's connection can be
  closed before it completes, whether the flood completes TLS or not. KiloCenter cannot tell such
  connections from stations before TLS; limit the connection rate per source before KiloCenter
  (firewall, load balancer or cloud network rate limit).
- Every connection an attacker opens costs a TLS handshake of CPU time (about 15 ms with RSA-4096
  keys), so the same per-source rate limit also bounds that cost.
- KC-Gateway limits how often one client address can have a new base station certificate signed
  (`gateway.rate_limit.classes.certificate`, default 5 per minute, burst 3), which slows a tenant
  that collects certificates to hold connections. The limit is per address: an attacker with many
  addresses multiplies it.
- An attacker who holds a station's own certificate can displace that station's pending
  connection; keep station private keys as secret as any other credential. Replacing or
  regenerating a station's certificate makes the old one useless at once.
- A certificate that names no base station, such as an organization certificate, is checked
  when the connect names the station, not before.
- `protocol.connection_establishment_timeout` (default 30 s) stays as it is: the specifications
  say the peer sends `con` immediately after the connection is established (BSSCI and SCACI §3.3)
  but give no time limit, and the timeout also covers the rest of the connect up to `conCmp`.
- On Kubernetes, give the LoadBalancer Service exposing BSSCI and SCACI
  `externalTrafficPolicy: Local` so the logs show the real source addresses.

## What do tenants see of each other's base stations?

Every tenant's base stations form one radio network: a base station receives the uplinks of every
endpoint in range, whoever registered the station, and the endpoint's owner receives them. An
endpoint's owner never learns which of another tenant's base stations served it, nor how many there
are. System administrators see every base station.

- **Receptions keep their radio values.** Receptions by other tenants' base stations appear as one
  unnamed reception with the strongest signal (its `snr`, `rssi` and subpackets) of them, so the
  number of such stations stays hidden. Your own stations' receptions are listed as they are. When
  another tenant's station received an uplink first and one of your own stations received it too,
  the uplink is reported with your station's strongest reception. The `duplicate` flag and its
  filter are true only when you see more than one reception, so two receptions by other tenants'
  stations read as one, and the `op_id` of another tenant's station is left empty.
- **KC-Web and the API** leave another tenant's base station unnamed (an empty `bs_eui`) in
  messages and their exports, the downlink queue and downlink results, DL RX status, an endpoint's
  serving base station, and events. Base station counts (dashboard, analytics, statistics, endpoint
  statistics) and signal quality per base station include only your own stations, and attach or
  detach events do not count the base stations they are sent to.
- **Filters and search.** A filter on a base station EUI that is not yours finds nothing, exactly
  like an EUI no station has. Searching messages does not match base station EUIs.
- **MQTT** leaves `bsEui` out for such a station on `event/up` (at the top level and in
  `baseStations`), `event/attach`, `event/detach` and `event/downlink_result`.
- **SCACI** requires a base station EUI in every `ulData` reception and in a `sent` `dlDataRes`,
  so another tenant's station is named `FFFFFFFFFFFFFFFF` there. Its group bit marks it as the EUI
  of no single station, and no base station can be registered or renamed to it.

## Hardening Checklist

- [ ] Rotate all default credentials listed above
- [ ] Restrict network access to management ports (50051, 5433, 6379)
- [ ] Store certificate private keys with restricted file permissions
- [ ] Enable audit-level logging in production environments
- [ ] Review `config.yaml` for any remaining development defaults

## Authentication and edition boundaries

The current Community Edition Docker configuration enables local sign-in in KC-Identity and token
validation in KC-Gateway. Do not disable authentication to make an integration work. Use the gateway
for external API access and keep internal service ports private.

The Enterprise Edition has additional organisation and commercial features. Their availability does
not mean that Community Edition has no authentication, or prove that every Community Edition route
has been independently checked. The existing bootstrap, signing-key and deployment-default issues
remain subject to the installation safety notice.

## Sign-in protection

Password guessing is limited in two places:

- **KC-Gateway** limits how often one client address calls the sign-in, password and SSO methods
  (`gateway.rate_limit.classes.credential`, default 20 per minute, burst 10).
- **KC-Identity** counts wrong passwords per account:
  - `auth.login_lockout.max_failures` (default 5) wrong passwords from one client address within
    `auth.login_lockout.window` (default 15 minutes) lock that address out of that account. Other
    addresses, the owner's included, are not locked.
  - `auth.login_lockout.account_max_failures` (default 50) wrong passwords from all addresses
    together within the window stop every address the account does not know. An address is known
    for `auth.login_lockout.known_client_ttl` (default 30 days) after a successful sign-in from it,
    and a known address keeps signing in during an attack spread over many addresses.
  - A successful sign-in clears only the attempts of the address it came from.
  - A user who changes their own password must enter the current one, and a wrong current password
    counts as a failed sign-in from that address under the same limits.
  - A password change, by the user or by an administrator who sets a new password, clears every
    attempt and every known address of the account: whoever signed in with the old password is an
    unknown address afterwards.

An IPv6 client counts by its /64 network. With Redis turned on (`redis.enabled: true`, or OIDC or
OAuth2 enabled) the counters are shared by every KC-Identity instance. Without it each instance
keeps them in memory for at most 10,000 accounts, so a restart forgets them and a flood of attempts
on other addresses can push an account's count out: turn Redis on for any installation reachable
from the internet. The Docker Compose installation does.
While Redis does not answer, sign-in is refused rather than allowed without counting.

**Limits.** An attacker behind the same address as the owner (one office NAT) locks the owner too.
During an attack spread over many addresses, an owner on an address they never signed in from
(or not within `known_client_ttl`) cannot sign in until the window ends, or until an
administrator sets a new password; that reset also clears the account's known addresses, so the
owner's other devices count as unknown until they sign in again. The limits hold only
if the gateway sees the real client address: behind a reverse proxy or ingress, set
`gateway.rate_limit.trusted_proxies` to the proxies' addresses (on Kubernetes, the cluster pod
CIDR), or every browser counts as the proxy's single address. Behind Cloudflare, set
`gateway.rate_limit.cloudflare_proxies` to Cloudflare's published ranges instead of trusting them: a
request received from a Cloudflare address counts under its `CF-Connecting-IP`, which Cloudflare
sets and a client, a Worker included, cannot choose.
