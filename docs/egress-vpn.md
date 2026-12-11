# WireGuard VPN egress

Optional. The base `docker-compose.yml` is unchanged; VPN is a **separate deployment**,
not an overlay, because the app must join the WireGuard sidecar's network namespace
(`network_mode: service:wireguard`), and Compose forbids a service that also declares
its own `networks:` — which the base `artex` service does. So VPN egress uses a
dedicated compose file that starts from the base and replaces the app's network
attachment.

## Egress modes

The engine's egress is one of three, selected by deployment:

| Mode | How |
|---|---|
| `direct` | base `docker-compose.yml` (no proxy, no VPN) |
| `proxy` | the proxy pool / `global_proxy` setting (HTTP/SOCKS5 upstream) |
| `vpn` | a dedicated compose file with a WireGuard sidecar (below) |

An `egress_mode` setting validates the value so a typo cannot silently fall back
to direct.

## VPN deployment (dedicated file)

1. Put your provider's client config at `./secrets/wg0.conf` (never commit it;
   the `[Peer] AllowedIPs` should exclude your management LAN so the console stays
   reachable).
2. Start from the base file with a VPN variant that (a) adds the `wireguard`
   service (`lscr.io/linuxserver/wireguard`, `NET_ADMIN`) mounting `wg0.conf`, and
   (b) gives `artex` `network_mode: "service:wireguard"` and **drops** its
   `networks:` block. Publish the console port (8787) on the sidecar.
3. Scope and egress controls still apply in front of the VPN: the agent does not
   bypass the egress-guard or frozen `task_scope_egress` — the VPN is the upstream.

## Why not an overlay

`docker-compose.yml`'s `artex` service lists `networks: [default, runner-net]`.
Compose rejects `network_mode` together with `networks` on the same service, so a
`-f docker-compose.yml -f overlay.yml` that sets `network_mode` fails to merge
(`mutually exclusive network_mode and networks`). A full copy that omits `networks`
on `artex` is the correct shape; that file is left to the operator because the
sidecar config and ports are provider-specific.
