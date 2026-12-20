# Shared by commands/ and lib/'s scripts: sourced, never run. POSIX sh.
#
# Traefik and acme-dns run as the environment's uid (DEVOPSY_UID), which
# owns mnt/letsencrypt and mnt/acmedns and everything in them, files mode
# 600: the deploy user running these scripts cannot read them. Anything
# touching them runs in a container as that uid (in_traefik).
# jq comes from the jq service, so the host needs neither jq nor curl;
# only lib/vet, which sources nothing here, runs the host's jq (and
# check_vet_tools and domains claims, through it).

dir=${DEVOPSY_PROJECT_DIR:?run through devopsy}

die() {
  echo "$(basename "$0"): $*" >&2
  exit 1
}

warn() {
  echo "$(basename "$0"): $*" >&2
}

# The certificate resolvers, as compose.yaml defines them, the DNS-01
# ones apart (a wildcard's), and the entrypoints sites use, in
# compose.yaml's order. Traefik's own entrypoints, traefik (the API) and
# hold (the loopback), are no site's.
dns01_resolvers='le-dns01-selfhosted le-dns01-cloudflare'
resolvers="le-http01 $dns01_resolvers"
site_entrypoints='web websecure tunnel private'

# private_port: where the private entrypoint is published, the host's
# loopback unless set, as compose.yaml has it; private_address: its
# address, empty for a bare port.
private_port() {
  printf '%s' "${PROXY_PRIVATE_PORT:-127.0.0.1:8083}"
}
private_address() {
  _port=$(private_port)
  case $_port in *:*) printf '%s' "${_port%:*}" ;; esac
}

# tunnel_port: the tunnel entrypoint's port in Traefik's container, 8081
# unless set, as compose.yaml has it: a connector's route names it
# (http://traefik.tunnel:<port>).
tunnel_port() {
  printf '%s' "${PROXY_TUNNEL_PORT:-8081}"
}

# private_problems: what keeps the private entrypoint, published past the
# host's loopback, from answering, a line each: its address not on this
# server (a typo, or a network not up yet), and, with
# net.ipv4.ip_nonlocal_bind off, Traefik failing to start at boot when the
# address comes up after Docker, which never starts it again.
private_problems() {
  _addr=$(private_address)
  case $_addr in '' | 127.*) return 0 ;; esac
  if command -v ip >/dev/null 2>&1 && ! ip -4 -o addr show 2>/dev/null | grep -qF " inet $_addr/"; then
    echo "$_addr is not on this server, so the proxies reach nothing there"
  fi
  if [ "$(cat /proc/sys/net/ipv4/ip_nonlocal_bind 2>/dev/null)" = 0 ]; then
    echo "net.ipv4.ip_nonlocal_bind is off, so Traefik fails to start at boot if $_addr comes up after Docker: devopsy --server-setup turns it on"
  fi
}

