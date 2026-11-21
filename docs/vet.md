# Project users' labels

On a server with project users
([devopsy-cli's project users doc](https://github.com/hanoii/devopsy-cli/blob/main/docs/project-users.md)),
each project's containers run through devopsy's door, which checks their
compose keys. Traefik reads every container's labels, so a project's
`traefik.*` labels could otherwise route another project's domain, take
a share of another site's requests through a service of the same name,
send requests to any address, or reach Traefik's own API. The door
leaves those labels to a program of the server's admin, a vet, and this
template's `lib/vet` is that program for Traefik.

The vet allows the labels the devopsy site templates write, in the
shapes they write them, and refuses every other `traefik.*` label. It
matches them literally: it never parses Traefik's rule language, so a
rule that means the same thing written another way is refused too.

## Setting it up

The vet runs on the host, with the host's `jq`. devopsy-server installs
`jq` and `flock`; on a server with project users, a release of Traefik
refuses before anything changes when either is missing (its `check`).

Set it only once every project user's environments run on names of the
form below, `<compose name>_<word>`, as the devopsy site templates (whoami,
drupal11, registry) write them: from then on, the door refuses any start
whose labels the vet refuses. In the deploy user's
`~/.config/devopsy/config.yaml`, name the script in Traefik's current
release, under the server's release root (the deploy user's home unless
`releases: root` says otherwise):

```yaml
door:
  vets:
    - prefix: traefik.
      command: /home/devopsy/traefik/prod/current/.devopsy/lib/vet
```

Through `current`, a rollback of Traefik rolls its vet back with it. With
no Traefik released, the vet cannot run, and the door refuses every start
that has `traefik.*` labels.

The vet reads this server's settings from `mnt/vet/`, which `deploy`
writes from Traefik's settings: the base domain (`PROXY_BASE_DOMAIN`),
the entrypoints and certificate resolvers below, and `PROXY_VET_HOSTS`,
the most custom domains one project may hold across its environments
(20 unless set). A changed setting reaches the vet with Traefik's next
`--reload` or release.

A server with project users needs the wildcard certificate of its base
domain (a DNS-01 resolver for `PROXY_WILDCARD_CERTRESOLVER`, [Domains](domains.md)):
without it, every environment's address is a certificate of its own, and
Let's Encrypt allows 50 a week under one registered domain, for every
account and server that uses it.

## What a project may set

For the environment `prod` of a project `shop`, its compose name
`shop-prod`:

- `traefik.enable=true`, nothing else.
- `traefik.docker.network`: a network of the compose file's own, named
  `shop-prod_<word>`, or a shared network the project may join (`joinable`
  in its entry, Traefik's `traefik` for example).
- Routers, services and middlewares named `shop-prod_<word>`, a word of
  lowercase letters, digits and hyphens, never the compose name alone.
  devopsy's names never hold `_`, and neither do the names Traefik makes
  up for a container (`<service>-<project>`), so no two projects' names
  meet. A container Traefik routes names its service, with a port, and
  has a router; a router with more than one service on its container
  names the one it sends to.
- A router's `rule`, one of:
  - ``Host(`<name>`)``, several joined by ` || ` with one space on each
    side;
  - the same in parentheses, followed by `` && (Method(`GET`) || Method(`HEAD`))``,
    as the registry's pull router writes it;
  - ``HostRegexp(`^app\.localhost$`)``, the templates' rule while they
    have no host.
- A router's `entrypoints`, among `web`, `websecure` and `tunnel`; its
  `priority`, a number; `tls=true`; `tls.certresolver`, among
  `le-http01`, `le-dns01-selfhosted` and `le-dns01-cloudflare`; its
  `service`, the project's own; its `middlewares`, the project's own and
  `hold@file` ([Stopped sites](hold.md)). A project's own name may end
  in `@docker`.
- A service's `loadbalancer.server.port`, a number, and
  `loadbalancer.server.scheme`, `http`, `https` or `h2c`.
- A middleware's `basicauth.users`, empty or `<user>:<hash>` joined by
  commas (a user of lowercase letters, digits, dots, hyphens and
  underscores, a hash with no space or comma), and `headers.stsseconds`,
  a number.

Everything else under `traefik.` is refused, for example a service's
`loadbalancer.server.url`, a health check, `tls.domains`, TCP and UDP
routers, `traefik.tls.*`, and middlewares such as `forwardauth` or
`plugin`. So is a label key not in lowercase or holding a character that
is not plain ASCII, a value with a line break or a control character,
and a value over 4096 characters. A literal `$` (`$$` in a compose file)
is read as one.

### Names

A name is lowercase letters, digits, hyphens and dots, with at least
one dot and none first or last, its last part not a number: no
wildcard, no address. Each name a router serves is listed in its rule.

Under the base domain (`vm1.example.com`), a project's environment has
one address, `shop-prod.vm1.example.com`, and no other: the base itself
and every other name under it are refused. A name of that form is that
environment's, so the admin serves none of them from a site of their own.

Any other name is a custom domain. A custom domain is served once a DNS
TXT record shows that the project controls it: `_devopsy.<domain>`,
holding the project's id (16 hexadecimal digits, `DEVOPSY_PROJECT_ID` in
the project's `devopsy --env`). One record covers one name, never the
names under it, and it stays as long as the site uses the domain.

## What a refusal says

The door runs the vet before a start and before a release goes live, so
a refusal comes while nothing has changed. The vet says every problem of
the file at once, each in its own message, then the door says how many
there were:

```
devopsy: error: service web: the Traefik router myapp_web must be named shop-prod_<something>
devopsy: | label: traefik.http.routers.myapp_web.rule
devopsy: | on this server a project's routers, services and middlewares start with its compose name and an underscore, so no two projects share one
devopsy: | to fix it:
devopsy: | rename it in every label that holds it, for example traefik.http.routers.shop-prod_web.rule (in the compose file: ${COMPOSE_PROJECT_NAME}_web)
devopsy: error: refused by this server's check of the project's traefik.* labels: 1 problem, above, so nothing would start
```

A message about a label starts with its compose service (`service web:`)
and names the label's key, which is what to look for in the compose
file; its fix names the label to write, the name filled in. Names from a
devopsy template older than the `_` names (`shop-prod`, `shop-prod-hsts`)
are said together, with their new names: updating the template fixes
them.

A message about a custom domain starts with the domain and gives the
record to create. The values of `basicauth.users` are never shown.

What only the server's admin can fix (no `jq` on the host, `mnt/vet/`
unreadable, a project with no id yet) is said for the admin, followed by
devopsy's code for the project user to pass on
([W0011](https://github.com/hanoii/devopsy-cli/blob/main/docs/codes.md#w0011-and-w0012)).
