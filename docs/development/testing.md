# Testing

```bash
go test ./...
go vet ./...
for script in web/live.js web/combinator.js web/topology.js web/ui.js web/workspace.js; do node --check "$script"; done
node tests/combinator.test.cjs
node tests/workspace.test.cjs
scripts/update-vendor.sh --verify   # vendored libraries match SHA256SUMS
```

The unit tests need no running services. They cover:

| Test file | Covers |
| --- | --- |
| `catalog_test.go` | catalog query parsing and URLs, history, flag and name matching, manager arguments for facets, legacy manager answers, taxonomy tags |
| `changes_test.go` | diff, pending plans, applying with record and backup, conflicts, failing backup or record, lifecycle guards, rollback including CouchDB tombstones, client deletion (forgets the discovery answer, leaves the legacy `clients` database alone), basic auth and user names (with an in-memory CouchDB) |
| `health_test.go` | issue database (file reopen, replace, remove), discovery answers and round in the same file, issue history, metadata and client checks (with a RabbitMQ API stub), combinator checks (with a gombinator stub), allowed age, issue filters, Prometheus output, codex links |
| `taxonomy_test.go` | similar values, the no-value filter, taxonomy field names |
| `couch_test.go` | `_all_docs` listing, design documents, `stripCouch`, document ID escaping, exact large integers in edits, backups and change records |
| `service_test.go` | RabbitMQ bindings URL, queue-to-token mapping |
| `jobs_test.go` | job completion and failure |
| `workshop_test.go` | duration parsing, interval validation, valid and invalid combinator expressions, keeping entry fields and metadata, evaluating and building expressions |
| `websocket_test.go` | handshake accept key, header tokens |
| `ui_test.go` | rendering of every template, topology graph data, edge and node building with rates, backup ownership |
| `client_workflow_test.go` | client token validation |
| `source_definition_test.go` | HTTP mapping, grouped/ambiguous rejection, source and config conflicts, config-only writes and backups, declaration status, editor/review route and safe catalog return URLs |
| `source_workflow_test.go` | LMGD metric choices for `cycle` and `gapless` |
| `plugins_test.go`, `plugins_more_test.go` | plugin choice, BACnet/HTTP/generic items and metrics, SNMP hosts and collections (objects, rename with references, removal in use), Modbus registers and group checks, locating SNMP hosts |
| `plugin_http_readers_test.go` | OpenBMC sensors as one item (discovery, units, save, removal), sidecooler pages (pairs, detection, data types) |
| `plugins_ipmi_test.go` | host list expansion, IPMI host groups and sensor checks, HTTP host lists and login checks, JSON lists and Redfish keys, discovery logins (basic, cookie, Redfish with session close) against a test server |

The Node test `tests/combinator.test.cjs` uses a minimal DOM stub to verify
that the expression editor preserves nested expressions, writes edits and
converts operations to the JSON schema expected by the combinators.
`tests/workspace.test.cjs` checks keyboard tabs, keeping the review open while
an apply request runs, and retaining the unsaved-edit guard after cancelled
navigation. These use DOM stubs, not a browser or live MetricQ deployment.

## Manual testing against a local MetricQ

Start RabbitMQ, CouchDB and the manager with the development compose file of
the [metricq](https://github.com/metricq/metricq) repository, then

```bash
METRICQ_SERVER=amqp://admin:admin@localhost:5672/ \
COUCHDB_URL=http://admin:admin@localhost:5984 \
RABBITMQ_API_URL=http://admin:admin@localhost:15672/api \
WEB_DIR=./web go run .
```

and open <http://localhost:8080>.
