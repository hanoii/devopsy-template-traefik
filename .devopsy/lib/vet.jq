# lib/vet's judgement of a project user's compose file (the door's JSON
# on stdin): every traefik.* label against the shapes this server takes
# (docs/vet.md), and every custom domain the file serves against
# mnt/claims, the record of which project each one is, as a shell script
# for lib/vet to eval, one call per line, words quoted by @sh.
#
# It reads and writes nothing itself: lib/vet runs it again with each
# thing it asks for, in phases (phase: look, locked, stamp, busy), until
# it gives a verdict. A first line `next ...` asks for one thing:
#
#   next containers | next containers2   the door's containers (ps -a)
#   next dns <host>...                   the TXT records at _devopsy.<host>
#   next lock                            mnt/claims.lock, the files read again
#   next counters <project>...           those projects' generation counters
#   next probe <project> <n> [...]       whether a start holds a generation <= n
#   next stamp [<claims>]                mnt/claims written when given, then phase stamp
#
# Any other output is the verdict:
#
#   bump <project> <n>
#   write_claims <claims>   mnt/claims replaced, under the lock
#   write_grants <grants>   mnt/grants replaced, under the lock (mode grant)
#   say <level> <message> [<detail>...] [--fix|--hint <text> [<command>...]]...
# and last, one of (no output is no verdict):
#   admin            a problem only the server's admin can fix
#   again            the door to run it again, once it bumped
#   fornow           refused for now: what it said may pass on its own
#   problems <n>     the project's problems, none to allow
#
# Its arguments, by --arg, --rawfile and --slurpfile, read from
# $ARGS.named so that each is optional: base (the base domain, empty for
# none), entrypoints and resolvers (one per line), joinable (the
# project's joinable networks, comma separated), id (the project's id,
# empty for none), project, cap (PROXY_VET_HOSTS), resolver (the DNS
# resolver's address), checkname (what it calls itself in what it
# says), rerun (1 in the door's rerun), dnswait and lockwait (seconds), dnsrounds (how
# many times it asked for DNS), claims (mnt/claims as read for this
# judgement: under the lock from phase locked on), disk (mnt/claims as it
# is now), grants (mnt/grants, the domains the server's admin gave),
# users (the live users, `user project id` lines), dns
# (`host<TAB>curl's exit<TAB>answer` lines), containers and containers2
# (the door's containers, as slurped objects, with havecontainers and
# havecontainers2 true once read), counters (`project n` lines, emptied by
# lib/vet at each read and write of mnt/claims, so every counter here was
# read after both) and probes (`project n held|free` lines). mode claims
# and mode failing take claims and containers, with no file, for `domains
# claims` and Traefik's check. mode grant takes grants, claims, base
# and what `domains` was asked: gact, grant, revoke, block or unblock,
# ghost, the domain, and for a grant gproject and gid, the project's.
#
# A literal matcher: keys are compared as path arrays, values with ==,
# startswith, endswith and split, characters through explode. No regex
# anywhere (Oniguruma's ^ and $ may match at a line break), and no
# parser of Traefik's rule language: any difference between one and
# Traefik's would be a way past it. jq 1.6 is the floor: nothing here
# is newer (no IN, no ?//, no limit(0), no string index, which counts
# bytes in 1.6, no if without else).

# The URL of what a project may set, which refusals name.
def doc: "https://github.com/hanoii/devopsy-template-traefik/blob/main/docs/vet.md";

# compose's config writes a literal $ as $$; the door refuses a lone $.
def undouble: split("$$") | join("$");

# Shown in a message: cut at 200 characters, then every character that
# is no printable ASCII escaped (\n, \t, \r, else its UTF-8 bytes as
# \xNN), so a value can neither break a line nor pass for another.
def hexdigit: "0123456789abcdef"[.:. + 1];
def hex2: ((. / 16 | floor) | hexdigit) + (. % 16 | hexdigit);
def utf8:
  if . < 128 then [.]
  elif . < 2048 then [192 + (. / 64 | floor), 128 + . % 64]
  elif . < 65536 then [224 + (. / 4096 | floor), 128 + ((. / 64 | floor) % 64), 128 + . % 64]
  else [240 + (. / 262144 | floor), 128 + ((. / 4096 | floor) % 64), 128 + ((. / 64 | floor) % 64), 128 + . % 64]
  end;
def shown:
  (if length > 200 then .[:200] + "..." else . end)
  | [explode[]
      | if . == 10 then "\\n"
        elif . == 9 then "\\t"
        elif . == 13 then "\\r"
        elif . >= 32 and . < 127 then [.] | implode
        else utf8 | map("\\x" + hex2) | join("")
        end]
  | join("");

# Character classes, by code point.
def isdigit: . >= 48 and . <= 57;
def islower: . >= 97 and . <= 122;
def digits: type == "string" and length > 0 and all(explode[]; isdigit);
# A word of a name: [a-z0-9-], at least one.
def word: type == "string" and length > 0 and all(explode[]; . == 45 or isdigit or islower);
# A compose name as devopsy makes one: [a-z0-9]+ joined by single hyphens.
def validname: word and (startswith("-") | not) and (endswith("-") | not) and (split("--") | length == 1);
# A host: [a-z0-9.-], a dot at least, none first, last or twice, its
# last label not a number (an address).
def hostname:
  length > 0 and all(explode[]; . == 45 or . == 46 or isdigit or islower)
  and (startswith(".") | not) and (endswith(".") | not) and (split("..") | length == 1)
  and (split(".") | length > 1) and (split(".") | last | digits | not);
def controls: any(explode[]; . < 32 or . == 127);
def nonplain: any(explode[]; . < 32 or . >= 127);
# A label key Traefik's prefix could read: traefik. in any case, once the
# runes Go folds into ASCII letters are those letters (U+212A k, U+0130 i,
# U+017F s: the door's strings.ToLower, Traefik's strings.EqualFold),
# which jq's ascii_downcase leaves as they are.
def traefikkey:
  [explode[] | if . == 8490 then 107 elif . == 304 then 105 elif . == 383 then 115 else . end]
  | implode | ascii_downcase | startswith("traefik.");

