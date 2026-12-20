# shellcheck shell=bash
closure_to_file_case() {
  local name="$1" check="$2" repo="$3" gotest="$4"
  shift 4
  local label letter base out stub rc how
  local image=golang:1.27-bookworm
  label="$(basename "$check" .sh)"
  label="${label#check-}"
  letter="$(printf '%s' "$label" | cut -d- -f2 | tr 'a-z' 'A-Z')"
  base="$(cat "$SANDBOX/$(basename "$repo").base")"
  stub="$SANDBOX/stubbin-to-file"
  out="$SANDBOX/to-file-$(basename "$repo").out"
  mkdir -p "$stub" "$repo/core"
  printf '#!/bin/sh\nprintf "=== RUN   %s\\n--- PASS: %s (0.00s)\\nPASS\\n"\n' "$gotest" "$gotest" > "$stub/go"
  chmod +x "$stub/go"
  local inner='stub="$1"; check="$2"; tmp="$3"; dest="$4"; shift 4; PATH="$stub:$PATH" env "$@" bash "$check" >"$tmp" 2>&1; rc=$?; [ "$tmp" = "$dest" ] || cat "$tmp" >"$dest"; exit $rc'
  local vars=("EPIC_${letter}_ROOT=$repo" "EPIC_${letter}_BASE=$base" "EPIC_${letter}_SKIP_GO=0" "$@")
  local limit=()
  command -v timeout >/dev/null 2>&1 && limit=(timeout 180)
  if [ "$(uname -s)" = "Linux" ]; then
    how="natively"
    ${limit[@]+"${limit[@]}"} sh -c "$inner" sh "$stub" "$check" "$out" "$out" "${vars[@]}"
    rc=$?
  elif command -v docker >/dev/null 2>&1 && docker image inspect "$image" >/dev/null 2>&1; then
    how="in $image"
    ${limit[@]+"${limit[@]}"} docker run --rm --pull=never --memory 512m --cpus 1 --user "$(id -u):$(id -g)" \
      -e HOME=/tmp -e GIT_CONFIG_COUNT=1 -e GIT_CONFIG_KEY_0=safe.directory -e GIT_CONFIG_VALUE_0='*' \
      -v "$REPO_ROOT:$REPO_ROOT:ro" -v "$SANDBOX:$SANDBOX" "$image" \
      sh -c "$inner" sh "$stub" "$check" /tmp/redirected.out "$out" "${vars[@]}" >/dev/null 2>&1
    rc=$?
  else
    printf '    skip %s (no Linux host and no local %s image to run it in)\n' "$name" "$image"
    return 0
  fi
  local nul_free=0 first_ok=0 go_output=0 last_ok=0
  if [ -f "$out" ]; then
    [ "$(tr -d '\000' < "$out" | wc -c)" -eq "$(wc -c < "$out")" ] && nul_free=1
    grep -aF "$label: ok   the canonical container contract" "$out" >/dev/null && first_ok=1
    grep -aF -- "--- PASS: $gotest" "$out" >/dev/null && go_output=1
    [ "$(tail -n 1 "$out" | tr -d '\000')" = "$label: ok" ] && last_ok=1
  fi
  if [ "$rc" -eq 0 ] && [ "$nul_free" -eq 1 ] && [ "$first_ok" -eq 1 ] && [ "$go_output" -eq 1 ] && [ "$last_ok" -eq 1 ]; then
    pass "$name ($how)"
  else
    fail "$name ($how)" "exit $rc, no NUL byte: $nul_free, earlier ok line kept: $first_ok, Go output kept: $go_output, final ok line: $last_ok
$(tr '\000' '@' < "$out" 2>/dev/null | head -20)"
  fi
}
