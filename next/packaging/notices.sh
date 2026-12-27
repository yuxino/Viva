#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
printf 'Go runtime\n'
cat "$(go env GOROOT)/LICENSE"
go list -tags mygo_noinspector -deps -f '{{if and .Module (not .Module.Main)}}{{.Module.Dir}}{{end}}' . | sort -u |
while IFS= read -r dir; do
  printf '\n%s\n' "$(basename "$dir")"
  cat "$dir/LICENSE"
done
go list -tags mygo_noinspector -deps -f '{{if and .Module (not .Module.Main) (ne .Module.Dir .Dir)}}{{.Dir}}{{end}}' . | sort -u |
while IFS= read -r dir; do
  if [[ -f "$dir/LICENSE" ]]; then
    printf '\n%s\n' "$(basename "$dir")"
    cat "$dir/LICENSE"
  fi
done
