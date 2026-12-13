#!/bin/sh
# Downloads the frontend libraries in web/vendor/ (no npm build step). The
# versions are pinned in web/vendor/VERSIONS; SHA256SUMS records the checksums
# of the files that were reviewed. Usage:
#   scripts/update-vendor.sh            download the pinned versions, then verify
#   scripts/update-vendor.sh --verify   only verify the files in web/vendor/
#   scripts/update-vendor.sh --record   download and rewrite SHA256SUMS (after changing VERSIONS)
#   scripts/update-vendor.sh --latest   pin the newest release within each library's
#                                       major version (needs npm), download, record
set -eu
cd "$(dirname "$0")/../web/vendor"
CDN=https://cdn.jsdelivr.net/npm
. ./VERSIONS

fetch() { # url destination
  mkdir -p "$(dirname "$2")"
  curl -fsSL "$1" -o "$2"
}

download() {
  fetch "$CDN/bootstrap@$BOOTSTRAP/dist/css/bootstrap.min.css" bootstrap/bootstrap.min.css
  fetch "$CDN/bootstrap@$BOOTSTRAP/dist/js/bootstrap.bundle.min.js" bootstrap/bootstrap.bundle.min.js
  fetch "https://raw.githubusercontent.com/twbs/bootstrap/v$BOOTSTRAP/LICENSE" bootstrap/LICENSE
  fetch "$CDN/htmx.org@$HTMX/dist/htmx.min.js" htmx/htmx.min.js
  fetch "https://raw.githubusercontent.com/bigskysoftware/htmx/v$HTMX/LICENSE" htmx/LICENSE
  fetch "$CDN/idiomorph@$IDIOMORPH/dist/idiomorph-ext.min.js" idiomorph/idiomorph-ext.min.js
  fetch "https://raw.githubusercontent.com/bigskysoftware/idiomorph/v$IDIOMORPH/LICENSE" idiomorph/LICENSE
  fetch "$CDN/uplot@$UPLOT/dist/uPlot.iife.min.js" uplot/uPlot.iife.min.js
  fetch "$CDN/uplot@$UPLOT/dist/uPlot.min.css" uplot/uPlot.min.css
  fetch "https://raw.githubusercontent.com/leeoniya/uPlot/$UPLOT/LICENSE" uplot/LICENSE
}

record() {
  find . -type f ! -name SHA256SUMS ! -name VERSIONS | sort | xargs sha256sum > SHA256SUMS
}

newest() { # npm package, current version: newest release with the same major version
  npm view "$1@^${2%%.*}" version --json | tr -d '[]" \n' | tr ',' '\n' | tail -n 1
}

case "${1:-}" in
  --verify) ;;
  --record) download; record; echo "recorded"; exit 0 ;;
  --latest)
    BOOTSTRAP=$(newest bootstrap "$BOOTSTRAP")
    HTMX=$(newest htmx.org "$HTMX")
    IDIOMORPH=$(newest idiomorph "$IDIOMORPH")
    UPLOT=$(newest uplot "$UPLOT")
    printf 'BOOTSTRAP=%s\nHTMX=%s\nIDIOMORPH=%s\nUPLOT=%s\n' "$BOOTSTRAP" "$HTMX" "$IDIOMORPH" "$UPLOT" > VERSIONS
    download; record; cat VERSIONS; exit 0 ;;
  "") download ;;
  *) echo "usage: $0 [--verify|--record|--latest]" >&2; exit 2 ;;
esac
sha256sum -c SHA256SUMS
