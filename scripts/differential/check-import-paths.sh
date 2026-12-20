#!/bin/bash
# rsync preserves links. Check the destination and its parents before a
# copied fixture can redirect an edit back outside the scratch directory.
set -euo pipefail
cd "$(dirname "$0")/../.."
for dir in cmd cmd/kitgate backbar backbar/declaration backbar/declaration/{spec,testdata}; do
  if [[ -L "$dir" || ! -d "$dir" ]]; then
    echo "expected a local import directory at $dir" >&2
    exit 1
  fi
done
for file in cmd/kitgate/{interlock.json,renderer-inputs.txt} backbar/declaration/{spec/machine.lock,spec/v1,testdata/examples,testdata/differential.json.gz}; do
  if [[ -e "$file" || -L "$file" ]]; then
    unexpected=$(find "$file" ! -type d \( ! -type f -o -perm -100 \) -print)
    if [[ -n "$unexpected" ]]; then
      echo "expected regular non-executable files at $file" >&2
      exit 1
    fi
  fi
done
