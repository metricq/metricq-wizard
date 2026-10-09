# metricq-wizard

Management-Oberfläche für MetricQ als einzelnes Go-Binary mit serverseitigen Go-Templates und einem eingebetteten HTMX-Frontend. Es gibt keinen Node-/npm-Buildschritt. Die ausführliche Dokumentation liegt in [`docs/`](docs/index.md) (MkDocs, veröffentlicht über GitHub Pages).

Bootstrap 5.3, HTMX 2.0.9 und idiomorph sind unter `web/vendor/` vendort (Lizenzen und `SHA256SUMS` liegen dabei); Aktualisierung mit `scripts/update-vendor.sh`.

## Funktionen

- Metrik-Katalog: Suche nach Name oder Beschreibung, Zustand, Taxonomie-Facetten mit Anzahl, Seiten
- Metrikseite mit Metadaten, Source, Consumern, Speicherung und Live-Graph (WebSocket)
- Lifecycle: live-only, archivieren, verstecken, geschütztes Löschen
- Client- und Source-Konfigurationen bearbeiten, anlegen, löschen und reconfiguren
- Metriken mit Intervallen einer Datenbank zuordnen, Combinator-Metriken bearbeiten
- Cluster-Health-Scan und Abhängigkeits-Topologie
- Jede Änderung mit Diff-Vorschau, Begründung, Benutzer, Ergebnis des Reconfigure, Backup und Rollback
- Optionales Basic Auth (bcrypt)

## Start

```bash
METRICQ_SERVER=amqp://admin:admin@localhost:5672/ \
COUCHDB_URL=http://admin:admin@localhost:5984 \
RABBITMQ_API_URL=http://admin:admin@localhost:15672/api \
go run .
```

Konfiguration:

| Variable | Standard | Zweck |
|---|---|---|
| `LISTEN_ADDR` | `:8080` | HTTP-Listen-Adresse |
| `METRICQ_SERVER` | `amqp://admin:admin@localhost:5672/` | MetricQ Management AMQP |
| `METRICQ_TOKEN` | `metricq-wizard` | Agent-Token |
| `COUCHDB_URL` | `http://admin:admin@localhost:5984` | CouchDB für Config, Metadata, Backups und Änderungen |
| `RABBITMQ_API_URL` | `http://admin:admin@localhost:15672/api` | RabbitMQ-Management-API für Consumer |
| `RABBITMQ_DATA_VHOST` | `/` | RabbitMQ-vHost des MetricQ-Daten-Exchange |
| `WIZARD_HTPASSWD` | leer | htpasswd-Datei (bcrypt, `htpasswd -B`); aktiviert Basic Auth |
| `WIZARD_USERS` | leer | `user:bcrypt-hash,…`; aktiviert Basic Auth |
| `WIZARD_USER_HEADER` | leer | Header mit dem Benutzernamen eines authentifizierenden Proxys |
| `WEB_DIR` | leer | Frontend vom Dateisystem statt aus `go:embed` ausliefern |

Details: [Konfiguration](docs/operations/configuration.md), [Sicherheit](docs/operations/security.md).

Frontend-Entwicklung:

```bash
WEB_DIR=./web go run .
```

Bei `WEB_DIR` werden statische Dateien mit `Cache-Control: no-store` ausgeliefert; Änderungen an CSS und JavaScript wirken nach einem Reload. Templates werden beim Start gelesen, Änderungen daran und an Go-Code erfordern einen Neustart.

## Tests

```bash
go test ./...
go vet ./...
node --check web/live.js web/combinator.js web/topology.js web/ui.js
```

Dokumentation lokal bauen:

```bash
pip install -r requirements-docs.txt
mkdocs serve
```