# or_list WORD...: the words as a list, joined by commas and a last "or".
or_list() {
  _list=
  while [ $# -gt 0 ]; do
    if [ -z "$_list" ]; then _list=$1
    elif [ $# -eq 1 ]; then _list="$_list or $1"
    else _list="$_list, $1"
    fi
    shift
  done
  printf '%s' "$_list"
}

# check_settings: refuses settings Traefik would take without a word. A
# router naming a resolver Traefik lacks, or one nothing answers, gets no
# certificate, which Traefik only logs.
# usable_resolver VAR VALUE: a DNS-01 resolver needs what answers it.
usable_resolver() {
  case $2 in
    le-dns01-selfhosted)
      case ",${COMPOSE_PROFILES:-}," in *,acmedns,*) ;; *)
        die "$1 is le-dns01-selfhosted: add acmedns to COMPOSE_PROFILES (devopsy setup)" ;;
      esac ;;
    le-dns01-cloudflare)
      [ -n "${PROXY_CLOUDFLARE_DNS_API_TOKEN:-}" ] ||
        die "$1 is le-dns01-cloudflare: set PROXY_CLOUDFLARE_DNS_API_TOKEN (devopsy setup)" ;;
  esac
}
# duration_seconds DURATION: <n>s, <n>m or <n>h in seconds, n above 0 with
# no leading zero, nine digits at most; fails on any other form. The form
# the vet takes for a router's read timeout, PROXY_VET_READ_TIMEOUT's too.
duration_seconds() {
  _n=${1%[smh]}
  case $_n in '' | 0* | *[!0-9]*) return 1 ;; esac
  [ ${#_n} -le 9 ] || return 1
  case $1 in
    *s) echo "$_n" ;;
    *m) echo $((_n * 60)) ;;
    *h) echo $((_n * 3600)) ;;
    *) return 1 ;;
  esac
}
check_settings() {
  # shellcheck disable=SC2086 # the lists, a word each
  case " $resolvers " in
    *" ${PROXY_CERTRESOLVER:-le-http01} "*) ;;
    *) die "PROXY_CERTRESOLVER must be $(or_list $resolvers): $PROXY_CERTRESOLVER" ;;
  esac
  # shellcheck disable=SC2086
  case " auto $dns01_resolvers none " in
    *" ${PROXY_WILDCARD_CERTRESOLVER:-auto} "*) ;;
    *) die "PROXY_WILDCARD_CERTRESOLVER must be $(or_list auto $dns01_resolvers none): $PROXY_WILDCARD_CERTRESOLVER" ;;
  esac
  # Anything but true would leave every site on the server's open ports.
  case ${PROXY_TUNNEL_ONLY:-} in
    '' | true | false) ;;
    *) die "PROXY_TUNNEL_ONLY must be true, false or unset: $PROXY_TUNNEL_ONLY" ;;
  esac
  # Anything but false would keep the wildcard URLs out of search engines.
  case ${PROXY_WILDCARD_NOINDEX:-} in
    '' | true | false) ;;
    *) die "PROXY_WILDCARD_NOINDEX must be true, false or unset: $PROXY_WILDCARD_NOINDEX" ;;
  esac
  # The private entrypoint is plain HTTP: a bare port, or one on every
  # address, would publish it to the internet, past the host's firewall,
  # which Docker's published ports skip. On IPv6, Traefik's networks being
  # IPv4 only, Docker passes it through its userland proxy, and every
  # request comes from Docker's gateway, never from a proxy's address.
  case $(private_address) in
    '' | 0.0.0.0)
      die "PROXY_PRIVATE_PORT must name the private address to listen on, as 10.0.0.2:8083: $(private_port) publishes plain HTTP on every address of the server" ;;
    *:* | *[[]*)
      die "PROXY_PRIVATE_PORT must be on an IPv4 address, as 10.0.0.2:8083: on $(private_port), Traefik would see every request come from Docker's gateway, never from the proxy" ;;
  esac
  # Traefik's other entrypoints hold 8080, 8082 and 8083 in its
  # container, and below 1024 it would need a capability it is not given.
  case $(tunnel_port) in
    *[!0-9]* | '' | 0*) _tport=0 ;;
    *) _tport=$(tunnel_port) ;;
  esac
  if [ "${#_tport}" -gt 5 ] || [ "$_tport" -lt 1024 ] || [ "$_tport" -gt 65535 ]; then
    die "PROXY_TUNNEL_PORT must be a port from 1024 to 65535, as 8081: $PROXY_TUNNEL_PORT"
  fi
  case $_tport in
    8080 | 8082 | 8083) die "PROXY_TUNNEL_PORT must not be 8080, 8082 or 8083, which Traefik's other entrypoints use: $PROXY_TUNNEL_PORT" ;;
  esac
  # Said, never refused: the address may be down a moment, and the
  # release must still go.
  private_problems | while IFS= read -r _line; do warn "$_line"; done
  # Every resolver registers with this email. Through a tunnel only, no
  # router asks for a certificate, so none is needed.
  [ -n "${PROXY_LE_ACME_EMAIL:-}" ] || [ "${PROXY_TUNNEL_ONLY:-}" = true ] ||
    die "set PROXY_LE_ACME_EMAIL, Let's Encrypt's account email (devopsy setup)"
  case ",${COMPOSE_PROFILES:-}," in
    *,acmedns,*)
      [ -n "${PROXY_ACMEDNS_DOMAIN:-}" ] || die "COMPOSE_PROFILES has acmedns: set PROXY_ACMEDNS_DOMAIN in .env" ;;
  esac
  usable_resolver PROXY_CERTRESOLVER "${PROXY_CERTRESOLVER:-}"
  usable_resolver PROXY_WILDCARD_CERTRESOLVER "${PROXY_WILDCARD_CERTRESOLVER:-}"
  case ${PROXY_BASE_DOMAIN:-} in
    *[!a-z0-9.-]* | .* | *. | *..*) die "PROXY_BASE_DOMAIN is not a domain name: $PROXY_BASE_DOMAIN" ;;
  esac
  case ${PROXY_VET_HOSTS:-20} in
    '' | *[!0-9]* | 0*) die "PROXY_VET_HOSTS must be a number above 0: $PROXY_VET_HOSTS" ;;
  esac
  duration_seconds "${PROXY_VET_READ_TIMEOUT:-600s}" >/dev/null ||
    die "PROXY_VET_READ_TIMEOUT must be a duration above 0, as 600s, 10m or 1h: $PROXY_VET_READ_TIMEOUT"
  # Within Traefik's stop_grace_period (1m), with its 10s to finish what
  # is in flight: past it, Docker would kill Traefik with requests open.
  _grace=$(duration_seconds "${PROXY_ACCEPT_GRACE:-5s}") && [ "$_grace" -le 45 ] ||
    die "PROXY_ACCEPT_GRACE must be a duration from 1s to 45s, as 5s: $PROXY_ACCEPT_GRACE"
}