# Lists in words: a, a and b, a, b and c.
def andlist: if length <= 1 then (.[0] // "") elif length == 2 then "\(.[0]) and \(.[1])" else (.[:-1] | join(", ")) + " and " + .[-1] end;
# Order kept, duplicates dropped.
def uniq: reduce .[] as $x ([]; if any(.[]; . == $x) then . else . + [$x] end);

# A router's rule from its host part H: H alone, or the registry's pull
# router's (H) && (Method(`GET`) || Method(`HEAD`)); H the templates'
# HostRegexp with no host, else Host(`h`) joined by " || ". Gives
# {ok, hosts}.
def methods: ") && (Method(`GET`) || Method(`HEAD`))";
def rulehosts:
  (if startswith("(") and endswith(methods) then .[1:length - (methods | length)] else . end) as $h
  | if $h == "HostRegexp(`^app\\.localhost$`)" then {ok: true, hosts: []}
    elif $h == "" then {ok: false}
    else ($h | split(" || ")) as $parts
    | if all($parts[]; startswith("Host(`") and endswith("`)") and length > 8 and (.[6:length - 2] | split("`") | length == 1))
      then {ok: true, hosts: [$parts[] | .[6:length - 2]]}
      else {ok: false}
      end
    end;

# What a router, service or middleware is called in a message.
def kindword: {routers: "router", services: "service", middlewares: "middleware"}[.];
# A list of words as a sentence says it: a, b and c.
def andlist: if length <= 2 then join(" and ") else (.[:-1] | join(", ")) + " and " + .[-1] end;

# Lines and words of a text, empty ones dropped.
def textlines: split("\n") | map(select(length > 0));
def fields: split(" ") | map(select(length > 0));
# A project's id: 16 lowercase hex digits.
def isid: type == "string" and length == 16 and all(explode[]; isdigit or (. >= 97 and . <= 102));
# A generation's number as the door writes it (parseDecimal): digits, no
# leading zero, 18 at most. Kept as text, compared by gt, since jq 1.6's
# numbers hold no more than 15 or so digits exactly.
def isnumber: digits and length <= 18 and ((startswith("0") | not) or . == "0");
def gt($a; $b): ($a | length) > ($b | length) or (($a | length) == ($b | length) and $a > $b);
# A duration as a router's read timeout takes it, <n>s, <n>m or <n>h, n
# above 0 with no leading zero and nine digits at most, in seconds; null
# for any other form (lib/common.sh's duration_seconds).
def seconds: ({s: 1, m: 60, h: 3600}[.[-1:]]) as $unit | .[:-1] as $n
  | if $unit != null and ($n | digits) and ($n | length) <= 9 and ($n | startswith("0") | not)
    then ($n | tonumber) * $unit else null end;

# Labels' problems: each an object with its type (t), its service (svc)
# and what its message needs, in the file's order of services and labels,
# a custom domain one too (t custom). $s: the compose name (N), the
# server's settings (base, eps, resolvers, joinable, readcap: the longest
# read timeout a router may ask for, in seconds), and shape, true to
# judge the shapes alone, settings apart: the check of another project's
# running containers, which a changed setting must not fail. Shape reads
# labels as Docker has them, never doubling $.
def labelproblems($file; $s):
  $s.N as $N | ($N + "_") as $P | $s.base as $base | $s.eps as $eps | $s.resolvers as $resolvers
  | $s.joinable as $joinable | $s.shape as $shape
  # Names: the project's own is <name>_<word>; one from a template older
  # than the `_` names is <name> or <name>-<word>.
  | def un: if $shape then . else undouble end;
    def own: startswith($P) and (ltrimstr($P) | word);
    def old: . == $N or (startswith($N + "-") and (ltrimstr($N + "-") | word));
    def renamed($svcword): if . == $N then $P + $svcword else $P + ltrimstr($N + "-") end;
    # A name suggested for a wrong one: its last word after a `_`, else the
    # compose service's.
    def suggest($svcword): (split("_") | last) as $w | if (contains("_") and ($w | word)) then $P + $w else $P + $svcword end;
    def hostkind:
      if (hostname | not) then "bad"
      elif $base != "" and (. == $base or endswith("." + $base)) then (if . == $N + "." + $base then "ok" else "base" end)
      else "custom"
      end;
    def ownnets: [.networks | if type == "object" then to_entries[] else empty end | .value | select(type == "object" and .external != true) | .name];
  ($file | ownnets) as $ownnets
  | ($file.services | if type == "object" then to_entries else [] end)[]
  | .key as $svc
  | ($svc | ascii_downcase | [explode[] | if . == 45 or isdigit or islower then . else 45 end] | implode
     | if . == "" then "app" else . end) as $svcword
  | (.value | if type == "object" then .labels else null end | if type == "object" then to_entries else [] end) as $labels
  | [$labels[] | {k: (.key | un), v: (if (.value | type) == "string" then (.value | un) else .value end)}] as $labels
  # Labels whose shape can be read: traefik.*, plain, lowercase, text.
  | [$labels[] | select((.k | nonplain | not) and (.k | ascii_downcase | startswith("traefik.")) and .k == (.k | ascii_downcase) and (.v | type) == "string")
      | . + {p: (.k | split("."))}] as $traefik
  | (
    # Each label.
    ($labels[] | .k as $k | .v as $v | ($k | split(".")) as $p
      | {svc: $svc, key: $k} as $at
      | def form($what): $at + {t: "form", value: $v, what: $what};
      if ($k | traefikkey | not) then empty
      elif ($k | nonplain) then $at + {t: "keychars"}
      elif $k != ($k | ascii_downcase) then $at + {t: "case"}
      elif ($v | type) != "string" then $at + {t: "nottext"}
      elif ($v | controls) then $at + {t: "control", value: $v}
      elif ($v | length) > 4096 then $at + {t: "long"}
      elif $p[1] == "tcp" or $p[1] == "udp" then $at + {t: "proto", proto: $p[1]}
      elif $p == ["traefik", "enable"] then (if $v == "true" then empty else $at + {t: "enable"} end)
      elif $p == ["traefik", "docker", "network"] then
        (if $shape or ($v | startswith($P)) and ($v | ltrimstr($P) | length > 0) and any($ownnets[]; . == $v) or any($joinable[]; . == $v)
         then empty else $at + {t: "network", net: $v} end)
      elif ($p | length) >= 5 and $p[1] == "http" and ($p[2] == "routers" or $p[2] == "services" or $p[2] == "middlewares") then
        $p[2] as $kind | $p[3] as $name | $p[4:] as $rest
        # Its name.
        | (if ($name | own) then empty
           elif ($name | old) then $at + {t: "old", kind: $kind, name: $name, new: ($name | renamed($svcword))}
           else $at + {t: "name", kind: $kind, name: $name, new: ($name | suggest($svcword))}
           end),
          # Its key and value.
          (if $kind == "routers" then
             if $rest == ["rule"] then
               ($v | rulehosts) as $r
               | if ($r.ok | not) then $at + {t: "rule", value: $v}
                 else $r.hosts[] as $h
                 | ($h | hostkind) as $hk
                 | if $hk == "bad" then $at + {t: "badhost", host: $h}
                   elif $hk == "base" then $at + {t: "basehost", host: $h}
                   elif $hk == "custom" then $at + {t: "custom", host: $h}
                   else empty
                   end
                 end
             elif $rest == ["entrypoints"] then
               ($v | split(",")) as $items
               | if any($items[]; . == "") then form("entrypoints")
                 elif $shape then empty
                 else $items[] | select(. as $e | any($eps[]; . == $e) | not) | $at + {t: "ep", ep: .}
                 end
             elif $rest == ["priority"] then (if ($v | digits) then empty else form("number") end)
             elif $rest == ["respondingtimeouts", "readtimeout"] then
               ($v | seconds) as $n
               | if $n == null then form("duration")
                 elif $shape or $n <= $s.readcap then empty
                 else $at + {t: "readtimeout", value: $v, cap: $s.readcap}
                 end
             elif $rest == ["tls"] then (if $v == "true" then empty else form("true") end)
             elif $rest == ["tls", "certresolver"] then
               (if $v == "" then form("resolver") elif $shape or any($resolvers[]; . == $v) then empty else $at + {t: "resolver", resolver: $v} end)
             elif $rest == ["service"] then
               ($v | rtrimstr("@docker")) as $ref
               | if ($ref | own) then empty
                 elif ($ref | old) then $at + {t: "old", kind: "services", name: $ref, new: ($ref | renamed($svcword))}
                 else $at + {t: "ref", kind: "services", name: $v, new: ($ref | suggest($svcword))}
                 end
             elif $rest == ["middlewares"] then
               ($v | split(",")) as $items
               | if any($items[]; . == "") then form("middlewares")
                 else $items[] | select(. != "hold@file") | rtrimstr("@docker") as $ref
                 | if ($ref | own) then empty
                   elif ($ref | old) then $at + {t: "old", kind: "middlewares", name: $ref, new: ($ref | renamed($svcword))}
                   else $at + {t: "ref", kind: "middlewares", name: ., new: (if ($ref | contains("@")) then null else ($ref | suggest($svcword)) end)}
                   end
                 end
             elif ($rest[0] == "tls" and ($rest[1] // "" | startswith("domains"))) then $at + {t: "tlsdomains", router: $name}
             else $at + {t: "unknown"}
             end
           elif $kind == "services" then
             if $rest == ["loadbalancer", "server", "port"] then (if ($v | digits) then empty else form("number") end)
             elif $rest == ["loadbalancer", "server", "scheme"] then (if $v == "http" or $v == "https" or $v == "h2c" then empty else form("scheme") end)
             elif $rest == ["loadbalancer", "server", "url"] then $at + {t: "url", service: (if ($name | own) then $name else ($name | suggest($svcword)) end)}
             else $at + {t: "unknown"}
             end
           else
             if $rest == ["basicauth", "users"] then
               (if $v == "" or all($v | split(",")[]; split(":") as $f
                   | ($f | length) >= 2 and ($f[0] | length > 0 and all(explode[]; . == 45 or . == 46 or . == 95 or isdigit or islower))
                     and ($f[1:] | join(":") | length > 0 and all(explode[]; . > 32 and . < 127)))
                then empty else $at + {t: "auth"} end)
             elif $rest == ["headers", "stsseconds"] then (if ($v | digits) then empty else form("number") end)
             else $at + {t: "unknown"}
             end
           end)
      else $at + {t: "unknown"}
      end),
    # The container, when Traefik routes it: its service named with a
    # port, a router, each router's rule and service.
    (if any($labels[]; .k == "traefik.enable" and .v == "true") then
       [$traefik[] | select((.p | length) >= 5 and .p[1] == "http" and .p[2] == "services") | .p[3]] | uniq as $services
       | [$traefik[] | select((.p | length) >= 5 and .p[1] == "http" and .p[2] == "routers") | .p[3]] | uniq as $routers
       | (if ($services | length) == 0 then {svc: $svc, t: "noport", service: ($P + $svcword)}
          else $services[] as $s
          | select(any($traefik[]; .p == ["traefik", "http", "services", $s, "loadbalancer", "server", "port"]) | not)
          | {svc: $svc, t: "noport", service: $s}
          end),
         (if ($routers | length) == 0 then {svc: $svc, t: "norouter", router: ($P + $svcword)} else empty end),
         ($routers[] as $r
          | (if any($traefik[]; .p == ["traefik", "http", "routers", $r, "rule"]) then empty else {svc: $svc, t: "norule", router: $r} end),
            (if ($services | length) < 2 or any($traefik[]; .p == ["traefik", "http", "routers", $r, "service"]) then empty
             else {svc: $svc, t: "which", router: $r, services: $services, mine: [$services[] | select(own)]} end))
     else empty
     end)
  );

# The live users, `user project id` lines: an array, null when a line
# is of no such form.
def parseusers:
  [textlines[] | fields | if length == 3 and (.[1] | validname) and (.[2] | isid) then {user: .[0], p: .[1], id: .[2]} else null end]
  | if any(.[]; . == null) then null else . end;

# mnt/claims, `host project id [waiting [passed <project> <id>]...]
# [from <project> <id> [<=n]]...` lines, a tombstone's `host - - from
# ...`: an array of {host, holder ({p, id}, null for a tombstone),
# waiting, passed: [{p, id}], the projects a waiting line's host passed
# from, from: [{p, id, e}]}, e null for an entry not stamped yet; null
# when a line is of no such form.
def parsepassed:
  if length >= 3 and .[0] == "passed" and (.[1] | validname) and (.[2] | isid)
  then (.[3:] | parsepassed) as $n | {passed: ([{p: .[1], id: .[2]}] + $n.passed), rest: $n.rest}
  else {passed: [], rest: .}
  end;
def parsefrom:
  if length == 0 then []
  elif .[0] == "from" and length >= 3 and (.[1] | validname) and (.[2] | isid) then
    if length >= 4 and (.[3] | startswith("<=")) then
      (if (.[3][2:] | isnumber) then [{p: .[1], id: .[2], e: .[3][2:]}] + (.[4:] | parsefrom) else [null] end)
    else [{p: .[1], id: .[2], e: null}] + (.[3:] | parsefrom)
    end
  else [null]
  end;
def parseclaim:
  fields as $w
  | if ($w | length) < 3 or ($w[0] | hostname | not) then null
    else ($w[3:] | if .[0] == "waiting" then {waiting: true} + (.[1:] | parsepassed) else {waiting: false, passed: [], rest: .} end) as $r
    | ($r.rest | parsefrom) as $from
    | if any($from[]; . == null) then null
      elif $w[1] == "-" and $w[2] == "-" then (if $r.waiting or ($from | length) == 0 then null else {host: $w[0], holder: null, waiting: false, passed: [], from: $from} end)
      elif ($w[1] | validname) and ($w[2] | isid) then {host: $w[0], holder: {p: $w[1], id: $w[2]}, waiting: $r.waiting, passed: $r.passed, from: $from}
      else null
      end
    end;
def parseclaims:
  [textlines[] | parseclaim]
  | if any(.[]; . == null) or (map(.host) | length) != (map(.host) | unique | length) then null else . end;
def claimline:
  ([.host] + (if .holder != null then [.holder.p, .holder.id] else ["-", "-"] end)
   + (if .waiting then ["waiting"] + [.passed[] | "passed", .p, .id] else [] end)
   + [.from[] | ["from", .p, .id] + (if .e == null then [] else ["<=\(.e)"] end) | .[]])
  | join(" ");
def claimstext: sort_by(.host) | map(claimline + "\n") | join("");

# mnt/grants, `host project id` lines, `host - -` for a domain no project
# may serve: an array of {host, to ({p, id}, null for no project)}; null
# when a line is of no such form.
def parsegrants:
  [textlines[] | fields as $w
    | if ($w | length) != 3 or ($w[0] | hostname | not) then null
      elif $w[1] == "-" and $w[2] == "-" then {host: $w[0], to: null}
      elif ($w[1] | validname) and ($w[2] | isid) then {host: $w[0], to: {p: $w[1], id: $w[2]}}
      else null
      end]
  | if any(.[]; . == null) or (map(.host) | length) != (map(.host) | unique | length) then null else . end;
def grantstext: sort_by(.host) | map("\(.host) " + (if .to == null then "- -" else "\(.to.p) \(.to.id)" end) + "\n") | join("");

# The DNS answers, `host<TAB>curl's exit<TAB>the resolver's JSON` lines:
# by host, {ok: true, values: [{v, single}]} with the TXT values
# (type 16), v unquoted when single (one string, which alone can match),
# else {ok: false, status} when the resolver answered with another status
# than NOERROR or NXDOMAIN, which is the domain's DNS, or {ok: false, why}
# when no answer of DNS came, which is the server's. A name with no
# record (NXDOMAIN, or no TXT) is an answer with no values.
def txtvalue:
  if startswith("\"") and endswith("\"") and length >= 2 and (.[1:length - 1] | contains("\"") | not)
  then {v: .[1:length - 1], single: true} else {v: ., single: false} end;
def rcodename: {"1": "FORMERR", "2": "SERVFAIL", "4": "NOTIMP", "5": "REFUSED"}[tostring] // "status \(.)";
def parsedns($wait):
  reduce (textlines[] | split("\t")) as $f ({};
    .[$f[0]] = (
      ($f[2:] | join("\t") | try fromjson catch null) as $j
      | if ($f[1] // "") == "28" then {ok: false, why: "timed out after \($wait) seconds"}
        elif ($f[1] // "") != "0" then {ok: false, why: "the request failed"}
        elif ($j | type) != "object" or ($j.Status | type) != "number" then {ok: false, why: "the answer was not one of DNS"}
        elif $j.Status == 0 or $j.Status == 3 then
          {ok: true, values: [($j.Answer // [])[] | select(type == "object" and .type == 16 and (.data | type) == "string") | .data | txtvalue]}
        else {ok: false, status: ($j.Status | rcodename)}
        end));

# Counters, `project n` lines (n empty for a missing file, read as 0),
# and probes, `project n held|free` lines: by project, and by "project n".
def parsecounters: reduce (textlines[] | fields) as $f ({}; .[$f[0]] = (if ($f | length) > 1 then $f[1] else "0" end));
def parseprobes: reduce (textlines[] | fields) as $f ({}; .["\($f[0]) \($f[1])"] = $f[2]);

# A container of the door's, from lib/vet's `docker inspect` (name, state,
# labels): its name, state, user (devopsy.door), compose project and
# service, its owner from the live users ({p, id}, null for a user no
# live project's), and the label-shape check (shape): bad when its
# labels fail it, which counts as serving every host, else hosts, the
# custom ones its routers' rules name.
def shapeof($compose; $svc; $l):
  if ($compose | validname) then
    [labelproblems({name: $compose, services: {($svc): {labels: $l}}};
      {N: $compose, base: "", eps: [], resolvers: [], joinable: [], shape: true})] as $ps
    | {bad: any($ps[]; .t != "custom"), hosts: ([$ps[] | select(.t == "custom") | .host] | uniq)}
  else {bad: any($l | keys[]; traefikkey), hosts: []}
  end;
def enrich($users):
  map((.labels | if type == "object" then . else {} end) as $l
    | {name: (.name | if type == "string" then ltrimstr("/") else "" end), state: (.state // ""),
       user: ($l["devopsy.door"] // ""), compose: ($l["com.docker.compose.project"] // ""),
       svc: ($l["com.docker.compose.service"] // "app")}
    | .user as $u
    | .owner = (first(($users // [])[] | select(.user == $u) | {p, id}) // null)
    | . + shapeof(.compose; .svc; $l));
def statew: if . == "running" or . == "restarting" then "running" elif . == "paused" then "paused" else "stopped" end;
def serves($h): .bad or any(.hosts[]; . == $h);

# Lists in words, a few named: a, b, c and 15 more.
def few: if length <= 3 then join(", ") else (.[:3] | join(", ")) + " and \(length - 3) more" end;
def plural($n; $word): "\($n) \($word)\(if $n == 1 then "" else "s" end)";

($ARGS.named) as $a
| ($a.mode // "judge") as $mode
| ($a.base // "") as $base
| (($a.entrypoints // "") | textlines) as $eps
| (($a.resolvers // "") | textlines) as $resolvers
| (($a.joinable // "") | split(",") | map(select(length > 0))) as $joinable
| ($a.id // "") as $id
| ($a.project // "") as $project
| ($a.resolver // "") as $resolver
| (($a.cap // "20") | tonumber) as $capn
| (($a.readcap // "600") | tonumber) as $readcap
| ($a.dnswait // "20") as $dnswait
| ($a.lockwait // "10") as $lockwait
| (($a.dnsrounds // "0") | tonumber) as $dnsrounds
| ($a.phase // "look") as $phase
| (($a.rerun // "") == "1") as $rerun
| (($a.users // "") | parseusers) as $users
| (($a.claims // "") | parseclaims) as $claims0
| ($a.disk // "") as $disk
| (($a.grants // "") | parsegrants) as $grants
| (($a.dns // "") | parsedns($dnswait)) as $dns
| (if $a.havecontainers == "true" then ($a.containers // []) | enrich($users) else null end) as $cs
| (if $a.havecontainers2 == "true" then ($a.containers2 // []) | enrich($users) else null end) as $cs2
| (($a.counters // "") | parsecounters) as $C
| (($a.probes // "") | parseprobes) as $PR
| {p: $project, id: $id} as $me
| def same($x; $y): $x != null and $y != null and $x.p == $y.p and $x.id == $y.id;
  def islive($x): any(($users // [])[]; .p == $x.p and .id == $x.id);
  # Whose the server's admin made a host: mine, other (another project's,
  # or no project's), or none, with no grant. A grant to a project gone
  # since is none: its id is no later project's.
  def grantof($h):
    (first(($grants // [])[] | select(.host == $h and (.to == null or islive(.to)))) // null) as $g
    | if $g == null then "none" elif same($g.to; $me) then "mine" else "other" end;
  # Whether an entry has drained, for the limit's count and for the stamp
  # alike: stamped, its project's counter past its number, and no start
  # holding a generation up to it (probed only then: no start takes such
  # a file). Read from one store of counters, each read after mnt/claims
  # was last read or written, so a stamp's counter is never one read
  # before its entry's write.
  def drained: .e != null and gt($C[.p]; .e) and $PR["\(.p) \(.e)"] == "free";
  # What drained needs before it judges the entries es: their projects'
  # counters, then the probes of those stamped and past their counters,
  # as a {next}; null once it has both.
  def asks($es):
    ([$es[] | .p] | unique | map(select(. as $q | $C | has($q) | not))) as $missc
    | if ($missc | length) > 0 then {next: (["counters"] + $missc)}
      else
        ([$es[] | select(.e != null and gt($C[.p]; .e)) | {p, e}] | unique | map(select("\(.p) \(.e)" as $k | $PR | has($k) | not))) as $missp
        | if ($missp | length) > 0 then {next: (["probe"] + [$missp[] | .p, .e])} else null end
      end;
  def byhost: reduce .[] as $l ({}; .[$l.host] = $l);
  def say($level; $msg; $details; $fixes; $hints): {level: $level, msg: $msg, details: $details, fixes: $fixes, hints: $hints};
  def fix($text): {text: $text, cmds: []};
  # A command of `domains`, for the admin alone, who typed one: devopsy adds
  # the address they typed, so it names none.
  def domains($text; $args): {text: $text, cmds: ["devopsy domains " + $args]};
  def words: [.level, .msg] + .details + ([.fixes[] | ["--fix", .text] + .cmds] | add // []) + ([.hints[] | ["--hint", .text] + .cmds] | add // []);
  def line: "say " + (words | @sh);

# The listings, for the server's admin: `domains claims` (claims) and
# Traefik's check (failing), from mnt/claims and the door's containers,
# their owners by their user, the live users being the door's.
if $mode == "claims" or $mode == "failing" then
  (($a.containers // []) | enrich([])) as $all
  | [$all[] | select(.bad)] as $bad
  | def container: "\(.user | shown)  \(.compose | shown)  \(.name | shown) (\(.state | statew))";
  if $mode == "failing" then $bad[] | container
  elif $claims0 == null then error("mnt/claims holds a line of no form this check writes")
  elif $grants == null then error("mnt/grants holds a line of no form this check writes")
  else
    (if ($claims0 | length) == 0 then "no custom domain of a project user's is recorded (mnt/claims)"
     else "custom domains of project users (mnt/claims):",
       ($claims0 | sort_by(.host)[]
        | .host as $h
        | "  \(.host)  " + (if .holder == null then "no project's, kept while these older starts may run:" else "\(.holder.p) \(.holder.id)" + (if .waiting then ", waiting for older starts and other projects' containers" else "" end) end),
          (.from[] | "    starts of \(.p) \(.id)" + (if .e == null then ", generation not read yet" else " up to generation \(.e)" end)),
          ($all[] | select(serves($h)) | "    served by \(container)" + (if .bad then " (its labels fail the check)" else "" end)))
     end),
    (if ($grants | length) == 0 then empty
     else "custom domains the server's admin granted or blocked, whatever their TXT records say (mnt/grants):",
       ($grants | sort_by(.host)[] | "  \(.host)  " + (if .to == null then "blocked" else "\(.to.p) \(.to.id)" end))
     end),
    (if ($bad | length) == 0 then empty
     else "project users' containers whose Traefik labels lib/vet does not take, each held as serving every custom domain:",
       ($bad[] | "  " + container)
     end)
  end

# `domains grant|revoke|block|unblock`: mnt/grants with the admin's
# word on one domain, a revoke mnt/claims too.
elif $mode == "grant" then
  ($a.ghost // "") as $h
  | def refuse($msg; $details; $fixes): (say("error"; $msg; $details; $fixes; []) | line), "problems 1";
  if $grants == null then refuse("this server's record of granted domains (mnt/grants) cannot be read"; ["a line of it is of no form this command writes"];
      [fix("correct or remove that line by hand in Traefik's mnt/grants, a line per domain: <domain> <project> <project id>, or <domain> - - for a blocked domain")])
  elif ($h | hostname | not) then
    refuse("\($h | shown) is not a custom domain"; ["a domain is lowercase letters, digits, hyphens and dots, with no wildcard: each name is given by itself"]; [])
  elif $base != "" and ($h == $base or ($h | endswith("." + $base))) then
    refuse("\($h) is under this server's base domain, \($base)"; ["each environment has its own address there, and no other name is a project's"]; [])
  # Only what parsegrants takes is written: a line it refuses would refuse
  # every project's custom domains, and this command too.
  elif $a.gact == "grant" and ((($a.gproject | validname) and ($a.gid | isid)) | not) then
    refuse("\($h) was not granted: project \($a.gproject | shown) has no valid project id on this server"; ["devopsy keeps it in door/ids/devopsy-\($a.gproject | shown), in the deploy user's devopsy directory"];
      [fix("remove that file, then run --project-users add for the project on this server, which gives it a new id")])
  else
    (first($grants[] | select(.host == $h)) // null) as $g
    | def drop: [$grants[] | select(.host != $h)];
      def done($gs; $msg; $details; $hints):
        ($gs | grantstext) as $text
        | (if $text != ($a.grants // "") then "write_grants " + ($text | @sh) else empty end),
          (say("info"; $msg; $details; []; $hints) | line),
          "problems 0";
    if $a.gact == "grant" then
      done(drop + [{host: $h, to: {p: $a.gproject, id: $a.gid}}]; "\($h) is granted to project \($a.gproject), no TXT record needed";
        ["\($a.gproject) can now use the domain in its Traefik labels: its next reload or release will route the domain to it",
         "if another project uses the domain now, remove it from that project's Traefik labels and release that project first"]; [])
    elif $a.gact == "block" then
      done(drop + [{host: $h, to: null}]; "\($h) is blocked: project users cannot reload or release with it";
        ["a site using the domain now keeps running, but its next reload or release will fail unless the domain is removed from its Traefik labels"];
        [domains("to unblock it:"; "unblock \($h)"), domains("to let one project use it, with the project's name in place of {project}:"; "grant \($h) {project}")])
    elif $a.gact == "unblock" then
      if $g == null then refuse("\($h) is not blocked"; []; [])
      elif $g.to != null then refuse("\($h) is not blocked: it is granted to project \($g.to.p)"; []; [domains("to revoke the grant instead:"; "revoke \($h)")])
      else done(drop; "\($h) is no longer blocked: its TXT record decides which project can use it";
        ["a project that already has the domain keeps it until the TXT record names another project"]; [])
      end
    elif $g == null then refuse("\($h) is not granted to any project"; []; [])
    elif $g.to == null then refuse("\($h) is not granted to any project: it is blocked"; []; [domains("to unblock it instead:"; "unblock \($h)")])
    elif $claims0 == null then refuse("this server's record of custom domains (mnt/claims) cannot be read"; ["a line of it is of no form it writes"]; [])
    else
      # The project's claim goes as the limit drops one: a tombstone with
      # an entry not stamped yet, so another project still waits on the
      # starts that read the claim. Written before the grant goes: cut
      # between the two, the grant stands and the revoke can run again.
      ([$claims0[] | if .host == $h and same(.holder; $g.to)
          then .from = [.from[] | select(same(.; $g.to) | not)] + [$g.to + {e: null}] | .holder = null | .waiting = false | .passed = [] else . end]
        | claimstext) as $cl
      | (if $cl != ($claims0 | claimstext) then "write_claims " + ($cl | @sh) else empty end),
        done(drop; "\($h) is no longer granted to project \($g.to.p)";
          ["its site keeps running, but \($g.to.p)'s next reload or release will fail unless the domain has its TXT record or is removed from \($g.to.p)'s Traefik labels"]; [])
    end
  end
else

. as $file
| (.name | if type == "string" then . else "" end) as $N
| ($N + "_") as $P
| def basehostrule: if $base != "" then "Host(`\($N).\($base)`)" else "Host(`<the site's name>`)" end;
  # The problems of one message together: what tells them apart.
  def group:
    if .t == "old" then ["old", .svc]
    elif .t == "name" or .t == "ref" then [.t, .svc, .kind, .name]
    elif .t == "tlsdomains" then [.t, .svc, .router]
    elif .t == "proto" then [.t, .svc, .proto]
    elif .t == "network" or .t == "norouter" then [.t, .svc]
    elif .t == "badhost" or .t == "basehost" then [.t, .svc, .host]
    elif .t == "ep" then [.t, .svc, .ep]
    elif .t == "resolver" then [.t, .svc, .resolver]
    elif .t == "noport" then [.t, .svc, .service]
    elif .t == "norule" or .t == "which" then [.t, .svc, .router]
    else [.t, .svc, .key]
    end
    | tojson;
  def grouped: reduce .[] as $p ({order: [], by: {}};
      ($p | group) as $g
      | if .by | has($g) then .by[$g] += [$p] else .order += [$g] | .by[$g] = [$p] end)
    | [.order[] as $g | .by[$g]];

  def svcmsg($m): "service \(.[0].svc | shown): " + $m;
  def labels: [.[].key] | uniq | map("label: " + shown);
  def error($msg; $details; $fixes; $hints): say("error"; $msg; $details; $fixes; $hints);
  def seedoc: [fix("the labels a project may set: " + doc)];

  # One group's message.
  def message:
    .[0] as $p
    | if $p.t == "keychars" then
        error(svcmsg("the label \($p.key | shown) holds a character that is not a plain letter, digit or sign");
          ["often a look-alike letter or an invisible character pasted with it"]; [fix("type the label's name again by hand")]; [])
      elif $p.t == "case" then
        error(svcmsg("the label \($p.key | shown) must be in lowercase"); []; [fix("write it as \($p.key | ascii_downcase | shown)")]; [])
      elif $p.t == "nottext" then
        error(svcmsg("the label \($p.key | shown) has a value that is no text"); []; []; [])
      elif $p.t == "control" then
        error(svcmsg("the label \($p.key | shown) holds a line break or a control character");
          (if ($p.key | endswith(".basicauth.users")) then ["its value is not shown: it holds password hashes"] else ["value: " + ($p.value | shown)] end);
          [fix("write the value on one line (in YAML, in quotes or after >-, never after |)")]; [])
      elif $p.t == "long" then
        error(svcmsg("the label \($p.key | shown) is longer than this server takes (4096 characters)"); []; []; [])
      elif $p.t == "proto" then
        error(svcmsg("this server serves only HTTP for a project"); labels; [fix("remove the traefik.\($p.proto).* labels")]; [])
      elif $p.t == "enable" then
        error(svcmsg("traefik.enable may only be true"); []; [fix("to leave the service out of Traefik, remove its traefik.* labels")]; [])
      elif $p.t == "network" then
        error(svcmsg("the network \($p.net | shown) is not one this project's containers are on"); ["label: traefik.docker.network"];
          [fix("name a network of this compose file, as \($P)<network>"
            + (if ($joinable | length) == 1 then ", or the server's shared one, \($joinable[0] | shown)"
               elif ($joinable | length) > 1 then ", or one of the server's shared ones: " + ($joinable | map(shown) | join(", "))
               else "" end))]; [])
      elif $p.t == "old" then
        # Every name the service must rename leads the message, each one's
        # kinds when there is one alone (a router and service of one name).
        . as $g
        | (map({name, new}) | uniq) as $names
        | (if ($names | length) == 1
           then "the Traefik \([$g[] | .kind | kindword] | unique | join(" and ")) \($names[0].name | shown) must be named"
           else "the Traefik names \($names | map(.name | shown) | andlist) must each be named" end) as $lead
        | error(svcmsg("\($lead) \($P)<something>"); labels
            + ["names from a devopsy template older than this check: "
               + ([$names | to_entries[] | "\(.value.name | shown) is \(if .key == 0 then "now " else "" end)\(.value.new | shown)"]
                  | if length <= 1 then .[0] elif length == 2 then "\(.[0]), and \(.[1])" else (.[:-1] | join(", ")) + ", and " + .[-1] end)];
            [fix("update the project's template, or rename \(if ($names | length) == 1 then "it" else "them" end) in the compose file ("
              + ($names | map("${COMPOSE_PROJECT_NAME}_" + (.new | ltrimstr($P) | shown)) | join(", ")) + ")")]; [])
      elif $p.t == "name" then
        ($p.key | split(".") | .[3] = $p.new | join(".")) as $example
        | error(svcmsg("the Traefik \($p.kind | kindword) \($p.name | shown) must be named \($P)<something>"); labels
            + ["on this server a project's routers, services and middlewares start with its compose name and an underscore, so no two projects share one"];
            [fix("rename it in every label that holds it, for example \($example | shown) (in the compose file: ${COMPOSE_PROJECT_NAME}_\($p.new | ltrimstr($P) | shown))")]; [])
      elif $p.t == "ref" and $p.kind == "middlewares" then
        error(svcmsg("the middleware \($p.name | shown) is not this project's"); labels
            + ["a router may use the middlewares this compose file defines (\($P)<something>) and hold@file"];
          [fix("remove \($p.name | shown) from the list" + (if $p.new then ", or define the project's own as \($p.new | shown)" else "" end))]; [])
      elif $p.t == "ref" then
        error(svcmsg("the service \($p.name | shown) is not this project's"); labels
            + ["a router may send requests to the services this compose file defines (\($P)<something>)"];
          [fix("name the project's own instead, as \($p.new | shown)")]; [])
      elif $p.t == "url" then
        error(svcmsg("this server does not take the label \($p.key | shown)"); ["a project's labels send requests to its own containers only, by port"];
          [fix("remove it, and name the container's port instead:\n  traefik.http.services.\($p.service | shown).loadbalancer.server.port=<port>")]; seedoc)
      elif $p.t == "unknown" then
        error(svcmsg("this server does not take the label \($p.key | shown)"); []; [fix("remove it")]; seedoc)
      elif $p.t == "tlsdomains" then
        error(svcmsg("this server does not take the label \($p.key | shown)"); (.[1:] | labels) + ["a router's certificate is for the names in its rule"];
          [fix("remove the tls.domains labels")]; [])
      elif $p.t == "form" then
        ({number: "must be a number", true: "may only be true", scheme: "must be http, https or h2c",
          resolver: "must name a certificate resolver", entrypoints: "must be entrypoints joined by commas, with none empty",
          middlewares: "must be middlewares joined by commas, with none empty",
          duration: "must be a duration above 0, as 600s, 10m or 1h"}[$p.what]) as $must
        | error(svcmsg("\($p.key | shown) \($must)"); ["value: " + ($p.value | shown)]; []; [])
      elif $p.t == "auth" then
        error(svcmsg("\($p.key | shown) is not a list of <user>:<hash>, joined by commas");
          ["its value is not shown: it holds password hashes", "a user is lowercase letters, digits, dots, hyphens and underscores, and a hash has no space or comma"]; []; [])
      elif $p.t == "rule" then
        error(svcmsg("this server does not take this router's rule"); ["label: " + ($p.key | shown), "value: " + ($p.value | shown),
            "a project's rule is one Host per name, in backticks, joined by \" || \" with one space on each side, and nothing else"];
          [fix("write it as:\n  Host(`<name>`) || Host(`<another name>`)")]; [])
      elif $p.t == "badhost" then
        error(svcmsg("\($p.host | shown) is not a name this server serves"); labels
            + ["a name is lowercase letters, digits, hyphens and dots, with no wildcard: each name is listed by itself"]; []; [])
      elif $p.t == "basehost" then
        error(svcmsg("\($p.host) is not this environment's address"); labels
            + ["under \($base) the server gives each environment one address, and this one's is \($N).\($base)"];
          [fix("use \($N).\($base), or a domain of the project's own (PROXY_DOMAINS in a devopsy template)")]; [])
      elif $p.t == "ep" then
        error(svcmsg("this server has no entrypoint \($p.ep | shown) for a project"); labels; [fix(if ($eps | length) == 1 then "use \($eps[0])" else "use one or more of: " + ($eps | join(", ")) end)]; [])
      elif $p.t == "readtimeout" then
        error(svcmsg("\($p.key | shown) asks for \($p.value | shown), and this server allows a router's read timeout of \($p.cap)s at most");
          []; [fix("use \($p.cap)s or less")]; [])
      elif $p.t == "resolver" then
        error(svcmsg("this server has no certificate resolver named \($p.resolver | shown)"); labels; [fix("use one of: " + ($resolvers | join(", ")))]; [])
      elif $p.t == "noport" then
        error(svcmsg("no label says which port Traefik sends its requests to"); ["this server asks every routed service to name it, under the project's own name"];
          [fix("add this label, with the port the container listens on:\n  traefik.http.services.\($p.service | shown).loadbalancer.server.port=<port>")]; [])
      elif $p.t == "norouter" then
        error(svcmsg("it sets traefik.enable=true but no router sends it requests"); [];
          [fix("add a router (traefik.http.routers.\($p.router | shown).rule), or remove its traefik.* labels")]; [])
      elif $p.t == "norule" then
        error(svcmsg("the router \($p.router | shown) has no rule"); [];
          [fix("add its label, with the site's names:\n  traefik.http.routers.\($p.router | shown).rule=" + basehostrule)]; [])
      elif $p.t == "which" then
        error(svcmsg("the router \($p.router | shown) does not say which of this container's \($p.services | length) services it sends to"); [];
          # Only the project's own are offered: another name is refused on its own.
          [fix("add traefik.http.routers.\($p.router | shown).service"
            + if ($p.mine | length) == 1 then "=" + ($p.mine[0] | shown)
              elif ($p.mine | length) > 1 then " with one of: " + ($p.mine | map(shown) | join(", "))
              else " naming a service of the project's own, \($P | shown)<something>" end)]; [])
      else error("no message for \($p.t)")
      end;

  # The verdict as lib/vet evals it: the bumps first, which lib/vet
  # prints on any exit, then the claims written, what it says and its
  # kind. A run that asks a bump for a line the project waits on (bumps)
  # asks to be run again and says only what it did, the info and warning
  # lines: the door runs it again, and that run says the rest, never
  # asking it again (rerun), so a refusal always says why. A
  # tombstone's bump (drains) asks for no run. A refusal whose problems
  # are all for now is one for now, and any of the project's makes it the
  # project's, the count all of them.
  def verdict($v):
    ($v.bumps // []) as $bumps | ($v.drains // []) as $drains | ($v.msgs // []) as $msgs | ($v.admin // false) as $admin
    | (($bumps | length) > 0 and ($admin | not) and ($rerun | not)) as $again
    | [$msgs[] | select(.level == "error" and (.foradmin | not))] as $errs
    | (($bumps + $drains) | unique | .[] | "bump \(.p) \(.e)"),
      (if $v.write != null then "write_claims " + ($v.write | @sh) else empty end),
      (($msgs | map(select(.level != "error"))) + (if $again then [] else $msgs | map(select(.level == "error")) end) | .[] | line),
      (if $admin then "admin"
       elif $again then "again"
       elif ($errs | length) > 0 and all($errs[]; .fornow) then "fornow"
       else "problems \($errs | length)" end);

  # The project's id, judged here alone: none is the admin's only for a
  # custom domain (below), one of no form whatever the file.
  if $id != "" and ($id | isid | not) then
    verdict({msgs: [error(($a.checkname // "") + " got a project id of no form it knows";
      ["a project's id is 16 lowercase hexadecimal digits"]; []; []) + {foradmin: true}], admin: true})
  elif ($N | validname | not) then
    "say " + (["error", "this compose file's name\(if $N == "" then "" else ", \($N | shown)," end) is not one this server takes",
      "a name is lowercase letters and digits, in groups joined by single hyphens (for example shop-prod)",
      "--fix", "leave name: and COMPOSE_PROJECT_NAME unset in the compose file, so devopsy gives the environment's"] | @sh),
    "problems 1"
  # Traefik names its copy of a router on each of its entrypoints
  # <entrypoint>-<router> when they have middlewares of their own, and
  # keeps one of two same-named routers: a project named <entrypoint>-<x>
  # has the names of the copies of project <x>'s routers.
  elif any($eps[]; . as $e | $N | startswith($e + "-")) then
    ([$eps[] | select(. as $e | $N | startswith($e + "-"))] | first) as $e
    | "say " + (["error", "this compose file's name, \($N | shown), is not one this server takes",
      "Traefik names its copies of a router \($e)-<router>, so this project's routers would have the names of another's (\($N | ltrimstr($e + "-") | shown)) and take their place on \($e)",
      "--fix", "name the project or the environment so the compose name does not start with \($e)-"] | @sh),
    "problems 1"
  else
    [labelproblems($file; {N: $N, base: $base, eps: $eps, resolvers: $resolvers, joinable: $joinable, readcap: $readcap, shape: false})] as $all
    | ([$all[] | select(.t != "custom")] | grouped | map(message)) as $labelmsgs
    | [$all[] | select(.t == "custom")] as $custom
    | ([$custom[].host] | uniq) as $H
    | def inH: . as $h | any($H[]; . == $h);
      def foradmin: . + {foradmin: true};
      def fornow: . + {fornow: true};
      def admin($msg; $details): {msgs: ($labelmsgs + [error($msg; $details; []; []) | foradmin]), admin: true};
      def checkname: $a.checkname // "";
    if ($H | length) == 0 then verdict({msgs: $labelmsgs})
    elif ($id | isid | not) then
      verdict({msgs: ($labelmsgs + [error(checkname + " needs the project's id, which it has none of yet";
        ["it is the value of the DNS record that verifies a custom domain (\($H | andlist))"];
        [fix("run --project-users add for the project \($project | shown) again on this server: it gives a project with no id its id")]; []) | foradmin]), admin: true})
    elif $a.users == null then "next users"
    elif $users == null then verdict(admin(checkname + " cannot read the list of project users"; ["a line of it is of no form it knows"]))
    elif any($users[]; same(.; $me)) | not then
      verdict(admin(checkname + " found no line for this project in the list of project users"; ["project \($project | shown), id \($id)"]))
    elif $claims0 == null then
      verdict(admin(checkname + " cannot read its record of custom domains (mnt/claims)"; ["a line of it is of no form it writes"]))
    elif $grants == null then
      verdict(admin(checkname + " cannot read its record of granted domains (mnt/grants)"; ["a line of it is of no form it writes"]))
    else

# Custom domains: each host's state in mnt/claims (claims as read),
# then what to do with it (o), after the DNS answers where it is not the
# project's yet.
      def states($cl):
        ($cl | byhost) as $by
        | [$H[] as $h | $by[$h] as $l
           | {host: $h, line: $l, grant: grantof($h),
              st: (if $l == null then "free" elif $l.holder == null then "tomb"
                   elif same($l.holder; $me) then (if $l.waiting then "minewait" else "mine" end)
                   elif islive($l.holder) then "other" else "stale" end)}];
      def isnew: .st == "free" or .st == "tomb" or .st == "stale" or .st == "other";
      def proved($x):
        ($dns[$x.host].values) as $v
        | any($v[]; .single and .v == $id) and ($x.st != "other" or (any($v[]; .single and .v == $x.line.holder.id) | not));
      # The containers of the project's other environments, and the
      # project's claims they serve: what a judged file never replaces.
      def otherboxes: [$cs[] | select(same(.owner; $me) and .compose != $N)];
      def otherenvs($cl):
        otherboxes as $mine
        | [$cl[] | select(same(.holder; $me)) | .host as $h | select(any($mine[]; any(.hosts[]; . == $h))) | $h];
      def capmsg($cl; $needed; $unchecked):
        otherboxes as $mine
        | (reduce ($mine | map(.compose) | unique)[] as $c ({seen: $H, list: []};
            .seen as $seen
            | [$cl[] | select(same(.holder; $me)) | .host | select(. as $h | (any($seen[]; . == $h) | not)
                and any($mine[] | select(.compose == $c); any(.hosts[]; . == $h)))] as $hs
            | if ($hs | length) > 0 then .list += [{compose: $c, hosts: $hs}] | .seen += $hs else . end)) as $others
        | (($needed | length) - $capn) as $over
        | error("project \($project) would have \($needed | length) custom domains, and this server allows a project \($capn)";
            ["this environment (\($N)): \($H | length) (\($H | few))"] + [$others.list[] | "\(.compose | shown): \(.hosts | length) (\(.hosts | few))"]
              + (if $unchecked then ["none of this environment's new domains was checked"] else [] end);
            [fix("remove \(plural($over; "domain")) from this environment, or from another one and release that one first"),
             fix("ask the server's admin for a higher limit (PROXY_VET_HOSTS in Traefik's settings)")]; []);

      # The limit counts, besides the project's domains, those it let go
      # (tombstones naming it) until they drain. Past it, the domains this
      # run would take (o claim or move) are refused for now (o full);
      # kept, those it let go that still count; due, when one of their
      # entries is unstamped or its counter not past it, which only the
      # stamp phase stamps and bumps, so the run goes through it.
      def full($cl; $mine; $hs):
        [$hs[] | select(.o == "claim" or .o == "move") | .host] as $take
        | [$cl[] | select(.holder == null and any(.from[]; same(.; $me))) | select(.host as $h | any($take[]; . == $h) | not)] as $tombs
        | (($mine + $take) | uniq | length) as $n
        | if ($take | length) == 0 or $n + ($tombs | length) <= $capn then {hosts: $hs, kept: [], due: false}
          else
            [$tombs[] | .from[] | select(same(.; $me))] as $es
            | asks([$es[] | select(.e != null)]) as $ask
            | if $ask != null then $ask
              else
                [$tombs[] | select(any(.from[]; same(.; $me) and (drained | not))) | .host] as $kept
                | ($n + ($kept | length) > $capn) as $over
                | {kept: $kept, due: ($over and any($es[]; .e == null or (gt($C[.p]; .e) | not))),
                   hosts: (if $over then [$hs[] | if .o == "claim" or .o == "move" then .o = "full" else . end] else $hs end)}
              end
          end;

      # plan: what the file asks of the claims as read, cl, under the cap:
      # {next} when it needs something first, {msgs} when the cap refuses,
      # else {hosts: [{host, line, st, o}], needed, kept, due}. needed, the hosts the
      # cap counts, is there whenever the project's claims after the plan
      # would be past the cap and the plan may write (a new host, or one
      # waiting): a cap lowered since, as much as a new host, drops what
      # it counts not. Only new hosts past the cap are refused.
      def plan($cl):
        states($cl) as $hs
        | [$hs[] | select(isnew) | .host] as $NH
        | [$cl[] | select(same(.holder; $me)) | .host] as $mine
        | ((($NH | length) > 0 or any($hs[]; .st == "minewait")) and (($mine + $NH) | uniq | length) > $capn) as $over
        | if $over and $cs == null then {next: ["containers"]}
          else
            (if $over then ($H + otherenvs($cl)) | uniq else null end) as $needed
            | if ($NH | length) > 0 and $needed != null and ($needed | length) > $capn then {msgs: [capmsg($cl; $needed; $phase == "look")]}
              else
                [$NH[] | select(grantof(.) == "none") | select(. as $h | $dns | has($h) | not)] as $missing
                | if ($missing | length) > 0 and $dnsrounds < 2 then {next: (["dns"] + $missing)}
                  else
                    full($cl; $mine; [$hs[] | . + {o: (
                       if .grant == "other" then "denied"
                       elif .st == "mine" then "ok"
                       elif .st == "minewait" then "wait"
                       elif .grant == "mine" then (if .st == "other" then "move" else "claim" end)
                       elif (.host as $h | $dns | has($h) | not) then "changed"
                       elif ($dns[.host].ok | not) then (if $dns[.host].status then "dnsdomain" else "dnsfail" end)
                       elif proved(.) then (if .st == "other" then "move" else "claim" end)
                       elif .st == "other" then (if any(.line.from[], .line.passed[]; same(.; $me)) then "nolonger" else "inuse" end)
                       else "unverified"
                       end)}]) as $f
                    | if $f.next then $f else {needed: $needed, hosts: $f.hosts, kept: $f.kept, due: $f.due} end
                  end
              end
          end;

      # At any write: an entry of no live project's, or naming its line's
      # holder, goes, a project the host passed from too; a holder no live
      # project's leaves a tombstone of the line's entries, and a tombstone
      # with none goes.
      def tidy:
        map(.from |= map(select(islive(.))) | .passed |= map(select(islive(.)))
          | if .holder != null and (islive(.holder) | not) then .holder = null | .waiting = false | .passed = [] else . end
          | .holder as $o | .from |= map(select(same(.; $o) | not)) | .passed |= map(select(same(.; $o) | not)))
        | map(select(.holder != null or (.from | length) > 0));

      # The claims after the plan: taken on a proof or a grant, the old holder's entry
      # appended unstamped and the old holder kept among those the host
      # passed from, the tombstone's entries kept; over the cap, the
      # project's claims the file and its other environments do not serve
      # dropped to tombstones that name it, the domains refused for now
      # (full) counted as taken. fresh: a new unstamped entry,
      # which is written before its counter is read.
      def planned($cl; $p):
        reduce ($p.hosts[] | select(.o == "claim" or .o == "move")) as $x ($cl | tidy | byhost;
          .[$x.host] as $l
          | .[$x.host] = {host: $x.host, holder: $me, waiting: true,
              passed: ((if $l == null or $l.holder == null then [] else $l.passed + [$l.holder] end) | map(select(same(.; $me) | not)) | uniq),
              from: ((if $l == null then [] else $l.from + (if $l.holder != null then [$l.holder + {e: null}] else [] end) end)
                     | map(select(same(.; $me) | not)))})
        | [.[]] as $after
        | [$after[] | select(same(.holder; $me)) | .host] as $mineafter
        | (($mineafter + [$p.hosts[] | select(.o == "full") | .host]) | uniq | length) as $counted
        | (if $counted > $capn and $p.needed != null then [$mineafter[] | select(. as $h | any($p.needed[]; . == $h) | not)] else [] end) as $drops
        | {claims: [$after[] | .host as $h
             | if any($drops[]; . == $h) then {host: .host, holder: null, waiting: false, passed: [], from: (.from + [$me + {e: null}])} else . end],
           drops: $drops,
           fresh: (any($p.hosts[]; .o == "move") or ($drops | length) > 0)};

      # What the file's hosts come to, their messages in order: what was
      # done (info, warnings), once written (done), then the refusals,
      # those for now last.
      def messages($p; $reasons; $drops; $done):
        def at($h): [$custom[] | select(.host == $h) | "service \(.svc | shown), label \(.key | shown)"] | uniq;
        def record($h): "\n  name:  _devopsy.\($h)   (a provider that adds the domain itself takes only the part before it)\n  type:  TXT\n  value: \($id)";
        def dig($hs): {text: "to see whether the record\(if ($hs | length) > 1 then "s are" else " is" end) visible yet, which can take a few minutes (it prints the value):",
          cmds: [$hs[] | "dig +short TXT _devopsy.\(.) @\($resolver)"]};
        def others($h): [$dns[$h].values[]? | select((.single and .v == $id) | not) | .v | shown];
        def found($h): others($h) as $o
          | if ($o | length) == 0 then [] elif ($o | length) == 1 then ["the record at _devopsy.\($h) holds another value: \($o[0])"]
            else ["the record at _devopsy.\($h) holds other values: \($o | join(", "))"] end;
        def of($o): [$p.hosts[] | select(.o == $o) | .host];
        def who($ps): if ($ps | length) == 1 then "project \($ps[0])" else "projects \($ps | andlist)" end;
        def verified($h): "\($h) is verified as this project's, and nothing has to change for it in this project";
        [$p.hosts[] | select($done and .o == "claim") | say("info"; (if .grant == "mine" then "\(.host) is this project's, as this server's admin granted it"
            else "\(.host) is verified as this project's: keep its DNS record as long as the site uses the domain" end); []; []; [])]
        + [$p.hosts[] | select($done and .o == "move") | say("info"; "\(.host) is now this project's, taken over from project \(.line.holder.p)"; []; []; [])]
        + [$drops[] | say("warning"; "\(.) is no longer kept for this project: no environment serves it, and the project is at this server's limit of \(plural($capn; "domain"))";
            [if grantof(.) == "mine" then "it is this project's again the next time an environment uses it"
             else "it is verified again by its DNS record the next time an environment uses it" end]; []; [])]
        + (of("unverified") as $hs | if ($hs | length) == 0 then [] else ($hs | length > 1) as $many | [error(
            "\($hs | andlist) \(if $many then "are" else "is" end) not verified as this project's yet";
            ([$hs[] | at(.)[]] | uniq) + ["this server serves a custom domain once a DNS record shows the project controls it, one record per name"]
              + [$hs[] | found(.)[]];
            [fix((if $many then "add these records where the domains' DNS is managed, and keep each as long as the site uses its domain:"
                  else "add this record where the domain's DNS is managed, and keep it as long as the site uses the domain:" end)
                 + ([$hs[] | record(.)] | join("\n")) + "\nthen try again")];
            [dig($hs)])] end)
        + [of("inuse")[] as $h | error("\($h) is in use by another project on this server";
            at($h) + ["whoever controls the domain's DNS decides which project serves it"] + found($h);
            [fix("to move the domain to this project, set this record where its DNS is managed, replacing the value of any TXT record already at that name:"
              + record($h) + "\nthen try again: the domain becomes this project's, and its site goes live once the other project has released without the domain")];
            [dig([$h])])]
        # The record may hold this project's value beside the new
        # holder's, which moves nothing back: it is said as naming both.
        + [of("nolonger")[] as $h | first($custom[] | select(.host == $h)) as $c
            | any($dns[$h].values[]?; .single and .v == $id) as $both | error(
            "service \($c.svc | shown): \($h) is no longer this project's: its DNS record "
              + (if $both then "names both this project and another project on this server" else "now names another project on this server" end);
            ([$custom[] | select(.host == $h) | "label: \(.key | shown)"] | uniq)
              + [if $both then "the record at _devopsy.\($h) decides which project serves the domain, and to keep the domain it must hold this project's value alone"
                 else "the record at _devopsy.\($h) decides which project serves the domain, and it no longer holds this project's value" end,
                 "the site that runs keeps serving \($h), but nothing of this environment starts again with it: no release, no rollback"];
            [fix("remove \($h) from this environment (PROXY_DOMAINS in a devopsy template, else the label's rule) and release"),
             fix(if $both then "if the domain is still this project's, remove every other TXT record at _devopsy.\($h), keeping the one that holds \($id), and try again"
                 else "if the domain is still this project's, set the TXT record at _devopsy.\($h) back to \($id) and try again" end)]; [])]
        + (of("denied") as $hs | if ($hs | length) == 0 then [] else ($hs | length > 1) as $many | [error(
            "\($hs | andlist) \(if $many then "are" else "is" end) not this project's to serve on this server";
            ([$hs[] | at(.)[]] | uniq) + ["this server's admin decides which project serves \(if $many then "them" else "it" end), whatever \(if $many then "their DNS records say" else "its DNS record says" end)",
              "a site that already serves \(if $many then "them" else "it" end) keeps running, but nothing of this environment starts again with \(if $many then "them" else "it" end): no release, no rollback"];
            [fix("remove \($hs | andlist) from this environment (PROXY_DOMAINS in a devopsy template, else the label's rule) and release"),
             fix("if \(if $many then "the domains are" else "the domain is" end) this project's, ask the server's admin to grant \(if $many then "them" else "it" end) to project \($project)")]; [])] end)
        # For now: the limit counting what the project let go, a start of
        # another project's begun before, another's containers serving the
        # host, the DNS, the claims changing, the lock.
        + ((if $phase == "busy" then [] else of("full") end) as $hs | if ($hs | length) == 0 then [] else ($hs | length > 1) as $many
            | ((($p.kept // []) + $drops) | uniq) as $let
            | [error("\($hs | andlist) cannot go live here yet: the project is at this server's limit of \(plural($capn; "domain")), counting \(plural($let | length; "domain")) it let go";
                [(if ($let | length) == 1 then "the domain it let go counts until every command of the project's begun before then has ended, the one that let it go included: "
                  else "the domains it let go count until every command of the project's begun before then has ended, the one that let them go included: " end) + ($let | few),
                 "\($hs | andlist) \(if any($hs[]; grantof(.) == "mine") then (if $many then "are" else "is" end) + " verified as this project's"
                    elif $many then "have their DNS records in place" else "has its DNS record in place" end), and nothing has to change for \(if $many then "them" else "it" end) in this project",
                 "try again once those commands have ended, usually within minutes: trying again does no harm"]; []; []) | fornow] end)
        + [$reasons[] | select(.held) | .host as $h | error(
            "\($h) cannot go live here yet: \(who(.held)) \(if (.held | length) == 1 then "is" else "are each" end) in the middle of a command begun before the domain became this project's";
            [verified($h), "try again once that command has ended, usually within minutes: trying again does no harm", "if it never ends, the server's admin can end it"]; []; []) | fornow]
        + [$reasons[] | select(.blocked) | .host as $h | .blocked as $bs | .swaps as $gs
            | ([$bs[] | .owner.p] | unique) as $ps
            | ($ps | andlist) as $them
            | if ($gs | length) > 0 and ($ps | length) == 1 and all($gs[]; .holder == $ps[0] and .here) then
                error("\($h) and \([$gs[].host] | andlist) are changing hands between this project and project \($ps[0]), and each waits for the other";
                  ["\($h) is verified as this project's, but \($ps[0])'s site still serves it"] + [$gs[] | "\(.host) is now \($ps[0])'s, but this environment's site still serves it"];
                  [fix("release this environment once with neither domain (PROXY_DOMAINS in a devopsy template, else the routers' rules)\nthen, once \($ps[0]) has released without \($h), add \($h) and release again")]; [])
              else
                error("\($h) cannot go live here yet: \(if ($ps | length) == 1 then "project \($ps[0])'s containers are" else "containers of projects \($them) are" end) still set to serve it";
                  [$bs[] | "\(.compose | shown): \(.name | shown) (\(.state | statew))"] + [verified($h)]
                    + (if any($bs[]; .state | statew == "running") then ["until then \($h) keeps answering from \($ps | map(. + "'s") | andlist) site, and this environment runs as before"]
                       else ["until then this environment runs as before"] end)
                    + ["it goes live here the first time after \($them) \(if ($ps | length) == 1 then "has" else "have" end) released without \($h)"
                       + (if any($bs[]; .state | statew != "running") then " and removed \(if ($ps | length) == 1 then "its" else "their" end) stopped containers" else "" end)
                       + ": trying again does no harm",
                       "if \($them) never \(if ($ps | length) == 1 then "does" else "do" end), the server's admin can take those containers down"]
                    + [$gs[] | "\(.host) is now another project's, but this project's \(.compose | shown) still serves it"];
                  [fix("to release this environment meanwhile, remove \($h) from it (PROXY_DOMAINS in a devopsy template, else the router's rule)")]; []) | fornow
              end]
        # The admin's: a container failing the label-shape check, which
        # serves every host, or one of a user the live users leave out (one
        # removed with its containers left, or made before project ids),
        # which no project's release ever takes down.
        + ([$reasons[] | select(.bad or .strays != null)] as $rs | if ($rs | length) == 0 then [] else
            [$rs[].host] as $hs
            | ([$rs[] | .strays // [] | .[]] | unique_by(.name)) as $ss
            | ([$ss[] | .user | shown] | unique) as $us
            | (($us | length) > 1) as $many
            | [error("\($hs | andlist) cannot be verified for now: the server's admin has to look at another project's containers first";
                ["this says nothing about the domain\(if ($hs | length) > 1 then "s" else "" end) or this project"]
                  + (if ($us | length) == 0 then [] else
                      ["for the server's admin: \($us | andlist), whose containers are set to serve \([$rs[] | select(.strays != null) | .host] | andlist), "
                        + "\(if $many then "have" else "has" end) no line in the list of project users, so \(if $many then "each" else "it" end) has no project id yet or is no project user any more"]
                      + [$ss[] | "\(.compose | shown): \(.name | shown) (\(.state | statew)), user \(.user | shown)"] end);
                (if ($us | length) == 0 then [] else
                  [fix("if \($us | andlist) \(if $many then "are project users" else "is a project user" end) with no project id yet, run --project-users add again on this server for \(if $many then "each one's" else "its" end) project, which gives it one"),
                   {text: "if \($us | andlist) \(if $many then "are" else "is" end) no project user any more, take \(if $many then "their" else "its" end) containers down, as the deploy user:",
                    cmds: ([$ss[] | .compose] | unique | map("docker compose -p \(.) down"))}] end); []) | foradmin] end)
        + (of("dnsfail") as $hs | if ($hs | length) == 0 then [] else [error(
            "\($hs | andlist) could not be verified for now: the server's DNS lookup failed";
            [$hs[] | "it asked for the TXT record at _devopsy.\(.) and got no answer (\($dns[.].why))"]
              + ["this says nothing about the record\(if ($hs | length) > 1 then "s" else "" end) or the project: try again in a few minutes, which does no harm",
                 "if it keeps failing, tell the server's admin that this server cannot reach its DNS resolver (\($resolver))"]; []; []) | fornow] end)
        + (of("dnsdomain") as $hs | if ($hs | length) == 0 then [] else ($hs | length > 1) as $many
            | (if $many then "the domains'" else "the domain's" end) as $theirs | [error(
            "\($hs | andlist) could not be verified for now: \(if $many then "their" else "its" end) DNS failed";
            [$hs[] | "the server asked for the TXT record at _devopsy.\(.), and the domain's DNS answered with an error (\($dns[.].status))"]
              + ["this is about \($theirs) DNS, not this project or this server: try again in a few minutes, which does no harm",
                 "if it keeps failing, whoever manages \($theirs) DNS can look into it"]; [];
            [{text: "to see what \($theirs) DNS answers, its status in the header:", cmds: [$hs[] | "dig TXT _devopsy.\(.) @\($resolver)"]}]) | fornow] end)
        + (of("changed") as $hs | if ($hs | length) == 0 then [] else [error(
            "\($hs | andlist) could not be verified for now: other projects' work on this server changed \(if ($hs | length) > 1 then "them" else "it" end) while it was checked";
            ["this says nothing about the domain\(if ($hs | length) > 1 then "s" else "" end) or this project: try again in a minute, which does no harm"]; []; []) | fornow] end)
        + (if $phase == "busy" and any($p.hosts[]; .o == "claim" or .o == "move" or .o == "wait" or .o == "full") then [error(
            "this server's check of domains is busy for now with other projects' work, and did not get its turn in \($lockwait) seconds";
            ["this says nothing about this project: try again in a minute, which does no harm"]; []; []) | fornow] else [] end);

      # The stamp, the clear and the verdict, under the lock: every
      # unstamped entry stamped with its project's counter, read after
      # the entry was written; then, for the file's hosts this project
      # waits on and the tombstones, each entry drained once its counter
      # is past its number and no start holds a generation up to it
      # (probed only then: no start takes such a file), a counter not past
      # it bumped, a tombstone's too, which nobody waits on but whose
      # counter nothing else would move; then, an entry left nowhere, the door's containers
      # (ps -a, after the probes) of other projects serving the host, one
      # failing the label-shape check serving every host.
      def stamp($p; $pl):
        $pl.claims as $c
        | [$p.hosts[] | select(.o == "denied") | .host] as $denied
        | def mywait: same(.holder; $me) and .waiting and (.host | inH) and (.host as $h | any($denied[]; . == $h) | not);
          # Stamped with the counters read so far, an entry whose counter
          # is not read yet left unstamped, so asks reads it first.
          [$c[] | .from |= map(if .e == null then .e = $C[.p] else . end)] as $s
        | asks([$c[] | .from[] | select(.e == null)] + [$s[] | select(mywait or .holder == null) | .from[]]) as $ask
        | if $ask != null then $ask
          else
            [$s[] | if mywait or .holder == null then .from |= map(select(drained | not)) else . end
              | select(.holder != null or (.from | length) > 0)] as $d
            | ([$d[] | select(.holder == null) | .from[] | select(gt($C[.p]; .e) | not) | {p, e}] | unique) as $drains
            | [$d[] | select(mywait and (.from | length) == 0) | .host] as $cand
            | if ($cand | length) > 0 and $cs2 == null then {next: ["containers2"]}
              else
                def blockers($h): [($cs2 // [])[] | select((same(.owner; $me) | not) and serves($h))];
                # The project's own containers serving a host another
                # project now holds: two projects swapping hosts, or a
                # cycle of them, each waiting for the other.
                def swaps($h): [($cs2 // [])[] | select(same(.owner; $me) and (.bad | not)) | .compose as $cmp | .hosts[] | select(. != $h) as $g
                  | $d[] | select(.host == $g and .holder != null and (same(.holder; $me) | not))
                  | {host: $g, holder: .holder.p, compose: $cmp, here: ($cmp == $N)}] | unique_by(.host);
                [$d[] | if (.host as $h | $cand | any(.[]; . == $h)) and (blockers(.host) | length) == 0 then .waiting = false | .passed = [] else . end] as $final
                | [$d[] | select(mywait) | .host as $h
                   | (blockers($h)) as $b
                   | {host: $h,
                      pending: [.from[] | select(gt($C[.p]; .e) | not)],
                      held: ([.from[] | select(gt($C[.p]; .e)) | .p] | unique),
                      blocked: (if (.from | length) == 0 then [$b[] | select((.bad | not) and .owner != null)] else [] end),
                      strays: (if (.from | length) == 0 then [$b[] | select((.bad | not) and .owner == null)] else [] end),
                      bad: ((.from | length) == 0 and any($b[]; .bad))}
                   | .swaps = (if (.blocked | length) > 0 then swaps($h) else [] end)
                   # A bump still to come asks the door's rerun, else
                   # it waits as a start held.
                   | if (.pending | length) > 0 and ($rerun | not) then {host, pending, ask: true}
                     elif (.pending | length) > 0 or (.held | length) > 0 then {host, pending, held: ((.held + [.pending[] | .p]) | unique)}
                     else {host} + (if (.blocked | length) > 0 then {blocked, swaps} else {} end) + (if .bad then {bad: true} else {} end)
                       + (if (.strays | length) > 0 then {strays} else {} end)
                     end] as $reasons
                | ($final | claimstext) as $text
                | verdict({write: (if $text != $disk then $text else null end),
                    msgs: ($labelmsgs + messages($p; [$reasons[] | select(.ask | not)]; $pl.drops; true)),
                    bumps: ([$reasons[] | .pending[]? | {p, e}] | unique),
                    drains: $drains,
                    admin: any($reasons[]; .bad or .strays != null)})
              end
          end;

      plan($claims0) as $p
      | if $p.next then "next " + ($p.next | @sh)
        elif $p.msgs then verdict({msgs: ($labelmsgs + $p.msgs)})
        elif $phase == "look" or $phase == "busy" then
          if $phase == "look" and any($p.hosts[]; .o == "claim" or .o == "move" or .o == "wait" or .o == "full") then "next lock"
          else verdict({msgs: ($labelmsgs + messages($p; []; []; false))})
          end
        else
          # A run that changes nothing, waits on nothing and owes no
          # entry of the limit a stamp or a bump ends here. A new entry
          # (fresh) is written before the stamp reads its counter. The
          # stamp's plan is the one written, though the limit reads the
          # counters again after the write: they only let more entries
          # drain, and a run that writes either moves a host, which the
          # limit did not refuse, or drops one, which takes the project
          # past the limit whatever drained.
          planned($claims0; $p) as $pl
          | if $phase == "locked" then
              if ($pl.claims | claimstext) == ($claims0 | claimstext) and (any($p.hosts[]; .o == "wait") | not) and ($p.due | not) then
                verdict({msgs: ($labelmsgs + messages($p; []; []; false))})
              elif $pl.fresh then "next " + (["stamp", ($pl.claims | claimstext)] | @sh)
              else "next stamp"
              end
            else stamp($p; $pl) | if type == "object" then "next " + (.next | @sh) else . end
            end
        end
    end
  end
end
