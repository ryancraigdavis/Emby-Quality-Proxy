# Client compatibility matrix

Fill in from captures and proxy logs (`kind` field) during Phase 0. Re-check after each Emby upgrade.

| Client | Reported `Client` string | Calls PlaybackInfo | Profile in body | Uses `TranscodingUrl` | Direct path used | HLS paths | Plays / seeks / resumes via proxy |
|---|---|---|---|---|---|---|---|
| Samsung Tizen | | | | | | | |
| LG webOS | | | | | | | |
| Android TV / Fire TV | | | | | | | |
| Android phone | | | | | | | |
| iOS | | | | | | | |
| Apple TV | | | | | | | |
| Roku | | | | | | | |
| Web | | | | | | | |
| Emby Theater | | | | | | | |
| Infuse | | | | | | | |

## Notes per client

Record anything a rule will depend on: pre-flight calls with `IsPlayback=false`, clients that skip
PlaybackInfo or send no `DeviceProfile`, and the exact `VideoRange` and codec strings seen.