# check_vet_tools: on a server with project users (the door's group,
# devopsy-projects), the host's tools lib/vet runs on their starts, as
# it finds them with its own PATH (lib/vet --tools): without them the door
# refuses every start of theirs.
check_vet_tools() {
  getent group devopsy-projects >/dev/null 2>&1 || return 0
  _missing=$("$dir/lib/vet" --tools) || die "could not run lib/vet"
  for _tool in $_missing; do
    case $_tool in
      jq) die "this server has project users, and the check of their Traefik labels (lib/vet) needs jq on the host: install Debian's package jq" ;;
      flock) die "this server has project users, and the check of their Traefik labels (lib/vet) needs flock on the host: install Debian's package util-linux" ;;
      *) die "this server has project users, and the check of their Traefik labels (lib/vet) needs $_tool on the host" ;;
    esac
  done
}

# warn_unvetted: on a server with project users, each of their containers
# whose labels fail lib/vet's label-shape check (lib/vet --failing): the
# vet holds one as serving every host, so until it is released again or
# removed, no project user's new custom domain goes live.
warn_unvetted() {
  getent group devopsy-projects >/dev/null 2>&1 || return 0
  _failing=$("$dir/lib/vet" --failing) || die "could not list the project users' containers lib/vet does not take"
  [ -n "$_failing" ] || return 0
  warn "warning: these project users' containers have Traefik labels lib/vet does not take, so no project user's new custom domain goes live until each is released again or removed:"
  printf '%s\n' "$_failing" | sed 's/^/  /' >&2
}

# vet_settings: what lib/vet reads, in mnt/vet/, a file a setting, one
# value a line: the base domain (empty: none), the entrypoints (tunnel and
# private alone on a server whose sites are all tunneled, PROXY_TUNNEL_ONLY,
# so no project user's router opens web or websecure there) and the resolvers,
# the most custom domains a project may hold (PROXY_VET_HOSTS), the longest
# read timeout a project's router may ask for, in seconds
# (PROXY_VET_READ_TIMEOUT), the curl
# image and the environment's uid, for the containers it runs. Written by
# deploy, as static_env writes mnt/traefik.env: the vet runs on a project
# user's start, when .env may hold a change not yet deployed.
vet_settings() {
  mkdir -p "$dir/mnt/vet"
  _curl=$(quiet config --images curl) || die "could not read the curl service's image"
  write_if_changed "$dir/mnt/vet/base-domain" "${PROXY_BASE_DOMAIN:-}
" || true
  _eps=$site_entrypoints
  [ "${PROXY_TUNNEL_ONLY:-}" != true ] || _eps='tunnel private'
  # shellcheck disable=SC2086 # the lists, a word each
  write_if_changed "$dir/mnt/vet/entrypoints" "$(printf '%s\n' $_eps)
" || true
  # shellcheck disable=SC2086
  write_if_changed "$dir/mnt/vet/resolvers" "$(printf '%s\n' $resolvers)
" || true
  write_if_changed "$dir/mnt/vet/hosts-cap" "${PROXY_VET_HOSTS:-20}
" || true
  write_if_changed "$dir/mnt/vet/read-timeout-cap" "$(duration_seconds "${PROXY_VET_READ_TIMEOUT:-600s}")
" || true
  write_if_changed "$dir/mnt/vet/curl-image" "$_curl
" || true
  write_if_changed "$dir/mnt/vet/uid" "${DEVOPSY_UID:?}
" || true
}

# wildcard_resolver: the public wildcard's resolver, auto resolved:
# le-dns01-selfhosted when acme-dns is set up, else le-dns01-cloudflare
# with a token, else none.
wildcard_resolver() {
  _r=${PROXY_WILDCARD_CERTRESOLVER:-auto}
  if [ "$_r" = auto ]; then
    case ",${COMPOSE_PROFILES:-}," in
      *,acmedns,*) _r=le-dns01-selfhosted ;;
      *) _r=none ;;
    esac
    if [ "$_r" = none ] && [ -n "${PROXY_CLOUDFLARE_DNS_API_TOKEN:-}" ]; then
      _r=le-dns01-cloudflare
    fi
  fi
  echo "$_r"
}

# Let's Encrypt's CA servers; unset is staging (compose.yaml's default).
le_production=https://acme-v02.api.letsencrypt.org/directory
le_staging=https://acme-staging-v02.api.letsencrypt.org/directory
# le_environment [<CA server>]: production, staging or custom (<url>).
le_environment() {
  case ${1:-} in
    "$le_production") echo production ;;
    "$le_staging" | '') echo staging ;;
    *) echo "custom ($1)" ;;
  esac
}

# connectors: the tunnel network's connectors (devopsy-template-
# cloudflared's containers), compose project, service and health, one per
# line. The template's healthcheck is `cloudflared tunnel ready`: healthy
# once connected to Cloudflare.
connectors() {
  # shellcheck disable=SC2016
  _ids=$(docker network inspect -f '{{range $id, $c := .Containers}}{{$id}} {{end}}' tunnel 2>/dev/null) || return 0
  [ -n "$_ids" ] || return 0
  # shellcheck disable=SC2086,SC2016
  docker inspect -f '{{index .Config.Labels "com.docker.compose.project"}}	{{index .Config.Labels "com.docker.compose.service"}}	{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' $_ids |
    awk -F '\t' -v self="${COMPOSE_PROJECT_NAME:-}" '$1 != self' | sort
}

