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

The vet runs on the host, with the host's `jq` and `flock`.
devopsy-server installs both; on a server with project users, a release
of Traefik refuses before anything changes when either is missing (its
`check`). It looks up DNS records in a container of Traefik's `curl`
image, which every release of Traefik pulls.

A custom domain is verified by its project's id, and a project user made
before devopsy gave project users ids has none: before setting the vet,
run `--project-users add` again on the server for each such project,
which gives it one (`devopsy --project-users` lists each project's id).
Without an id, every start of a file with a custom domain is refused,
for the server's admin to fix.

Until it is set, the door refuses every project user's `traefik.*`
label (devopsy-cli's code `W0013`), so set it once Traefik is released,
at a time when no project user's command is starting containers: from
then on, the door refuses any start whose labels the vet refuses, and a
start begun before is never checked. A project user's environment still
running on names older than the form below, `<compose name>_<word>`, as
the devopsy site templates (whoami, drupal11, registry) write them,
keeps running, and takes them at its next release with a current
template; until it does, no project can take a custom domain, so each
project with one publishes its record ([Custom domains](#custom-domains))
meanwhile. In the deploy user's `~/.config/devopsy/config.yaml`, name
the script in Traefik's current release, under the server's release root
(the deploy user's home unless `releases: root` says otherwise):

```yaml
door:
  vets:
    - label: traefik.*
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
  meet. Traefik also names its copy of a router on each entrypoint
  `<entrypoint>-<router>`, so a compose name may not start with an
  entrypoint's name and a hyphen (`web-`, `websecure-`, `tunnel-`,
  `private-`): `private-shop-prod_web` would be both a router of project
  `private-shop` and Traefik's copy of `shop-prod_web` on `private`. A container Traefik routes names its service, with a port, and
  has a router; a router with more than one service on its container
  names the one it sends to.
- A router's `rule`, one of:
  - ``Host(`<name>`)``, several joined by ` || ` with one space on each
    side;
  - the same in parentheses, followed by `` && (Method(`GET`) || Method(`HEAD`))``,
    as the registry's pull router writes it;
  - ``HostRegexp(`^app\.localhost$`)``, the templates' rule while they
    have no host.
- A router's `entrypoints`, among `web`, `websecure`, `tunnel` and
  `private`, or `tunnel` and `private` alone on a server whose sites are
  all tunneled (`PROXY_TUNNEL_ONLY=true`); its
  `priority`, a number; its `respondingtimeouts.readtimeout`, a
  duration `<n>s`, `<n>m` or `<n>h` above 0, at most the server's
  `PROXY_VET_READ_TIMEOUT` (600s unless set, [Slow
  uploads](running.md#slow-uploads)); `tls=true`; `tls.certresolver`, among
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
`plugin`. So is a `traefik.` label key not in lowercase or holding a
character that is not plain ASCII, a look-alike of one of its letters
included, a value with a line break or a control character,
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

Any other name is a custom domain ([Custom domains](#custom-domains)).

## Custom domains

A custom domain is served once a DNS TXT record shows that the project
controls it, or once the server's admin grants it to the project
([Granting a domain](#granting-a-domain)). The record:

```
name:  _devopsy.shop.com
type:  TXT
value: 5f3a9c1e7d2b4a60
```

The value is the project's id, 16 hexadecimal digits, which devopsy
gives each project user (`DEVOPSY_PROJECT_ID` in the project's `devopsy
--env`, and `--project-users` on the server). One record covers one name,
never the names under it: `shop.com` and `www.shop.com` each need one.
The record stays as long as the site uses the domain.

The vet looks the record up the first time an environment of the project
serves the domain, from the server, over DNS over HTTPS to 1.1.1.1, so a
record just added is seen once it is published, and gives up after 20
seconds. Then it records that the domain is the project's, in
`mnt/claims`, and later starts read that record and ask DNS nothing: a
DNS outage refuses no start of a domain already verified. An answer of
the resolver's that is an error (`SERVFAIL`, `REFUSED`) is said as the
domain's DNS failing, not the server's. Every environment of the project
may serve its domains.

A domain goes live for a project only once no container of another
project user's is set to serve it, running or stopped: until then, the
project's starts are refused, the refusal naming those containers. Only
the server's admin can end a wait on a container whose user is not in
the list of project users (a project user removed with its containers
left, or one made before devopsy gave project users ids), by taking it
down or by giving its project an id (`--project-users add` again), so
that refusal is said for the admin.

### Moving a domain

Whoever controls a domain's DNS decides which project serves it. To move
a domain from one project user to another, set its record to the new
project's id, replacing the old value. At the new project's next start
or release the domain becomes its own, and from then on:

- every start of the old project's from a compose file that serves the
  domain is refused, a release, a rollback or a one-off command of a
  service that does not serve it included, while its running site goes
  on serving the domain, the refusal saying that the domain is no
  longer the project's until the new project's site serves it;
- the new project's starts are refused until the old project has
  released without the domain and removed its stopped containers that
  still name it, and until any command of the old project's begun before
  the move has ended; meanwhile, it can release without the domain.

The new project then needs nothing more: its next start or release
serves the domain. Setting the record back to the old project's id
alone moves the domain back the same way: while the record holds both
ids, the domain stays the new project's. Two projects swapping domains
each release once with neither, then add the domain they gained.

When the old project never releases again, the server's admin takes its
containers down as the deploy user (`docker compose -p <compose name>
down`), and the new project's next start passes.

### Granting a domain

The server's admin can say which project serves a custom domain, with no
TXT record, for example for a client whose DNS someone else manages (the
domain itself still has to point at the server):

```sh
devopsy @vm1-traefik domains grant shop.com shop
```

`shop` is a project user of the server, added before the grant. Each name
is granted by itself: `shop.com` and `www.shop.com` each need a grant.

A grant goes before the TXT record. The project can use the domain in its
Traefik labels, and its next reload or release will route the domain to it.
Every other project's reload or release with the domain is refused, whatever
the record says. If another project uses
the domain now, its site keeps running: remove the domain from that
project's Traefik labels and release that project first, as when a changed
record moves it ([Moving a domain](#moving-a-domain)).

To take the domain back:

```sh
devopsy @vm1-traefik domains revoke shop.com
```

The project's site keeps running, but the project's next reload or release
will fail unless the domain has its TXT record or is removed from the
project's Traefik labels, as if the project had never had the domain.

### Blocking a domain

```sh
devopsy @vm1-traefik domains block shop.com
devopsy @vm1-traefik domains unblock shop.com
```

While a domain is blocked, no project user can reload or release with
it, whatever its TXT record says. A site using it keeps running, but its next
reload or release will fail unless the domain is removed from its Traefik
labels. A grant to a project also removes the block.

After `unblock`, a project that already had the domain has it again, until
the TXT record names another project.

### A grant's project

A grant holds the project's id, so a project removed with `--destroy` and
added again under the same name needs a new one. Until then the old grant
counts for nothing, though `domains claims` still lists it: the domain's TXT
record decides. A granted domain counts
toward the project's limit as any other. Grants are for project users: a
project of the deploy user's is never checked, and its site can serve any
domain.

### The limit

A project holds at most `PROXY_VET_HOSTS` custom domains (20 unless set),
counted across its environments. At a start, the domains counted are
those of the compose file it judges, and those that the project's other
environments' containers serve. A compose file whose new domains would
take the project past the limit is refused before any DNS lookup. When a
new domain would take the project past it, or a domain goes live while
the project is past a limit lowered since, the project's domains that
none of these serve are let go, with a warning: they are verified again
by their record the next time an environment uses them. A domain let go
still counts toward the limit until every command of the project's
begun before then has ended, the one that let it go included: until
then, a new domain past the limit is refused for now, and trying again
once those commands have ended takes it.

### What the server's admin sees

`domains claims` lists each project user's custom domain, the project it
is recorded for, and the containers set to serve it, then the domains
granted, then the project
users' containers whose labels the vet does not take ([Domains](domains.md#project-users-domains)).
The vet holds such a container as serving every domain, so no project's
new domain goes live while one exists: Traefik's `check` warns of them
at every release.

No command but `domains revoke` removes a recorded domain, and only the one
it takes back. `mnt/claims` is the vet's alone;
deleting it while no project user's command is starting containers
resets it safely, and each project verifies its domains again by their
records.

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

When a domain changes hands, the vet may ask the door to run it once
more at once, and that second run says why it refuses, if it does.

A message about a label starts with its compose service (`service web:`)
and names the label's key, which is what to look for in the compose
file; its fix names the label to write, the name filled in. Names from a
devopsy template older than the `_` names (`shop-prod`, `shop-prod-hsts`)
are said together, with their new names: updating the template fixes
them.

A message about a custom domain starts with the domain and gives the
record to create. The values of `basicauth.users` are never shown.

A message about a domain another project uses names that project only
once this project's record verifies the domain. A refusal that is only
for now (a DNS lookup that failed, the server's or the domain's DNS,
another project's command still running or its containers still serving
the domain, the limit counting domains the project let go, the check
busy with other projects) says so, and the door's last line then says to
try again instead of counting problems: trying again does no harm.

A refusal for something only the server's admin can fix says what is
wrong, then devopsy's code to report to the admin
([W0011](https://github.com/hanoii/devopsy-cli/blob/main/docs/codes.md#w0011-and-w0012)).
It offers no fix, since the project user can apply none. For the admin,
the refusals with a known fix:

| The refusal says | What to do |
| --- | --- |
| the check needs `jq` or `flock` | install it on the server (in Debian, `jq` is in the package `jq` and `flock` in `util-linux`) |
| the check cannot read its settings | release Traefik again, or `--reload` it: Traefik's deploy writes them |
| the check needs an image to look up DNS records | pull the image the refusal names (`docker pull`), or release Traefik again |
| the check needs the id of a project | run `--project-users add` for that project again |
| the server's admin has to look at another project's containers first | find them in `domains claims`: one whose labels fail the check is marked so; for one whose user `--project-users` does not list, run `--project-users add` for its project again, or take it down as the deploy user (`docker compose -p <compose name> down`) if the project is gone |
