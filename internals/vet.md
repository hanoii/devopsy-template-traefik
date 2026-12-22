# Vet

`lib/vet`, the check of a project user's `traefik.*` labels and custom domains that devopsy's door runs (`door: vets:`, devopsy-cli's docs/project-users.md) on the project's rendered compose file before a start and before a release goes live: what it takes, the TXT records, `mnt/claims` and `mnt/grants`, the door's generations, its messages, its exit and its settings. Code: `lib/vet`, `lib/vet.jq`, `lib/doh`, `vet_settings`, `check_vet_tools` and `warn_unvetted` in `lib/common.sh`, `domains claims` and `domains grant` in `commands/domains`; tests `tests/vet_test.go`, `tests/testdata/vet/`.

## What it takes

- Match literally, keys as path arrays (`split(".")`), values with `==`, `startswith`, `endswith` and `split`, characters through `explode`, and parse no rule language: any difference between a parser of the vet's and Traefik's would be a way past it.
- No regex in `lib/vet.jq`: Oniguruma's `^` and `$` may match at a line break.
- Take only the keys and value shapes the site templates write (docs/vet.md lists them), every other `traefik.*` key refused.
- Name routers, services and middlewares `<compose name>_<word>`, never bare: `_` is in no devopsy name and in no name Traefik makes up (`<service>-<project>`, normalised), so a project's name can be neither another project's nor one Traefik made up for a deploy user's container, and same-named services merge their servers.
- Refuse a compose name starting with a site entrypoint's name and `-`: Traefik names its copy of router `<name>` on an entrypoint `<entrypoint>-<name>`, and keeps one of two same-named routers, so project `private-shop`'s routers would knock project `shop`'s off `private`.
- Take the compose name from the file's `name`, never from `COMPOSE_PROJECT_NAME` or the door's project: labels rendered under another name are refused.
- Keep of the file on disk only what `lib/vet.jq` reads (its name, services' labels, networks' names and `external`), cut as `lib/vet` reads it: a vet the door kills outright leaves its temporary directory, and the file holds the project's environment.
- Read a label key as Traefik's when it starts with `traefik.` once ASCII is lowercased and U+212A, U+0130 and U+017F are `k`, `i` and `s` (`traefikkey`), refuse such a key holding a control character or a byte that is not ASCII, and ignore every other key, a container's included: Go folds those three into ASCII letters (the door's `strings.ToLower`, Traefik's `strings.EqualFold`), which jq's `ascii_downcase` does not, and a key of no such prefix is no label Traefik reads.
- Undouble `$$` before matching: the vet reads the file as compose's `config` wrote it.
- Take a host under the base domain only as the environment's address, `<compose name>.<base domain>`, and any other host only as a custom domain of the project's (below).
- Take a router's read timeout (`respondingtimeouts.readtimeout`) as `<n>s`, `<n>m` or `<n>h` above 0, at most `mnt/vet/read-timeout-cap`, the seconds `vet_settings` writes from `PROXY_VET_READ_TIMEOUT`: `0` lifts the limit, and a router with none lets a slow client hold a connection for good.
- Keep the site templates' labels passing (`TestVetLabels`, on their rendered files): narrowing what the vet takes refuses a project's next start, so it is a breaking change of Traefik's, released only once every project user has released past it.

## Custom domains

- Take a custom domain for a project on the TXT record at `_devopsy.<host>` holding the project's id as one single-string value (type 16 answers alone), and move one another live project holds only when the record holds the asker's id and not the holder's.
- Ask DNS over HTTPS (`lib/doh`), never the host's resolver, in one `docker run --rm` of the curl image `mnt/vet/` names for all the file's hosts under one deadline (`dnswait`), as Traefik's rules run a container (the environment's uid from `mnt/vet/uid`, `--read-only`, `--cap-drop ALL`, `no-new-privileges`, `--network bridge`) and `--pull never`, a missing image said as the admin's, its `timeout` in the vet's process group (`--foreground`, `-k`), the container's `sh` trapping TERM and the lookup waited for in the background: the host's resolver caches a missing record, and the door's TERM to the vet's group must end the vet and its lookup at once.
- Ask DNS only for a host not yet the project's, and Docker only for a line `waiting` or a cap to judge: a start of verified domains is jq alone, and a DNS outage refuses none.
- Keep `mnt/claims` to `host project id [waiting [passed <project> <id>]...] [from <project> <id> [<=n]]...` lines, a tombstone `host - - from ...`, replaced whole by rename (`umask 077`) under `mnt/claims.lock` (`flock -w`, `lockwait`, its wait said), never held across a DNS lookup, the live users and the file read again under it: two starts proving one host, or two environments under the cap, would both pass on what they read before.
- Read a line whose `project id` is no live user's as no claim, dropped at a write, or a tombstone of its live entries; a re-added project has another id.
- Append a move's or a drop's `from` entry unstamped and write it before reading that project's counter, then stamp it `<=` the counter, and stamp every unstamped entry at any write: a start that read the old line took its generation before the write.
- Keep `from` append-only, an entry pruned once drained, once its pair is no live user's, or when it names its line's holder.
- Keep on a `waiting` line each project the host passed from (`passed`), appended at a move, never drained, pruned as `from` is and cleared with `waiting`, and tell those projects the domain is no longer their own: a `from` entry often drains in the very start that moved the host, while the old holder's site still serves it.
- Drain an entry only once its project's counter is past its number and no start holds a lock file up to it, probed then alone (a start never takes such a file), under the project's mutex, on a descriptor the vet opens, never creating a file under `DEVOPSY_DOOR_GENERATIONS`; bump a counter not past it, for the project's own waiting lines and for every tombstone, a tombstone's bump asking for no rerun (`again`): nothing else moves a tombstone's counter.
- Judge whether an entry drained by one predicate (`drained`), for the cap's count and the stamp alike, on one store of counters emptied at each read and write of `mnt/claims`: a counter read before an entry's write would stamp it below a start that read the old line.
- Take a run the cap refuses through the stamp when an entry it counts is unstamped or its counter not past it, so the run stamps and bumps it, and refuse before the stamp only when a start holds every such entry: an entry no run stamps or bumps would count toward the cap for good.
- Clear a `waiting` line once its entries are drained and then no container of another door project (`ps -a`, `devopsy.door` mapped through the live users, one of no live user included) serves the host, a container failing the label-shape check serving every host, and say one failing it, or one of no live user, as the admin's: a user the live users leave out (removed with its containers left, or made before project ids) has no project to release without the host.
- Judge the label shapes of a container as `labelproblems` with `shape` (no setting read, no `$$` undoubled): a changed setting must block nobody.
- Count for the cap the file's hosts and the project's claims its other compose names' containers serve, refuse before any DNS lookup a file whose new hosts take it past the cap, and drop to tombstones naming the project the claims neither counts whenever its claims after the plan, the hosts refused below included, are past the cap, a cap lowered since included.
- Count toward a project's cap its entries on tombstones until they drain, and refuse for now every host a run would take when its claims and those entries would be past the cap, its drops written all the same: a start held for good would otherwise drop the project's claims to tombstones at every judge of new hosts, and `mnt/claims` would grow without bound.
- Name another project, its environments and containers only once the asker's record verifies the host.
- Say what a run did (info, warnings) only once written, and in a run that asks to be run again nothing else: the door runs it again, and that run says the rest.
- Never ask to be run again in the door's rerun (`DEVOPSY_DOOR_RERUN=1`), which says its errors and ends with `fornow` or `problems` as they are, a bump still to come said as a command of that project's begun before: the door runs a vet again once only, and a refusal that says nothing leaves the project user with no reason.
- Give `domains claims` (`lib/vet --claims`) and `check` (`lib/vet --failing`, `warn_unvetted`) the same jq as a start, the containers by their user: the live users are the door's.

