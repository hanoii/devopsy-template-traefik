# Domains

## Wildcard URLs

With a base domain for the server, like `vm1.example.com`, every
environment can answer on a URL beside its own domains, named after its compose
project: `whoami-prod.vm1.example.com`. Set the base domain once, in this
Traefik's settings, as `PROXY_BASE_DOMAIN`. Traefik exports it to projects
as `BASE_DOMAIN` with devopsy's labels ([Roles, exports and
imports](https://github.com/hanoii/devopsy-cli/blob/main/docs/roles.md)):

```yaml
# this template's traefik service
- devopsy.role=proxy
- devopsy.export.BASE_DOMAIN=${PROXY_BASE_DOMAIN:-}
```

A project imports it, and each of the project's releases writes it into
the release's `devopsy-target.env`, unless the target sets
`PROXY_BASE_DOMAIN` itself (empty for no automatic URL). A release fails
while no proxy runs, unless the import ends in `?`.

devopsy-cli knows nothing of URLs. The project's router rule lists the
wildcard URL, its compose project name (`COMPOSE_PROJECT_NAME`, which
devopsy sets) under the base domain, beside its own domains:

```yaml
labels:
  - devopsy.import.PROXY_BASE_DOMAIN=proxy/BASE_DOMAIN
  - traefik.enable=true
  - traefik.http.routers.whoami-prod_web.rule=Host(`whoami-prod.vm1.example.com`) || Host(`example.org`)
```

How the project builds that rule for each environment is its own choice.

A router with no host to match, such as a release with no base domain
and no domains of its own, can match a `HostRegexp` instead. Traefik
requests no certificate for a `HostRegexp`, while a `Host` it cannot get
a certificate for logs an ACME error on every attempt.

Without a base domain, an environment answers only on the hosts its rule
names. Without a target, a rule can name a `*.localhost` host, which
browsers resolve to the local machine.

The DNS for wildcard URLs is one wildcard record, `*.vm1.example.com A
<server IP>`. With `PROXY_BASE_DOMAIN` set, `deploy` also requests one
wildcard certificate for all of them (`mnt/dynamic/public-wildcard.yaml`),
which avoids Let's Encrypt's limit of 50 certificates per domain a week.
It needs a DNS-01 resolver, set as `PROXY_WILDCARD_CERTRESOLVER`:

- `auto`: `le-dns01-selfhosted` when acme-dns is set up, else
  `le-dns01-cloudflare` with a token, else none;
- `le-dns01-selfhosted` or `le-dns01-cloudflare`;
- `none`, for one HTTP-01 certificate per wildcard URL.

With `le-dns01-selfhosted`, `devopsy acmedns` then lists the CNAME for
`_acme-challenge.vm1.example.com`.

### Search engines

Wildcard URLs are kept out of search engines. On every name under
`PROXY_BASE_DOMAIN`, Traefik answers `/robots.txt` itself, disallowing
every path, and adds `X-Robots-Tag: noindex, nofollow` to every response,
for a crawler that ignores robots.txt. A site's own domains are not
affected.

To have wildcard URLs indexed, the server's admin sets
`PROXY_WILDCARD_NOINDEX=false` ([Settings](running.md#settings)): each
site then serves its own robots.txt on its wildcard URL, and Traefik adds
no header. A change of the setting restarts Traefik once.

## Checking domains

```sh
devopsy @vm1-traefik domains whoami-prod          # one compose project's hosts
devopsy @vm1-traefik domains                      # every host, and the wildcards
devopsy @vm1-traefik domains whoami-prod --retry  # ask again for missing certificates
```

Given a compose project, `domains` checks the hosts its running
containers' Traefik rules name. Without one, it checks every host Traefik
routes, and the public wildcard. For each host it reports:

- what Traefik knows, from `lib/facts`: whether the host is routed, its
  resolver, how its certificate is issued, and the acme-dns CNAME it
  needs;
- from the server itself: DNS through 1.1.1.1 (over HTTPS), the
  certificate Traefik presents for the name, and a request through what
  DNS returns, so Cloudflare's proxy and its origin errors (521, 522, 525,
  526) are recognized;
- what to do next, like the CNAME to create, or "certificate ready: point
  its DNS at ...".

It then prints the `devopsy --probe` line that checks the same hosts from
the operator's machine (devopsy-cli). Hosts behind a Cloudflare Tunnel are checked
through Cloudflare, with the tunnel's connectors ([Behind a Cloudflare
Tunnel](tunnel.md)).

The server's public IP, for "this server" and the `--probe --ip` line, is
`PROXY_PUBLIC_IP` when set, else what 1.1.1.1 sees (`/cdn-cgi/trace`, so it
works behind NAT), else `PROXY_ACMEDNS_IP`, else the default route's. Only
host names reach the checks: a project's rule that names something else is
listed as not checked.

`--retry` writes a router file asking Traefik for the missing certificates
again (`lib/retry`, no restart), then checks again. Once every routed host
has a valid certificate, `domains` withdraws the request, and Traefik keeps
and renews the certificates without it. The checks run in the `curl`
service (profile `tools`), so the host needs no `curl` or `dig`.

## Project users' domains

On a server with project users, `lib/vet` records which project each
custom domain is, once the domain's DNS record shows it ([Project users'
labels](vet.md#custom-domains)) or the server's admin grants it
(`domains grant`, [Granting a domain](vet.md#granting-a-domain)).
`domains claims` lists that record:

```sh
devopsy @vm1-traefik domains claims
```

```
custom domains of project users (mnt/claims):
  shop.example.net  shop 5f3a9c1e7d2b4a60
    served by devopsy-shop  shop-prod  shop-prod-web-1 (running)
  www.example.org  blog 0123456789abcdef, waiting for older starts and other projects' containers
    starts of shop 5f3a9c1e7d2b4a60 up to generation 3
    served by devopsy-shop  shop-prod  shop-prod-web-1 (running)
custom domains the server's admin granted or blocked, whatever their TXT records say (mnt/grants):
  shop.example.net  shop 5f3a9c1e7d2b4a60
project users' containers whose Traefik labels lib/vet does not take, each held as serving every custom domain:
  devopsy-news  news-prod  news-prod-web-1 (running)
```

Each domain shows its project and id, and every project user's container
set to serve it: its user, compose project, name and state. A domain
that moved is waiting while a start of the old project's begun before
the move may still run, or another project's container serves it. A
domain with no project (`no project's`) was let go at the limit and is
kept only until such starts have ended. The last list is the containers
the vet holds as serving every domain, which keep any new domain from
going live until each is released again or removed.