# Runs devopsy, showing its messages (the compose notice, container
# creation) only when it fails. stdout passes through.
quiet() {
  _err=$(mktemp)
  set +e
  devopsy "$@" 2>"$_err"
  _rc=$?
  set -e
  [ "$_rc" -eq 0 ] || cat "$_err" >&2
  rm -f "$_err"
  return "$_rc"
}

# in_traefik SCRIPT [ARGS...]: runs a shell script in a one-off Traefik
# container, as Traefik's uid with its mounts (/letsencrypt, /dynamic), no
# ports published. Works whether Traefik runs or not.
in_traefik() {
  _script=$1
  shift
  quiet run --rm --no-deps -T --entrypoint sh traefik -c "$_script" sh "$@"
}

# jq ARGS...: jq from the jq service, reading stdin.
jq() {
  quiet run --rm --no-deps -T jq "$@"
}

# Writes $2 to $1 when different; returns 1 when unchanged.
write_if_changed() {
  if [ -f "$1" ] && printf '%s' "$2" | cmp -s - "$1"; then
    return 1
  fi
  printf '%s' "$2" >"$1.tmp"
  mv "$1.tmp" "$1"
}

# Writes $2 to $1, a <name>.yaml in mnt/dynamic, when different; returns 1 when
# unchanged. $1 is a link, made once, to <name>.live, the file renamed over:
# Traefik reads the folder on every change, a listing during a rename over a
# name can miss that name (btrfs), and a file missed takes its routers and
# middlewares with it until the next read. It skips .live, and never misses
# what stays put.
write_dynamic() {
  _live=${1%.yaml}.live
  _dynamic_changed=1
  if write_if_changed "$_live" "$2"; then
    _dynamic_changed=0
  fi
  if [ ! -L "$1" ]; then
    ln -sf "$(basename "$_live")" "$1.tmp"
    mv -f "$1.tmp" "$1"
  fi
  return "$_dynamic_changed"
}

# Removes $1, written by write_dynamic, the link first: a link left to nothing
# would fail Traefik's every read of the folder.
remove_dynamic() {
  rm -f "$1"
  rm -f "${1%.yaml}.live"
}

# Replaces KEY=value in .env, or appends it. Writes through the file, never
# replacing it: on a server .env is a link to shared/.env.
env_set() {
  _env=$dir/.env
  [ -e "$_env" ] || : >"$_env"
  _tmp=$(mktemp)
  awk -v key="$1" -v line="$1=$2" '
    index($0, key "=") == 1 { if (!done) print line; done = 1; next }
    { print }
    END { if (!done) print line }
  ' "$_env" >"$_tmp"
  cat "$_tmp" >"$_env"
  rm -f "$_tmp"
}

# The IPv4 of the default route: the public IP on most cloud servers.
detect_ip() {
  ip -4 route get 1.1.1.1 2>/dev/null | awk '{ for (i = 1; i < NF; i++) if ($i == "src") { print $(i + 1); exit } }'
}

# Opens Traefik's API and dashboard (entrypoint traefik, :8080) to Traefik
# itself (lib/facts, through `exec`) and to the host (the published port,
# for SSH tunnels), never to projects' containers on the same networks.
# Connections from the host arrive from the gateway of one of Traefik's
# networks, which Docker assigns, so they are read from the running
# container: after every `up`. Until then the API answers 404.
api_access() {
  _id=$(devopsy ps -q traefik 2>/dev/null) && [ -n "$_id" ] || {
    warn "Traefik is not running: API access not updated"
    return 0
  }
  # Docker 29 prints a missing gateway as "invalid IP", older ones as "":
  # keep addresses only. One bad range would make the router invalid.
  _list=127.0.0.1/32,::1/128
  for _gw in $(docker inspect -f '{{range .NetworkSettings.Networks}}{{.Gateway}},{{.IPv6Gateway}},{{end}}' "$_id" | tr ',' '\n' | tr -d ' '); do
    case $_gw in
      *[!0-9a-f.:]* | '') ;;
      *:*) _list="$_list,$_gw/128" ;;
      *.*) _list="$_list,$_gw/32" ;;
    esac
  done
  if write_dynamic "$dir/mnt/dynamic/devopsy-api.yaml" "# Written by 'devopsy deploy' and 'devopsy restart'.
http:
  routers:
    devopsy-api:
      rule: 'Path(\`/\`) || PathPrefix(\`/api\`) || PathPrefix(\`/dashboard\`)'
      entryPoints: [traefik]
      service: api@internal
      middlewares: [devopsy-api-local, devopsy-api-root]
  middlewares:
    # / to the dashboard, as Traefik's insecure API does.
    devopsy-api-root:
      redirectRegex:
        regex: '^(https?://[^/]+)/\$'
        replacement: '\${1}/dashboard/'
    devopsy-api-local:
      ipAllowList:
        sourceRange:
