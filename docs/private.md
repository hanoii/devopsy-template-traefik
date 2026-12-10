# A proxy in front on a private network

A cache or a load balancer on another server can stand in front of this
one and reach its sites over a private network, the provider's or a VPN
such as WireGuard. It uses the `private` entrypoint: plain HTTP, on port
8083 in the container, published where `PROXY_PRIVATE_PORT` says.

```
visitor -> the proxy, on another server -> http://10.0.0.2:8083 (the private entrypoint) -> the site
```

By default the entrypoint is published on the host's loopback, which no
other server reaches, and nothing but Traefik itself gets in.

## Setting it up

1. Publish it on this server's private address:

   ```sh
   devopsy @vm1-traefik --vars set --show PROXY_PRIVATE_PORT   # 10.0.0.2:8083
   devopsy @vm1-traefik --reload
   ```

   `check` refuses a bare port, `0.0.0.0` and `::`, which would publish
   plain HTTP on every address of the server: Docker's published ports
   skip the host's firewall.

2. Let the proxy in by its address, with the header it passes the
   visitor's IP in:

   ```sh
   devopsy @vm1-traefik proxies add front CF-Connecting-IP 10.0.0.3/32
   ```

   A proxy that appends the visitor to `X-Forwarded-For` names that header
   instead ([Real client IPs](proxies.md)).

Every router that names no entrypoint is on `private` as well, so every
site answers the proxy with no change of its own. A site that names its
entrypoints adds `private` to them, for example
`traefik.http.routers.<name>.entrypoints=tunnel,private`. As on the
tunnel, a router with a `tls.certresolver` or `tls=true` label is a TLS
router, which never matches plain HTTP.

`devopsy @vm1-traefik --status` shows the entrypoint's address once it is
published past the loopback, and warns while no proxy may use it.

## Who gets in

Requests come in only from the ranges of the proxies `devopsy proxies`
lists, judged by the connection's address, never a header, and from
Traefik itself, for the hold's probes ([Stopped sites](hold.md)). Anything
else gets a 403, a container on this server included. Adding or removing
a proxy beside others changes who gets in without restarting Traefik.

Every proxy listed gets in, including those added for `websecure`, such as
Cloudflare's ranges, which cannot reach a private address.

From a proxy, the visitor's IP comes from the proxy's header, and the
proxy's `X-Forwarded-Proto` is kept, so applications build `https://` URLs
for visitors who came over HTTPS. Traefik keeps that header from the
private ranges only (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`,
`100.64.0.0/10` and `fc00::/7`): a proxy listed on another address gets
in, but its `X-Forwarded-Proto` becomes `http`. A visitor's `Forwarded`
header is removed, as on the other entrypoints.

## In front of a tunneled server

On a server whose sites come through a Cloudflare Tunnel, a cache on
another server can take the tunnel's requests and pass them on here. The
tunnel's route then sends its hostnames to `http://origin.tunnel:8081`.
Traefik answers to `origin` on the `tunnel` network as well as to
`traefik`, so the same route works whether the connectors run here,
straight to Traefik, or on the cache's server, where the cache takes the
`origin` alias. The cache passes `CF-Connecting-IP` on, which is the
header to add it with.

`domains` still checks such a site through Cloudflare, as a tunneled one.
A site reached only through a proxy in front of a server without a tunnel
is checked as a direct one, so its DNS shows the proxy's address, not this
server's.
