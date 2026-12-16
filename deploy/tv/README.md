# Driving the TV

The TV page is a static page that needs no input: open `http://<server>/tv/` full screen and leave it. It scales its pixel art to the screen by whole numbers, and zooms out to fit more repos when it can (see [web/tv/README.md](../../web/tv/README.md#address-options)). It reconnects on its own when the server restarts or the network drops.

If the server runs with `--tv-key` (needed only when it is reachable from outside the office or tailnet), the address is `http://<server>/tv/?key=<key>`. Treat that address like a password: it is enough to watch the board.

Any device that can show a web page full screen will do. These are the options, cheapest first.

## Option 1: the TV's own browser

Most smart TVs (webOS, Tizen, Android/Google TV) have a browser.

- Good: nothing extra to buy or power.
- Bad: TV browsers are often old and slow with canvas animation. Few of them can start on boot, open a page full screen, or stop the screen saver. Many show a toolbar or exit to the home screen after a while.
- Try it first: open the address, check that it animates smoothly and still runs after an hour. If it does, set the TV's "no signal / eco" timers to off.
- On Android/Google TV, a kiosk-browser app (one that starts on boot and opens a fixed address full screen) works better than the stock browser.

## Option 2: Raspberry Pi (recommended if the TV's browser is not good enough)

A Raspberry Pi 4 (2 GB or more) or Pi 5 on an HDMI port. A Pi 3 struggles with Chromium at 1080p.

1. Flash **Raspberry Pi OS Lite (64-bit, Bookworm)** with Raspberry Pi Imager. In its settings, set the hostname, Wi-Fi (or use Ethernet) and enable SSH with your key.
2. If the server is on Tailscale, install Tailscale on the Pi too (`curl -fsSL https://tailscale.com/install.sh | sh && sudo tailscale up`) and tag it in the ACLs so it can reach only the server.
3. Copy the script over and run it:

   ```sh
   scp deploy/tv/setup-pi-kiosk.sh pi@tv-pi.local:
   ssh pi@tv-pi.local "sudo sh setup-pi-kiosk.sh 'http://branchwall.local:8080/tv/?key=…'"
   ssh pi@tv-pi.local sudo reboot
   ```

What [`setup-pi-kiosk.sh`](setup-pi-kiosk.sh) does:

- installs `cage`, a Wayland compositor that shows one app full screen, and Chromium
- runs Chromium in kiosk mode as an unprivileged `kiosk` user on tty1, from a systemd unit with `Restart=always`
- uses a fresh browser profile each start, so there is no "restore pages?" bubble
- restarts the kiosk every night at 04:30 (`branchwall-kiosk-reload.timer`)
- turns off console blanking (`consoleblank=0`); cage never blanks or sleeps the screen
- shows no cursor, because none is drawn while no mouse is plugged in. Unplug the mouse after setup.
- keeps the address (which may hold the TV key) in `/etc/branchwall/kiosk.env`, readable only by root and the kiosk user

Change the address: re-run the script with the new one. Logs: `journalctl -u branchwall-kiosk -f`. To get a console, press Ctrl+Alt+F2 or SSH in.

Turning the TV off at night: the TV page dims itself out of hours (Display settings). To switch the panel off as well, use the TV's own sleep timer, or HDMI-CEC from the Pi (`sudo apt install cec-utils`, then `echo standby 0 | cec-client -s -d 1` from a timer).

## Option 3: a stick PC or mini PC

An Intel Compute Stick, a cheap N100 mini PC, or an old laptop.

- **Windows:** create a local standard user that logs in automatically. Add a shortcut to its Startup folder:
  `"C:\Program Files\Google\Chrome\Application\chrome.exe" --kiosk --noerrdialogs --disable-session-crashed-bubble --no-first-run "http://<server>/tv/?key=…"`
  Then set Power & sleep to "Never" and turn off the screen saver. Windows "Assigned access" (kiosk mode) with Edge is a tidier option on Pro editions.
- **Linux:** install Debian or Ubuntu Server, then follow the Pi steps. `setup-pi-kiosk.sh` works on any Debian-based system with cage and Chromium. Only the `cmdline.txt` step is Pi-specific, and the script skips it when the file is missing.
- **ChromeOS Flex:** has a managed kiosk mode, but it needs a Google admin console.

## Checklist for any option

- The TV and its driver can reach the server. Check by opening `http://<server>/healthz` from the device; it should say `ok`.
- Screen saver, eco mode, "no signal" timer and auto power-off are all off.
- After a power cut it comes back on its own: test by pulling the plug.
- The page shows the clock in the right timezone (Settings, Display).