$(subnet_list "$_list" '          ')
"; then
    echo "$(basename "$0"): API open to Traefik and the host only"
  fi
}

# The tunnel network's subnets, comma separated: what its connectors'
# requests come from. Empty until the network exists (a first `up`
# creates it); any other failure of Docker's fails, or Traefik would lose
# the tunnel's trust over a daemon restarting.
tunnel_subnet() {
  if ! _out=$(docker network inspect -f '{{range .IPAM.Config}}{{.Subnet}},{{end}}' tunnel 2>&1); then
    case $_out in
      *"not found"*) return 0 ;;
      *) die "could not read the tunnel network: $_out" ;;
    esac
  fi
  printf '%s\n' "$_out" | tr ',' '\n' | grep -E '^[0-9a-f.:]+/[0-9]+$' | paste -sd, - || true
}

# What Traefik reaches directly behind an HTTP proxy, comma separated
# (PROXY_NO_PROXY, which compose.yaml's entrypoint appends to the list
# Docker gives it): its own services by their scoped names, the private
# ranges and Docker's address pools, where every site's container is.
# Sorted, so the file changes only with them. A failure of Docker's fails,
# or a release would drop the pools.
no_proxy_list() {
  _pools=$(docker info --format '{{range .DefaultAddressPools}}{{.Base}} {{end}}' 2>&1) ||
    die "could not read Docker's address pools: $_pools"
  # shellcheck disable=SC2086 # the pools, one word each
  printf '%s\n' "dockerproxy.${COMPOSE_PROJECT_NAME:?}_dockerproxy" "acmedns.${COMPOSE_PROJECT_NAME}_acmedns" \
    10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 fd00::/8 $_pools | LC_ALL=C sort -u | paste -sd, -
}

# Comma-separated subnets ($1) as YAML list items, indented by $2.
subnet_list() {
  printf '%s\n' "$1" | tr ',' '\n' | sed "/^\$/d; s/^/$2- /"
}

# allow_middleware ENTRYPOINT RANGES: mnt/dynamic/<entrypoint>-allow.yaml,
# the allow list first on that entrypoint, by the connection's address:
# the ranges (comma separated) and Traefik's loopback, for the hold's
# probes (hold_middleware).
allow_middleware() {
  write_dynamic "$dir/mnt/dynamic/$1-allow.yaml" "# Written by 'devopsy deploy' and 'devopsy proxies': who may use the $1 entrypoint.
http:
  middlewares:
    $1-allow:
      ipAllowList:
        sourceRange:
          - 127.0.0.1/32
$(subnet_list "$2" '          ')
" || true
}

# Holding visitors through an app's stop, for the sites whose router names
# hold@file (the hold plugin, plugins-local/.../hold): mnt/dynamic/hold.yaml.
#
# - hold@file, the errors middleware: on the site's 502 (its port closed
#   while its container still runs) it asks the hold service, Traefik
#   itself on the loopback `hold` entrypoint, where the hold router runs
#   the plugin, which answers once a router answers the visitor's URL. The
#   visitor gets a 307 to that URL (statusRewrites: Traefik passes the
#   original status otherwise), or past the wait the page under it.
# - The catch-alls on websecure, tunnel and private, at priority 1: a request no
#   router took, held when its host lost a router naming hold@file
#   moments ago (read from the API) and a container still carries it
#   (asked of Docker), else a 404 as Traefik's own.
#
# Probes go to Traefik's own entrypoints inside its container; the API is
# open to 127.0.0.1 (api_access); Docker's is dockerproxy's, as for Traefik's
# provider.
hold_middleware() {
  _probes="            websecure: https://127.0.0.1:443
            tunnel: http://127.0.0.1:$(tunnel_port)
            private: http://127.0.0.1:8083"
  _catchall=
  _routers=
  for _ep in websecure tunnel private; do
    _catchall="$_catchall
    hold-$_ep:
      plugin:
        hold:
          entryPoint: $_ep
          api: http://127.0.0.1:8080
          docker: http://dockerproxy.${COMPOSE_PROJECT_NAME:?}_dockerproxy:2375
          probes:
$_probes"
    _routers="$_routers
    hold-$_ep:
      entryPoints: [$_ep]
      rule: 'PathPrefix(\`/\`)'
      priority: 1
      service: noop@internal
      middlewares: [hold-$_ep]"
  done
  write_dynamic "$dir/mnt/dynamic/hold.yaml" "# Written by 'devopsy deploy': holding visitors through an app's stop.
http:
  middlewares:
    # What a site's router names: traefik.http.routers.<name>.middlewares=hold@file
    hold:
      errors:
        status: ['502']
        statusRewrites:
          '502': 307
        service: hold
        query: '/?url={url}'
    hold-wait:
      plugin:
        hold:
          probes:
$_probes$_catchall
  services:
    hold:
      loadBalancer:
        servers:
          - url: http://127.0.0.1:8082
  routers:
    # The errors middleware's request carries the site's Host: on the hold
    # entrypoint, which no site's router names, this one takes it.
    hold:
      entryPoints: [hold]
      rule: 'PathPrefix(\`/\`)'
      priority: 2000000000
      service: noop@internal
      middlewares: [hold-wait]$_routers
" || true
}

