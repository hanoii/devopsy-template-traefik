# Vet

`lib/vet`, the check of a project user's `traefik.*` labels that devopsy's door runs (`door: vets:`, devopsy-cli's docs/project-users.md) on the project's rendered compose file before a start and before a release goes live: what it takes, its messages, its exit and its settings. Code: `lib/vet`, `lib/vet.jq`, `vet_settings` and `check_vet_tools` in `lib/common.sh`; tests `tests/vet_test.go`, `tests/testdata/vet/`.

## What it takes

- Match literally, keys as path arrays (`split(".")`), values with `==`, `startswith`, `endswith` and `split`, characters through `explode`, and parse no rule language: any difference between a parser of the vet's and Traefik's would be a way past it.
- No regex in `lib/vet.jq`: Oniguruma's `^` and `$` may match at a line break.
- Take only the keys and value shapes the site templates write (docs/vet.md lists them), every other `traefik.*` key refused.
- Name routers, services and middlewares `<compose name>_<word>`, never bare: `_` is in no devopsy name and in no name Traefik makes up (`<service>-<project>`, normalised), so a project's name can be neither another project's nor one Traefik made up for a deploy user's container, and same-named services merge their servers.
- Take the compose name from the file's `name`, never from `COMPOSE_PROJECT_NAME` or the door's project: labels rendered under another name are refused.
- Refuse a label key holding a control character or a byte that is not ASCII, whatever its prefix: the door's prefix match folds case with Go's `strings.ToLower` (U+212A to `k`), which jq's `ascii_downcase` does not, so such a key would pass unchecked.
- Undouble `$$` before matching: the vet reads the file as compose's `config` wrote it.
- Take a host under the base domain only as the environment's address, `<compose name>.<base domain>`, and refuse every other custom domain as not verified yet.
- Keep the site templates' labels passing (`TestVetLabels`, on their rendered files): narrowing what the vet takes refuses a project's next start, so it is a breaking change of Traefik's, released only once every project user has released past it.

## Its program

- Pass every value to jq through `--arg`, never spliced into the program.
- Keep `lib/vet.jq` to jq 1.6, Debian 12's, and test it on 1.6 and the latest: devopsy-server installs the distribution's jq.
- Write `lib/vet.jq`'s verdict as a script of `say`, `admin` and a last `problems <n>`, words quoted by `@sh`, for `lib/vet` to evaluate, and refuse as the admin's a jq that fails or prints nothing: sh has no pipefail, and a jq failing in a pipe would read as a file with no labels.
- Exit 0 to allow, 1 for a refusal of the project's with one `problems <n>` line on stdout, and 2 for one of the admin's with nothing on stdout: the door reads stdout strictly and takes any other line for a broken vet.
- Set the vet's own `PATH` and `LC_ALL=C`, and list its host tools in `lib/vet` alone, which `check_vet_tools` asks (`lib/vet --tools`): the door's environment is the deploy user's.
- Resolve the vet's directory once (`cd -P`) and read `mnt/vet/` beside it: one run reads one release's program and settings, and a rollback of Traefik rolls the vet back.
- Read the server's settings from `mnt/vet/`, which `vet_settings` writes at each `deploy`, never from `.env`: `.env` may hold a change not yet deployed.
- Keep `site_entrypoints` and `resolvers` (`lib/common.sh`, `check_settings`'s too) to what `compose.yaml` defines for sites (`TestVetSettings`): a router naming one Traefik lacks gets nothing, which Traefik only logs.

## Its messages

- Say everything through `devopsy --say`, laid out as `report` lays out devopsy's own lines (details, then the fix, then hints), a command only as a remedy's.
- Escape every value of the file a message shows and cut it at 200 characters (`shown`), and never show `basicauth.users`'s value: a line break in a value would make lines of its own, and a hash is a secret.
- Start a label's message with its compose service (`service web:`) and a custom domain's with the domain, name the label key in full with the name filled in, and name the templates' setting where they set it (`PROXY_DOMAINS`, `${COMPOSE_PROJECT_NAME}`): a template's user never wrote the label.
- Say one message per problem, the labels of one problem in it, in the file's order of services, then custom domains: the door counts them from `problems`.
- Never say claim, vet, door, holder, judge, shape, start as a noun, prove or proof, nor routes for what a site does (serves): a project user knows its compose file and its domains, not this check.
