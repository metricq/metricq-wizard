# Documentation

This site is built with [MkDocs](https://www.mkdocs.org) and the Material
theme from `docs/` and `mkdocs.yml`, and published by the workflow
`.github/workflows/docs.yml` to GitHub Pages (repository settings: Pages source
*GitHub Actions*). Pull requests build the site with `--strict` but do not
publish it.

```bash
python -m venv .venv-docs
.venv-docs/bin/pip install -r requirements-docs.txt
.venv-docs/bin/mkdocs serve      # preview on http://127.0.0.1:8000
.venv-docs/bin/mkdocs build --strict
```

## Keeping it current

The documentation describes the code as it is. Every change that affects
behaviour updates the matching page in the same commit:

| Change | Page |
| --- | --- |
| new or changed page, button or workflow | `usage/…`, `usage/tasks.md` |
| new or changed route | `reference/ui-routes.md`, `reference/json-api.md` |
| environment variable, timeout, permission | `operations/configuration.md` |
| CouchDB document or field | `architecture/data-model.md` |
| lifecycle rule | `architecture/metric-lifecycle.md` |
| new file or moved responsibility | `development/code-structure.md` |
| decision about scope or direction | `concept/vision.md` |
| feature from the legacy wizard implemented or dropped | `roadmap/legacy-comparison.md`, `roadmap/open-work.md` |

Diagrams use Mermaid fences (` ```mermaid `).