# Traefik's static settings that depend on what is enabled, in
# mnt/traefik.env (compose.yaml's env_file): the entrypoints' middlewares
# (a visitor's Forwarded removed on websecure, tunnel and private, then
# `devopsy proxies` on websecure and private and the tunnel's on tunnel),
# the local plugins, the forwarded-headers trust, the default entrypoints,
# and what Traefik reaches directly behind an HTTP proxy (no_proxy_list).
# One writer, called by deploy and proxies.
#
# The tunnel entrypoint trusts its network's subnet, read from Docker: its
# visitor's IP from CF-Connecting-IP (the `tunnel` middleware, the proxies
# plugin with that one entry, mnt/dynamic/tunnel.yaml) and its
# X-Forwarded-Proto, so applications build https URLs. Nothing else is on
# that network but Traefik and the connectors.
#
# It also takes requests from nowhere else (`tunnel-allow`, first on it, by
# the connection's address, never a header): Traefik is on every project's
# network, and a project's container there would skip Cloudflare's rules.
# Traefik's own loopback stays in, for the hold's probes (hold_middleware).
#
# The private entrypoint takes requests only from the proxies' ranges
# (`private-allow`, first on it, from mnt/proxies/ranges, which `devopsy
# proxies` writes) and Traefik's loopback, for the same reasons. Its
# forwarded-headers trust is static, the private ranges (compose.yaml).
#
# An entrypoint naming a missing middleware breaks every router: a
# middleware's file is written before the env names it, and removed only
# once the running Traefik no longer names it. Static settings need a
# restart: done here when the file changed, unless --no-restart (deploy,
# whose `up` follows).
static_env() {
  _restart=true
  [ "${1:-}" != --no-restart ] || _restart=false

  _env="# Written by 'devopsy deploy' and 'devopsy proxies': Traefik's static settings.
"
  _plugin=false
  # A visitor's Forwarded (RFC 7239), which Traefik never removes, is
  # removed first on every entrypoint that reaches apps: an app trusting
  # Traefik would take its host and proto. Not web, which only redirects:
  # its internal routers are built before the file provider loads, so
  # each start would log them failing.
  write_dynamic "$dir/mnt/dynamic/forwarded.yaml" "# Written by 'devopsy deploy' and 'devopsy proxies': a visitor's Forwarded removed.
http:
  middlewares:
    forwarded:
      headers:
        customRequestHeaders:
          Forwarded: \"\"
" || true
  _websecure=forwarded@file
  _tunnelmw=tunnel-allow@file,forwarded@file
  _privatemw=private-allow@file,forwarded@file

  # The wildcard URLs kept out of search engines (PROXY_WILDCARD_NOINDEX):
  # last on every entrypoint that reaches apps, after the allow lists, so
  # a request they refuse gets no robots.txt.
  _noindex=false
  if [ -n "${PROXY_BASE_DOMAIN:-}" ] && [ "${PROXY_WILDCARD_NOINDEX:-true}" = true ]; then
    _noindex=true
    write_dynamic "$dir/mnt/dynamic/noindex.yaml" "# Written by 'devopsy deploy' and 'devopsy proxies' from PROXY_BASE_DOMAIN.
http:
  middlewares:
    noindex:
      plugin:
        noindex:
          domain: $PROXY_BASE_DOMAIN
" || true
  fi

  # Proxies: configured and their middleware written (`devopsy proxies`).
  _proxies=false
  if [ -s "$dir/mnt/dynamic/proxies.yaml" ] && [ -f "$dir/mnt/proxies/proxies.conf" ] &&
    grep -qv '^[[:space:]]*\(#\|$\)' "$dir/mnt/proxies/proxies.conf"; then
    _proxies=true
    _plugin=true
    if [ -s "$dir/mnt/proxies/forwarded-ips" ]; then
      _env="${_env}TRAEFIK_ENTRYPOINTS_WEBSECURE_FORWARDEDHEADERS_TRUSTEDIPS=$(cat "$dir/mnt/proxies/forwarded-ips")
"
    fi
    _websecure="$_websecure,proxies@file"
    _privatemw="$_privatemw,proxies@file"
  fi
  if [ "$_noindex" = true ]; then
    _websecure="$_websecure,noindex@file"
    _privatemw="$_privatemw,noindex@file"
  fi
  _env="${_env}TRAEFIK_ENTRYPOINTS_WEBSECURE_HTTP_MIDDLEWARES=$_websecure
"

  # The private entrypoint: the proxies' ranges, by the connection's
  # address, and Traefik's loopback for the hold's probes. A dynamic file,
  # so a proxy added or removed restarts nothing more than before.
  _ranges=
  [ "$_proxies" = false ] || [ ! -s "$dir/mnt/proxies/ranges" ] || _ranges=$(cat "$dir/mnt/proxies/ranges")
  allow_middleware private "$_ranges"
  _env="${_env}TRAEFIK_ENTRYPOINTS_PRIVATE_HTTP_MIDDLEWARES=$_privatemw
"

  # The tunnel: once its network exists.
  _tunnel=false
  _subnet=$(tunnel_subnet) || exit 1
  allow_middleware tunnel "$_subnet"
  if [ -n "$_subnet" ]; then
    _tunnel=true
    _plugin=true
    write_dynamic "$dir/mnt/dynamic/tunnel.yaml" "# Written by 'devopsy deploy' and 'devopsy proxies' from the tunnel network's subnet.
http:
  middlewares:
    tunnel:
      plugin:
        proxies:
          proxies:
            - name: tunnel
              header: CF-Connecting-IP
              trustedIPs:
$(subnet_list "$_subnet" '                ')
" || true
    _env="${_env}TRAEFIK_ENTRYPOINTS_TUNNEL_FORWARDEDHEADERS_TRUSTEDIPS=$_subnet
"
    _tunnelmw="$_tunnelmw,tunnel@file"
  fi
  [ "$_noindex" = false ] || _tunnelmw="$_tunnelmw,noindex@file"
  _env="${_env}TRAEFIK_ENTRYPOINTS_TUNNEL_HTTP_MIDDLEWARES=$_tunnelmw
"

  if [ "$_plugin" = true ]; then
    _env="${_env}TRAEFIK_EXPERIMENTAL_LOCALPLUGINS_PROXIES_MODULENAME=github.com/hanoii/devopsy-traefik/proxies
"
  fi
  # Always: hold.yaml names it (hold_middleware), and noindex.yaml may
  # still name it after the setting is turned off, until removed below.
  _env="${_env}TRAEFIK_EXPERIMENTAL_LOCALPLUGINS_HOLD_MODULENAME=github.com/hanoii/devopsy-traefik/hold
TRAEFIK_EXPERIMENTAL_LOCALPLUGINS_NOINDEX_MODULENAME=github.com/hanoii/devopsy-traefik/noindex
"

  # Routers naming no entrypoint: only the tunnel's on a server whose sites
  # are all tunneled, else web and websecure, so a tunnel opens no site
  # that does not name it (a router's entrypoints label). The private
  # entrypoint on both, since only a proxy added reaches it.
  if [ "${PROXY_TUNNEL_ONLY:-}" = true ]; then
    _env="${_env}TRAEFIK_ENTRYPOINTS_TUNNEL_ASDEFAULT=true
"
  else
    _env="${_env}TRAEFIK_ENTRYPOINTS_WEB_ASDEFAULT=true
TRAEFIK_ENTRYPOINTS_WEBSECURE_ASDEFAULT=true
"
  fi
  _env="${_env}TRAEFIK_ENTRYPOINTS_PRIVATE_ASDEFAULT=true
"

  _noproxy=$(no_proxy_list) || exit 1
  _env="${_env}PROXY_NO_PROXY=$_noproxy
"

  if write_if_changed "$dir/mnt/traefik.env" "$_env" && [ "$_restart" = true ]; then
    echo "$(basename "$0"): restarting Traefik for its new static settings"
    devopsy up -d --wait
  fi

  # Middlewares turned off: their files go once Traefik stops naming them.
  _off=
  [ "$_proxies" = true ] || _off="$_off proxies"
  [ "$_tunnel" = true ] || _off="$_off tunnel"
  [ "$_noindex" = true ] || _off="$_off noindex"
  if [ -n "$_off" ]; then
    _running=
    if _id=$(devopsy ps -q traefik 2>/dev/null) && [ -n "$_id" ]; then
      _running=$(docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$_id" |
        sed -n 's/^TRAEFIK_ENTRYPOINTS_[A-Z]*_HTTP_MIDDLEWARES=//p' | paste -sd, -)
    fi
    for _mw in $_off; do
      case ",$_running," in *,"$_mw@file",*) ;; *) remove_dynamic "$dir/mnt/dynamic/$_mw.yaml" ;; esac
    done
  fi
}

