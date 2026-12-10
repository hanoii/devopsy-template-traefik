# Private

The `private` entrypoint, for a proxy in front of the server on another one, over a private network. Code: `static_env` and `check_settings` in `lib/common.sh`, `commands/proxies`, `compose.yaml`.

- The entrypoint is static and always there (`:8083`, plain HTTP), published on `PROXY_PRIVATE_PORT`, the host's loopback unless set, so a proxy added later is no change to Traefik's static settings.
- `check_settings` refuses a `PROXY_PRIVATE_PORT` with no address or on every address (a bare port, `0.0.0.0`, `::`): the entrypoint is plain HTTP, and Docker's published ports skip the host's firewall.
- `private-allow@file` comes first on it and lets in, by the connection's address, only the ranges of every proxy `devopsy proxies` lists (`mnt/proxies/ranges`) and `127.0.0.1/32`: Traefik is on every project's network.
- `private-allow@file` keeps `127.0.0.1/32` for the hold's probes, as `tunnel-allow@file` does (`internals/tunnel.md`).
- `private-allow@file` is a dynamic file, rewritten by `static_env`, so a proxy added or removed restarts Traefik only when `devopsy proxies` did before (`internals/proxies.md`).
- The entrypoint's forwarded-headers trust is static, the private ranges in `compose.yaml`, never the proxies' ranges: in `mnt/traefik.env` those would restart Traefik on every proxy added, and the allow list already narrows who gets in.
- It takes `forwarded@file`, and `proxies@file` while proxies are listed, as `websecure` does.
- It is a default entrypoint on every server, beside `tunnel` or beside `web` and `websecure`: only a proxy listed reaches it, and every site then answers the proxy with no label of its own.
- Traefik splits a router on `private` and another entrypoint into one per entrypoint, `<entrypoint>-<name>`, since each has middlewares of its own (`internals/hold.md` for the names).
- `lib/facts` takes a host whose routers are on `tunnel`, `private` aside, for a tunneled one.
- Traefik answers to `origin` on the `tunnel` network beside `traefik`, so a tunnel's route to `http://origin.tunnel:8081` also fits a server where a cache in front takes that alias.
