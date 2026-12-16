#!/bin/sh
# Turn a Raspberry Pi running Raspberry Pi OS Lite (Bookworm, 64-bit) into a
# Branchwall TV kiosk: cage (a one-window Wayland compositor) running
# Chromium in kiosk mode on the TV page. Run once, as root, on the Pi:
#
#   sudo sh setup-pi-kiosk.sh 'http://branchwall.local:8080/tv/?key=…'
#
# What it sets up:
#   - a locked-down `kiosk` user (no password, no sudo)
#   - branchwall-kiosk.service: cage + Chromium on tty1, restarted if it exits
#   - branchwall-kiosk-reload.timer: restarts the kiosk every night at 04:30,
#     which clears any memory growth and picks up a new TV page
#   - no console blanking; cage itself never blanks or sleeps the screen
#   - no mouse cursor: wlroots draws none while no pointer is plugged in
#
# Re-run with a new URL to change it. Undo with:
#   sudo systemctl disable --now branchwall-kiosk.service branchwall-kiosk-reload.timer
set -eu

URL=${1:-}
[ -n "$URL" ] || { echo "usage: sudo sh $0 'http://<server>/tv/?key=…'" >&2; exit 2; }
[ "$(id -u)" = 0 ] || { echo "run as root (sudo)" >&2; exit 1; }
case "$URL" in http://*|https://*) ;; *) echo "the URL must start with http:// or https://" >&2; exit 2 ;; esac

KUSER=kiosk

echo "== packages"
apt-get update
# Bookworm ships Chromium as chromium-browser; Trixie and later as chromium.
if apt-cache show chromium-browser >/dev/null 2>&1; then CHROMIUM_PKG=chromium-browser; else CHROMIUM_PKG=chromium; fi
DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends cage "$CHROMIUM_PKG" fonts-dejavu-core
CHROMIUM=$(command -v chromium-browser || command -v chromium)

echo "== user"
if ! id "$KUSER" >/dev/null 2>&1; then
  useradd --create-home --shell /usr/sbin/nologin --groups video,render,input "$KUSER"
fi
passwd -l "$KUSER" >/dev/null

echo "== config"
install -d -m 0755 /etc/branchwall
# The URL may hold the TV key: readable by root and the kiosk user only.
umask 027
printf 'KIOSK_URL=%s\n' "$URL" > /etc/branchwall/kiosk.env
chgrp "$KUSER" /etc/branchwall/kiosk.env
chmod 0640 /etc/branchwall/kiosk.env
umask 022

cat > /usr/local/bin/branchwall-kiosk <<EOF
#!/bin/sh
# Started by branchwall-kiosk.service inside cage.
# A fresh profile each start: no "restore pages?" bubble, no stale cache.
PROFILE=\$(mktemp -d /tmp/bw-chromium.XXXXXX)
trap 'rm -rf "\$PROFILE"' EXIT
exec "$CHROMIUM" \\
  --user-data-dir="\$PROFILE" \\
  --kiosk --start-fullscreen --noerrdialogs --disable-infobars \\
  --no-first-run --no-default-browser-check --disable-session-crashed-bubble \\
  --disable-features=Translate,MediaRouter,HardwareMediaKeyHandling \\
  --check-for-update-interval=31536000 --password-store=basic \\
  --ozone-platform=wayland --enable-features=OverlayScrollbar \\
  --autoplay-policy=no-user-gesture-required \\
  "\$KIOSK_URL"
EOF
chmod 0755 /usr/local/bin/branchwall-kiosk

cat > /etc/systemd/system/branchwall-kiosk.service <<EOF
[Unit]
Description=Branchwall TV kiosk (cage + Chromium)
After=systemd-user-sessions.service plymouth-quit-wait.service network-online.target
Wants=network-online.target
Conflicts=getty@tty1.service
After=getty@tty1.service

[Service]
User=$KUSER
PAMName=login
TTYPath=/dev/tty1
TTYReset=yes
TTYVHangup=yes
TTYVTDisallocate=yes
StandardInput=tty-fail
StandardOutput=journal
StandardError=journal
UtmpIdentifier=tty1
UtmpMode=user
EnvironmentFile=/etc/branchwall/kiosk.env
Environment=XDG_SESSION_TYPE=wayland
# -d: no client-side decorations; -s: allow VT switching for maintenance.
ExecStart=/usr/bin/cage -d -s -- /usr/local/bin/branchwall-kiosk
Restart=always
RestartSec=5

[Install]
WantedBy=graphical.target
EOF

cat > /etc/systemd/system/branchwall-kiosk-reload.service <<'EOF'
[Unit]
Description=Nightly restart of the Branchwall TV kiosk

[Service]
Type=oneshot
ExecStart=/usr/bin/systemctl restart branchwall-kiosk.service
EOF

cat > /etc/systemd/system/branchwall-kiosk-reload.timer <<'EOF'
[Unit]
Description=Nightly restart of the Branchwall TV kiosk

[Timer]
OnCalendar=*-*-* 04:30:00
RandomizedDelaySec=5min
Persistent=false

[Install]
WantedBy=timers.target
EOF

echo "== screen blanking"
CMDLINE=/boot/firmware/cmdline.txt
[ -f "$CMDLINE" ] || CMDLINE=/boot/cmdline.txt
if [ -f "$CMDLINE" ] && ! grep -q 'consoleblank=0' "$CMDLINE"; then
  cp "$CMDLINE" "$CMDLINE.bak-branchwall"
  sed -i '1 s/$/ consoleblank=0/' "$CMDLINE"
fi

echo "== enable"
systemctl daemon-reload
systemctl set-default graphical.target
systemctl disable getty@tty1.service >/dev/null 2>&1 || true
systemctl enable branchwall-kiosk.service branchwall-kiosk-reload.timer
systemctl restart branchwall-kiosk.service || true
systemctl start branchwall-kiosk-reload.timer

echo
echo "Done. The TV page should appear on the HDMI output within a few seconds."
echo "Logs:    journalctl -u branchwall-kiosk -f"
echo "Reboot once to apply consoleblank=0:  sudo reboot"