# Domains `devopsy forget` queued, one per line, without `*.`.
forget_list=$dir/mnt/forget.pending

# Traefik's stores as one JSON object, file name to content: every
# resolver's ACME file and the acme-dns registrations. With private keys:
# only ever piped into jq.
forget_stores() {
  # shellcheck disable=SC2016
  in_traefik '
    printf "{"
    sep=
    for f in acme-le-http01.json acme-le-dns01-selfhosted.json acme-le-dns01-cloudflare.json acme-dns-accounts.json; do
      [ -s "/letsencrypt/$f" ] || continue
      printf "%s\"%s\":" "$sep" "$f"
      cat "/letsencrypt/$f"
      sep=,
    done
    printf "}"' </dev/null
}

# forget_edits NAMES: what forgetting the names (one per line) changes in
# Traefik's stores, as tab-separated lines: `removed certificate <name>
# <resolver>`, `removed registration <name> <acme-dns subdomain>`, and
# `file <name> <json>` with
# the new content of each store that changes. A name stands for itself and
# its wildcard; a certificate goes when any of its names matches. The file
# lines hold private keys: only ever piped back into a Traefik container.
forget_edits() {
  forget_stores | jq -r --arg names "$1" '
    ($names | split("\n") | map(select(length > 0) | ltrimstr("*."))) as $n
    | def hit: ltrimstr("*.") as $b | ($n | index($b)) != null;
      def names: [.domain.main] + (.domain.sans // []);
      def certs: if type == "object" and (.Certificates | type) == "array" then .Certificates else [] end;
    to_entries[] | .key as $f | .value as $v
    | if $f == "acme-dns-accounts.json" then
        ($v | with_entries(select(.key | hit | not))) as $new
        | ($v | to_entries[] | select(.key | hit)
            | "removed\tregistration\t\(.key)\t\(.value.subdomain // "")"),
          (if $new != $v then "file\t\($f)\t\($new | tojson)" else empty end)
      else
        ($v | map_values(if (certs | length) > 0
            then .Certificates |= map(select(names | any(hit) | not))
            else . end)) as $new
        | ($v | to_entries[] | .key as $r | .value | certs[]
            | select(names | any(hit)) | "removed\tcertificate\t\(names | join(", "))\t\($r)"),
          (if $new != $v then "file\t\($f)\t\($new | tojson)" else empty end)
      end'
}

# Applies `devopsy forget`'s queue, for callers about to start Traefik
# (deploy, restart, `forget --now`): Traefik reads its stores only at
# startup and writes its own copy back on changes, so they are edited while
# it is stopped. Stops it only when a store has something to forget. Each
# edited store keeps a copy next to it (<file>.forget-<time>, Traefik's uid's).
# Forgotten registrations also leave acme-dns's own database, by their
# subdomain: acme-dns reads it on every request, so it keeps running.
forget_apply() {
  [ -s "$forget_list" ] || return 0
  _names=$(sort -u "$forget_list")
  _edits=$(forget_edits "$_names")
  if ! printf '%s\n' "$_edits" | grep -q '^removed'; then
    echo "$(basename "$0"): nothing stored for $(printf '%s' "$_names" | tr '\n' ' ')"
    rm -f "$forget_list"
    return 0
  fi
  echo "$(basename "$0"): stopping Traefik to forget $(printf '%s' "$_names" | tr '\n' ' ')"
  quiet stop traefik
  # Again, now that Traefik no longer writes.
  _edits=$(forget_edits "$_names")
  # shellcheck disable=SC2016
  _done=$(printf '%s\n' "$_edits" | in_traefik '
    umask 077
    tab=$(printf "\t")
    while IFS= read -r line; do
      case $line in
        "file$tab"*)
          rest=${line#"file$tab"}
          name=${rest%%"$tab"*}
          case $name in
            acme-le-http01.json | acme-le-dns01-selfhosted.json | acme-le-dns01-cloudflare.json | acme-dns-accounts.json) ;;
            *) continue ;;
          esac
          cp -p "/letsencrypt/$name" "/letsencrypt/$name.forget-$1"
          # Through the file: it keeps its mode, which Traefik checks.
          printf "%s\n" "${rest#*"$tab"}" >"/letsencrypt/$name"
          ;;
        "removed$tab"*) printf "%s\n" "$line" ;;
      esac
    done' "$(date +%Y%m%d%H%M%S)")
  printf '%s\n' "$_done" | while IFS="$(printf '\t')" read -r _ _kind _name _resolver; do
    case $_kind in
      certificate) echo "$(basename "$0"): forgot the certificate for $_name ($_resolver)" ;;
      registration) echo "$(basename "$0"): forgot the acme-dns registration of $_name" ;;
    esac
  done
  _subs=$(printf '%s\n' "$_done" | awk -F '\t' '$2 == "registration" && $4 ~ /^[0-9a-f-]+$/ { print $4 }')
  if [ -n "$_subs" ]; then
    # shellcheck disable=SC2086
    quiet run --rm --no-deps -T sqlite python3 -c '
import os, sqlite3, sys
path = "/acmedns/acme-dns.db"
if os.path.exists(path):
    db = sqlite3.connect(path, timeout=30)
    for sub in sys.argv[1:]:
        db.execute("DELETE FROM txt WHERE Subdomain = ?", (sub,))
        db.execute("DELETE FROM records WHERE Subdomain = ?", (sub,))
    db.commit()' $_subs </dev/null ||
      warn "could not remove the registrations from acme-dns's database"
  fi
  rm -f "$forget_list"
}
