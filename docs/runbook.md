# Runbook

## Build and test

```bash
make test     # unit tests (runs Go in Docker if no local toolchain)
make vet
make image    # builds emby-policy-proxy:local
```

## Deploy (Phase 0: pass-through and capture)

1. Copy `deploy/policy.example.yaml` to `deploy/policy.yaml` and set `emby.url`.
2. Set `network.trusted_proxies` to the address Caddy connects from:
   - Caddy on the NAS host, proxy port published on `127.0.0.1:8080`: the Docker bridge gateway
     of the compose network (`docker network inspect deploy_default`).
   - Caddy in Docker on a shared network: Caddy's container subnet.
   Check it by looking at `client_ip` in the proxy log. If it shows a Docker address instead of
   the visitor's public address, the peer is not in `trusted_proxies`.
3. Create `deploy/.env` with `POLICY_LAN_BIND=<NAS LAN IP>` so the test listener (8081) and admin
   port (9090) are reachable from the LAN. Leave `POLICY_PROXY_BIND` at `127.0.0.1` unless Caddy
   runs on another machine.
4. `docker compose -f deploy/docker-compose.yml up -d --build`
5. Merge `deploy/Caddyfile.snippet` into the existing Caddyfile and reload Caddy.

## Emby settings to check

- Secure connection mode: handled by reverse proxy. External domain and public HTTPS port set.
- LAN networks: the real LAN CIDRs only. Do not add the Docker bridge subnet.
- Every user has a password; "allow local login without password" is off.
- Ports 8096/8920 are not forwarded on the router.

## Capturing fixtures

1. Set `capture.enabled: true` and restart the container.
2. Play something on each client. Each PlaybackInfo call writes one JSON file under
   `/var/lib/policy/captures/<client>/` in the `policy_state` volume.
3. Copy the useful ones into `fixtures/<client>/<scenario>.json`.

Tokens, cookies and client addresses are redacted. Media file paths and item names inside
`MediaSources` are not: review a capture before committing it.

At home, add `http://<NAS LAN IP>:8081` as a second server address in a client to exercise the
proxy without going through the WAN. That listener never trusts forwarding headers.

`scripts/fetch-openapi.sh http://EMBY_LAN_IP:8096` saves the server's API description to
`fixtures/openapi.json`.

## Phase 0 acceptance

Verified locally against a mock upstream with real Caddy:

- [x] Spoofed `X-Forwarded-For` / `X-Real-IP` from a client is overwritten with the real peer.
- [x] Admin paths return 403 through Caddy; `/System/Info/Public` stays open.
- [x] Stopping the proxy container: Caddy serves the next request from Emby directly (about
      0.5 s for the first request), and routes back when the proxy returns.
- [x] PlaybackInfo is captured with no token in the file; traffic is byte-identical.
- [x] Range requests, unbuffered streaming and WebSocket upgrades pass through (unit tests).
- [x] Container healthcheck reports healthy.

To verify on the real server:

- [ ] Every client in `docs/compat-matrix.md` plays, seeks and resumes remotely.
- [ ] Emby's dashboard shows the visitor's public IP and treats the session as remote.
- [ ] Same result while the proxy container is stopped (Caddy fallback path).
- [ ] `/emby/System/Ping` answers 200 through both upstreams (Caddy health check).
- [ ] 4K remux throughput through the proxy on LAN is at least 100 Mbps.
- [ ] `curl -H 'X-Forwarded-For: 192.168.1.5' https://<host>/emby/System/Info/Public` from outside
      is logged by Emby with the real public IP.
- [ ] Fixtures exist for at least 5 client types and `fixtures/openapi.json` is saved.

## Rollback

1. Fastest: in the Caddyfile, change `reverse_proxy POLICY_ADDR EMBY_LAN_IP:8096` to
   `reverse_proxy EMBY_LAN_IP:8096` and reload Caddy.
2. `docker compose -f deploy/docker-compose.yml stop policy`: Caddy fails over to Emby by itself.
