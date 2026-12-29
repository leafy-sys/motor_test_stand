#!/usr/bin/env bash
# Install / update the HMI on the Pi. Run from this folder, on the Pi:
#   sudo ./install.sh ./motor-hmi
# where ./motor-hmi is the arm64 binary (see README.md for building it).
#
# What it sets up (safe to run again; it only adds what's missing):
#   - the service, running as the operator account (lab), started at boot
#   - /etc/default/motor-hmi (Pico paths), only the first time
#   - starter docs in /var/lib/motor-hmi/docs, only if there are none
#   - lab logs in with one tap, no password (LightDM nopasswdlogin group)
#   - lab's desktop session opens the HMI full screen (kiosk)
#   - a "Motor Test Stand" menu entry for every other user
set -euo pipefail

bin=${1:?usage: sudo ./install.sh <path to motor-hmi binary>}
operator=${OPERATOR:-lab}
here=$(cd "$(dirname "$0")" && pwd)
state=/var/lib/motor-hmi

[[ $EUID -eq 0 ]] || { echo "run with sudo" >&2; exit 1; }
id "$operator" >/dev/null 2>&1 || { echo "user '$operator' doesn't exist: create it first (sudo adduser $operator)" >&2; exit 1; }
home=$(getent passwd "$operator" | cut -d: -f6)

# lab logs in without a password, so it must not be able to become root.
if id -nG "$operator" | tr ' ' '\n' | grep -qx sudo; then
    echo "!! '$operator' is in the sudo group. With a passwordless login that means anyone"
    echo "!! at the touchscreen can get root. Remove it: sudo deluser $operator sudo"
    exit 1
fi

# ---- Service ----
install -m 0755 "$bin" /usr/local/bin/motor-hmi
sed "s/@USER@/$operator/" "$here/motor-hmi.service" > /etc/systemd/system/motor-hmi.service
if [[ ! -f /etc/default/motor-hmi ]]; then
    install -m 0644 "$here/motor-hmi.env.example" /etc/default/motor-hmi
    echo ">> Edit /etc/default/motor-hmi (Pico paths), then: sudo systemctl restart motor-hmi"
fi
usermod -aG dialout "$operator"

install -d -o "$operator" -g "$operator" "$state"
# One-time migration: keep counters from a copy that ran from the source tree.
if [[ -f "$here/../hmi/data/stand.json" && ! -f $state/stand.json ]]; then
    cp "$here/../hmi/data/stand.json" "$state/stand.json"
    echo ">> Copied hmi/data/stand.json to $state/"
fi
# Starter docs, only if there are none yet (never overwrite edited docs;
# updates come in through the Docs tab's "Update docs from a USB stick").
if [[ ! -d $state/docs ]]; then
    cp -r "$here/operator-docs" "$state/docs"
    echo ">> Installed the starter docs in $state/docs"
fi
chown -R "$operator:$operator" "$state"

# ---- Tap-to-login for the operator (LightDM) ----
# Members of nopasswdlogin log in without a password; everyone else still
# needs theirs. Debian's /etc/pam.d/lightdm normally has this line already.
groupadd -f nopasswdlogin
gpasswd -a "$operator" nopasswdlogin >/dev/null
pam=/etc/pam.d/lightdm
rule='auth    sufficient  pam_succeed_if.so user ingroup nopasswdlogin'
if [[ -f $pam ]]; then
    if ! grep -Eq '^[[:space:]]*auth[[:space:]]+sufficient[[:space:]]+pam_succeed_if\.so[[:space:]]+user[[:space:]]+ingroup[[:space:]]+nopasswdlogin' "$pam"; then
        cp "$pam" "$pam.before-motor-hmi"
        # Must come before "@include common-auth": insert after line 1.
        sed -i "1a $rule" "$pam"
        echo ">> Added the nopasswdlogin rule to $pam (backup: $pam.before-motor-hmi)"
    fi
else
    echo "!! $pam not found: is this image using LightDM? Passwordless login NOT set up."
fi

# ---- Kiosk for the operator's desktop session ----
install -m 0755 "$here/motor-hmi-kiosk" /usr/local/bin/motor-hmi-kiosk
cfg=$home/.config/labwc
install -d -o "$operator" -g "$operator" "$home/.config" "$cfg"
auto=$cfg/autostart
# A user autostart file replaces the system one, so run the system one first:
# it starts the desktop's USB automounter (pcmanfm) and the display setup
# (kanshi). The kiosk window covers the desktop and panel.
if [[ ! -f $auto ]] || ! grep -q motor-hmi-kiosk "$auto"; then
    {
        [[ -f $auto ]] || echo '[ -f /etc/xdg/labwc/autostart ] && . /etc/xdg/labwc/autostart'
        echo '/usr/local/bin/motor-hmi-kiosk &'
    } >> "$auto"
    chown "$operator:$operator" "$auto"
fi
# Don't pop up "Removable medium inserted" over the kiosk when a stick goes in.
libfm=$home/.config/libfm/libfm.conf
install -d -o "$operator" -g "$operator" "$(dirname "$libfm")"
if [[ ! -f $libfm ]]; then
    printf '[config]\nautorun=0\n' > "$libfm"
elif grep -q '^autorun=' "$libfm"; then
    sed -i 's/^autorun=.*/autorun=0/' "$libfm"
else
    sed -i '/^\[config\]/a autorun=0' "$libfm"
fi
chown "$operator:$operator" "$libfm"

# ---- Menu entry for everyone else (opens the HMI in a window) ----
install -m 0644 "$here/motor-hmi.desktop" /usr/share/applications/motor-hmi.desktop

systemctl daemon-reload
systemctl enable motor-hmi
systemctl restart motor-hmi
systemctl --no-pager status motor-hmi | head -5
echo ">> Done. Reboot to check that it all comes up on its own: sudo reboot"
