# Runbook

## What it does

Before playing, every Emby player sends a `PlaybackInfo` request listing what it claims it can
play. Caddy routes only that request through this app. The app edits the claim according to
`policy.yaml`, so Emby transcodes what the player is not allowed to receive directly:

- `av1: false` removes AV1 from the player's direct-play and transcode-target lists.
- `max_bit_depth: 10` adds a condition that video above 10-bit must be transcoded.

The app also reads Emby's answer and withdraws direct play if Emby still offers it for blocked
media. Video, images and websockets never pass through the app.

## Rules

`defaults` apply to every player. Each entry under `players` is an exception: the first entry
whose `match` fits overrides the fields it sets. See `deploy/policy.example.yaml`.

To allow-list a player, find what it reports on Emby's Devices page (app name and device name),
or in this app's log (`identity` in each `playbackinfo decision` line), and add an entry.
Restart the app after editing `policy.yaml`.

`mode: observe` logs what would change without changing anything.

## Deploy on TrueNAS

1. Push to `main`. The `publish` workflow tests the code and pushes
   `ghcr.io/ryancraigdavis/emby-quality-proxy:latest`.
2. Put `policy.yaml` (from `deploy/policy.example.yaml`, with `emby.url` set) in
   `/mnt/main_storage/emby-quality-proxy/`.
3. Apps > Discover Apps > Install via YAML, paste `deploy/truenas-app.yaml`.
4. Replace the Emby site block in the Caddyfile with `deploy/Caddyfile.snippet` and reload Caddy.

To update: push, then restart the app in TrueNAS (it pulls `latest` on start).

If the app cannot read `policy.yaml`, the container runs as uid 568 (`apps`): make the file
readable by that user.

## Players at home

Rules only apply to players that connect through Caddy. On each home device, set the Emby
server address to the public hostname instead of `NAS_LAN_IP:8096`.

## Checking it works

App log, one line per PlaybackInfo call that the rules touched:

- `request_changes`: what was edited in the player's claim.
- `response_changes`: direct play withdrawn from Emby's answer.
- `unenforced` (level WARN): blocked media that Emby still offers directly and the app could
  not prevent. This happens when a player sends no `DeviceProfile`.

In Emby's dashboard the session shows as transcoding with reason "video codec not supported",
"video bit depth not supported" or, for players that claim every codec, "video resolution not
supported" (the AV1 block is expressed as an impossible resolution limit).

## If the app is down

Caddy sends PlaybackInfo straight to Emby within about half a second, so playback behaves as it
did before the app existed. Traffic returns to the app about 15 seconds after it comes back.

## Rollback

Restore the single `reverse_proxy` line in the Emby site block and reload Caddy, or stop the app.

## Development

```bash
make test     # unit tests (runs Go in Docker if no local toolchain)
make vet
make image    # builds emby-policy-proxy:local
```

Behaviour was checked against a local `emby/embyserver:4.10.2.0` with generated H.264, HEVC
10-bit, HEVC 12-bit and AV1 clips. Re-check after an Emby upgrade.
