#!/bin/sh
# Downloads the frontend libraries in web/vendor/ (no npm). The versions are
# pinned below; SHA256SUMS records the checksums of the files that were
# reviewed. Usage:
#   scripts/update-vendor.sh            download the pinned versions, then verify
#   scripts/update-vendor.sh --verify   only verify the files in web/vendor/
#   scripts/update-vendor.sh --record   download and rewrite SHA256SUMS (after changing a version)
set -eu
cd "$(dirname "$0")/../web/vendor"
CDN=https://cdn.jsdelivr.net/npm

BOOTSTRAP=5.3.8
IDIOMORPH=0.8.0
UPLOT=1.6.32

fetch() { # url destination
  mkdir -p "$(dirname "$2")"
  curl -fsSL "$1" -o "$2"
}

download() {
  fetch "$CDN/bootstrap@$BOOTSTRAP/dist/css/bootstrap.min.css" bootstrap/bootstrap.min.css
  fetch "$CDN/bootstrap@$BOOTSTRAP/dist/js/bootstrap.bundle.min.js" bootstrap/bootstrap.bundle.min.js
  fetch "https://raw.githubusercontent.com/twbs/bootstrap/v$BOOTSTRAP/LICENSE" bootstrap/LICENSE
  fetch "$CDN/idiomorph@$IDIOMORPH/dist/idiomorph-ext.min.js" idiomorph/idiomorph-ext.min.js
  fetch "https://raw.githubusercontent.com/bigskysoftware/idiomorph/v$IDIOMORPH/LICENSE" idiomorph/LICENSE
  fetch "$CDN/uplot@$UPLOT/dist/uPlot.iife.min.js" uplot/uPlot.iife.min.js
  fetch "$CDN/uplot@$UPLOT/dist/uPlot.min.css" uplot/uPlot.min.css
  fetch "https://raw.githubusercontent.com/leeoniya/uPlot/$UPLOT/LICENSE" uplot/LICENSE
}
# htmx is vendored by hand (htmx/htmx.min.js, version 2.0.9); update it by
# replacing the file and running --record.

case "${1:-}" in
  --verify) ;;
  --record) download; find . -type f ! -name SHA256SUMS | sort | xargs sha256sum > SHA256SUMS; echo "recorded"; exit 0 ;;
  "") download ;;
  *) echo "usage: $0 [--verify|--record]" >&2; exit 2 ;;
esac
sha256sum -c SHA256SUMS
