# Changes and rollback

Every modification made through the wizard — of a client configuration or of
metric metadata, from the UI or the [JSON API](../reference/json-api.md) — is a
**change**: it is planned, reviewed, applied as one unit, recorded, and can be
rolled back.

```mermaid
flowchart LR
  edit[Edit or action] --> plan[Plan:<br/>documents before/after]
  plan --> review[Review the diff,<br/>reason, reconfigure?]
  review -->|Apply| record[Record the change]
  record --> backup[Back up configurations]
  backup --> write[Write documents]
  write --> reconfigure[Reconfigure clients]
  reconfigure --> result[Result with<br/>reconfigure answers]
```

## Review

Saving an editor, a lifecycle action, a database assignment, restoring a
backup, deleting a client and every other write opens a dialog instead of
writing immediately. It shows

- the summary and what changes (for one document: operation and name),
- for each affected document the changed fields as a list: the field path,
  then `old → new`, `+ value` for added and `− value` for removed fields
  (removed values red, new values green). Strings are shown without quotes
  and flat objects as `key value · key value`; `interval_min` and
  `interval_max` (nanoseconds) are shown as exact durations, so a new
  database entry reads `interval_factor 10 · interval_max 4d15h6m40s ·
  interval_min 6m40s · mode RW`. Deeper values stay JSON. With more than three documents the fields are folded,
  and the documents are listed above,
- metrics that are skipped and why (for example *historic metrics cannot be
  deleted*),
- warnings, for example when a rollback discards later changes,
- an optional **reason**, stored with the change,
- one checkbox per client to **reconfigure afterwards**; it is preselected when
  the form asked for it (*Reconfigure afterwards*, *Save & reconfigure*) and for
  rollbacks.

Reason, reconfigure choices, *Cancel* and *Apply* stay at the bottom of the
dialog while its content scrolls. *Apply* writes, *Cancel* (or <kbd>Esc</kbd>,
or × in the header) discards the plan. A planned change
stays applicable for one hour and can be applied once. If nothing would change,
the dialog says so and shows the reasons for skipped metrics.

*Reconfigure* without editing is recorded as a change without documents.

## Applying

Applying a change

1. checks that every document still has the revision it had when the change
   was planned; otherwise nothing is written (*changed since this change was
   planned*),
2. writes the change record to the CouchDB database `wizard_changes` — if that
   fails, nothing is written,
3. backs up every configuration it replaces into `config_backup` (format of
   the legacy wizard plus `x-wizard-change: <change id>`) — if that fails,
   nothing is written and the change is recorded as `failed`,
4. writes the documents in order; a failing write stops the change, which is
   recorded as `failed` with the result of each document. A configuration
   keeps the key order of its stored revision (new keys follow, sorted):
   clients may depend on it, e.g. the BACnet source applies its name
   substitutions in that order,
5. reconfigures the selected clients in parallel (20 s timeout each) and
   records each answer,
6. updates the record to `applied`.

After applying, the review closes and the destination page refreshes. A
result above the page shows what happened and links the change record; it
stays visible until dismissed:

- *Saved.* when documents were written and every selected client took the
  new configuration over,
- per reconfigured client ✓ or ✗ with the error (for example a timeout when
  the client is not running),
- a warning (yellow) when documents were written but a client did not take
  them over: it keeps running with its previous configuration,
- *Not reconfigured: …* for clients whose configuration was written without
  reconfiguring them,
- no *Saved.* for a plain *Reconfigure*, which writes nothing.

The result disappears when its change record is opened, which shows the same.
Clients that did not answer the last [discovery](clients.md#discovery) are
not preselected for reconfiguring in the review: their checkbox says that the
reconfigure would probably time out (after 20 seconds). The *Reconfigure*
button of such a client asks before it starts.

HTTP metric edits also report whether the expected declaration was observed.

## Change records

**Changes** in the navigation lists all changes, newest first, with time, user,
summary, reason, status and reconfigure results. The status shown combines
the record's `status` with the reconfigure answers: *applied*, *saved,
reconfigure failed* (documents written, a client did not take them over),
*reconfigured* or *reconfigure failed* (a plain reconfigure without
documents), *failed* or *applying*. The [filter bar](overview.md#filter-bar)
searches summary, reason, user and document names, and the tabs *All / With
problems* show the changes that did not end ok; both look at the newest 200
changes. Client and source pages show the changes of their configuration;
*All changes of …* opens the list filtered to that client, shown as a chip. A change page shows all details, including
the before/after diff of every document.

| Field | Content |
| --- | --- |
| `kind` | `edit-config`, `create-client`, `delete-client`, `restore`, `reconfigure`, `lifecycle`, `metadata` (historical), `source-metadata`, `database`, `combinator`, `rule` (historical, rules were removed), `rollback` |
| `summary`, `reason` | what and why |
| `user` | see [Security](../operations/security.md#users) |
| `time` | RFC 3339 with nanoseconds |
| `status` | `applying`, `applied` or `failed` (with `error`) |
| `documents` | `db`, `id`, `before`, `after` (`null` = absent) and `result` per document |
| `skipped` | metric → reason |
| `reconfigure` | `token`, `ok`, `error`, `time` per client |
| `metadata_checks` | optional source-definition checks: `metric`, `source`, `expected`, `observed`, `status` (`not_requested`, `reconfigure_failed`, `pending`, `observed`), optional `error` |
| `rollback_of` | the change a rollback reverts |

Discovery answers, health-scan issues and dismissing issues are runtime data
in the wizard's own SQLite file and are not recorded as changes. Deleting a
client records the deleted configuration; its discovery answer is dropped
without a record.

## Rollback

*Roll back* on the page of an applied change that wrote documents (not on a
plain reconfigure) plans a new change that restores every document
the change wrote to its content before the change — including deleting
documents the change created and recreating documents it deleted. If a
configuration was changed again afterwards, the dialog warns that those later
changes are discarded too. Metadata documents, which the manager and sources
keep writing, are reverted field by field: only the fields the change touched
get their old value back, other fields (for example `historic`) stay. Recreating a deleted document uses its CouchDB tombstone
revision, which is also checked for concurrent changes. Integer values retain
their exact precision in plans, backups and rollback records. Reconfiguring the affected clients is preselected.

## Backups

The backups of a configuration are listed on its client or source page;
*Inspect* shows the current configuration and the backup side by side, and
*Restore* plans a change back to the backup. Backups are never deleted by the
wizard. Backups written by the legacy wizard have the same format and can be
restored too.

## Concurrent edits

- **Content hash.** Editors embed a SHA-256 hash of what they loaded (the
  whole configuration for the raw editors, the item for item editors, the
  entry for combined metrics). Planning a change compares it with the stored
  content: *changed since it was loaded; reload before saving*.
- **Revision check.** Between review and apply, a change by someone else makes
  *Apply* fail (step 1 above).

Actions that modify the current state instead of replacing it (lifecycle,
database assignment, adding items) need no hash; their diff shows exactly what
they change.
