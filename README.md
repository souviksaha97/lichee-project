# Presence lights — Lichee Pi Nano home automation

A single Go program on a Lichee Pi Nano (Allwinner F1C100s, 32 MB RAM, RTL8188EU USB WiFi)
that runs two Tapo colour bulbs and two Tapo plugs: lights off when you leave, on when you come
home after dark, a web page to control everything, and a set of scenes.

Web page: **http://192.168.178.110** (add it to the phone's home screen; no password).
Screen sync needs the secure page: **https://192.168.178.110/screen** (accept the
self-signed certificate warning once).

## Devices

| What | Address |
|---|---|
| Board (Lichee Pi Nano) | 192.168.178.110 — SSH as `root` |
| Phone (presence) | 192.168.178.96 |
| Bulb "Monitor Lamp" | 192.168.178.142 |
| Bulb "Bedlight" | 192.168.178.128 |
| Plug "Globe" | 192.168.178.161 |
| Plug "Music" | 192.168.178.162 |

## Features

- **Presence**: phone gone from WiFi for 15 min → bulbs off (with fade), alert if plugs are
  still on, Spotify on a home device (speaker/computer/TV, not the phone) paused. Phone back
  and it's dark → bulbs on with their last look.
- **Darkness**: estimated outdoor light from sun position + Open-Meteo hourly forecast
  (clouds/rain make it dark earlier). Slider for the moment lights are needed (default: sun
  2° below the horizon); "It's dark enough now" calibrates it. Optional: switch lights on when
  it gets dark while you're home; they follow the sky and go off again if it clears.
- **Biorhythm**: white light follows the day — ~5500 K/100% at midday, 40% at sunset, a
  mellow 2700 K/18% once it's dark, 12% by 22:00, 2500 K/10% at night.
  Colder outside → warmer white (up to 700 K warmer at −5 °C; none above 15 °C). Only white-mode bulbs; a bulb
  you adjust yourself is left alone until switched off. **"Back to biorhythm"** button resets.
- **Fade on/off**: 0/1/2/5/10 s, for web, arrival/leaving and dusk.
- **Album colours**: while you're home and Spotify plays (any device), bulbs take the cover's
  colours, drifting slowly and breathing with the song's tempo. In daylight only bulbs already
  on are recoloured. Tempo/danceability from ReccoBeats (Spotify's audio-features API is closed
  to new apps). **Disco** button appears for fast dance tracks.
- **Now playing card** (top of the page): cover, progress/seek, play/pause/skip, shuffle,
  repeat, volume.
- **Scenes** (one at a time; bulbs restored afterwards): Fireplace (cosy/lively, burn-down),
  Wake-up light (sunrise ending at the alarm, scheduled days), Sleep timer (dims then off),
  Pomodoro (after dark: bright white while working, green on breaks; red flash at every phase
  change, day or night), Screen sync (bulbs follow the laptop screen, left/right halves).
- **Plugs**: auto-off after N hours and/or daily at a time.
- **Phone alerts** via ntfy (app → subscribe to the topic shown on the web page): "you left,
  Globe is still on" with buttons that switch it off from anywhere.
- **Activity** list on the web page.

## Files on the board

| Path | What |
|---|---|
| `/usr/bin/presence-lights` | the program |
| `/etc/presence-lights.json` | config — **contains Tapo login, ntfy topics (mode 600)** |
| `/etc/spotify.json` | Spotify client id + refresh token (600, rotates automatically) |
| `/etc/presence-lights-settings.json` | settings changed on the web page |
| `/etc/presence-lights-tls.pem` | self-made HTTPS certificate (for screen sync) |
| `/etc/album-colours.on` | album colours switched on |
| `/var/lib/presence-lights/activity.jsonl` | activity list |
| `/var/log/presence-lights.log` | program log |
| `/etc/wpa_supplicant.conf` | WiFi (600) |
| `/swapfile` | 16 MB swap (needed — see Memory) |
| `/etc/init.d/S02swap`, `S03expand-rootfs`, `S39wifi`, `S60presence-lights` | startup scripts |

