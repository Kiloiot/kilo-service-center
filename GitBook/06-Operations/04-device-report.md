# Device report before moving to the new rules

The `mioty-report` program turns an export of the database into a private report about every mioty device:
direction, formats and their protection, whether a key is stored, session and setup numbers, contradictions,
open commands, counter history, traffic, and what has to be decided before a device moves. It never connects
to a database and never sees key bytes, check values or readings.

## Make the export

The export is one read-only transaction at repeatable-read isolation. It counts and classifies; it selects no
key, no check value and no reading content.

```
mioty-report -print-export-sql > export.sql
psql "$DATABASE_URL" -X -q -A -t -v ON_ERROR_STOP=1 -f export.sql > export.jsonl
```

The file holds one JSON object per line, starting with a header line that carries the format version and ending
with an end line that counts every kind of line. A table or column the database does not have is written as not
available. Tables of later schema versions are counted but their contents are not classified.

## Make the report

```
mioty-report -export export.jsonl -out ./report
```

Two files are written, both readable by their owner only: `mioty-report.txt` (summary first, then devices
grouped by what has to be decided, the dry run of corrections, stations, application centers and what would keep the older version from stepping back (counts only) per company,
what the export could not answer) and `mioty-report.json` for tools. Do not upload them.

A device that the older rules serve today but the new rules would not is named in its own line, "would fall silent with the switch: no over-the-air join on record", counted in the summary and listed under what has to be decided. It is a device that joins over the air, is attached, and has no joined session with a key. The dry run of the correction to pre-attached shows the reason gone. The export reads only whether such a session exists, never its key.

A device that nothing blocks is listed as "Ready to move, nothing to decide", or as "Ready to move, read the notes first" when the report still has something to say about it, for example a missing application key: its encrypted readings stay unopened after the move as well.

A counter history is "proven empty" only when no message of the device is stored in any form, archived ones and copies included.

Exit codes: 0 done; 1 refused (unknown export format version, unreadable file); 3 export incomplete, either the
end line is missing or its counts disagree, or a device's definition could not be looked up.

## What the dry run shows

For a record that says a device joins over the air while a permanent network key is stored, the report shows
the change that would mark the device as using its permanent key, and the findings before and after. A device
that has attached over the air proves the record right, so no correction is offered. Nothing is written.
