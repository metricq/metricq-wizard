# metricq-wizard

Go/HTMX/Bootstrap reimplementation of the MetricQ wizard (legacy: ../metricq-wizard-backend,
../metricq-wizard-frontend). Not a 1:1 port: the goal is
an operations interface for MetricQ, described in `docs/concept/vision.md`
(admins only, basic auth, manager may be extended, client protocol changes
only case by case, no rules or automation). The UI has five entries:
Problems, Metrics, Sources, Databases, Combined; the rest is under More. The legacy per-source Python
plugins are ported as Go source plugins (`plugins.go`, `plugin_*.go`) behind
the source workbench; focus is on UX.

## Documentation must stay current

`docs/` (MkDocs, `mkdocs.yml`, published to GitHub Pages by
`.github/workflows/docs.yml`) describes the code as it is. Every change that
affects behaviour, routes, configuration, CouchDB documents or file layout
updates the matching page in the same change — see the table in
`docs/development/documentation.md`. When a feature from
`docs/roadmap/open-work.md` is implemented, remove it there and update
`docs/roadmap/legacy-comparison.md`. Check with `mkdocs build --strict`.

## Commits

Commit every completed change in this repository (branch `main`), together
with the documentation it requires. Do not commit in other repositories
(e.g. ../metricq-manager) unless asked.

## Checks

    go test ./... && go vet ./...
    node --check web/live.js web/combinator.js web/topology.js web/ui.js web/workspace.js
    node tests/workspace.test.cjs && node tests/combinator.test.cjs
    scripts/update-vendor.sh --verify
    go test -tags browser -run Browser ./...   # needs the dev environment below

A local MetricQ dev environment (../metricq/docker-compose-development.yml:
RabbitMQ 5672/15672, CouchDB 5984, admin/admin) can be used for manual tests;
the defaults of `config.go` point to it.
