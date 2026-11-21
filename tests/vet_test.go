//go:build e2e

package tests

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The vet's fixtures (testdata/vet/render): the site templates' compose
// files as the door renders them, for project shop's environment prod
// (compose name shop-prod), with no host (<name>.json), the
// environment's address under vm1.example.com (<name>-base.json), and
// custom domains too (<name>-domains.json).
var vetTemplates = []string{"whoami", "drupal11", "registry"}

// vetFile reads a fixture as a compose file to change.
func vetFile(t *testing.T, name string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "vet", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var f map[string]any
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	return f
}

// vetCase is a file for lib/vet.jq, the server's settings it is judged
// on, and what vet.jq says of it: each message's first line, in order,
// and admin when it is the admin's to fix. None: it passes.
type vetCase struct {
	name     string
	file     map[string]any
	base     string
	joinable string
	id       string
	want     []string
}

// labels changes the labels of svc in f, a nil value removing one, and
// gives f.
func labels(f map[string]any, svc string, set map[string]any) map[string]any {
	services := f["services"].(map[string]any)
	s, _ := services[svc].(map[string]any)
	if s == nil {
		s = map[string]any{}
		services[svc] = s
	}
	l, _ := s["labels"].(map[string]any)
	if l == nil {
		l = map[string]any{}
		s["labels"] = l
	}
	for k, v := range set {
		if v == nil {
			delete(l, k)
		} else {
			l[k] = v
		}
	}
	return f
}

// rename renames router from to to in the labels of svc in f, every key
// of it, and gives f.
func rename(f map[string]any, svc, from, to string) map[string]any {
	l := f["services"].(map[string]any)[svc].(map[string]any)["labels"].(map[string]any)
	for k, v := range l {
		if rest, ok := strings.CutPrefix(k, "traefik.http.routers."+from+"."); ok {
			delete(l, k)
			l["traefik.http.routers."+to+"."+rest] = v
		}
	}
	return f
}

