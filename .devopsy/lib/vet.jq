# lib/vet's judgement of a project user's compose file (the door's JSON
# on stdin): every traefik.* label against the shapes this server takes
# (docs/vet.md), as a shell script for lib/vet to eval, one call per
# line or quoted word:
#
#   say <level> <message> [<detail>...] [--fix|--hint <text> [<command>...]]...
#   admin            (a problem only the server's admin can fix)
#   problems <n>     (always last: no output is no verdict)
#
# Its arguments, all by --arg: base (the base domain, empty for none),
# entrypoints and resolvers (one per line), joinable (the project's
# joinable networks, comma separated) and id (the project's id, empty
# for none).
#
# A literal matcher: keys are compared as path arrays, values with ==,
# startswith, endswith and split, characters through explode. No regex
# anywhere (Oniguruma's ^ and $ may match at a line break), and no
# parser of Traefik's rule language: any difference between one and
# Traefik's would be a way past it. jq 1.6 is the floor: nothing here
# is newer (no IN, no ?//, no limit(0), no string index, which counts
# bytes in 1.6).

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

($base) as $base
| ($entrypoints | split("\n") | map(select(length > 0))) as $eps
| ($resolvers | split("\n") | map(select(length > 0))) as $resolvers
| ($joinable | split(",") | map(select(length > 0))) as $joinable
| .name as $N
| (if ($N | type) == "string" then $N else "" end) as $N
| ($N + "_") as $P

# Names: the project's own is <name>_<word>; one from a template older
# than the `_` names is <name> or <name>-<word>.
| def own: startswith($P) and (ltrimstr($P) | word);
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

  . as $file
  | ($file | ownnets) as $ownnets

