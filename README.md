# Presence lights — Lichee Pi Nano home automation

A single Go program on a Lichee Pi Nano (Allwinner F1C100s, 32 MB RAM, RTL8188EU USB WiFi)
that runs two Tapo colour bulbs and two Tapo plugs: lights off when you leave, on when you come
home after dark, a web page to control everything, and a set of scenes.

Web page: **http://192.168.178.110** (add it to the phone's home screen; no password).
Tabs: **Home** (active scene on top, lights, plugs, activity), **Scenes**, **Lumi** (display,
faces, habits), **Settings**. Link straight to a tab with `#scenes`, `#lumi` or `#settings`.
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
- **Habit learning** (phase 1: recording): every action you take is logged with its context
  (time, weekday, light outside, weather, home for how long, music, lights on) to
  `/var/lib/presence-lights/habits.jsonl` on the board (last 5000). Patterns → suggestions → automatic
  actions with undo come later. Pause it on the web page.
- **Automations up to 30%** (slider on the web page): the brightest any automation goes.
  Animated modes (fireplace, disco, sunrise, Pomodoro, screen sync) are scaled into that range;
  steady levels (biorhythm, dusk lights, album colours) are capped. Manual changes aren't limited.
- **Fade on/off**: 0/1/2/5/10 s, for web, arrival/leaving and dusk.
- **Album colours**: while you're home and Spotify plays (any device), bulbs take the cover's
  colours, drifting slowly and breathing with the song's tempo. In daylight only bulbs already
  on are recoloured. Tempo/danceability from ReccoBeats (Spotify's audio-features API is closed
  to new apps). **Disco** button appears for fast dance tracks.
- **Now playing card** (top of the page): cover, progress/seek, play/pause/skip, shuffle,
  repeat, volume.
- **Scenes** (one at a time; bulbs restored afterwards): Fireplace (cosy/lively, burn-down),
  Wake-up light (sunrise ending at the alarm, scheduled days), Sleep mode (very low warm light; off after 15/30/60 min,
  or until 07:00 / you stop it; started while the fireplace burns, the fire settles into embers
  and burns out over the timer instead),
  Pomodoro (after dark: biorhythm white while working, green on breaks — change the lights
  yourself and it leaves them to you for the session; red flash at every phase
  change, day or night), Screen sync (bulbs follow the laptop screen, left/right halves).
- **Power modes** (automatic, can be switched off in the Display card): *low* when you're
  away or asleep (display off, no Spotify checks, background adjustments every 60 s), *medium*
  at home with the lights not animating (display at 5 fps, Spotify every 15 s until music plays),
  *high* while lights animate (album colours, disco, fireplace, screen sync, sunrise).
- **Vinyl** (record player on the Music plug): plug on and Spotify not active (playing or
  paused in the last 10 min) = a record. After dark the lamps glow a slow warm amber, or the
  colours of the album you pick under "What's on the platter?" (Spotify search). Lumi shows a
  spinning record. Sleep mode switches "off when I sleep" plugs off at the end of its timer (or
  after 45 min without one), so the last record finishes.