Config fields (`/etc/presence-lights.json`): `phone_ip`, `bulbs`, `plugs`, `username`,
`password` (Tapo account), `lat`, `lon`, `away_minutes`, `check_seconds`, `ntp_server`, `iface`,
`gateway`, `web_addr` (":80"), `web_password` (empty = none), `spotify_file`, `timezone`,
`settings_file`, `activity_file`, `ntfy_server`, `ntfy_topic`, `ntfy_cmd_topic`.
Secrets live only on the board, never in this folder or in Buildroot.

## Everyday commands

```sh
ssh root@192.168.178.110
tail -f /var/log/presence-lights.log        # program log
/etc/init.d/S60presence-lights restart       # restart (it also restarts itself if it dies)
free; cat /proc/swaps                        # memory
```

## Build and deploy

Needs Go (`~/.local/go/bin`). Tests: `go test ./...`

```sh
tools/deploy.sh            # cross-compile for ARMv5, install on the board, restart,
                           # and copy into the Buildroot overlay
```

Manual: `GOOS=linux GOARCH=arm GOARM=5 go build -trimpath -ldflags="-s -w" -o presence-lights .`

The board runs it with `GOGC=50 GOMEMLIMIT=6MiB` and `vm.overcommit_memory=1` (Go's address
space reservation is refused otherwise).

## Spotify login (only if the token stops working)

App "client id" is in `/etc/spotify.json`. Redirect URI in the Spotify dashboard:
`http://127.0.0.1:8888/callback`.

```sh
python3 tools/spotify-auth.py <client_id> /tmp/spotify.json     # log in in the browser
scp /tmp/spotify.json root@192.168.178.110:/etc/spotify.json && rm /tmp/spotify.json
ssh root@192.168.178.110 'chmod 600 /etc/spotify.json; /etc/init.d/S60presence-lights restart'
```

## Buildroot (OS image)

`~/Personal/buildroot` (Buildroot 2024.02), `make sipeed_licheepi_nano_defconfig`-based.
Board files in `board/sipeed/licheepi_nano/` (a copy is kept in this repo under
`board/licheepi_nano/`; copy it back into Buildroot to rebuild):

- `linux.fragment` — RTL8XXXU WiFi, plus a **slimmed kernel**: unused drivers removed and
  `ARCH_FORCE_MAX_ORDER=7`. With the default (10) the kernel used 4 MB page blocks and kept a
  whole block as an atomic reserve; the program's code kept being evicted and re-read from the
  SD card (50% iowait, OOM kills). Slim kernel: 23.3 MB usable instead of 20.1 MB.
- `patches/linux/0001-licheepi-nano-usb-host-mode.patch` — USB port forced to host mode
  (otherwise the WiFi dongle is never detected).
- `uboot.fragment` — autoboot only stops on typing `stop` (noise on a loose USB-serial
  adapter used to halt boot).
- `post-build.sh` — dhcpcd ignores wlan0 (udhcpc in `S39wifi` handles it).
- `rootfs_overlay/` — init scripts and the program binary.

Kernel: `make linux-rebuild`, then copy `output/build/linux-6.5.9/arch/arm/boot/zImage` to
the boot partition (`mount /dev/mmcblk0p1 /mnt/boot` on the board → `/mnt/boot/boot/zImage`).
The previous kernel is kept as `boot/zImage.old`. Full image: `make` → `output/images/sdcard.img`.

## Recovery

- **Board doesn't come back after a kernel change**: put the SD card in the laptop, on the
  first (FAT) partition rename `boot/zImage.old` to `boot/zImage`. Or on serial (115200),
  type `stop` during autoboot and run:
  `load mmc 0:1 0x80008000 /boot/zImage.old; load mmc 0:1 0x80C00000 /boot/suniv-f1c100s-licheepi-nano.dtb; bootz 0x80008000 - 0x80C00000`
- **WiFi dongle wedges** (rtl8xxxu + musb under load): the program reboots the board after
  3 min without reaching the router.
- **Never download big files to `/tmp`** — it's RAM; use the SD card.
- **Board powered from a USB-serial adapter**: TX/RX only, power it from its own USB supply.

## Memory notes

32 MB RAM total; ~10 MB available with the slim kernel. Swap is required (without it the
program is killed for lack of memory). Screen sync debug numbers: tick "Debug" on the
screen page, or `GET /api/screen`.