# Problems, in the file's order of services and labels: each an object
# with its type (t), its service (svc) and what its message needs.
  | def problems:
      ($file.services | if type == "object" then to_entries else [] end)[]
      | .key as $svc
      | ($svc | ascii_downcase | [explode[] | if . == 45 or isdigit or islower then . else 45 end] | implode
         | if . == "" then "app" else . end) as $svcword
      | (.value | if type == "object" then .labels else null end | if type == "object" then to_entries else [] end) as $labels
      | [$labels[] | {k: (.key | undouble), v: (if (.value | type) == "string" then (.value | undouble) else .value end)}] as $labels
      # Labels whose shape can be read: traefik.*, plain, lowercase, text.
      | [$labels[] | select((.k | nonplain | not) and (.k | ascii_downcase | startswith("traefik.")) and .k == (.k | ascii_downcase) and (.v | type) == "string")
          | . + {p: (.k | split("."))}] as $traefik
      | (
        # Each label.
        ($labels[] | .k as $k | .v as $v | ($k | split(".")) as $p
          | {svc: $svc, key: $k} as $at
          | def form($what): $at + {t: "form", value: $v, what: $what};
          if ($k | nonplain) then $at + {t: "keychars"}
          elif ($k | ascii_downcase | startswith("traefik.") | not) then empty
          elif $k != ($k | ascii_downcase) then $at + {t: "case"}
          elif ($v | type) != "string" then $at + {t: "nottext"}
          elif ($v | controls) then $at + {t: "control", value: $v}
          elif ($v | length) > 4096 then $at + {t: "long"}
          elif $p[1] == "tcp" or $p[1] == "udp" then $at + {t: "proto", proto: $p[1]}
          elif $p == ["traefik", "enable"] then (if $v == "true" then empty else $at + {t: "enable"} end)
          elif $p == ["traefik", "docker", "network"] then
            (if ($v | startswith($P)) and ($v | ltrimstr($P) | length > 0) and any($ownnets[]; . == $v) or any($joinable[]; . == $v)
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
                     else $items[] | select(. as $e | any($eps[]; . == $e) | not) | $at + {t: "ep", ep: .}
                     end
                 elif $rest == ["priority"] then (if ($v | digits) then empty else form("number") end)
                 elif $rest == ["tls"] then (if $v == "true" then empty else form("true") end)
                 elif $rest == ["tls", "certresolver"] then
                   (if $v == "" then form("resolver") elif any($resolvers[]; . == $v) then empty else $at + {t: "resolver", resolver: $v} end)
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
                 else {svc: $svc, t: "which", router: $r, services: $services} end))
         else empty
         end)
      );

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
    def say($msg; $details; $fixes; $hints): {msg: $msg, details: $details, fixes: $fixes, hints: $hints};
    def fix($text): {text: $text, cmds: []};
    def seedoc: [fix("the labels a project may set: " + doc)];
    def basehostrule: if $base != "" then "Host(`\($N).\($base)`)" else "Host(`<the site's name>`)" end;

    # One group's message.
    def message:
      .[0] as $p
      | if $p.t == "keychars" then
          say(svcmsg("the label \($p.key | shown) holds a character that is not a plain letter, digit or sign");
            ["often a look-alike letter or an invisible character pasted with it"]; [fix("type the label's name again by hand")]; [])
        elif $p.t == "case" then
          say(svcmsg("the label \($p.key | shown) must be in lowercase"); []; [fix("write it as \($p.key | ascii_downcase | shown)")]; [])
        elif $p.t == "nottext" then
          say(svcmsg("the label \($p.key | shown) has a value that is no text"); []; []; [])
        elif $p.t == "control" then
          say(svcmsg("the label \($p.key | shown) holds a line break or a control character");
            (if ($p.key | endswith(".basicauth.users")) then ["its value is not shown: it holds password hashes"] else ["value: " + ($p.value | shown)] end);
            [fix("write the value on one line (in YAML, in quotes or after >-, never after |)")]; [])
        elif $p.t == "long" then
          say(svcmsg("the label \($p.key | shown) is longer than this server takes (4096 characters)"); []; []; [])
        elif $p.t == "proto" then
          say(svcmsg("this server serves only HTTP for a project"); labels; [fix("remove the traefik.\($p.proto).* labels")]; [])
        elif $p.t == "enable" then
          say(svcmsg("traefik.enable may only be true"); []; [fix("to leave the service out of Traefik, remove its traefik.* labels")]; [])
        elif $p.t == "network" then
          say(svcmsg("the network \($p.net | shown) is not one this project's containers are on"); ["label: traefik.docker.network"];
            [fix("name a network of this compose file, as \($P)<network>"
              + (if ($joinable | length) == 1 then ", or the server's shared one, \($joinable[0] | shown)"
                 elif ($joinable | length) > 1 then ", or one of the server's shared ones: " + ($joinable | map(shown) | join(", "))
                 else "" end))]; [])
        elif $p.t == "old" then
          (map({name, new}) | uniq) as $names
          | say(svcmsg("the Traefik \($p.kind | kindword) \($p.name | shown) must be named \($P)<something>"); labels
              + ["names from a devopsy template older than this check: "
                 + ([$names | to_entries[] | "\(.value.name | shown) is \(if .key == 0 then "now " else "" end)\(.value.new | shown)"]
                    | if length <= 1 then .[0] elif length == 2 then "\(.[0]), and \(.[1])" else (.[:-1] | join(", ")) + ", and " + .[-1] end)];
              [fix("update the project's template, or rename \(if ($names | length) == 1 then "it" else "them" end) in the compose file ("
                + ($names | map("${COMPOSE_PROJECT_NAME}_" + (.new | ltrimstr($P) | shown)) | join(", ")) + ")")]; [])
        elif $p.t == "name" then
          ($p.key | split(".") | .[3] = $p.new | join(".")) as $example
          | say(svcmsg("the Traefik \($p.kind | kindword) \($p.name | shown) must be named \($P)<something>"); labels
              + ["on this server a project's routers, services and middlewares start with its compose name and an underscore, so no two projects share one"];
              [fix("rename it in every label that holds it, for example \($example | shown) (in the compose file: ${COMPOSE_PROJECT_NAME}_\($p.new | ltrimstr($P) | shown))")]; [])
        elif $p.t == "ref" and $p.kind == "middlewares" then
          say(svcmsg("the middleware \($p.name | shown) is not this project's"); labels
              + ["a router may use the middlewares this compose file defines (\($P)<something>) and hold@file"];
            [fix("remove \($p.name | shown) from the list" + (if $p.new then ", or define the project's own as \($p.new | shown)" else "" end))]; [])
        elif $p.t == "ref" then
          say(svcmsg("the service \($p.name | shown) is not this project's"); labels
              + ["a router may send requests to the services this compose file defines (\($P)<something>)"];
            [fix("name the project's own instead, as \($p.new | shown)")]; [])
        elif $p.t == "url" then
          say(svcmsg("this server does not take the label \($p.key | shown)"); ["a project's labels send requests to its own containers only, by port"];
            [fix("remove it, and name the container's port instead:\n  traefik.http.services.\($p.service | shown).loadbalancer.server.port=<port>")]; seedoc)
        elif $p.t == "unknown" then
          say(svcmsg("this server does not take the label \($p.key | shown)"); []; [fix("remove it")]; seedoc)
        elif $p.t == "tlsdomains" then
          say(svcmsg("this server does not take the label \($p.key | shown)"); (.[1:] | labels) + ["a router's certificate is for the names in its rule"];
            [fix("remove the tls.domains labels")]; [])
        elif $p.t == "form" then
          ({number: "must be a number", true: "may only be true", scheme: "must be http, https or h2c",
            resolver: "must name a certificate resolver", entrypoints: "must be entrypoints joined by commas, with none empty",
            middlewares: "must be middlewares joined by commas, with none empty"}[$p.what]) as $must
          | say(svcmsg("\($p.key | shown) \($must)"); ["value: " + ($p.value | shown)]; []; [])
        elif $p.t == "auth" then
          say(svcmsg("\($p.key | shown) is not a list of <user>:<hash>, joined by commas");
            ["its value is not shown: it holds password hashes", "a user is lowercase letters, digits, dots, hyphens and underscores, and a hash has no space or comma"]; []; [])
        elif $p.t == "rule" then
          say(svcmsg("this server does not take this router's rule"); ["label: " + ($p.key | shown), "value: " + ($p.value | shown),
              "a project's rule is one Host per name, in backticks, joined by \" || \" with one space on each side, and nothing else"];
            [fix("write it as:\n  Host(`<name>`) || Host(`<another name>`)")]; [])
        elif $p.t == "badhost" then
          say(svcmsg("\($p.host | shown) is not a name this server serves"); labels
              + ["a name is lowercase letters, digits, hyphens and dots, with no wildcard: each name is listed by itself"]; []; [])
        elif $p.t == "basehost" then
          say(svcmsg("\($p.host) is not this environment's address"); labels
              + ["under \($base) the server gives each environment one address, and this one's is \($N).\($base)"];
            [fix("use \($N).\($base), or a domain of the project's own (PROXY_DOMAINS in a devopsy template)")]; [])
        elif $p.t == "ep" then
          say(svcmsg("this server has no entrypoint \($p.ep | shown) for a project"); labels; [fix("use one or more of: " + ($eps | join(", ")))]; [])
        elif $p.t == "resolver" then
          say(svcmsg("this server has no certificate resolver named \($p.resolver | shown)"); labels; [fix("use one of: " + ($resolvers | join(", ")))]; [])
        elif $p.t == "noport" then
          say(svcmsg("no label says which port Traefik sends its requests to"); ["this server asks every routed service to name it, under the project's own name"];
            [fix("add this label, with the port the container listens on:\n  traefik.http.services.\($p.service | shown).loadbalancer.server.port=<port>")]; [])
        elif $p.t == "norouter" then
          say(svcmsg("it sets traefik.enable=true but no router sends it requests"); [];
            [fix("add a router (traefik.http.routers.\($p.router | shown).rule), or remove its traefik.* labels")]; [])
        elif $p.t == "norule" then
          say(svcmsg("the router \($p.router | shown) has no rule"); [];
            [fix("add its label, with the site's names:\n  traefik.http.routers.\($p.router | shown).rule=" + basehostrule)]; [])
        elif $p.t == "which" then
          say(svcmsg("the router \($p.router | shown) does not say which of this container's \($p.services | length) services it sends to"); [];
            [fix("add traefik.http.routers.\($p.router | shown).service with one of: " + ($p.services | map(shown) | join(", ")))]; [])
        else error("no message for \($p.t)")
        end;

    # Custom domains, one message for all: none is this project's yet.
    def domains:
      ([.[].host] | uniq) as $hosts
      | ($hosts | length > 1) as $many
      | say("\($hosts | andlist) \(if $many then "are" else "is" end) not verified as this project's yet";
          ([.[] | "service \(.svc | shown), label \(.key | shown)"] | uniq)
            + ["this server serves a custom domain once a DNS record shows the project controls it, one record per name"];
          [fix((if $many then "add these records where the domains' DNS is managed, and keep each as long as the site uses its domain:"
                else "add this record where the domain's DNS is managed, and keep it as long as the site uses the domain:" end)
               + ([$hosts[] | "\n  name:  _devopsy.\(.)   (a provider that adds the domain itself takes only the part before it)\n  type:  TXT\n  value: \($id)"] | join("\n"))
               + "\nthen try again")];
          [{text: "to see whether the record\(if $many then "s are" else " is" end) visible yet, which can take a few minutes (it prints the value):",
            cmds: [$hosts[] | "dig +short TXT _devopsy.\(.) @1.1.1.1"]}]);

    def words: ["error", .msg] + .details + ([.fixes[] | ["--fix", .text] + .cmds] | add // []) + ([.hints[] | ["--hint", .text] + .cmds] | add // []);
    def line: "say " + (words | @sh);

    if ($N | validname | not) then
      "say " + (["error", "this compose file's name\(if $N == "" then "" else ", \($N | shown)," end) is not one this server takes",
        "a name is lowercase letters and digits, in groups joined by single hyphens (for example shop-prod)",
        "--fix", "leave name: and COMPOSE_PROJECT_NAME unset in the compose file, so devopsy gives the environment's"] | @sh),
      "problems 1"
    else
      [problems] as $all
      | ([$all[] | select(.t != "custom")] | grouped | map(message)) as $labels
      | [$all[] | select(.t == "custom")] as $custom
      | ($id | length == 16 and all(explode[]; isdigit or (. >= 97 and . <= 102)))  as $hasid
      | ($labels[] | line),
        (if ($custom | length) == 0 then empty
         elif $hasid then $custom | domains | line
         else
           "say " + (["error", "this server's check of the project's Traefik labels needs the project's id, which it has none of yet",
             "it is the value of the DNS record that verifies a custom domain (\([$custom[].host] | uniq | andlist))",
             "--fix", "run --project-users add for the project \($file.name) again on this server: it gives a project with no id its id"] | @sh),
           "admin"
         end),
        "problems \(($labels | length) + (if ($custom | length) > 0 and $hasid then 1 else 0 end))"
    end
