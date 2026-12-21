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

1. Publish it on this server's private IPv4 address:

   ```sh
   devopsy @vm1-traefik --vars set --show PROXY_PRIVATE_PORT   # 10.0.0.2:8083
   devopsy @vm1-traefik --reload
   ```

   `check` refuses a bare port and `0.0.0.0`, which would publish plain
   HTTP on every address of the server, since Docker's published ports
   skip the host's firewall. It also refuses an IPv6 address: Traefik's
   networks are IPv4 only, so Docker would pass the port through its
   userland proxy, and every request would come from Docker's gateway
   instead of the proxy.

   If the address is not up yet when Docker starts Traefik at boot,
   Docker fails to start it and never tries again, so every site on the
   server stays down. `devopsy --server-setup` turns on
   `net.ipv4.ip_nonlocal_bind`, with which Traefik starts anyway and
   answers on the address once it is up. `check`, which every release
   runs, and `--status` warn while that setting is off, and while the
   address is not on the server.

2. Let the proxy in by its address, with the header it passes the
   visitor's IP in:

   ```sh
   devopsy @vm1-traefik proxies add front CF-Connecting-IP 10.0.0.3/32
   ```

   A proxy that appends the visitor to `X-Forwarded-For` names that header
   instead ([Real client IPs](proxies.md)).

Every router that names no entrypoint is on `private` as well, so a site
answers the proxy with no change of its own, unless its router has a
`tls.certresolver` or `tls=true` label. Either makes it a TLS router,
which never matches plain HTTP, here as on the tunnel: such a site needs a
second router on `private`, without TLS, with the same rule and
middlewares (`hold@file`, basic auth and the like), or the proxy's
visitors get past them:

```
traefik.http.routers.<name>-private.rule=Host(`shop.example.com`)
traefik.http.routers.<name>-private.entrypoints=private
traefik.http.routers.<name>-private.middlewares=hold@file
```

Never name it `private-<name>`: Traefik gives that name to its own copy
of `<name>` on `private`, and keeps one of the two at random.

A site that names its entrypoints adds `private` to them, for example
`traefik.http.routers.<name>.entrypoints=tunnel,private`.

`devopsy @vm1-traefik --status` shows the entrypoint's address once it is
published past the loopback, and warns while no proxy may use it.

## Who gets in

Requests come in only from the ranges of the proxies `devopsy proxies`
lists, judged by the connection's address, never a header, and from
Traefik itself, for the hold's probes ([Stopped sites](hold.md)). Anything
else gets a 403, a container on this server included. Every proxy listed
gets in, including those added for `websecure`, such as Cloudflare's
ranges, which cannot reach a private address.

A proxy added or removed beside others changes who gets in without
restarting Traefik, unless it names `X-Forwarded-For` or `X-Real-Ip`,
whose ranges `websecure` trusts for forwarded headers, a static setting.

From a proxy, the visitor's IP comes from the proxy's header, and the
proxy's `X-Forwarded-Proto` is kept, so applications build `https://` URLs
for visitors who came over HTTPS. A client's own `X-Forwarded-For` never
passes through a proxy that names a header of its own, and a visitor's
`Forwarded` header is removed, as on the other entrypoints.

Traefik keeps forwarded headers on this entrypoint from the private ranges
only: `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16` and `100.64.0.0/10`.
A proxy listed on another address gets in, but its `X-Forwarded-Proto`
becomes `http`, and with `X-Forwarded-For` or `X-Real-Ip` as its header,
its visitor's IP is lost too.

## Taking the server out before it stops

The proxy in front can learn that Traefik is about to stop, at a release
of Traefik or at the server's shutdown, before Traefik refuses anything.
Traefik answers its ping on `private` for the host `ping.invalid`: 200
while it serves, and 503 from the moment it is told to stop. It then
keeps accepting requests on every entrypoint for `PROXY_ACCEPT_GRACE`
(5s unless set, from 1s to 45s), and gives those in flight up to 10
seconds more. Have the proxy probe the ping, and take the server out
after fewer failed probes than fit in the grace, for example with
Varnish:

```vcl
probe traefik {
    .request = "HEAD / HTTP/1.1"
        "Host: ping.invalid"
        "Connection: close";
    .interval = 1s;
    .window = 3;
    .threshold = 2;
}
```

Here two failed probes in a row take the server out, within about 2
seconds. A probe that needs longer needs a longer grace:

```sh
devopsy @vm1-traefik --vars set --show PROXY_ACCEPT_GRACE   # 15s
devopsy @vm1-traefik --reload
```

At the server's shutdown, Traefik stops before the sites behind it,
which still answer through its grace, and starts after them: its
`devopsy.shutdown.priority` label is 100 (devopsy-cli's ordered
shutdown).

## In front of a tunneled server

On a server whose sites come through a Cloudflare Tunnel, a cache on
another server can take the tunnel's requests and pass them on here. The
tunnel's route then sends its hostnames to `http://origin.tunnel:8081`.
Traefik answers to `origin` on the `tunnel` network as well as to
`traefik`, so the same route works whether the connectors run here,
straight to Traefik, or on the cache's server, where the cache takes the
`origin` alias. The cache holds the `proxy` role there, in Traefik's
place: with both on one `tunnel` network, each would get some of the
connectors' requests. The cache passes `CF-Connecting-IP` on, which is the
header to add it with.

A cache in front of several servers tells them apart by the port a
route names: `http://origin.tunnel:8081` for one server's sites,
`http://origin.tunnel:8091` for another's. A connector for the cache's
tunnel that runs here instead, as a standby while the cache's server
restarts (devopsy-template-cloudflared's
[Handover](https://github.com/hanoii/devopsy-template-cloudflared/blob/main/docs/handover.md)),
sends this server's sites to the same port, so Traefik must listen
there. Set it on each server whose routes name a port other than
8081:

```sh
devopsy @vm2-traefik --vars set --show PROXY_TUNNEL_PORT   # 8091
devopsy @vm2-traefik --release
```

Any port from 1024 to 65535 works, except 8080, 8082 and 8083, which
Traefik's other entrypoints use. The server's own tunnel's routes then
name that port too (`http://traefik.tunnel:8091`). Traefik listens on one
port only, so on a server whose own tunnel already routes to 8081, its
sites answer 502 from that release until the routes are changed in the
dashboard: set the port before the server's own tunnel has routes, or
change the routes right after the release.

`domains` still checks such a site through Cloudflare, as a tunneled one.
A site reached only through a proxy in front of a server without a tunnel
is checked as a direct one, so its DNS shows the proxy's address, not this
server's.
