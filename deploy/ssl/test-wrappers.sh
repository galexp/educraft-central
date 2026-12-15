#!/usr/bin/env bash
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
for file in "$here"/educraft-nginx-{validate,reload}; do bash -n "$file"; done
if "$here/educraft-nginx-validate" -s reload >/dev/null 2>&1; then echo 'unexpected validate acceptance' >&2; exit 1; fi
if "$here/educraft-nginx-reload" -t >/dev/null 2>&1; then echo 'unexpected reload acceptance' >&2; exit 1; fi
echo 'nginx wrapper argument validation passed'
