# Going back to an older version safely

A database can go back to an older schema version, but only to an exact version you name, and only when the
older version can keep everything the database holds. This page gives the order to follow and what the command
refuses.

## The command

```
migrate -command=down -to=<version>
migrate -command=down -steps=<n>
migrate -command=down-check -to=<version>
```

- `down-check` runs every check of `down` and changes nothing. A program that is older than these rules does not
  know it and stops with "Unknown command" before touching the database; run it first and run `down` only when it
  succeeds. Without it, an older program ignores `-to` for `down` and removes every migration.

- One of `-to` and `-steps` is required. Both together, neither, an unknown version, a version above the
  current one, or a database in a dirty migration state are refused before anything changes.
- `-steps` counts shipped versions, not file numbers; versions that were never shipped are skipped.
- A step that would remove every migration is refused.
- Asking for the version the database is already at does nothing and succeeds.
- `-command=up -to=<version>` follows the same rule: a version that is not shipped is refused.

## Refusal instead of loss

Each down script from version 201 on starts with a check (between `-- guard:begin` and `-- guard:end`), and `down-check` runs the same one. Before the first script runs, every check on the way
runs on a read-only transaction that is rolled back. If any check finds something the older version cannot
keep, the command stops with the version and the reason, and the database is untouched and clean. Each script
checks once more when its turn comes. That second check only finds something when a writer was still running
(step 4 below): the command then stops halfway, and the database stays marked as dirty.

Each refusal means the older version would lose or misread something. What to do about it:

| Version | Refuses when the database holds | What you do |
| --- | --- | --- |
| 208 | a number used under an application key, by a command or by a reading of an endpoint on the new rules, or an attempt to hand a command to a base station that is still open | Wait until open attempts end or take the commands back. Used numbers cannot be undone, and they stay recorded when the endpoint is removed: stay on this version |
| 207, 206 | nothing: the 207 index is only dropped, and the older version sends the station attachments again | Nothing to do |
| 205 | exact decoded text the older version cannot rebuild, or a reading identity still owed to a receiver | Let the receiver collect what is owed and check that nothing is waiting. Exact text cannot be rebuilt: stay on this version while such readings exist |
| 204 | an endpoint on the new rules, a reading waiting for its decision, an acknowledgment waiting for the result of its command, a base station answer for an operation that has not completed, or a used network packet number above the one the older version keeps | Wait until the decisions are made and the station operations complete. Endpoints and numbers that the older version does not hold cannot move back: stay on this version |
| 203 | a join that is still open | Let the open join finish or end |
| 202 | an endpoint that is not on the previous rules, an approval to move, or an erased application key | Take the endpoint back to the previous rules and remove the approval first, or stay on this version |
| 201 | stored packet counters or stored application session keys | These belong to the newer rules; stay on this version |

Joins and key changes of endpoints on the previous rules do not prevent a step back: the setup and session numbers they raise are rebuilt when the database moves forward again.

`down-check` is the complete answer. The device report shows the open work behind it per company: open joins,
unsettled transmissions, acknowledgments waiting for the result of their command, uncompleted station results, devices
with used network numbers above the older counter, protected commands sent and open attempts. It lists used application
numbers as one count for the whole database, because they outlive the endpoint and its company. It shows counts only, never
keys or readings.

## Order before a step back

1. Stop new readings: stop the base stations' connections to the service center, or scale the receiving
   service to zero.
2. Stop automatic migrations: take the migrate job out of the release so the new schema is not applied again.
3. Finish or take back open work: commands waiting, reserved, held by a station, being sent or uncertain. The
   device report lists them per device, including those at offline stations.
4. Stop every writer of the database: the service center, the identity service and any job.
5. Take a backup and check that it restores.
6. Run `migrate -command=down -to=<version>` with the program of the newer release, on the database.
7. Start the older release only after the command printed the version you asked for.
8. Match the listener to the release you go back to (next section).

If the command refuses before the first script, read the reason, undo what it names (for example finish the open work) and
run it again. Such a refusal never needs a repair.

If the command stops later, because it was interrupted or a writer was still running, the database is between two
versions and is marked as dirty; the device report says so in its first lines. Do not start any release on it and do not
clear the mark by hand: restore the backup of step 5 and begin again at step 1.

## Listener settings that belong to a release

The release at version 201 and later expects a PROXY protocol header first on a base station connection that comes from an address in its
`proxy_trusted_proxies` list; the release at version 192 does not read one and
expects the TLS handshake directly. Going back to 192 therefore needs both turned off together with the older
release: the load balancer in front of the station ports must stop sending the PROXY header, and
`proxy_trusted_proxies` must be removed from the service center configuration. If either stays on, every station
connection fails at the first bytes. Going forward again needs both turned back on.

## Check first on a copy

Run the same command against a restored copy of the backup before the real one. The test suite does the same
on synthetic data: it goes from the newest version down to 201 and down to 192, and each time either keeps
everything or refuses before the first change.
