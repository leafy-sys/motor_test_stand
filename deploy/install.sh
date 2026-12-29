#!/usr/bin/env bash
# Install / update the HMI on the Pi. Run from this folder, on the Pi:
#   sudo ./install.sh ./motor-hmi
# where ./motor-hmi is the arm64 binary (see README.md for building it).
set -euo pipefail

bin=${1:?usage: sudo ./install.sh <path to motor-hmi binary>}
user=${SUDO_USER:?run with sudo from the desktop user account}
here=$(cd "$(dirname "$0")" && pwd)

install -m 0755 "$bin" /usr/local/bin/motor-hmi
sed "s/@USER@/$user/" "$here/motor-hmi.service" > /etc/systemd/system/motor-hmi.service
if [[ ! -f /etc/default/motor-hmi ]]; then
    install -m 0644 "$here/motor-hmi.env.example" /etc/default/motor-hmi
    echo ">> Edit /etc/default/motor-hmi (Pico paths), then: sudo systemctl restart motor-hmi"
fi
usermod -aG dialout "$user"

# One-time migration: keep counters from a copy that ran from the source tree.
if [[ -f "$here/../hmi/data/stand.json" && ! -f /var/lib/motor-hmi/stand.json ]]; then
    install -d /var/lib/motor-hmi
    cp "$here/../hmi/data/stand.json" /var/lib/motor-hmi/stand.json
    chown -R "$user" /var/lib/motor-hmi
    echo ">> Copied hmi/data/stand.json to /var/lib/motor-hmi/"
fi

systemctl daemon-reload
systemctl enable motor-hmi
systemctl restart motor-hmi
systemctl --no-pager status motor-hmi | head -5
