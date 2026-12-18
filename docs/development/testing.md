# Testing

```bash
go test ./...
go vet ./...
for script in web/live.js web/combinator.js web/topology.js web/ui.js web/workspace.js web/workbench.js; do node --check "$script"; done
node tests/combinator.test.cjs
node tests/workspace.test.cjs
scripts/update-vendor.sh --verify   # vendored libraries match SHA256SUMS
```

The unit tests need no running services. They cover:

| Test file | Covers |
| --- | --- |
| `catalog_test.go` | catalog query parsing and URLs, history, flag and name matching, manager arguments for facets, legacy manager answers, taxonomy tags |
| `changes_test.go` | diff, pending plans (applied once, expiry, kept across reopening the SQLite file with revisions and exact numbers), applying with record and backup, conflicts, failing backup or record, lifecycle guards, rollback including CouchDB tombstones, client deletion (forgets the discovery answer, leaves the legacy `clients` database alone), basic auth and user names (with an in-memory CouchDB) |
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
| `plugins_test.go`, `plugins_more_test.go` | plugin choice, BACnet/HTTP/generic items and metrics, BACnet names as the source builds them (mapping, ordered substitutions, vendor address, device name) and located from the metadata, SNMP hosts and collections (objects, rename with references, removal in use), Modbus registers and group checks, locating SNMP hosts |
| `jsonorder_test.go` | reading the key order of a stored document, writing it back without reordering (new keys follow), ordered settings text |
| `combined_view_test.go` | Combined page: filters and paging per combinator |
| `database_view_test.go` | readable database view and its paging |
| `issue_explain_test.go` | an explanation for every checked issue type, stale and missing sources |
| `rate_test.go` | rate text, declared rate, rate mismatch and its explanation, round-robin rate check set |
| `review_fixes_test.go` | database assignment (list-form configs, stored metrics), same-site check for writes, rollback keeping concurrent updates and other fields, safe return URLs, constant-time auth for unknown users, facet cache key (search text and mode), restricting facet counts to search results |
| `source_locate_test.go` | locating a metric in a generic source configuration |
| `trace_test.go` | dependency trace: missing inputs upstream, running workers, recursion downstream, cycles, folded causes; the page answers with its placeholder without building the trace; the trace index follows revisions and bindings, the per-queue consumer resolver; `BenchmarkConsumerIndex` (per binding against per queue) |
| `ui_search_test.go` | search dialog: client matching, kind and scope, template |
| `static_test.go` | asset caching by content hash, no templates served, every asset referenced with its hash, the build id (changes with templates, marks every answer) |
| `plugin_nsca_test.go` | NSCA sink: plugin and workbench choice, check summaries, metrics with overrides (untick, add), check form (unchanged form keeps the check, range order, durations, rename, postprocessing, new check), global settings (nested sections, override patterns) |
| `plugin_http_readers_test.go` | OpenBMC sensors as one item (discovery, units, save, removal), sidecooler pages (pairs, detection, data types) |
| `plugins_ipmi_test.go` | host list expansion, IPMI host groups and sensor checks, HTTP host lists and login checks, JSON lists and Redfish keys, discovery logins (basic, cookie, Redfish with session close) against a test server |

The Node test `tests/combinator.test.cjs` uses a minimal DOM stub to verify
that the expression editor preserves nested expressions, writes edits and
converts operations to the JSON schema expected by the combinators.
`tests/workspace.test.cjs` checks keyboard tabs, keeping the review open while
an apply request runs, and retaining the unsaved-edit guard after cancelled
navigation. These use DOM stubs, not a browser or live MetricQ deployment.

## Browser tests

