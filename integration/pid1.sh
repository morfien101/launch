#!/bin/sh
# Run under a real PID namespace, not --init. Pass an absolute Linux binary path.
set -eu
runtime=${RUNTIME:-docker}
work=$(mktemp -d)
name=launch-pid1-$$
cleanup() {
    "$runtime" rm -f "$name" >/dev/null 2>&1 || true
    rm -f "$work/launch.yaml" "$work/launch"
    rmdir "$work"
}
trap cleanup EXIT
cp "$1" "$work/launch"
cat > "$work/launch.yaml" <<'YAML'
processes:
  main_processes:
  - name: observer
    command: sh
    arguments:
    - -c
    - |
      sh -c 'sleep 0.05 >/dev/null 2>&1 &'
      sleep 0.4
      ps -o pid,ppid,stat,comm
      trap 'echo TERM_SEEN; exit 7' TERM
      echo READY
      while true; do sleep 0.1; done
YAML
"$runtime" run --name "$name" --network none -d -v "$work:/test:ro,Z" alpine:3.22 /test/launch -f /test/launch.yaml >/dev/null
for i in $(seq 1 50); do
    if "$runtime" logs "$name" 2>&1 | grep -q 'observer: READY'; then break; fi
    sleep 0.1
done
logs=$("$runtime" logs "$name" 2>&1)
printf '%s\n' "$logs"
printf '%s\n' "$logs" | grep -q 'observer: READY'
if printf '%s\n' "$logs" | grep -Eq 'observer: +[0-9]+ +1 +Z'; then exit 1; fi
"$runtime" kill --signal TERM "$name" >/dev/null
test "$(timeout 5 "$runtime" wait "$name")" = 7
"$runtime" logs "$name" 2>&1 | grep 'observer: TERM_SEEN'
