#!/bin/bash
# Called by vendor-machine-spec.sh --check with a checkout of Machine main.
set -euo pipefail
machine=$1
historical=1a1fd587eea5fed628a1e6d970dfe84363d50ff2
root=$(cd "$(dirname "$0")/../.." && pwd)
bash "$root/scripts/differential/check-import-paths.sh"
temp=$(mktemp -d)
trap 'rm -rf "$temp"' EXIT
copy=$temp/circuit
rsync -a --exclude .git "$root/" "$copy/"
lock=backbar/declaration/spec/machine.lock
pin=cmd/kitgate/interlock.json
commit=$(awk '$1 == "commit" {print $2}' "$root/$lock")
[[ "$commit" =~ ^[0-9a-f]{40}$ ]]
grep -Fxq "# Interlock fixture from Machine $commit" "$root/$lock"
vendor=$copy/scripts/vendor-machine-spec.sh

# Refuse names, abbreviations and expressions before opening a repository.
for ref in main "${commit:0:10}" "$commit^"; do
  if bash "$vendor" "$ref" "$temp" >"$temp/log" 2>&1; then exit 1; fi
  grep -q 'expected a full Machine commit' "$temp/log"
done

# A full commit outside the history of main is not a valid source either.
git clone -q --shared --bare "$machine" "$temp/probe"
git -C "$temp/probe" update-ref refs/remotes/origin/main "$commit"
child=$(git -C "$temp/probe" -c user.name=test -c user.email=test@example.invalid commit-tree "$commit^{tree}" -p "$commit" -m probe)
if bash "$vendor" "$child" "$temp/probe" >"$temp/log" 2>&1; then exit 1; fi
grep -q 'expected a commit on Machine main' "$temp/log"

# Neither entry point may follow a link or install executable input.
expect_path_failure() {
  local mode
  for mode in --check "$commit"; do
    if bash "$vendor" "$mode" "$machine" >"$temp/log" 2>&1; then exit 1; fi
    grep -Eq 'expected (a local import directory|regular non-executable files)' "$temp/log"
  done
}
for path in cmd cmd/kitgate "$pin" cmd/kitgate/renderer-inputs.txt "$lock" backbar backbar/declaration \
    backbar/declaration/{spec,spec/v1,spec/v1/backbar.schema.json} \
    backbar/declaration/testdata/{examples,examples/valid/minimal.backbar.yaml,differential.json.gz} \
    backbar/declaration/testdata; do
  mv "$copy/$path" "$temp/original"
  for target in original missing; do
    ln -s "$temp/$target" "$copy/$path"
    expect_path_failure
    unlink "$copy/$path"
  done
  mv "$temp/original" "$copy/$path"
  if [[ -f "$copy/$path" ]]; then
    chmod u+x "$copy/$path"
    expect_path_failure
    chmod u-x "$copy/$path"
  fi
done
cmp "$root/$pin" "$copy/$pin"

# Old schema revisions must not silently bless a local change to the pin.
printf '\n' >> "$copy/$pin"
if bash "$vendor" "$historical" "$machine" >"$temp/log" 2>&1; then exit 1; fi
grep -q 'differs from spec/machine.lock' "$temp/log"
cmp "$copy/$lock" "$root/$lock"
cp "$root/$pin" "$copy/$pin"

# This revision predates the pin and accepts header checks. Its examples
# must fail on the retired grant without replacing the reviewed files.
if bash "$vendor" "$historical" "$machine" >"$temp/log" 2>&1; then exit 1; fi
grep -Fq 'TestMachineExamples/pair_valid/webhook-checks.' "$temp/log"
grep -Fq 'must name check: app (A3)' "$temp/log"
cmp "$copy/$pin" "$root/$pin"
cmp "$copy/$lock" "$root/$lock"

# A matching edit to the lock and fixture can pass both local hash checks.
# The import must restore the exact upstream bytes, even in that case.
python3 -I - "$copy/$pin" "$copy/$lock" <<'PY'
import hashlib, json, sys
from pathlib import Path

pin, lock = map(Path, sys.argv[1:])
before = pin.read_bytes()
digest = json.loads(before)["image_digest"].encode()
replacement = b"sha256:" + (b"0" if digest[7] != 48 else b"1") + digest[8:]
after = before.replace(digest, replacement, 1)
old = hashlib.sha256(before).hexdigest()
new = hashlib.sha256(after).hexdigest()
text = lock.read_text()
if old == new or text.count(old) != 1:
    sys.exit("expected one locked Interlock fixture")
pin.write_bytes(after)
lock.write_text(text.replace(old, new))
PY

# Compare with the original tree, so a paired edit in a PR fails too.
bash "$vendor" "$commit" "$machine"
for path in "$pin" "$lock" backbar/declaration/{spec/v1,testdata/examples,testdata/differential.json.gz}; do
  diff -qr "$root/$path" "$copy/$path"
done
