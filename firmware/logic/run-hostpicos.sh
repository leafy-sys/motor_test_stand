#!/usr/bin/env bash
# Run the HMI against two copies of the *firmware's* controller logic on
# this PC (no Picos needed). Each fake Pico sits behind a pseudo-terminal,
# so the HMI opens it exactly like a USB serial port.
#
#   ./run-hostpicos.sh            # then open http://localhost:8091
#   HOSTPICO_FAULT=3:locked ./run-hostpicos.sh   # break Pico B's station 3
#                                  (locked | open | stuck | shorted)
# Ctrl-C stops everything. Needs socat and Go.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'kill 0' EXIT

(cd "$here" && cargo build --example hostpico -q)
bin=$(ls "$here"/target/*/debug/examples/hostpico | head -1)

env -u HOSTPICO_FAULT socat PTY,link="$tmp/pico-a",raw,echo=0 EXEC:"$bin" &
HOSTPICO_FAULT=${HOSTPICO_FAULT:-} socat PTY,link="$tmp/pico-b",raw,echo=0 EXEC:"$bin" &
sleep 1
cd "$here/../../hmi"
go run . -addr 127.0.0.1:8091 -data "$tmp/stand.json" -pico-a "$tmp/pico-a" -pico-b "$tmp/pico-b"
