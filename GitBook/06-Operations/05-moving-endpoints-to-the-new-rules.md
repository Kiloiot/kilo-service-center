# Moving endpoints to the new rules

After the update every endpoint that was already registered keeps working exactly as before: it follows the
*previous rules*. The *new rules* for keys, over-the-air joins, readings and commands apply to an endpoint only
after a system administrator approved it. Endpoints move one at a time.

## What the new rules change

| Area | Previous rules | New rules |
|---|---|---|
| Network key | an endpoint without a joined session is served with its stored key; one that is not pre-attached only by its own organization's base stations | a pre-attached endpoint is served with its permanent key, every other one only with the key of its last join |
| Join | takes effect when the base station is answered; a pre-attached endpoint joins only through a base station of its own organization | takes effect when the base station confirms it or a reading proves it |
| Rolling application key | the original key stays stored | the original key is erased after the first completed join |
| Reading without encryption and signature | delivered | delivered and marked, or withheld, as approved |
| Command | may be sent to a base station ahead of time | leaves after the next reading, encrypted and signed where the definition says so |

## Before the first switch

1. Make the [device report](04-device-report.md). It names every endpoint that needs a decision.
2. Make sure no older instance of the service center runs. An older version does not know the new state and must
   not be started again once the first endpoint moved. See [Going back to an older version safely](03-going-back-safely.md).

## The steps for one endpoint

The requests are in the gRPC interface (`kilocenter.api.v1`, service `CoreService`) and need the system
administrator role.

| Step | Request | What happens |
|---|---|---|
| Assess | `AssessEndpointActivation` | reports the present state and the findings; changes nothing |
| Approve | `StartEndpointDraining` | records your approval for exactly the setup and session number of the assessment; new commands wait from now on, and every connected base station is asked to give back the commands it holds |
| Switch | `ActivateEndpoint` | applies the approved correction and the new rules together, or neither, and names what is still open |
| Withdraw | `CancelEndpointDraining` | returns the endpoint to the previous rules; possible until the switch |

An approval that no longer fits, because the endpoint joined again or its keys changed, is refused: assess and
approve again. Repeating a step has no second effect. While an endpoint is draining, readings and results go on,
new commands are accepted and wait, and its keys and its way of joining cannot be edited.

## Findings

A blocking finding keeps the endpoint on the previous rules until it is settled.

| Code | Blocking | What to do |
|---|---|---|
| `send_only_without_permanent_key` | yes | the endpoint cannot join; approve with `corrected_pre_attach` true |
| `missing_join` | yes | the endpoint is served today without a join and would fall silent; let it join, or approve with `corrected_pre_attach` true |
| `rolling_key_without_join` | yes | a rolling application key needs a join; use a definition that fits a pre-attached endpoint |
| `rolling_and_fixed_key` | yes | split the definition: one endpoint uses one kind of application key |
| `unprotected_format` | yes | say in the approval whether unprotected data is delivered or withheld (`unprotected_policy`) |
| `station_downlink` | yes | a base station may still hold a command; wait for its result. A base station that is offline keeps this open; `base_stations` of the finding names it |
| `uncertain_transmission` | yes | wait for the result of a protected command |
| `open_reading` | yes | wait a moment and repeat the switch |
| `unknown_counters` | yes | wait for the next reading or a new join, so the packet counter is known |
| `unprotected_format_approved` | no | your decision about unprotected data |
| `no_application_key` | no | store the application key, otherwise protected readings stay withheld |
| `no_definition` | no | without a definition nothing proves that the data is protected |
| `commands_without_source` | no | an application center sent commands and nobody decided who protects them; they wait until you decide (see below) |
| `command_numbers_unknown` | no | commands were sent before the switch and the definition has a command format with its own counter, so the numbers they used are not known; name the last used number with `SetCommandSource`, or set a new application key, otherwise such commands wait (`counter_unproven`) |
| `packet_number_unproven` | no | the endpoint was heard and no signature vouches for its highest packet number. Readings up to that number are refused after the switch, so compare it with the latest readings; if it is far above them, let the endpoint join again, or give a pre-attached one a new network key, before the switch |
| `permanent_network_key` | no | the endpoint keeps one network key for life; `protocol.permanent_network_key_scope` says which base stations get it |

Correcting `pre_attach` only changes the record. An endpoint that really joins over the air must not be marked as
pre-attached: its base stations would then be given a key it does not use.

## Who protects the commands

Commands are protected by one party per application key. Commands queued through the page, the API or MQTT are
protected by KiloCenter. Commands of an application center are protected by KiloCenter only when you decide so;
without a decision they wait with the reason `source_unverified`. `SetCommandSource` (`CoreService`, same right as
editing the endpoint) records the decision for the endpoint's present application key:

| Field | Meaning |
|---|---|
| `source` | `KILOCENTER` or `APPLICATION_CENTER` |
| `ac_eui` | the application center; required for `APPLICATION_CENTER`, absent for `KILOCENTER` |
| `last_used_number` | the last downlink packet counter number used under this key; absent keeps the counter closed (`counter_unproven`) until a number is proven |

A number lower than the one already known is refused. A new application key starts with a clean counter and no
decision. Every change of the decision raises its revision, and commands queued under an earlier revision wait with
the reason `source_changed`; queue them again. A command protected by the application center itself stays
`source_unverified`: KiloCenter has no way yet to check that protection, so such commands are not sent.

On the new rules a command whose data is longer than its protection leaves room for (196 bytes in the signed
modes, 193 in the agnostic modes, 200 for data protected by the application center) is refused when it is queued.

## New endpoints

`protocol.new_endpoint_rules` decides the rules a newly registered endpoint starts on: `previous` (default) or
`active`. Change it only after the endpoints of this installation moved.

## After the switch

An endpoint cannot return to the previous rules. The endpoint shows why it waits, for example for its first join,
and whether its readings are protected. A command that waits shows its reason.

When a base station loses its session right after it was given a command, nobody can say whether it still sent it.
The command is then sent again, so the endpoint may carry it out twice.