- **Plugs**: auto-off after N hours and/or daily at a time, and optionally off when you leave
  or go to sleep (sleep mode, or 01:00–06:00 with all bulbs off). While you sleep the board
  also stops polling Spotify. (WiFi power-save isn't supported by the rtl8xxxu driver.)
- **Phone alerts** via ntfy (app → subscribe to the topic shown on the web page): "you left,
  Globe is still on" with buttons that switch it off from anywhere.
- **Activity** list on the web page.
- **Lumi** (the face on the display) has personalities: shivering below 0 °C, scared during
  thunderstorms, sweating above 28 °C, partying on Friday/Saturday evenings, bored after 2 h
  without you doing anything, heart eyes for liked Spotify songs (needs `user-library-read`:
  re-run `tools/spotify-auth.py`), grumpy on return if a plug stayed on, and a water reminder
  (face + phone notification with a Done button). Preview: `/api/mood` with shiver, scared,
  sweat, party, bored, love, grumpy, water, welcome.
- **Lumi's game**: points and streaks for good habits (+5 per glass of water up to 8, +10 at
  6 glasses, +10 per Pomodoro tree, +10 for sleep mode 21:00–00:30); streaks Hydrated, Focused
  (weekends don't break it), Good night, with records. Each finished Pomodoro work phase grows a
  tree on the display (a skipped one withers); after the session Lumi shows the forest and the
  best-session record. Saved in `/var/lib/presence-lights/game.json`.
- **Lumi's little life**: 6-second scenes of a tiny Lumi doing dishes, laundry, football,
  watering the orchid, flipping pancakes, skateboarding, painting and juggling. Each minute is
  52 s of clock, then 8 s of Lumi (an activity one minute, eyes or a personality the next).
- **OLED display** (SSD1306 128×64 on I2C: SCL → PE11, SDA → PE12, VCC → 3.3V): big clock
  with date and animated weather icon, Pomodoro countdown, now playing with a tempo-synced
  equaliser, and a face with moods — a 4-minute welcome-home dance when you arrive, sad when lights go off or you
  leave, asleep at night with the lights off, a waking-up stretch, dancing under a disco ball
  in disco mode, coding on a laptop with builds passing or failing (work) or sipping a mug (break) during a Pomodoro, and
  watching with popcorn while Screen sync runs (dimmed).
  Standby: off while you're away; after lights off in the dark (or at night) the sleeping
  face shows 5 min, then the display turns off; without WiFi, off after 2 min (both
  adjustable on the web page). Wakes when lights come on, you arrive or a Pomodoro starts.
  Dimmed 22:00–07:00. Preview an expression:
  `curl -XPOST -d '{"mood":"happy"}' http://<board>/api/mood` (happy, sad, sleep, wake).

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

## Getting started with the code

One Go program (`package main`, no frameworks) runs everything on the board: it talks to the
Tapo devices, Spotify, Open-Meteo and ntfy over the network, drives the OLED over I2C, and
serves the web page. Everything is in memory except a few small files on the SD card.

### How it fits together

```
main()                                  main.go
 ├─ runDisplay        OLED screens       display.go, mood.go, persona.go, activities.go, boot.go
 ├─ runBootChecks     start-up checklist boot.go
 ├─ startWeb          HTTP + HTTPS API   web.go (+ index.html, screen.html embedded)
 ├─ runAlbumMode      Spotify → colours  spotify.go, player.go, rhythm.go
 ├─ runDaylight       weather, darkness  weather.go
 ├─ runBiorhythm      time-of-day white  bio.go
 ├─ runAlarmScheduler wake-up light      wakeup.go
 ├─ runPlugRules      plug auto-off      timers.go
 ├─ runWater          water reminder     water.go
 ├─ runEco            sleep, power modes eco.go
 ├─ runVinyl          record player      vinyl.go
 └─ presence loop     phone on WiFi?     main.go (arrive → lights on, leave → off)
```

Each `run…` is a goroutine with its own loop (`for { time.Sleep(…) … }`). They share a few
global states, each with its own mutex: `presence`, `album`, `pomo`, `daylight`, `vinyl`,
`settings`, `effects`, `game`.

### Key ideas

- **Talking to devices** — `bulbPool` (web.go) keeps one encrypted KLAP session per Tapo device
  (main.go: `klapConnect`) and a per-device lock. `pool.call(host, "set_device_info", params)`
  changes a bulb; `pool.state()` reads one; `pool.view()` returns the cached state (fast, for
  the web page).
- **One scene at a time** — `effects` (core.go) runs fireplace, sleep mode, screen sync, the
  wake-up light, the vinyl glow and Pomodoro looks. `effects.start(…, fn)` snapshots the bulbs,
  stops whatever ran before and runs `fn`; `effects.stop(pool, restore)` ends it. Background
  loops (album colours, biorhythm, dusk lights) step aside while a scene runs.
- **Settings** — `settings` (core.go) is saved to `/etc/presence-lights-settings.json` on every
  change; defaults live in `settingsStore.load`. Secrets are only in `/etc/presence-lights.json`
  (`Config`, main.go).
- **Brightness** — automations go through `scaleBri` (animations) or `capBri` (steady levels)
  so they stay under the "Automations up to" limit; `glider` (glide.go) smooths colour changes.
- **The display** — `runDisplay` builds a `dispData` snapshot ~10× a second, `pickScreen`
  chooses what to show, `renderScreen` draws into a 128×64 `canvas` (oled.go), and the driver
  only sends it when it changed. Expressions are "moods" (`setMood("happy", 10*time.Second)`),
  drawn by `drawMood`.
- **The web page** — plain HTML/JS in `index.html`, embedded into the binary. It polls
  `GET /api/state` (everything the page shows) and calls `POST /api/<feature>` for actions.

### Common changes

| You want to… | Where |
|---|---|
| Add a setting | field in `Settings` (core.go) + default in `load` + a `POST` handler in web.go + a control in index.html |
| Add an API endpoint | `mux.HandleFunc("/api/…", auth(…))` in `startWeb` (web.go) |
| Add a scene | a `start…` func using `effects.start` (see fireplace.go), an endpoint, a card in index.html |
| Add a face or activity | a `draw…` func (mood.go / activities.go), a case in `drawMood`, a duration in `/api/mood`, a button in the faces grid |
| Show something on `/api/state` | add a key in the `/api/state` handler (web.go) |
| Change when the display shows what | `pickScreen` (display.go) |

### Testing

```sh
go test ./...                      # unit tests (colour maths, sun/biorhythm curves, gliding…)
GOARCH=386 go test ./...           # as 32-bit, like the board: catches int overflows
PREVIEW_DIR=/tmp/oled go test -run Preview ./...   # every screen rendered to PNG to look at
```

Then `tools/deploy.sh` and watch `tail -f /var/log/presence-lights.log` on the board. Faces
can be tried on the real display with `curl -XPOST -d '{"mood":"party"}' http://<board>/api/mood`.

## Buildroot (OS image)

The `buildroot/` folder of this repo is a Buildroot **external tree**: it holds everything
this board needs on top of stock Buildroot 2024.02.13, and Buildroot builds the whole SD card
image from it — kernel, U-Boot, system and the lights program — with one `make`.

```
buildroot/
  external.desc, external.mk, Config.in     # makes it an external tree ("LICHEE_LIGHTS")
  configs/licheepi_nano_lights_defconfig     # the Buildroot configuration
  package/presence-lights/                   # builds the Go program from this repo
  board/licheepi_nano/
    linux.fragment        # WiFi driver + slimmed kernel (see below)
    uboot.fragment        # boot command; autoboot only stops on typing "stop"
    patches/linux/        # USB port forced to host mode (else the WiFi dongle is never seen)
    genimage.cfg          # SD card layout: U-Boot @8K, FAT boot 16M, ext4 root
    post-build.sh         # kernel + dtb into the boot folder, wpa_supplicant sample removed
    rootfs_overlay/       # init scripts: swap, root partition growth, WiFi, the program
    *.example.*           # templates for the secret config files
```

Kernel notes (`linux.fragment`): unused drivers removed and `ARCH_FORCE_MAX_ORDER=7`. With the
default (10) the kernel used 4 MB page blocks and kept a whole block as an atomic reserve; the
program's code kept being evicted and re-read from the SD card (50% iowait, OOM kills). Slim
kernel: 23.3 MB usable instead of 20.1 MB.

The Go program is built by the `presence-lights` package with the **Go installed on the
build machine** (Buildroot's own Go 1.22 is older than `go.mod` needs). Its one dependency is
vendored in `vendor/`, so no network is needed for it.

## Building everything from scratch

Tested from a clean Buildroot 2024.02.13 checkout on Ubuntu (12 cores: 25 min). The first build takes 30–60 min and
about 10 GB of disk; later builds only redo what changed.

### 1. Install the tools

```sh
sudo apt install build-essential git rsync bc cpio unzip wget file python3 perl patch \
  gzip bzip2 tar findutils diffutils libncurses-dev
```

Go, the version in `go.mod` or newer, from https://go.dev/dl/:

```sh
mkdir -p ~/.local && tar -C ~/.local -xzf go*.linux-amd64.tar.gz   # → ~/.local/go
export PATH=$HOME/.local/go/bin:$PATH && go version
```

### 2. Get the sources

```sh
git clone git@github.com:souviksaha97/lichee-project.git ~/lichee-project
git clone https://gitlab.com/buildroot.org/buildroot.git -b 2024.02.13 ~/buildroot
```

### 3. Configure

```sh
cd ~/buildroot
make BR2_EXTERNAL=~/lichee-project/buildroot licheepi_nano_lights_defconfig
```

Buildroot remembers the external tree from now on (no need to pass `BR2_EXTERNAL` again).

Set the root password: `make menuconfig` → *System configuration* → *Root password*
(the defconfig has the placeholder `CHANGE_ME`; don't commit the real one).

### 4. Build

```sh
make
```

Result: `output/images/sdcard.img` (about 145 MB).

### 5. Write it to the SD card

Find the card: `lsblk` before and after inserting it (e.g. `/dev/sdb` or `/dev/mmcblk0` —
**not** your laptop's own disk). This erases the card:

```sh
sudo dd if=output/images/sdcard.img of=/dev/sdX bs=4M conv=fsync status=progress
sync
```

### 6. Add the secrets (before the first boot)

Re-insert the card. Its second partition is the root filesystem. Copy the templates from
`buildroot/board/licheepi_nano/`, fill them in, and install them with mode 600:

| File on the card | From | Contains |
|---|---|---|
| `/etc/wpa_supplicant.conf` | `wpa_supplicant.example.conf` | WiFi name and password |
| `/etc/presence-lights.json` | `presence-lights.example.json` | Tapo login, device IPs, location, ntfy topics |
| `/etc/spotify.json` (optional) | `tools/spotify-auth.py` | Spotify login |

```sh
sudo mount /dev/sdX2 /mnt
sudo install -m 600 wpa_supplicant.conf   /mnt/etc/wpa_supplicant.conf
sudo install -m 600 presence-lights.json  /mnt/etc/presence-lights.json
sudo install -m 600 spotify.json          /mnt/etc/spotify.json      # optional
sudo umount /mnt
```

### 7. First boot

Put the card in the board and power it (its own USB power supply, not the serial adapter).

1. The root partition grows to fill the card and the board reboots once (~1 min).
2. WiFi connects; the swap file is created; the program starts.
3. Find the board in the router's device list (hostname `licheepi-nano`) and give it a fixed
   IP there. Then open `http://<board-ip>` and `ssh root@<board-ip>`.

No network? Use the serial console: USB-serial adapter on the UART pins (TX, RX, GND only),
115200 baud, e.g. `picocom -b 115200 /dev/ttyUSB0`. Typing `stop` during the 2-second
countdown gives the U-Boot prompt.

### Rebuilding after changes

| Changed | Run in `~/buildroot` |
|---|---|
| Go program | `make presence-lights-rebuild all` (or just `tools/deploy.sh` to the running board) |
| `linux.fragment` | `make linux-reconfigure all` |
| `uboot.fragment` | `make uboot-reconfigure all` |
| overlay / init scripts | `make` |
| removed a package from the config | `make clean all` (Buildroot never removes packages from an existing build) |

Only the kernel changed? Copy `output/images/zImage` onto the board's boot partition
(`mount /dev/mmcblk0p1 /mnt/boot` → `/mnt/boot/boot/zImage`) instead of reflashing; keep the
old one as `zImage.old`.

## Recovery

- **Board doesn't come back after a kernel change**: put the SD card in the laptop, on the
  first (FAT) partition rename `boot/zImage.old` to `boot/zImage`. Or on serial (115200),
  type `stop` during autoboot and run:
  `load mmc 0:1 0x80008000 /boot/zImage.old; load mmc 0:1 0x80C00000 /boot/suniv-f1c100s-licheepi-nano.dtb; bootz 0x80008000 - 0x80C00000`
- **WiFi watchdog** (`/usr/sbin/wifi-watchdog`, started by `S45wifi-watchdog`): router unreachable
  for 5 min → WiFi restarted (with a dongle reset); 10 min → board rebooted. Reboots that don't help
  wait longer each time (10/20/40/60 min). Logged to `/var/log/messages` and the Activity list.
- **Never download big files to `/tmp`** — it's RAM; use the SD card.
- **Board powered from a USB-serial adapter**: TX/RX only, power it from its own USB supply.

- **Health watchdog** (`/usr/sbin/health-watchdog`, `S46health-watchdog`): memory under 2 MB →
  caches cleared, 2 min → lights program restarted, 5 min → reboot; CPU load over 3 for 5 min →
  program restarted, 10 min → reboot; swap over 75% → emptied when RAM can take it. Reboots at
  most once an hour.

## Memory notes

32 MB RAM total; ~10 MB available with the slim kernel. Swap is required (without it the
program is killed for lack of memory). Screen sync debug numbers: tick "Debug" on the
screen page, or `GET /api/screen`.