- Read a grant (`mnt/grants`, `host project id` lines, `host - -` for no project) before the claim and before DNS: a host granted to the asker is proved with no lookup, and one granted to another live project, or to none, is refused whatever the claim or the record says.
- Never let a grant write `mnt/claims`: a move on a grant is the asker's own start's, with its stamp, bump and wait on the old holder's containers, since those guard against what the old holder runs, not how the host was proved.
- Take a grant whose `project id` is no live user's as no grant: the id is the destroyed project's, and a later one of the same name is granted nothing.
- Write and read `mnt/grants` under `mnt/claims.lock` when a start takes a host: a grant made between a start's proof and its write would otherwise be missed.
- Leave out of the stamp's clear a `waiting` line whose host is granted away: it would go live for a project the admin refused.
- Read the project's id for `domains grant` where devopsy keeps it (`door/ids/` in the deploy user's config directory): the door's list of live users is there only during a start.

## Its program

- Pass every value to jq through `--arg`, never spliced into the program.
- Keep `lib/vet.jq` to jq 1.6, Debian 12's, and test it on 1.6 and the latest: devopsy-server installs the distribution's jq.
- Take a generation's number in the door's form (`parseDecimal`, up to 18 digits, no leading zero) and compare numbers as text (`gt`): jq 1.6's numbers hold only about 15 digits exactly.
- Keep every decision in `lib/vet.jq`, which reads and writes nothing: it asks for each thing it needs (`next ...`, its arguments optional through `$ARGS.named`) and `lib/vet` runs it again with it, in phases, so the claims' logic is tested in tables of starts with only Docker faked (`TestVetClaims`, `runVetCases`).
- Write `lib/vet.jq`'s verdict as a script of `write_claims`, `say` and `bump`, then one of `admin`, `again`, `fornow` and `problems <n>`, words quoted by `@sh`, for `lib/vet` to evaluate, and refuse as the admin's a jq that fails or prints nothing: sh has no pipefail, and a jq failing in a pipe would read as a file with no labels.
- Exit 0 to allow, 1 for a refusal of the project's with one `problems <n>` line on stdout, 2 for one of the admin's, and 3 for one for now or for a run that asks to be run again with an `again` line, the `bump <project> <n>` lines on stdout on any exit and nothing else there: the door reads stdout strictly and takes any other line for a broken vet.
- Print stdout in the EXIT trap alone, once the temporary directory is removed: a closed stdout ends the shell at the print, and nothing after it runs.
- Refuse for now only when every problem said is of the moment (`fornow`, for a DNS lookup that failed, another project's command or containers still in the way, the cap counting domains the project let go, the lock busy, domains changed while checked), any of the project's making the refusal the project's, counted whole: the door's line after a refusal for now says to try again, and counts nothing.
- Refuse as the admin's custom domains without `DEVOPSY_DOOR_PROJECT`, `DEVOPSY_DOOR_PROJECT_ID`, `DEVOPSY_DOOR_USERS` or `DEVOPSY_DOOR_GENERATIONS`, a list of users of no form or lacking the project's pair, and a `mnt/claims` it cannot read: an empty list would drop every claim.
- Set the vet's own `PATH` and `LC_ALL=C`, and list its host tools in `lib/vet` alone, which `check_vet_tools` asks (`lib/vet --tools`): the door's environment is the deploy user's.
- Resolve the vet's directory once (`cd -P`) and read `mnt/vet/` beside it: one run reads one release's program and settings, and a rollback of Traefik rolls the vet back.
- Read the server's settings from `mnt/vet/`, which `vet_settings` writes at each `deploy`, never from `.env`: `.env` may hold a change not yet deployed.
- Keep `site_entrypoints` and `resolvers` (`lib/common.sh`, `check_settings`'s too) to what `compose.yaml` defines for sites (`TestVetSettings`): a router naming one Traefik lacks gets nothing, which Traefik only logs.
- Give the vet `tunnel` and `private` alone as the site entrypoints on a server whose sites are all tunneled (`PROXY_TUNNEL_ONLY=true`, `vet_settings`): a project user's router naming `web` or `websecure` there would open its site on the server's own ports.

## Its messages

- Say everything through `devopsy --say`, laid out as `report` lays out devopsy's own lines (details, then the fix, then hints), a command only as a remedy's.
- Escape every value of the file a message shows and cut it at 200 characters (`shown`), and never show `basicauth.users`'s value: a line break in a value would make lines of its own, and a hash is a secret.
- Start a label's message with its compose service (`service web:`) and a custom domain's with the domain, name the label key in full with the name filled in, and name the templates' setting where they set it (`PROXY_DOMAINS`, `${COMPOSE_PROJECT_NAME}`): a template's user never wrote the label.
- Say `yet` or `for now` in the first line of a refusal for now, and in its details that trying again does no harm: a project user told neither changes what needs no change.
- Tell an old holder whose record holds its value beside the new holder's that the record names both and must hold its value alone: told the record no longer holds its value, it sets it again, which moves nothing.
- Say one message per problem, the labels of one problem in it, in the file's order of services, then custom domains, then what is only for now: the door counts them from `problems`.
- Say a DNS answer whose status is no NOERROR or NXDOMAIN as the domain's DNS failing, with its status and the `dig` without `+short` as a hint, and only no answer (a timeout, a failed request, an answer that is no DNS) as the server's, for its admin: a resolver that answered reached DNS.
- Say a custom domain's record as name, type and value on lines of their own, with the `dig` against `lib/doh`'s resolver as a hint, and a value found that is not the project's as a detail: it is public.
- Never say claim, vet, door, holder, judge, shape, start as a noun, prove or proof, nor routes for what a site does (serves): a project user knows its compose file and its domains, not this check.