// What lib/vet.jq allows and refuses (docs/vet.md), each case on jq 1.6,
// the floor, and on the latest, which must say the same: the site
// templates' labels pass, every label shape it does not take is refused,
// and hosts under the base domain are the environment's own address
// only.
func TestVetLabels(t *testing.T) {
	h := take(t, scripts)
	const r = "traefik.http.routers.shop-prod_web."
	const s = "traefik.http.services.shop-prod_web."
	const m = "traefik.http.middlewares.shop-prod_auth."
	base := func(set map[string]any) map[string]any { return labels(vetFile(t, "whoami-base"), "web", set) }
	svc := "service web: "
	var cases []vetCase
	add := func(name string, f map[string]any, want ...string) {
		cases = append(cases, vetCase{name: name, file: f, base: "vm1.example.com", joinable: "traefik", id: "5f3a9c1e7d2b4a60", want: want})
	}
	notTaken := func(key string) string { return svc + "this server does not take the label " + key }
	customs := "shop.example.net and www.shop.example.net are not verified as this project's yet"

	// The site templates, as they render with no host, the environment's
	// address, or custom domains too.
	for _, tpl := range vetTemplates {
		add(tpl, vetFile(t, tpl))
		add(tpl+" with no base domain", vetFile(t, tpl))
		cases[len(cases)-1].base = ""
		add(tpl+" under the base domain", vetFile(t, tpl+"-base"))
		add(tpl+" with custom domains", vetFile(t, tpl+"-domains"), customs)
	}

	// What else passes.
	add("the shared network", base(map[string]any{"traefik.docker.network": "traefik"}))
	add("names by their provider", base(map[string]any{r + "middlewares": "hold@file,shop-prod_auth@docker", r + "service": "shop-prod_web@docker"}))
	add("a priority, TLS, a scheme", base(map[string]any{r + "priority": "10", r + "tls": "true", s + "loadbalancer.server.scheme": "h2c"}))
	add("two users", base(map[string]any{m + "basicauth.users": "admin:$$apr1$$x$$y,ops.1:$$2y$$05$$z"}))
	add("HSTS", base(map[string]any{"traefik.http.middlewares.shop-prod_hsts.headers.stsseconds": "31536000"}))
	add("labels of no prefix of the vet's", base(map[string]any{"com.example.note": "any text at all, Host(`x`)"}))
	add("no id and no custom domain", base(nil))
	cases[len(cases)-1].id = ""

	// Names: the project's own, <name>_<word>, never a template's older
	// ones, another project's or one Traefik could make up.
	add("another name", rename(base(nil), "web", "shop-prod_web", "myapp_web"),
		svc+"the Traefik router myapp_web must be named shop-prod_<something>")
	add("the fallback's name", base(map[string]any{s + "loadbalancer.server.port": nil, "traefik.http.services.app_web.loadbalancer.server.port": "80"}),
		svc+"the Traefik service app_web must be named shop-prod_<something>")
	add("a name with no word", base(map[string]any{"traefik.http.middlewares.shop-prod_.headers.stsseconds": "1"}),
		svc+"the Traefik middleware shop-prod_ must be named shop-prod_<something>")
	add("a bare name", rename(base(map[string]any{r + "middlewares": "hold@file,shop-prod-auth", m + "basicauth.users": nil,
		"traefik.http.middlewares.shop-prod-auth.basicauth.users": ""}), "web", "shop-prod_web", "shop-prod"),
		svc+"the Traefik middleware shop-prod-auth must be named shop-prod_<something>")
	add("an older name's reference", base(map[string]any{r + "middlewares": "hold@file,shop-prod-hsts"}),
		svc+"the Traefik middleware shop-prod-hsts must be named shop-prod_<something>")
	add("another project's service", base(map[string]any{r + "service": "blog-prod_web"}), svc+"the service blog-prod_web is not this project's")
	add("another provider's service", base(map[string]any{r + "service": "shop-prod_web@file"}), svc+"the service shop-prod_web@file is not this project's")
	add("another project's middleware", base(map[string]any{r + "middlewares": "hold@file,blog-prod_auth"}), svc+"the middleware blog-prod_auth is not this project's")
	add("Traefik's own middleware", base(map[string]any{r + "middlewares": "api@internal"}), svc+"the middleware api@internal is not this project's")
	add("a file provider's middleware", base(map[string]any{r + "middlewares": "forwarded@file"}), svc+"the middleware forwarded@file is not this project's")
	add("an empty middleware", base(map[string]any{r + "middlewares": "hold@file,"}), svc+r+"middlewares must be middlewares joined by commas, with none empty")

	// Explicit services and routers.
	add("no service", base(map[string]any{s + "loadbalancer.server.port": nil}), svc+"no label says which port Traefik sends its requests to")
	add("a service with no port", base(map[string]any{"traefik.http.services.shop-prod_api.loadbalancer.server.scheme": "http", r + "service": "shop-prod_web"}),
		svc+"no label says which port Traefik sends its requests to")
	add("two services, a router naming none", base(map[string]any{"traefik.http.services.shop-prod_api.loadbalancer.server.port": "81"}),
		svc+"the router shop-prod_web does not say which of this container's 2 services it sends to")
	add("a router with no rule", base(map[string]any{r + "rule": nil}), svc+"the router shop-prod_web has no rule")
	add("no router", base(map[string]any{r + "rule": nil, r + "middlewares": nil, r + "entrypoints": nil, r + "tls.certresolver": nil}),
		svc+"it sets traefik.enable=true but no router sends it requests")
	add("enable not true", base(map[string]any{"traefik.enable": "false"}), svc+"traefik.enable may only be true")
	add("a service Traefik does not route", labels(base(nil), "worker", map[string]any{"traefik.http.middlewares.shop-prod_x.headers.stsseconds": "1"}))

	// Rules: one Host per name joined by " || ", the registry's methods, or
	// the templates' fallback, literally.
	for _, rule := range []string{
		"Host(`shop-prod.vm1.example.com`) && PathPrefix(`/api`)", "PathPrefix(`/`)", "Host(`a.example.net`)||Host(`b.example.net`)",
		"Host('shop-prod.vm1.example.com')", "Host(`shop-prod.vm1.example.com`) ", "HostRegexp(`.+`)", "HostSNI(`*`)", "",
		"Host(`a.example.net`, `b.example.net`)", "Host(``)", "(Host(`shop-prod.vm1.example.com`)) && Method(`POST`)",
		"Host(`shop-prod.vm1.example.com`) || PathPrefix(`/`)",
	} {
		add("rule "+rule, base(map[string]any{r + "rule": rule}), svc+"this server does not take this router's rule")
	}
	add("the methods' rule", base(map[string]any{r + "rule": "(Host(`shop-prod.vm1.example.com`)) && (Method(`GET`) || Method(`HEAD`))"}))
	for _, host := range []string{"Shop-prod.vm1.example.com", "*.vm1.example.com", "203.0.113.10", "localhost", "shop.example.net.", ".example.net", "a..example.net", "shop_1.example.net", "shöp.example.net"} {
		want := strings.NewReplacer("ö", `\xc3\xb6`).Replace(host)
		add("host "+host, base(map[string]any{r + "rule": "Host(`" + host + "`)"}), svc+want+" is not a name this server serves")
	}

	// Hosts under the base domain: the environment's address alone.
	for _, host := range []string{"blog-prod.vm1.example.com", "vm1.example.com", "www.shop-prod.vm1.example.com"} {
		add("base host "+host, base(map[string]any{r + "rule": "Host(`" + host + "`)"}), svc+host+" is not this environment's address")
	}
	add("a custom domain", base(map[string]any{r + "rule": "Host(`shop.example.net`) || Host(`shop-prod.vm1.example.com`)"}),
		"shop.example.net is not verified as this project's yet")
	add("the address with no base domain", base(nil), "shop-prod.vm1.example.com is not verified as this project's yet")
	cases[len(cases)-1].base = ""
	add("a custom domain with no id", base(map[string]any{r + "rule": "Host(`shop.example.net`)"}),
		"this server's check of the project's Traefik labels needs the project's id, which it has none of yet", "admin")
	cases[len(cases)-1].id = ""

	// Values: the server's entrypoints and resolvers, numbers, the forms
	// the templates write.
	for _, ep := range []string{"traefik", "hold", "metrics"} {
		add("entrypoint "+ep, base(map[string]any{r + "entrypoints": "web," + ep}), svc+"this server has no entrypoint "+ep+" for a project")
	}
	add("an empty entrypoint", base(map[string]any{r + "entrypoints": "web,"}), svc+r+"entrypoints must be entrypoints joined by commas, with none empty")
	add("a resolver", base(map[string]any{r + "tls.certresolver": "letsencrypt"}), svc+"this server has no certificate resolver named letsencrypt")
	add("no resolver", base(map[string]any{r + "tls.certresolver": ""}), svc+r+"tls.certresolver must name a certificate resolver")
	add("TLS off", base(map[string]any{r + "tls": "false"}), svc+r+"tls may only be true")
	add("a priority", base(map[string]any{r + "priority": "-1"}), svc+r+"priority must be a number")
	add("a port", base(map[string]any{s + "loadbalancer.server.port": "http"}), svc+s+"loadbalancer.server.port must be a number")
	add("a scheme", base(map[string]any{s + "loadbalancer.server.scheme": "ftp"}), svc+s+"loadbalancer.server.scheme must be http, https or h2c")
	add("HSTS's seconds", base(map[string]any{"traefik.http.middlewares.shop-prod_hsts.headers.stsseconds": "1y"}),
		svc+"traefik.http.middlewares.shop-prod_hsts.headers.stsseconds must be a number")
	for _, users := range []string{"Admin:$$apr1$$x", "admin:", "admin", ":x", "admin:a b", "admin:x,,ops:y"} {
		add("users "+users, base(map[string]any{m + "basicauth.users": users}), svc+m+"basicauth.users is not a list of <user>:<hash>, joined by commas")
	}
	for net, f := range map[string]map[string]any{
		"proxy": base(map[string]any{"traefik.docker.network": "proxy"}), "blog-prod_proxy": base(map[string]any{"traefik.docker.network": "blog-prod_proxy"}),
		"shop-prod_other": base(map[string]any{"traefik.docker.network": "shop-prod_other"}),
	} {
		add("network "+net, f, svc+"the network "+net+" is not one this project's containers are on")
	}

	// Keys: only those the templates set.
	for _, key := range []string{
		s + "loadbalancer.healthcheck.path", s + "loadbalancer.sticky.cookie", s + "loadbalancer.serverstransport", s + "loadbalancer.passhostheader",
		m + "basicauth.usersfile", "traefik.http.middlewares.shop-prod_x.forwardauth.address", "traefik.http.middlewares.shop-prod_x.errors.service",
		"traefik.http.middlewares.shop-prod_x.plugin.hold.api", "traefik.http.middlewares.shop-prod_x.headers.customrequestheaders.x",
		"traefik.tls.stores.default.defaultcertificate.certfile", "traefik.http.routers.shop-prod_web", "traefik.docker.lbswarm", "traefik.http.serverstransports.shop-prod_x.insecureskipverify",
		r + "tls.options",
	} {
		add("key "+key, base(map[string]any{key: "x"}), notTaken(key))
	}
	add("a URL", base(map[string]any{s + "loadbalancer.server.url": "http://203.0.113.10/"}), notTaken(s+"loadbalancer.server.url"))
	add("tls.domains", base(map[string]any{r + "tls.domains[0].main": "a.example.net", r + "tls.domains[0].sans": "b.example.net"}),
		notTaken(r+"tls.domains[0].main"))
	add("TCP", base(map[string]any{"traefik.tcp.routers.shop-prod_db.rule": "HostSNI(`*`)", "traefik.tcp.services.shop-prod_db.loadbalancer.server.port": "5432"}),
		svc+"this server serves only HTTP for a project")
	add("UDP", base(map[string]any{"traefik.udp.routers.shop-prod_dns.entrypoints": "dns"}), svc+"this server serves only HTTP for a project")
	add("a key in capitals", base(map[string]any{"Traefik.HTTP.Routers.shop-prod_web.rule": "x"}), svc+"the label Traefik.HTTP.Routers.shop-prod_web.rule must be in lowercase")
	add("a look-alike letter", base(map[string]any{"traefi\u212a.http.routers.shop-prod_web.rule": "x"}),
		svc+`the label traefi\xe2\x84\xaa.http.routers.shop-prod_web.rule holds a character that is not a plain letter, digit or sign`)
	add("a control character in another key", base(map[string]any{"com.example.\x1bnote": "x"}),
		svc+`the label com.example.\x1bnote holds a character that is not a plain letter, digit or sign`)
	add("a line break", base(map[string]any{r + "rule": "Host(`a.example.net`) ||\n  Host(`b.example.net`)"}),
		svc+"the label "+r+"rule holds a line break or a control character")
	add("a long value", base(map[string]any{r + "rule": strings.Repeat("x", 4097)}), svc+"the label "+r+"rule is longer than this server takes (4096 characters)")

	// The file's own name.
	for _, name := range []any{"Shop_Prod", "shop--prod", "-shop", "shop-", "", nil} {
		f := base(nil)
		f["name"] = name
		want := fmt.Sprintf("this compose file's name, %v, is not one this server takes", name)
		if name == nil || name == "" {
			want = "this compose file's name is not one this server takes"
		}
		add(fmt.Sprintf("name %v", name), f, want)
	}

	// Every case's file and settings, then one run on the host for all,
	// each on both jq: a block per case, its messages' first lines.
	var tarball bytes.Buffer
	tw := tar.NewWriter(&tarball)
	put := func(name string, data []byte) {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	for i, c := range cases {
		data, err := json.Marshal(c.file)
		if err != nil {
			t.Fatal(err)
		}
		put(fmt.Sprintf("%03d.json", i), data)
		put(fmt.Sprintf("%03d.args", i), []byte(fmt.Sprintf("base=%s joinable=%s id=%s\n", shQuote(c.base), shQuote(c.joinable), shQuote(c.id))))
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	out, stderr, code := h.run("/", nil, tarball.String(), `set -eu
		d=$(mktemp -d) && cd "$d" && tar -xf -
		say() { printf 'say %s\n' "$2"; }
		admin() { echo admin; }
		problems() { echo "problems $1"; }
		for f in *.json; do
			n=${f%.json}
			. "./$n.args"
			for jq in jq-1.6 jq-1.8.1; do
				"$jq" -r -f /src/.devopsy/lib/vet.jq --arg base "$base" --arg entrypoints "$(printf 'web\nwebsecure\ntunnel\n')" \
					--arg resolvers "$(printf 'le-http01\nle-dns01-selfhosted\nle-dns01-cloudflare\n')" --arg joinable "$joinable" --arg id "$id" \
					<"$f" >"$n.$jq" 2>&1 || echo "$jq failed: $(cat "$n.$jq")" >>"$n.failed"
			done
			echo "=== $n"
			if [ -e "$n.failed" ]; then cat "$n.failed"
			elif ! cmp -s "$n.jq-1.6" "$n.jq-1.8.1"; then echo "jq-1.6 and jq-1.8.1 differ:"; diff "$n.jq-1.6" "$n.jq-1.8.1" || true
			else (eval "$(cat "$n.jq-1.6")")
			fi
		done
		rm -rf "$d"`)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	got := map[string]string{}
	for _, block := range strings.Split(out, "=== ")[1:] {
		n, said, _ := strings.Cut(block, "\n")
		got[n] = said
	}
	for i, c := range cases {
		var want strings.Builder
		problems := 0
		for _, w := range c.want {
			if w == "admin" {
				want.WriteString("admin\n")
				continue
			}
			want.WriteString("say " + w + "\n")
			if !strings.HasPrefix(w, "this server's check") {
				problems++
			}
		}
		fmt.Fprintf(&want, "problems %d\n", problems)
		if said := got[fmt.Sprintf("%03d", i)]; said != want.String() {
			t.Errorf("%s:\n%s\nwant:\n%s", c.name, said, want.String())
		}
	}
}

// shQuote quotes s for sh.
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// The vet's settings in mnt/vet/, as deploy writes them (vet_settings):
// the entrypoints and resolvers a project may name are the ones
// compose.yaml defines for sites, the curl image compose.yaml's, the
// environment's uid, the base domain and the cap.
func TestVetSettings(t *testing.T) {
	h, dir := project(t, "vetsettings", nil)
	compose, err := os.ReadFile(filepath.Join(repoRoot, ".devopsy", "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	defined := func(kind string) string {
		var names []string
		for _, m := range regexp.MustCompile(`(?m)^ +- TRAEFIK_`+kind+`_([A-Z0-9-]+)=true$`).FindAllStringSubmatch(string(compose), -1) {
			name := strings.ToLower(m[1])
			// Traefik's own entrypoints, the API's and the hold's loopback: no site's.
			if name != "traefik" && name != "hold" {
				names = append(names, name)
			}
		}
		return strings.Join(names, "\n") + "\n"
	}
	curl := regexp.MustCompile(`(?m)^  curl:\n(?:    .*\n)*?    image: (\S+)$`).FindStringSubmatch(string(compose))
	if curl == nil {
		t.Fatal("no curl image in compose.yaml")
	}
	uid := h.sh(dir, nil, `devopsy t 'echo "$DEVOPSY_UID"'`)
	for _, c := range []struct {
		env        map[string]string
		base, hcap string
	}{
		{nil, "\n", "20\n"},
		{map[string]string{"PROXY_BASE_DOMAIN": "vm1.example.com", "PROXY_VET_HOSTS": "7"}, "vm1.example.com\n", "7\n"},
	} {
		h.sh(dir, c.env, `devopsy t vet_settings`)
		for file, want := range map[string]string{
			"entrypoints": defined("ENTRYPOINTS"), "resolvers": defined("CERTIFICATESRESOLVERS"), "curl-image": curl[1] + "\n",
			"uid": uid, "base-domain": c.base, "hosts-cap": c.hcap,
		} {
			if got := h.sh(dir, nil, "cat .devopsy/mnt/vet/"+file); got != want {
				t.Errorf("%v: mnt/vet/%s: %q, want %q", c.env, file, got, want)
			}
		}
	}
}

// lib/vet as the door runs it: the file on stdin, its verdict in its exit,
// only a problems line on stdout, and its messages said through
// devopsy's --say, each laid out as devopsy's own lines; what the admin
// must fix exits 2, with nothing on stdout.
func TestVetScript(t *testing.T) {
	h, dir := project(t, "vet", map[string]string{"PROXY_BASE_DOMAIN": "vm1.example.com"})
	h.sh(dir, nil, `devopsy t vet_settings`)
	door := map[string]string{"DEVOPSY_DOOR_PROJECT": "shop", "DEVOPSY_DOOR_JOINABLE": "traefik", "DEVOPSY_DOOR_PROJECT_ID": "5f3a9c1e7d2b4a60"}
	vet := func(env map[string]string, stdin string) (string, string, int) {
		return h.run(dir, env, stdin, ".devopsy/lib/vet")
	}

	for _, tpl := range vetTemplates {
		data, err := os.ReadFile(filepath.Join("testdata", "vet", tpl+"-base.json"))
		if err != nil {
			t.Fatal(err)
		}
		if out, said, code := vet(door, string(data)); code != 0 || out != "" || said != "" {
			t.Errorf("%s: exit %d, stdout %q, stderr:\n%s", tpl, code, out, said)
		}
	}

	const r = "traefik.http.routers."
	data, err := json.Marshal(rename(labels(vetFile(t, "whoami-base"), "web", map[string]any{
		r + "shop-prod_web.rule": "Host(`shop-prod.vm1.example.com`) || Host(`shop.example.net`)",
		"traefik.http.services.shop-prod_web.loadbalancer.server.url": "http://203.0.113.10/",
	}), "web", "shop-prod_web", "myapp_web"))
	if err != nil {
		t.Fatal(err)
	}
	refused := string(data)
	out, said, code := vet(door, refused)
	if code != 1 || out != "problems 3\n" {
		t.Errorf("refused: exit %d, stdout %q", code, out)
	}
	if want := `devopsy: error: service web: the Traefik router myapp_web must be named shop-prod_<something>
devopsy: | label: traefik.http.routers.myapp_web.entrypoints
devopsy: | label: traefik.http.routers.myapp_web.middlewares
devopsy: | label: traefik.http.routers.myapp_web.rule
devopsy: | label: traefik.http.routers.myapp_web.tls.certresolver
devopsy: | on this server a project's routers, services and middlewares start with its compose name and an underscore, so no two projects share one
devopsy: | to fix it:
devopsy: | rename it in every label that holds it, for example traefik.http.routers.shop-prod_web.entrypoints (in the compose file: ${COMPOSE_PROJECT_NAME}_web)
devopsy: error: service web: this server does not take the label traefik.http.services.shop-prod_web.loadbalancer.server.url
devopsy: | a project's labels send requests to its own containers only, by port
devopsy: | to fix it:
devopsy: | remove it, and name the container's port instead:
devopsy: |   traefik.http.services.shop-prod_web.loadbalancer.server.port=<port>
devopsy: | the labels a project may set: https://github.com/hanoii/devopsy-template-traefik/blob/main/docs/vet.md
devopsy: error: shop.example.net is not verified as this project's yet
devopsy: | service web, label traefik.http.routers.myapp_web.rule
devopsy: | this server serves a custom domain once a DNS record shows the project controls it, one record per name
devopsy: | to fix it:
devopsy: | add this record where the domain's DNS is managed, and keep it as long as the site uses the domain:
devopsy: |   name:  _devopsy.shop.example.net   (a provider that adds the domain itself takes only the part before it)
devopsy: |   type:  TXT
devopsy: |   value: 5f3a9c1e7d2b4a60
devopsy: | then try again
devopsy: | to see whether the record is visible yet, which can take a few minutes (it prints the value):
devopsy: | $ dig +short TXT _devopsy.shop.example.net @1.1.1.1
`; said != want {
		t.Errorf("refused, said:\n%s\nwant:\n%s", said, want)
	}

	// The admin's: no id for a custom domain, a file that is no JSON, a
	// setting gone, jq gone.
	noID := map[string]string{"DEVOPSY_DOOR_JOINABLE": "traefik"}
	admin := func(what string, env map[string]string, stdin string) {
		t.Helper()
		out, said, code := vet(env, stdin)
		if code != 2 || out != "" || !strings.HasPrefix(said, "devopsy: error: ") {
			t.Errorf("%s: exit %d, stdout %q, stderr:\n%s", what, code, out, said)
		}
	}
	admin("no id", noID, refused)
	admin("an id of no form", map[string]string{"DEVOPSY_DOOR_JOINABLE": "traefik", "DEVOPSY_DOOR_PROJECT_ID": "5f3a9c1e"}, refused)
	admin("no JSON", door, "{")
	h.sh(dir, nil, "mv .devopsy/mnt/vet/resolvers .devopsy/mnt/vet/resolvers.away")
	admin("a setting gone", door, refused)
	h.sh(dir, nil, "mv .devopsy/mnt/vet/resolvers.away .devopsy/mnt/vet/resolvers")
	t.Cleanup(func() {
		_, _ = docker("exec", h.name, "sh", "-c", "[ ! -e /usr/bin/jq.away ] || mv /usr/bin/jq.away /usr/bin/jq")
	})
	if out, err := docker("exec", h.name, "mv", "/usr/bin/jq", "/usr/bin/jq.away"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	admin("jq gone", door, refused)
}
