# Proxies

The `proxies` plugin and the forwarded headers: how a request from a trusted proxy in front gets its visitor's IP, and what no visitor may set. Code: `plugins-local/.../proxies/`, `commands/proxies`, `static_env` in `lib/common.sh`. The Yaegi rules hold for every plugin, `hold` too.

## The plugin and the headers

- `devopsy proxies add` warns of a range sharing addresses with Docker's networks or address pools, never refuses it: the e2e tests list the `traefik` network's subnet to be a proxy from a container.
- `devopsy proxies` keeps the proxies in `mnt/proxies/proxies.conf` and writes `mnt/dynamic/proxies.yaml` (the middleware and its ranges), which needs no restart, and `mnt/proxies/ranges`, every proxy's, for the private entrypoint's allow list (`internals/private.md`).
- The plugin maps a request from a proxy's ranges to the visitor's IP from that proxy's header by changing the request's remote address, from which Traefik then builds X-Forwarded-For.
- Proxies that send X-Forwarded-For or X-Real-Ip get `websecure`'s forwarded-headers trust (`static_env`, from `mnt/proxies/forwarded-ips`), since Traefik strips those headers from an untrusted peer before middlewares run; `private`'s trust is in `internals/private.md`.
- The plugin reads the visitor from the proxy's header before removing any header, since X-Real-Ip is among those it removes and may be the proxy's own.
- A proxy naming a header other than X-Forwarded-For passes no X-Forwarded-For, with its header or without: on an entrypoint trusting it for forwarded headers (`private`, which trusts the private ranges) a client's own would reach the app.
- For a request from a proxy only X-Forwarded-For (from a proxy naming it) and X-Forwarded-Proto are the proxy's, and the plugin sets the rest as Traefik does for an untrusted peer (X-Forwarded-Host from the Host, -Port by Traefik's rule, -Uri, -Method and -Prefix, the TLS client certificate's two and X-Real-Ip removed, X-Real-Ip then set from the proxy's header): an entrypoint trusting the proxy keeps every X-Forwarded-* it passes on, and Cloudflare passes its visitor's own, so a visitor would set the host an app builds links on.
- Accepted: a load balancer's own X-Forwarded-Host and X-Forwarded-Port are replaced too.
- A visitor's `Forwarded` is removed on every entrypoint that reaches apps, for every request (`forwarded@file`, a headers middleware `static_env` puts on `websecure`, `tunnel` and `private`, first on `websecure` and after the allow list on the other two), since Traefik never sets or removes RFC 7239's header and an app trusting Traefik as its reverse proxy takes its host and proto from it.
- Accepted: a proxy in front that speaks only `Forwarded` loses it, which Traefik never read for the client IP anyway.
- `web` gets no `forwarded@file`: it only redirects (a project would need a router above the redirect's priority to reach an app there), and its internal routers (the redirect and ACME's) are built before the file provider loads, so a file middleware there would fail them at every start.
- A file middleware goes only on entrypoints without internal routers, as `proxies@file` and `tunnel@file` do.

## Loading plugins

- A plugin that fails to load stops Traefik (`TRAEFIK_EXPERIMENTAL_ABORTONPLUGINFAILURE=true`): skipped, the entrypoints' lists still name it and every router is dropped while the container looks healthy, whereas stopped, `up --wait` fails and the release rolls back.
- A changed plugin needs a new container, since Traefik loads plugins only when it starts: `deploy` keeps their checksum in `PROXY_PLUGINS_SUM`, the `devopsy.plugins` label, so a change recreates Traefik.

## Yaegi

- Plugins use the standard library only and pass `yaegi test` as well as `go test` (AGENTS.md, Checks), at Traefik's Yaegi version.
- A plugin never wraps the ResponseWriter: Yaegi hands a wrapper to Go code as ResponseWriter and Hijacker only, never Flusher, so a response through it goes out only as Go's buffer fills (websockets still work).
- An http-wasm plugin cannot call the next handler twice.
- A `for` statement's variable is per iteration under Yaegi, so an assignment to it in the body never reaches the next one (write `page := 1; for {`).
- A map index on the left of a multiple assignment stores nothing under Yaegi (`m[k], err = f()`), so assign through a plain variable.
- Goroutines running the same `select` at once deadlock in it under Yaegi, never woken by its `time.After`, so a request's waits are `time.Sleep` then `ctx.Err()`, and only one reader goroutine selects.
- An interpreted function with unnamed parameters panics when Go code calls it under Yaegi (`reflect.Set`), so name them (`_` counts).
- To try a proxy without a target, add one for Docker's gateway range (for example `192.168.0.0/16` on OrbStack) and send its header through a whoami.
