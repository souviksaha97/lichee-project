# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

A single Go program (`package main`, one binary, no frameworks) that runs on a Lichee Pi Nano
(Allwinner F1C100s: one ARM926 core at 408 MHz, 32-bit, ~23 MB usable RAM, swap on the SD card).
It drives Tapo bulbs/plugs, an SSD1306 OLED ("Lumi", the face), and serves a web UI. `buildroot/`
is a Buildroot external tree that builds the whole SD-card image, including this program.
README.md has the user-facing feature list, wiring, board files and recovery steps.

## Commands

```sh
export PATH=$HOME/.local/go/bin:$PATH          # Go (version in go.mod) lives here
go vet . && go test ./...
GOARCH=386 go test ./...                        # run tests as 32-bit too — the board is 32-bit
go test -run TestBioBri ./...                   # a single test
PREVIEW_DIR=/tmp/oled go test -run Preview ./... # render every display screen to PNG for inspection
gofmt -w *.go
GOOS=linux GOARCH=arm GOARM=5 go build -trimpath -ldflags="-s -w" -o presence-lights .   # board build
tools/deploy.sh [board-ip]                      # build, copy to the board over SSH, restart service
```

On the board: log `/var/log/presence-lights.log`, service `/etc/init.d/S60presence-lights
restart` (wrapped in a respawn loop). The web UI (`index.html`, `screen.html`) is `go:embed`ed,
so UI changes need a rebuild + deploy. `index.html`'s script can be syntax-checked by wrapping it
in a function and running it with `gjs`. Restarting the program drops in-memory state (a running
Pomodoro, the album-colour session).

## Architecture

`main()` (main.go) starts one goroutine per concern, each a `for { sleep; … }` loop, then runs the
presence loop (phone on WiFi → arrive/leave) itself: `runDisplay`, `runBootChecks`, `startWeb`,
`runAlbumMode`, `runDaylight`, `runBiorhythm`, `runAlarmScheduler`, `runPlugRules`, `runWater`,
`runEco`, `runVinyl`. They share package-level state structs, each guarded by its own mutex
(`presence`, `album`, `pomo`, `daylight`, `vinyl`, `game`, `settings`, `effects`).

Cross-cutting mechanisms to know before changing anything:

- **Devices**: `bulbPool` (web.go) holds one KLAP-encrypted session and a lock per Tapo device
  (KLAP client in main.go). `pool.call(host, "set_device_info", params)` changes a device;
  `pool.state` queries it; `pool.view` returns the cached state (updated by every successful
  call) — use `view` on hot paths like `/api/state` and the display.
- **One scene at a time**: `effects` (core.go). `effects.start(pool, c, name, label, dur, fn)`
  snapshots the bulbs, stops the previous scene (keeping the original snapshot) and runs `fn`;
  `fn` returning true restores the snapshot. Fireplace, sleep mode, screen sync, wake-up light,
  vinyl glow and Pomodoro looks are effects. Background loops (album colours, biorhythm, dusk
  auto-on, power modes) check `effects.active()` and step aside.
- **Settings vs config**: `settings` (core.go) is user-changeable, saved to
  `/etc/presence-lights-settings.json` on every `settings.update`; defaults are set in
  `settingsStore.load` *before* unmarshalling, so new fields get defaults automatically.
  `Config` (main.go, `/etc/presence-lights.json`) holds secrets and device IPs — never in the repo.
- **Brightness limits**: automations must pass brightness through `scaleBri` (animations: maps
  1–100 onto 1–AutoMax) or `capBri` (steady levels). Manual changes from `/api/set` are not limited.
  `glider` (glide.go) smooths colour changes since Tapo bulbs can't fade themselves.
- **"Dark"**: `darkNow(c)` (weather.go) combines sun elevation with the Open-Meteo forecast; use it
  rather than raw sun elevation.
- **Display pipeline**: `runDisplay` builds a `dispData` snapshot ~10×/s, `pickScreen` chooses the
  screen (priority: WiFi/boot, moods, Pomodoro, sleep, movie, vinyl, disco, music, clock/Lumi
  slot), `renderScreen` draws into a 128×64 `canvas` (oled.go), `oled.show` only writes changed
  frames over I2C. Expressions are moods: `setMood(name, duration)`, drawn in `drawMood`
  (mood.go); idle personalities in persona.go, short Lumi scenes in activities.go. Standby and
  power modes (`powerMode()`, eco.go) decide when it's off.
- **Web**: every handler is registered in `startWeb` (web.go) behind `auth(...)`; POSTs count as
  user interaction (`touchInteraction`). The page polls `GET /api/state` (one JSON with everything)
  and calls `POST /api/<feature>`. Tabs/Active-now/toast logic is at the bottom of index.html.
- **Logging for the user**: `activity.logf` (shown on the web page) vs `log.Printf` (log file only).
  `habitLog` records user actions with context to `habits.jsonl` (habit learning, phase 1).

## Gotchas

- **32-bit board**: `int` is 32 bits. Never do `int(t*rate)%n` on Unix-time-sized floats (it
  overflowed and crashed the display); use `cycle(t, rate, n)` (oled.go). That's why tests also
  run with `GOARCH=386`.
- **Memory is tight**: avoid per-request allocations of large buffers, keep loops' sleep
  intervals generous, and prefer cached state. The kernel is slimmed (`ARCH_FORCE_MAX_ORDER=7`)
  for this reason — see `buildroot/board/licheepi_nano/linux.fragment`.
- **BusyBox userland**: no `timeout`, limited `ps`/`ip`; shell scripts must be POSIX `sh`.
- **WiFi dongle (rtl8xxxu)** fails to start on weak power and doesn't support power-save;
  `S39wifi` resets it, `/usr/sbin/wifi-watchdog` restarts WiFi/reboots, and
  `/usr/sbin/health-watchdog` handles memory/CPU. These live in
  `buildroot/board/licheepi_nano/rootfs_overlay/` (copy changes to the board manually or via image).
- Hardware I2C for the OLED is on PE11 (SCL) / PE12 (SDA), enabled by the device-tree patch in
  `buildroot/board/licheepi_nano/patches/linux/`.