`browser_test.go` (build tag `browser`) clicks through the UI like a user: it
starts the wizard in-process with the same handler as `main`
(`newHandler`), against the local MetricQ development environment described
below, and drives a headless Chromium with [go-rod](https://go-rod.github.io).

```bash
go test -tags browser -run Browser ./...
WIZARD_BROWSER_SHOW=1 go test -tags browser -run Browser ./...   # watch the browser
```

On the first run go-rod downloads a Chromium (about 150 MB) to
`~/.cache/rod`. Without a reachable RabbitMQ the tests are skipped, as are
the topology test without a topology and the catalog test with fewer than
two metrics; with `WIZARD_BROWSER_REQUIRE=1` these fail instead. Each test
connects with its own token (`metricq-wizard-browsertest-…`, the RPC queue is
exclusive) and creates its own documents with the token prefix
`browsertest-`; they are removed afterwards together with their backups and
change records, so the development environment stays as it was.

| Test | Covers |
| --- | --- |
| `TestBrowserNavigation` | every sidebar entry: URL, `<main id="content">` kept and filled, heading, current entry marked; no link on the page would swap `outerHTML` into `#content` (also inherited from an ancestor's `hx-swap`); no JavaScript errors or failed HTMX requests |
| `TestBrowserCombinedMetric` | *+ New combined metric* on Combined keeps the layout and starts the expression editor; name, unit and two inputs entered; review shows the metric and does not preselect the silent combinator; Apply stores it; the result closes on its change record, which names the client not reconfigured; *Roll back…* removes the metric |
| `TestBrowserSourceWorkbench` | an LMGD source: open a channel, activate a metric (active count updates), review shows `channels[0].metrics`, apply; then change the voltage range in the channel settings, review, apply; the stored configuration has both |
| `TestBrowserTopology` | after a health scan: filter by a source (fewer clients, the source marked, `client=` in the URL), whole data flow (`flow=chain`), values per second (every value ends in `/s`), a click on the source keeps it highlighted without navigating and a click on the background releases it, a double click opens its page, *Show in topology* leads back with the source marked and the whole data flow; skipped if the environment has no topology |
| `TestBrowserCatalogSelection` | select two metrics in the catalog (one by its checkbox, one by a click in its row; a click on a metric name does not tick it), the selection bar counts them and keeps them after navigating to Sources, *Combine…* counts two inputs, review names the metric and both inputs, apply stores them, *Clear* hides the bar |
| `TestBrowserTraceShowsConfiguration` | trace of a combined metric (fixture): its *combinator entry* folds out with the expression and input; the input's *source configuration* loads (if the input names a source) |
| `TestBrowserInspectorInView` | clicking the last metric of a long page shows its details in view: beside the list (column reserved and sticky, the clicked row does not move) and in a narrow window above it (scrolled to) |
| `TestBrowserCatalogFacetsFollowSearch` | *More filters* suggests values counting several metrics; searching one metric's full name reloads them so that no value counts more than one. Skipped when the manager lacks the catalog arguments and the suggestions say so (the published `metricq-manager:edge` used in CI) |
| `TestBrowserReconfigureSilentClientAsks` | *Reconfigure* of a client that does not answer asks first; declining records nothing |
| `TestBrowserSessionExpired` | the test server answers like a proxy whose login expired (redirect to an identity provider on another origin); a click shows the *Your login has expired* banner once, no error toast |

The helpers (`open`, `click`, `clickText`, `apply`, `settle`, `layoutIntact`,
`noErrors`, `configFixture`) are meant for further scenarios: `settle` waits
until HTMX has no request or swap in progress, and every page records
JavaScript errors and failed HTMX requests for `noErrors`.

## Continuous integration

`.github/workflows/tests.yml` runs on every push to `main`, every version
tag `v*` and every pull request.

- **unit:** `gofmt`, `go vet` (also with the `browser` tag), `go test`, a
  static build (`CGO_ENABLED=0`, as in the image), the Node checks and tests,
  and `scripts/update-vendor.sh --verify`.
- **browser:** checks out [metricq](https://github.com/metricq/metricq) to
  `.ci/metricq` (ignored by `go ./...` like every dot directory) and
  starts from its `docker-compose-development.yml` only RabbitMQ, CouchDB
  (with `couchdb-setup`), the manager, `metricq-source-rabbitmq` and
  `db-hta-dummy`: a fresh MetricQ whose catalog has metrics and whose
  topology has an edge. It waits until their queues exist and the manager
  has stored metadata, then runs the browser tests with
  `WIZARD_BROWSER_REQUIRE=1`. Chromium is cached by `go.sum` and runs with
  its sandbox: the job lifts the AppArmor restriction on unprivileged user
  namespaces of the Ubuntu 24.04 runner, which the sandbox needs. On failure
  the job prints the container logs.
- **image:** after both, builds the container image from the `Dockerfile`
  and publishes it to `ghcr.io/metricq/metricq-wizard` from `main` and version
  tags (pull requests and other branches only build it); see
  [Deployment](../operations/deployment.md#container).
- **vulncheck:** runs [govulncheck](https://go.dev/doc/security/vuln/)
  (`go run golang.org/x/vuln/cmd/govulncheck@latest ./...`) and fails on a
  known vulnerability the code can reach, in a module or in the standard
  library of the Go release CI uses. It is not a prerequisite of *image*, so
  a new advisory without a fix does not stop publishing.

To reproduce the browser job next to a running development environment,
start the same services under another project name with other ports (a
compose override with `ports: !override`) and point `METRICQ_SERVER`,
`COUCHDB_URL` and `RABBITMQ_API_URL` at them.

### Vulnerabilities and updates

New advisories appear without a change to the repository, so
`.github/workflows/vulncheck.yml` runs the same check on `main` every Monday
(or on demand). There is no issue or pull request for its result: the failed
run is the alert (GitHub notifies whoever last changed the workflow's
schedule, and the run shows red under *Actions*), and the fix usually is an
open pull request of `update-go.yml` or Dependabot already.

`go.mod` has two lines: `go` is the oldest Go release the code needs,
`toolchain` the release CI builds and tests with (`actions/setup-go` reads it
with `go-version-file: go.mod`). The `golang` build image in the `Dockerfile`
names the same patch release, so the published image and CI agree.
`.github/workflows/update-go.yml` moves both to the newest patch release of
that Go minor version every Monday (or on demand): `go get toolchain@patch`,
then the image tag; once Docker Hub has that image (otherwise the run fails
and the next one retries) it opens or updates the pull request from the
branch `update-go` and dispatches `tests.yml` on it. Go patch releases fix
vulnerabilities in the standard library, and merging the pull request
rebuilds the image with them. A new minor version (`go`, `toolchain` and the
`Dockerfile`) is changed by hand.

`.github/workflows/update-vendor.yml` keeps the [vendored
libraries](code-structure.md#frontend) current: every Monday (or on demand)
it runs `scripts/update-vendor.sh --latest`, runs the Go and Node tests, and
opens or updates the pull request from the branch `update-vendor`. GitHub
holds the pull request's own workflow runs of a pull request opened by the
workflow token (*action required*, to approve on the pull request), so the
workflow dispatches `tests.yml` on that branch itself; its checks, including
the browser tests, show on the pull request's commit.

Dependabot (`.github/dependabot.yml`) proposes updates weekly for the Go
modules, the GitHub Actions and the MkDocs packages in
`requirements-docs.txt`. `metricq-go` is pinned to a pseudo-version of its
master branch, which Dependabot does not update:
`.github/workflows/update-metricq-go.yml` moves it to the newest master
commit every Monday (or on demand), runs `go vet` and `go test`, opens or
updates the pull request from the branch `update-metricq-go` and dispatches
`tests.yml` on it, like the vendor workflow.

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
