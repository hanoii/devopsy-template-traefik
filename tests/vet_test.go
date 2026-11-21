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

// labelCase is a file for lib/vet.jq, the server's settings it is judged
// on, and what vet.jq says of it: each message's first line, in order,
// and admin when it is the admin's to fix. None: it passes.
type labelCase struct {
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
	var cases []labelCase
	add := func(name string, f map[string]any, want ...string) {
		cases = append(cases, labelCase{name: name, file: f, base: "vm1.example.com", joinable: "traefik", id: "5f3a9c1e7d2b4a60", want: want})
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

	// Every case one step of the vet's driver (vetDriver), the project
	// shop with its own line in the live users, no DNS record anywhere;
	// what it says, each message's first line.
	var steps []vetCase
	for _, c := range cases {
		steps = append(steps, vetCase{name: c.name, file: c.file, steps: []vetStep{{base: &c.base, joinable: c.joinable, id: &c.id}}})
	}
	got := runVetCases(t, h, steps)
	for i, c := range cases {
		var want strings.Builder
		problems := 0
		for _, w := range c.want {
			if w == "admin" {
				want.WriteString("admin\n")
				continue
			}
			want.WriteString("say error " + w + "\n")
			if !strings.HasPrefix(w, "this server's check") {
				problems++
			}
		}
		fmt.Fprintf(&want, "problems %d\n", problems)
		var said strings.Builder
		for _, line := range strings.Split(got[i], "\n") {
			if strings.HasPrefix(line, "say ") || line == "admin" || strings.HasPrefix(line, "problems ") || strings.HasPrefix(line, "jq") {
				said.WriteString(line + "\n")
			}
		}
		if said.String() != want.String() {
			t.Errorf("%s:\n%s\nwant:\n%s", c.name, got[i], want.String())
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
		"traefik.http.services.shop-prod_web.loadbalancer.server.url": "http://203.0.113.10/",
	}), "web", "shop-prod_web", "myapp_web"))
	if err != nil {
		t.Fatal(err)
	}
	refused := string(data)
	data, err = json.Marshal(labels(vetFile(t, "whoami-base"), "web", map[string]any{r + "shop-prod_web.rule": "Host(`shop.example.net`)"}))
	if err != nil {
		t.Fatal(err)
	}
	custom := string(data)
	out, said, code := vet(door, refused)
	if code != 1 || out != "problems 2\n" {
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
`; said != want {
		t.Errorf("refused, said:\n%s\nwant:\n%s", said, want)
	}

	// The admin's: no id for a custom domain, nor the door's list of live
	// users, a file that is no JSON, a setting gone, jq gone.
	noID := map[string]string{"DEVOPSY_DOOR_JOINABLE": "traefik"}
	admin := func(what string, env map[string]string, stdin string) {
		t.Helper()
		out, said, code := vet(env, stdin)
		if code != 2 || out != "" || !strings.HasPrefix(said, "devopsy: error: ") {
			t.Errorf("%s: exit %d, stdout %q, stderr:\n%s", what, code, out, said)
		}
	}
	admin("no id", noID, custom)
	admin("no live users", door, custom)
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

// The projects of the vet's cases and their ids, all live users.
const (
	shopID = "5f3a9c1e7d2b4a60"
	blogID = "0123456789abcdef"
	newsID = "89abcdef01234567"
)

var vetUsers = []string{"devopsy-shop shop " + shopID, "devopsy-blog blog " + blogID, "devopsy-news news " + newsID}

// vetCase is a run of the vet's starts on one server: mnt/claims and the
// door's counters as they start, the file each start judges, then each
// step, in order, sharing mnt/claims and the counters, and what the
// driver prints of them (want).
type vetCase struct {
	name     string
	claims   string
	counters string
	file     map[string]any
	steps    []vetStep
	want     string
}

// vetStep is one start's vet, with the door's rerun after a bump: whose
// start (shop's by default), on what file (the case's by default), and
// what the server answers it.
type vetStep struct {
	project  string
	id, base *string
	joinable string
	cap      int
	file     map[string]any
	users    []string // vetUsers when nil
	// dns: a host's TXT values at _devopsy.<host>, joined by commas, or
	// timeout or servfail; a host not here has no record.
	dns map[string]string
	// The door's containers (ps -a) for the cap, and for the clear when
	// clear is nil.
	containers, clear []vetBox
	held              []string // "<project> <n>": a start holds generation n
	busy              bool     // mnt/claims.lock stays held
	lockClaims        *string  // mnt/claims as another vet left it, read under the lock
}

// vetBox is a container of the door's: its user, compose project, name
// and state, the custom hosts its router serves, and labels added to or
// replacing (a nil value) its own.
type vetBox struct {
	user, compose, name, state string
	hosts                      []string
	labels                     map[string]any
}

func (b vetBox) json(t *testing.T) string {
	l := map[string]any{"devopsy.door": b.user, "com.docker.compose.project": b.compose, "com.docker.compose.service": "web"}
	if len(b.hosts) > 0 {
		var rule []string
		for _, h := range b.hosts {
			rule = append(rule, "Host(`"+h+"`)")
		}
		l["traefik.enable"] = "true"
		l["traefik.http.routers."+b.compose+"_web.rule"] = strings.Join(rule, " || ")
		l["traefik.http.services."+b.compose+"_web.loadbalancer.server.port"] = "80"
	}
	for k, v := range b.labels {
		if v == nil {
			delete(l, k)
		} else {
			l[k] = v
		}
	}
	data, err := json.Marshal(map[string]any{"name": "/" + b.name, "state": b.state, "labels": l})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// siteFile is a compose file whose service web serves hosts, as the door
// gives it to the vet.
func siteFile(compose string, hosts ...string) map[string]any {
	var rule []string
	for _, h := range hosts {
		rule = append(rule, "Host(`"+h+"`)")
	}
	return map[string]any{"name": compose, "services": map[string]any{"web": map[string]any{"labels": map[string]any{
		"traefik.enable": "true", "traefik.http.routers." + compose + "_web.rule": strings.Join(rule, " || "),
		"traefik.http.services." + compose + "_web.loadbalancer.server.port": "80",
	}}}}
}

// vetDriver runs lib/vet.jq's phases on each case directory, as lib/vet
// runs them, each thing it asks for answered from the step's files, and
// does the door's part: each bump of a live project's makes its counter
// greater, and a refusal after one runs again, once. It prints what vet.jq
// asks for, what it writes, says, bumps and its verdict, then mnt/claims.
const vetDriver = `set -eu
JQ=$1
VETJQ=$2
shift 2
tab=$(printf '\t')
for c in "$@"; do
  echo "=== ${c##*/}"
  : >"$c/claims.now"
  [ ! -e "$c/claims" ] || cp "$c/claims" "$c/claims.now"
  : >"$c/counters.now"
  [ ! -e "$c/counters" ] || cp "$c/counters" "$c/counters.now"
  k=1
  while [ -e "$c/$k.args" ]; do
    s=$c/$k
    vet() {
      w=$c/w
      rm -rf "$w"
      mkdir "$w"
      for f in users claims disk dns containers containers2 counters probes; do : >"$w/$f"; done
      phase=look rounds=0 state=false havec=false havec2=false
      file=$c/file.json
      [ ! -e "$s.file.json" ] || file=$s.file.json
      . "$s.args"
      reread() {
        cp "$s.users" "$w/users"
        cp "$c/claims.now" "$w/claims"
        cp "$c/claims.now" "$w/disk"
      }
      next() {
        what=$1
        shift
        case $what in users) ;; stamp) echo "asks stamp" ;; *) echo "asks $what${*:+ $*}" ;; esac
        case $what in
          users) state=true; reread ;;
          containers) [ ! -e "$s.containers" ] || cp "$s.containers" "$w/containers"; havec=true ;;
          containers2)
            if [ -e "$s.clear" ]; then cp "$s.clear" "$w/containers2"
            elif [ -e "$s.containers" ]; then cp "$s.containers" "$w/containers2"; fi
            havec2=true ;;
          dns)
            for h; do
              l=$(grep "^$h$tab" "$s.dns" 2>/dev/null || printf '%s\t0\t{"Status":3}' "$h")
              printf '%s\n' "$l" >>"$w/dns"
            done
            rounds=$((rounds + 1))
            [ "$phase" = look ] || reread ;;
          lock)
            if [ -e "$s.busy" ]; then phase=busy
            else
              [ ! -e "$s.lockclaims" ] || cp "$s.lockclaims" "$c/claims.now"
              phase=locked
              reread
            fi ;;
          stamp)
            if [ $# -gt 0 ]; then printf '%s' "$1" >"$c/claims.now"; printf '%s' "$1" >"$w/disk"; echo "writes:"; sed 's/^/  /' "$c/claims.now"; fi
            phase=stamp ;;
          counters)
            for p; do
              printf '%s %s\n' "$p" "$(awk -v p="$p" '$1 == p { print $2 }' "$c/counters.now")" >>"$w/counters"
            done ;;
          probe)
            while [ $# -ge 2 ]; do
              r=free
              ! awk -v p="$1" -v e="$2" '$1 == p && $2 + 0 <= e + 0 { f = 1 } END { exit !f }' "$s.held" || r=held
              printf '%s %s %s\n' "$1" "$2" "$r" >>"$w/probes"
              shift 2
            done ;;
          *) echo "asks for no known thing"; return 1 ;;
        esac
      }
      runs=0
      while :; do
        runs=$((runs + 1))
        [ "$runs" -le 30 ] || { echo "no verdict"; return 0; }
        set --
        if [ "$state" = true ]; then
          set -- --rawfile users "$w/users" --rawfile claims "$w/claims" --rawfile disk "$w/disk" --rawfile dns "$w/dns" \
            --rawfile counters "$w/counters" --rawfile probes "$w/probes" \
            --slurpfile containers "$w/containers" --arg havecontainers "$havec" \
            --slurpfile containers2 "$w/containers2" --arg havecontainers2 "$havec2"
        fi
        out=$("$JQ" -r -f "$VETJQ" --arg phase "$phase" --arg base "$base" --arg entrypoints "$(printf 'web\nwebsecure\ntunnel\n')" \
          --arg resolvers "$(printf 'le-http01\nle-dns01-selfhosted\nle-dns01-cloudflare\n')" --arg joinable "$joinable" \
          --arg id "$id" --arg project "$project" --arg cap "$cap" --arg resolver 1.1.1.1 --arg dnswait 20 --arg lockwait 10 \
          --arg dnsrounds "$rounds" "$@" <"$file" 2>&1) || { echo "jq failed: $out"; return 0; }
        case $out in
          "next "*) eval "$out" ;;
          *) break ;;
        esac
      done
      problems= admin=false bumps=
      say() { printf 'say %s %s\n' "$1" "$2"; }
      admin() { admin=true; echo admin; }
      problems() { problems=$1; echo "problems $1"; }
      bump() { bumps="$bumps $1"; echo "bump $1 $2"; }
      write_claims() { printf '%s' "$1" >"$c/claims.now"; echo "writes"; }
      eval "$out"
      if [ "$admin" = true ]; then echo "exit 2"
      elif [ "$problems" != 0 ] || [ -n "$bumps" ]; then echo "exit 1"
      else echo "exit 0"
      fi
    }
    echo "--- $k"
    out=$(vet)
    printf '%s\n' "$out"
    bumped=false
    for b in $(printf '%s\n' "$out" | awk '$1 == "bump" { print $2 ":" $3 }'); do
      p=${b%:*} e=${b#*:}
      awk -v p="$p" '$2 == p { f = 1 } END { exit !f }' "$s.users" || continue
      bumped=true
      awk -v p="$p" -v e="$e" 'BEGIN { n = e + 1 } $1 == p { if ($2 + 0 > n) n = $2; next } { print } END { print p, n }' "$c/counters.now" >"$c/counters.tmp"
      mv "$c/counters.tmp" "$c/counters.now"
    done
    if [ "$bumped" = true ] && [ "$(printf '%s\n' "$out" | tail -n 1)" = "exit 1" ]; then
      echo "--- $k again"
      vet
    fi
    echo "claims:"
    sed 's/^/  /' "$c/claims.now"
    k=$((k + 1))
  done
done
`

// runVetCases runs the driver on each case, on jq 1.6 and the latest,
// which must print the same, and gives each case's output.
func runVetCases(t *testing.T, h host, cases []vetCase) []string {
	t.Helper()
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
	jsonOf := func(v any) []byte {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	lines := func(ls []string) []byte {
		if len(ls) == 0 {
			return nil
		}
		return []byte(strings.Join(ls, "\n") + "\n")
	}
	put("driver.sh", []byte(vetDriver))
	for i, c := range cases {
		d := fmt.Sprintf("%03d/", i)
		put(d+"file.json", jsonOf(c.file))
		put(d+"claims", []byte(c.claims))
		put(d+"counters", []byte(c.counters))
		for k, s := range c.steps {
			n := fmt.Sprintf("%s%d", d, k+1)
			project, id, base, joinable, hcap := "shop", shopID, "vm1.example.com", "traefik", 20
			if s.project != "" {
				project, id = s.project, map[string]string{"blog": blogID, "news": newsID}[s.project]
			}
			if s.id != nil {
				id = *s.id
			}
			if s.base != nil {
				base = *s.base
			}
			if s.joinable != "" {
				joinable = s.joinable
			}
			if s.cap != 0 {
				hcap = s.cap
			}
			put(n+".args", []byte(fmt.Sprintf("project=%s id=%s base=%s joinable=%s cap=%d\n", shQuote(project), shQuote(id), shQuote(base), shQuote(joinable), hcap)))
			if s.file != nil {
				put(n+".file.json", jsonOf(s.file))
			}
			users := s.users
			if users == nil {
				users = vetUsers
			}
			put(n+".users", lines(users))
			var dns []string
			for host, v := range s.dns {
				answer := `{"Status":0,"Answer":[`
				switch v {
				case "timeout":
					dns = append(dns, host+"\t28\t")
					continue
				case "servfail":
					dns = append(dns, host+"\t0\t"+`{"Status":2}`)
					continue
				}
				for j, value := range strings.Split(v, ",") {
					if j > 0 {
						answer += ","
					}
					answer += fmt.Sprintf(`{"name":"_devopsy.%s.","type":16,"TTL":300,"data":%q}`, host, `"`+value+`"`)
				}
				dns = append(dns, host+"\t0\t"+answer+"]}")
			}
			put(n+".dns", lines(dns))
			boxes := func(bs []vetBox) []byte {
				var ls []string
				for _, b := range bs {
					ls = append(ls, b.json(t))
				}
				return lines(ls)
			}
			if s.containers != nil {
				put(n+".containers", boxes(s.containers))
			}
			if s.clear != nil {
				put(n+".clear", boxes(s.clear))
			}
			put(n+".held", lines(s.held))
			if s.busy {
				put(n+".busy", nil)
			}
			if s.lockClaims != nil {
				put(n+".lockclaims", []byte(*s.lockClaims))
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	out, stderr, code := h.run("/", nil, tarball.String(), `set -eu
		d=$(mktemp -d) && cd "$d" && tar -xf -
		for jq in jq-1.6 jq-1.8.1; do sh driver.sh "$jq" /src/.devopsy/lib/vet.jq "$d"/[0-9]* >"$jq.out" 2>&1 || { cat "$jq.out"; exit 1; }; done
		if cmp -s jq-1.6.out jq-1.8.1.out; then cat jq-1.6.out; else echo "jq-1.6 and jq-1.8.1 differ:"; diff jq-1.6.out jq-1.8.1.out || true; fi
		rm -rf "$d"`)
	if code != 0 || strings.HasPrefix(out, "jq-1.6 and") {
		t.Fatalf("exit %d: %s%s", code, out, stderr)
	}
	got := make([]string, len(cases))
	for _, block := range strings.Split(out, "=== ")[1:] {
		n, said, _ := strings.Cut(block, "\n")
		var i int
		if _, err := fmt.Sscanf(n, "%03d", &i); err != nil || i >= len(cases) {
			t.Fatalf("a block of no case: %q", n)
		}
		got[i] = said
	}
	return got
}

// What mnt/claims comes to through the vet's starts, as section by
// section docs/vet.md says (custom domains, moving a domain, the limit):
// each case a run of starts on one server, on jq 1.6 and the latest, the
// door's bumps and its rerun done by the driver. A host is a project's
// once its TXT record holds the project's id; it moves to another project
// on that one's record, once no start of the old holder's begun before
// the move still runs and no container of another project's serves it;
// the old holder's starts are refused from the move on; the cap drops
// what no environment serves, as tombstones a next claimant waits on.
func TestVetClaims(t *testing.T) {
	h := take(t, scripts)
	const host = "shop.example.net"
	shopFile := siteFile("shop-prod", host)
	blogFile := siteFile("blog-prod", host)
	newsFile := siteFile("news-prod", host)
	ptr := func(s string) *string { return &s }
	box := func(user, compose, state string, hosts ...string) vetBox {
		return vetBox{user: "devopsy-" + user, compose: compose, name: compose + "-web-1", state: state, hosts: hosts}
	}
	cases := []vetCase{
		{name: "a first claim, then a start that reads it", file: shopFile, steps: []vetStep{
			{dns: map[string]string{host: shopID}},
			{},
		},
			want: `--- 1
asks dns shop.example.net
asks lock
asks stamp
asks containers2
writes
say info shop.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
problems 0
exit 0
claims:
  shop.example.net shop ` + shopID + `
--- 2
problems 0
exit 0
claims:
  shop.example.net shop ` + shopID + `
`},
		{name: "no record, then one of another value", file: shopFile, steps: []vetStep{
			{},
			{dns: map[string]string{host: "5f3a9c1e7d2b4a6"}},
		},
			want: `--- 1
asks dns shop.example.net
say error shop.example.net is not verified as this project's yet
problems 1
exit 1
claims:
--- 2
asks dns shop.example.net
say error shop.example.net is not verified as this project's yet
problems 1
exit 1
claims:
`},
		{name: "a second project's first claim of a held host", claims: host + " shop " + shopID + "\n", file: blogFile, steps: []vetStep{
			{project: "blog", dns: map[string]string{host: shopID + "," + blogID}},
		},
			want: `--- 1
asks dns shop.example.net
say error shop.example.net is in use by another project on this server
problems 1
exit 1
claims:
  shop.example.net shop ` + shopID + `
`},
		{name: "two projects proving one host at once", file: blogFile, steps: []vetStep{
			{project: "blog", dns: map[string]string{host: shopID + "," + blogID}, lockClaims: ptr(host + " shop " + shopID + "\n")},
		},
			want: `--- 1
asks dns shop.example.net
asks lock
say error shop.example.net is in use by another project on this server
problems 1
exit 1
claims:
  shop.example.net shop ` + shopID + `
`},
		{name: "a move, the old holder's containers running, stopped, gone", claims: host + " blog " + blogID + "\n", file: shopFile, steps: []vetStep{
			{dns: map[string]string{host: shopID}, clear: []vetBox{box("blog", "blog-prod", "running", host)}},
			{clear: []vetBox{box("blog", "blog-prod", "exited", host), box("shop", "shop-prod", "running", host)}},
			{},
		},
			want: `--- 1
asks dns shop.example.net
asks lock
asks stamp
writes:
  shop.example.net shop ` + shopID + ` waiting from blog ` + blogID + `
asks counters blog
writes
say info shop.example.net is now this project's, taken over from project blog
bump blog 0
problems 0
exit 1
--- 1 again
asks lock
asks stamp
asks counters blog
asks probe blog 0
asks containers2
writes
say error shop.example.net cannot go live here yet: project blog's containers are still set to serve it
problems 1
exit 1
claims:
  shop.example.net shop ` + shopID + ` waiting
--- 2
asks lock
asks stamp
asks containers2
say error shop.example.net cannot go live here yet: project blog's containers are still set to serve it
problems 1
exit 1
claims:
  shop.example.net shop ` + shopID + ` waiting
--- 3
asks lock
asks stamp
asks containers2
writes
problems 0
exit 0
claims:
  shop.example.net shop ` + shopID + `
`},
		{name: "the old holder's starts after the move", claims: host + " shop " + shopID + " waiting from blog " + blogID + " <=0\n", file: blogFile, steps: []vetStep{
			{project: "blog", dns: map[string]string{host: shopID}},
			{project: "blog", file: siteFile("blog-prod", "blog.example.net"), dns: map[string]string{"blog.example.net": blogID}},
		},
			want: `--- 1
asks dns shop.example.net
say error service web: shop.example.net is no longer this project's: its DNS record now names another project on this server
problems 1
exit 1
claims:
  shop.example.net shop ` + shopID + ` waiting from blog ` + blogID + ` <=0
--- 2
asks dns blog.example.net
asks lock
asks stamp
asks containers2
writes
say info blog.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
problems 0
exit 0
claims:
  blog.example.net blog ` + blogID + `
  shop.example.net shop ` + shopID + ` waiting from blog ` + blogID + ` <=0
`},
		{name: "the old holder's record set back", claims: host + " shop " + shopID + " waiting from blog " + blogID + " <=0\n", file: blogFile, steps: []vetStep{
			{project: "blog", dns: map[string]string{host: blogID}},
		},
			want: `--- 1
asks dns shop.example.net
asks lock
asks stamp
writes:
  shop.example.net blog ` + blogID + ` waiting from shop ` + shopID + `
asks counters shop
writes
say info shop.example.net is now this project's, taken over from project shop
bump shop 0
problems 0
exit 1
--- 1 again
asks lock
asks stamp
asks counters shop
asks probe shop 0
asks containers2
writes
problems 0
exit 0
claims:
  shop.example.net blog ` + blogID + `
`},
		{name: "a moved host the old holder no longer waits on", claims: host + " shop " + shopID + "\n", file: blogFile, steps: []vetStep{
			{project: "blog", dns: map[string]string{host: shopID}},
		},
			want: `--- 1
asks dns shop.example.net
say error shop.example.net is in use by another project on this server
problems 1
exit 1
claims:
  shop.example.net shop ` + shopID + `
`},
		{name: "an old holder's start in flight, then one after the bump", claims: host + " blog " + blogID + "\n", counters: "blog 3\n", file: shopFile, steps: []vetStep{
			{dns: map[string]string{host: shopID}, held: []string{"blog 3"}},
			{held: []string{"blog 4"}},
		},
			want: `--- 1
asks dns shop.example.net
asks lock
asks stamp
writes:
  shop.example.net shop ` + shopID + ` waiting from blog ` + blogID + `
asks counters blog
writes
say info shop.example.net is now this project's, taken over from project blog
bump blog 3
problems 0
exit 1
--- 1 again
asks lock
asks stamp
asks counters blog
asks probe blog 3
say error shop.example.net cannot go live here yet: project blog is in the middle of a command begun before the domain became this project's
problems 1
exit 1
claims:
  shop.example.net shop ` + shopID + ` waiting from blog ` + blogID + ` <=3
--- 2
asks lock
asks stamp
asks counters blog
asks probe blog 3
asks containers2
writes
problems 0
exit 0
claims:
  shop.example.net shop ` + shopID + `
`},
		{name: "two moves of one start", claims: "a.example.net blog " + blogID + "\nb.example.net news " + newsID + "\n",
			file: siteFile("shop-prod", "a.example.net", "b.example.net"), steps: []vetStep{
				{dns: map[string]string{"a.example.net": shopID, "b.example.net": shopID}},
			},
			want: `--- 1
asks dns a.example.net b.example.net
asks lock
asks stamp
writes:
  a.example.net shop ` + shopID + ` waiting from blog ` + blogID + `
  b.example.net shop ` + shopID + ` waiting from news ` + newsID + `
asks counters blog news
writes
say info a.example.net is now this project's, taken over from project blog
say info b.example.net is now this project's, taken over from project news
bump blog 0
bump news 0
problems 0
exit 1
--- 1 again
asks lock
asks stamp
asks counters blog news
asks probe blog 0 news 0
asks containers2
writes
problems 0
exit 0
claims:
  a.example.net shop ` + shopID + `
  b.example.net shop ` + shopID + `
`},
		{name: "a second move before the first drained", claims: host + " shop " + shopID + " waiting from blog " + blogID + " <=3\n", counters: "blog 4\n", file: newsFile, steps: []vetStep{
			{project: "news", dns: map[string]string{host: newsID}, held: []string{"blog 3"}},
			{project: "news"},
		},
			want: `--- 1
asks dns shop.example.net
asks lock
asks stamp
writes:
  shop.example.net news ` + newsID + ` waiting from blog ` + blogID + ` <=3 from shop ` + shopID + `
asks counters blog shop
asks probe blog 3
writes
say info shop.example.net is now this project's, taken over from project shop
bump shop 0
problems 0
exit 1
--- 1 again
asks lock
asks stamp
asks counters blog shop
asks probe shop 0 blog 3
writes
say error shop.example.net cannot go live here yet: project blog is in the middle of a command begun before the domain became this project's
problems 1
exit 1
claims:
  shop.example.net news ` + newsID + ` waiting from blog ` + blogID + ` <=3
--- 2
asks lock
asks stamp
asks counters blog
asks probe blog 3
asks containers2
writes
problems 0
exit 0
claims:
  shop.example.net news ` + newsID + `
`},
		{name: "the cap's drop, then a tombstone inherited", claims: "a.example.net shop " + shopID + "\nb.example.net shop " + shopID + "\n",
			file: siteFile("shop-prod", "c.example.net"), steps: []vetStep{
				{cap: 2, dns: map[string]string{"c.example.net": shopID}},
				{project: "blog", file: siteFile("blog-prod", "a.example.net"), dns: map[string]string{"a.example.net": blogID}},
			},
			want: `--- 1
asks containers
asks dns c.example.net
asks lock
asks stamp
writes:
  a.example.net - - from shop ` + shopID + `
  b.example.net - - from shop ` + shopID + `
  c.example.net shop ` + shopID + ` waiting
asks counters shop
asks containers2
writes
say info c.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
say warning a.example.net is no longer kept for this project: no environment serves it, and the project is at this server's limit of 2 domains
say warning b.example.net is no longer kept for this project: no environment serves it, and the project is at this server's limit of 2 domains
problems 0
exit 0
claims:
  a.example.net - - from shop ` + shopID + ` <=0
  b.example.net - - from shop ` + shopID + ` <=0
  c.example.net shop ` + shopID + `
--- 2
asks dns a.example.net
asks lock
asks stamp
asks counters shop
writes
say info a.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
bump shop 0
problems 0
exit 1
--- 2 again
asks lock
asks stamp
asks counters shop
asks probe shop 0
asks containers2
writes
problems 0
exit 0
claims:
  a.example.net blog ` + blogID + `
  c.example.net shop ` + shopID + `
`},
		{name: "the cap with another environment's hosts", claims: "a.example.net shop " + shopID + "\nb.example.net shop " + shopID + "\n",
			file: siteFile("shop-prod", "c.example.net"), steps: []vetStep{
				{cap: 2, containers: []vetBox{box("shop", "shop-staging", "running", "a.example.net", "b.example.net")}},
			},
			want: `--- 1
asks containers
say error project shop would have 3 custom domains, and this server allows a project 2
problems 1
exit 1
claims:
  a.example.net shop ` + shopID + `
  b.example.net shop ` + shopID + `
`},
		{name: "stale lines at a write", claims: "g.example.net gone 2222222222222222\n" + host + " old 1111111111111111 from blog " + blogID + " <=2\n", counters: "blog 5\n",
			file: siteFile("shop-prod", "x.example.net"), steps: []vetStep{
				{dns: map[string]string{"x.example.net": shopID}, held: []string{"blog 2"}},
			},
			want: `--- 1
asks dns x.example.net
asks lock
asks stamp
asks counters blog
asks probe blog 2
asks containers2
writes
say info x.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
problems 0
exit 0
claims:
  shop.example.net - - from blog ` + blogID + ` <=2
  x.example.net shop ` + shopID + `
`},
		{name: "an unstamped entry stamped by any write", claims: host + " blog " + blogID + " waiting from news " + newsID + "\n", counters: "news 7\n",
			file: siteFile("shop-prod", "x.example.net"), steps: []vetStep{
				{dns: map[string]string{"x.example.net": shopID}},
			},
			want: `--- 1
asks dns x.example.net
asks lock
asks stamp
asks counters news
asks containers2
writes
say info x.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
problems 0
exit 0
claims:
  shop.example.net blog ` + blogID + ` waiting from news ` + newsID + ` <=7
  x.example.net shop ` + shopID + `
`},
		{name: "a vet killed between its two writes", claims: host + " shop " + shopID + " waiting from blog " + blogID + "\n", counters: "blog 2\n", file: shopFile, steps: []vetStep{
			{},
		},
			want: `--- 1
asks lock
asks stamp
asks counters blog
writes
bump blog 2
problems 0
exit 1
--- 1 again
asks lock
asks stamp
asks counters blog
asks probe blog 2
asks containers2
writes
problems 0
exit 0
claims:
  shop.example.net shop ` + shopID + `
`},
		{name: "a project added again, with a new id", claims: host + " shop 0000000000000001 from blog 0000000000000002 <=1\n", file: shopFile, steps: []vetStep{
			{dns: map[string]string{host: "0000000000000001"}},
			{dns: map[string]string{host: shopID}},
		},
			want: `--- 1
asks dns shop.example.net
say error shop.example.net is not verified as this project's yet
problems 1
exit 1
claims:
  shop.example.net shop 0000000000000001 from blog 0000000000000002 <=1
--- 2
asks dns shop.example.net
asks lock
asks stamp
asks containers2
writes
say info shop.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
problems 0
exit 0
claims:
  shop.example.net shop ` + shopID + `
`},
		{name: "the lock busy", file: shopFile, steps: []vetStep{
			{dns: map[string]string{host: shopID}, busy: true},
		},
			want: `--- 1
asks dns shop.example.net
asks lock
say error this server's check of domains is busy with other projects' work, and did not get its turn in 10 seconds
problems 1
exit 1
claims:
`},
		{name: "DNS failing", file: siteFile("shop-prod", "a.example.net", "b.example.net"), steps: []vetStep{
			{dns: map[string]string{"a.example.net": "timeout", "b.example.net": "servfail"}},
		},
			want: `--- 1
asks dns a.example.net b.example.net
say error a.example.net and b.example.net could not be verified for now: the server's DNS lookup failed
problems 1
exit 1
claims:
`},
		{name: "another project's container the label-shape check fails", claims: host + " shop " + shopID + " waiting\n", file: shopFile, steps: []vetStep{
			{clear: []vetBox{{user: "devopsy-blog", compose: "blog-prod", name: "blog-prod-web-1", state: "running",
				labels: map[string]any{"traefik.enable": "true", "traefik.http.services.blog-prod_web.loadbalancer.server.url": "http://203.0.113.10/"}}}},
		},
			want: `--- 1
asks lock
asks stamp
asks containers2
say error shop.example.net cannot be verified for now: the server's admin has to look at another project's containers first
admin
problems 0
exit 2
claims:
  shop.example.net shop ` + shopID + ` waiting
`},
		{name: "two projects swapping hosts", claims: "a.example.net shop " + shopID + " waiting\nb.example.net blog " + blogID + " waiting\n",
			file: siteFile("shop-prod", "a.example.net"), steps: []vetStep{
				{clear: []vetBox{box("blog", "blog-prod", "running", "a.example.net"), box("shop", "shop-prod", "running", "b.example.net")}},
			},
			want: `--- 1
asks lock
asks stamp
asks containers2
say error a.example.net and b.example.net are changing hands between this project and project blog, and each waits for the other
problems 1
exit 1
claims:
  a.example.net shop ` + shopID + ` waiting
  b.example.net blog ` + blogID + ` waiting
`},
	}
	got := runVetCases(t, h, cases)
	for i, c := range cases {
		if got[i] != c.want {
			t.Errorf("%s:\n%s\nwant:\n%s", c.name, got[i], c.want)
		}
	}
}

// stubCurl is curl in the image lib/vet's DNS runs in, for the tests:
// the answer for the TXT record asked, from /answers/<name> (else no
// record), or the exit in /answers/<name>.rc; a request of another form
// than the vet's DoH exits 99, so no test reaches a real resolver.
const stubCurl = `#!/bin/sh
n=
ok=false
for a; do
  case $a in
    "https://1.1.1.1/dns-query?name="*"&type=TXT") n=${a#*name=}; n=${n%%&*} ;;
    20) ok=true ;;
  esac
done
[ -n "$n" ] && [ "$ok" = true ] || exit 99
[ ! -e "/answers/$n.rc" ] || exit "$(cat "/answers/$n.rc")"
if [ -e "/answers/$n" ]; then cat "/answers/$n"; else printf '{"Status":3}'; fi
`

// doorRun is the door's part around lib/vet, as devopsy's door does it:
// the file on stdin, the vet's bump lines honoured for live projects (the
// counter made greater), and the vet run once more when it refused after
// one; the last run's stdout and exit.
const doorRun = `f=$(mktemp)
cat >"$f"
rc=0
.devopsy/lib/vet <"$f" >"$f.out" || rc=$?
bumped=false
while read -r w p n; do
  [ "$w" = bump ] && grep -q "^[^ ]* $p " "$DEVOPSY_DOOR_USERS" || continue
  bumped=true
  d=$DEVOPSY_DOOR_GENERATIONS/$p
  mkdir -p "$d"
  c=$(cat "$d/counter" 2>/dev/null || echo 0)
  [ "$c" -gt "$n" ] || echo $((n + 1)) >"$d/counter"
done <"$f.out"
if [ "$bumped" = true ] && [ "$rc" = 1 ]; then
  echo "(the door runs it again)" >&2
  rc=0
  .devopsy/lib/vet <"$f" >"$f.out" || rc=$?
fi
cat "$f.out"
rm -f "$f" "$f.out"
exit "$rc"
`

// lib/vet's custom domains as the door runs it, through a real devopsy,
// flock and Docker, the TXT records answered by a stub of the curl image:
// a first claim, a move whose old holder's start is in flight, then whose
// containers serve the host, the bump and the rerun; what is for now (DNS
// that fails, the lock busy) and what is the admin's (the image gone, a
// list of users without the project, another project's container the
// label-shape check fails); the listing of domains claims and check's
// warning of that container.
func TestVetDomains(t *testing.T) {
	h, dir := project(t, "vetdomains", map[string]string{"PROXY_BASE_DOMAIN": "vm1.example.com"})
	h.sh(dir, nil, `devopsy t vet_settings`)
	door := "/home/devopsy/vetdoor"
	users := "devopsy-shop shop " + shopID + "\ndevopsy-blog blog " + blogID + "\ndevopsy-news news " + newsID + "\n"
	h.sh("/", nil, `rm -rf "$1" && mkdir -p "$1/generations" && printf '%s' "$2" >"$1/live-users"`, door, users)
	var made []string
	t.Cleanup(func() {
		_, _ = docker(append([]string{"exec", h.name, "sh", "-c", `docker rm -f "$@" >/dev/null 2>&1; docker image rm -f vet-doh-stub:1 >/dev/null 2>&1; pkill -f 'sleep 600[1]'; groupdel devopsy-projects; true`, "sh"}, made...)...)
	})

	// stub builds the curl image's stub with answers (host: the TXT value,
	// or an exit as "rc <n>") and names it to the vet.
	stub := func(answers map[string]string) {
		t.Helper()
		var files []string
		for host, a := range answers {
			if rc, ok := strings.CutPrefix(a, "rc "); ok {
				files = append(files, "_devopsy."+host+".rc", rc)
			} else {
				files = append(files, "_devopsy."+host, fmt.Sprintf(`{"Status":0,"Answer":[{"name":"_devopsy.%s.","type":16,"TTL":300,"data":"\"%s\""}]}`, host, a))
			}
		}
		h.sh(dir, nil, `d=$(mktemp -d) && mkdir "$d/answers" && printf '%s' "$1" >"$d/curl" && chmod 755 "$d/curl" && shift &&
			while [ $# -ge 2 ]; do printf '%s' "$2" >"$d/answers/$1"; shift 2; done &&
			printf 'FROM busybox:1.37\nCOPY curl /usr/local/bin/curl\nCOPY answers /answers\n' >"$d/Dockerfile" &&
			docker build -q -t vet-doh-stub:1 "$d" >/dev/null && rm -rf "$d" && echo vet-doh-stub:1 >.devopsy/mnt/vet/curl-image`,
			append([]string{stubCurl}, files...)...)
	}
	env := func(project, id string) map[string]string {
		return map[string]string{"DEVOPSY_DOOR_PROJECT": project, "DEVOPSY_DOOR_PROJECT_ID": id, "DEVOPSY_DOOR_JOINABLE": "traefik",
			"DEVOPSY_DOOR_USERS": door + "/live-users", "DEVOPSY_DOOR_GENERATIONS": door + "/generations"}
	}
	shop, blog := env("shop", shopID), env("blog", blogID)
	file := func(compose string, hosts ...string) string {
		data, err := json.Marshal(siteFile(compose, hosts...))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	vet := func(what string, env map[string]string, stdin string, code int, stdout, said string) {
		t.Helper()
		out, got, c := h.run(dir, env, stdin, doorRun)
		if c != code || out != stdout || said != "" && got != said {
			t.Errorf("%s: exit %d, stdout %q, stderr:\n%s\nwant exit %d, stdout %q, stderr:\n%s", what, c, out, got, code, stdout, said)
		}
	}
	claims := func(want string) {
		t.Helper()
		if got := h.sh(dir, nil, `cat .devopsy/mnt/claims`); got != want {
			t.Errorf("mnt/claims:\n%s\nwant:\n%s", got, want)
		}
	}
	container := func(name, user, compose string, labels ...string) {
		t.Helper()
		args := []string{"-d", "--name", name, "--label", "devopsy.door=" + user, "--label", "com.docker.compose.project=" + compose, "--label", "com.docker.compose.service=web"}
		for _, l := range labels {
			args = append(args, "--label", l)
		}
		h.sh("/", nil, `docker run "$@" busybox:1.37 sleep 6000 >/dev/null`, args...)
		made = append(made, name)
	}
	const host = "shop.example.net"

	// No record of the project's yet: the record to add, the value found.
	stub(map[string]string{host: "5f3a9c1e7d2b4a6"})
	vet("no record yet", shop, file("shop-prod", host), 1, "problems 1\n", `devopsy: error: `+host+` is not verified as this project's yet
devopsy: | service web, label traefik.http.routers.shop-prod_web.rule
devopsy: | this server serves a custom domain once a DNS record shows the project controls it, one record per name
devopsy: | the record at _devopsy.`+host+` holds another value: 5f3a9c1e7d2b4a6
devopsy: | to fix it:
devopsy: | add this record where the domain's DNS is managed, and keep it as long as the site uses the domain:
devopsy: |   name:  _devopsy.`+host+`   (a provider that adds the domain itself takes only the part before it)
devopsy: |   type:  TXT
devopsy: |   value: `+shopID+`
devopsy: | then try again
devopsy: | to see whether the record is visible yet, which can take a few minutes (it prints the value):
devopsy: | $ dig +short TXT _devopsy.`+host+` @1.1.1.1
`)

	// A first claim, on the record; the file is mnt/claims's alone, mode 600.
	stub(map[string]string{host: shopID})
	vet("a first claim", shop, file("shop-prod", host), 0, "", "devopsy: "+host+" is verified as this project's: keep its DNS record as long as the site uses the domain\n")
	claims(host + " shop " + shopID + "\n")
	if mode := h.sh(dir, nil, `stat -c %a .devopsy/mnt/claims`); mode != "600\n" {
		t.Errorf("mnt/claims's mode: %s", mode)
	}

	// The move, on blog's record: a start of shop's begun before it holds
	// its generation, then shop's container serves the host, then neither.
	stub(map[string]string{host: blogID})
	h.sh("/", nil, `mkdir -p "$1/generations/shop" && touch "$1/generations/shop/lock"`, door)
	if out, err := docker("exec", "-d", "-u", "devopsy", h.name, "flock", "-s", door+"/generations/shop/0", "sleep", "6001"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	h.sh("/", nil, `for i in $(seq 100); do pgrep -f 'sleep 600[1]' >/dev/null && exit 0; sleep 0.1; done; exit 1`)
	container("vd-shop-web", "devopsy-shop", "shop-prod", "traefik.enable=true", "traefik.http.routers.shop-prod_web.rule=Host(`"+host+"`)",
		"traefik.http.services.shop-prod_web.loadbalancer.server.port=80")
	vet("the move, shop's start in flight", blog, file("blog-prod", host), 1, "problems 1\n", `devopsy: `+host+` is now this project's, taken over from project shop
(the door runs it again)
devopsy: error: `+host+` cannot go live here yet: project shop is in the middle of a command begun before the domain became this project's
devopsy: | `+host+` is verified as this project's, and nothing has to change for it in this project
devopsy: | try again once that command has ended, usually within minutes: trying again does no harm
devopsy: | if it never ends, the server's admin can end it
`)
	claims(host + " blog " + blogID + " waiting from shop " + shopID + " <=0\n")
	if got := h.sh("/", nil, `cat "$1/generations/shop/counter"`, door); got != "1\n" {
		t.Errorf("shop's counter after the bump: %q", got)
	}
	vet("shop's own start, after the move", shop, file("shop-prod", host), 1, "problems 1\n", "")
	h.sh("/", nil, `pkill -f 'sleep 600[1]'; for i in $(seq 100); do pgrep -f 'sleep 600[1]' >/dev/null || exit 0; sleep 0.1; done; exit 1`)
	vet("the move, shop's container", blog, file("blog-prod", host), 1, "problems 1\n", `devopsy: error: `+host+` cannot go live here yet: project shop's containers are still set to serve it
devopsy: | shop-prod: vd-shop-web (running)
devopsy: | `+host+` is verified as this project's, and nothing has to change for it in this project
devopsy: | until then `+host+` keeps answering from shop's site, and this environment runs as before
devopsy: | it goes live here the first time after shop has released without `+host+`: trying again does no harm
devopsy: | if shop never does, the server's admin can take those containers down
`)
	claims(host + " blog " + blogID + " waiting\n")
	h.sh("/", nil, `docker rm -f vd-shop-web >/dev/null`)
	vet("the move done", blog, file("blog-prod", host), 0, "", "")
	claims(host + " blog " + blogID + "\n")

	// For now: DNS that fails, the lock held past its wait.
	stub(map[string]string{"slow.example.net": "rc 28", "new.example.net": shopID})
	vet("DNS failing", shop, file("shop-prod", "slow.example.net"), 1, "problems 1\n", `devopsy: error: slow.example.net could not be verified for now: the server's DNS lookup failed
devopsy: | it asked for the TXT record at _devopsy.slow.example.net and got no answer (timed out after 20 seconds)
devopsy: | this says nothing about the record or the project: try again in a few minutes
devopsy: | if it keeps failing, tell the server's admin that this server cannot reach its DNS resolver (1.1.1.1)
`)
	if out, err := docker("exec", "-d", "-u", "devopsy", "-w", dir, h.name, "flock", ".devopsy/mnt/claims.lock", "sleep", "6001"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	h.sh("/", nil, `for i in $(seq 100); do pgrep -f 'sleep 600[1]' >/dev/null && exit 0; sleep 0.1; done; exit 1`)
	vet("the lock busy", shop, file("shop-prod", "new.example.net"), 1, "problems 1\n", `devopsy: waiting for this server's check of other projects' domains, 10 seconds at most
devopsy: error: this server's check of domains is busy with other projects' work, and did not get its turn in 10 seconds
devopsy: | this says nothing about this project: try again in a minute
`)
	h.sh("/", nil, `pkill -f 'sleep 600[1]'; for i in $(seq 100); do pgrep -f 'sleep 600[1]' >/dev/null || exit 0; sleep 0.1; done; exit 1`)

	// The admin's: the image gone, a list of users without the project,
	// another project's container whose labels fail the check.
	h.sh(dir, nil, `echo vet-doh-stub:gone >.devopsy/mnt/vet/curl-image`)
	vet("the image gone", shop, file("shop-prod", "new.example.net"), 2, "", "")
	h.sh(dir, nil, `echo vet-doh-stub:1 >.devopsy/mnt/vet/curl-image`)
	vet("no line for the project", env("other", "fedcba9876543210"), file("other-prod", "new.example.net"), 2, "", "")
	container("vd-news-web", "devopsy-news", "news-prod", "traefik.enable=true", "traefik.http.services.news-prod_web.loadbalancer.server.url=http://203.0.113.10/")
	vet("another project's container failing the check", shop, file("shop-prod", "new.example.net"), 2, "", `devopsy: new.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
devopsy: error: new.example.net cannot be verified for now: the server's admin has to look at another project's containers first
devopsy: | this says nothing about the domain or this project
`)

	// The admin's listing, and check's warning of that container.
	container("vd-blog-web", "devopsy-blog", "blog-prod", "traefik.enable=true", "traefik.http.routers.blog-prod_web.rule=Host(`"+host+"`)",
		"traefik.http.services.blog-prod_web.loadbalancer.server.port=80")
	if got, want := h.sh(dir, nil, `devopsy domains claims`), `custom domains of project users (mnt/claims):
  new.example.net  shop `+shopID+`, waiting for older starts and other projects' containers
    served by devopsy-news  news-prod  vd-news-web (running) (its labels fail the check)
  `+host+`  blog `+blogID+`
    served by devopsy-blog  blog-prod  vd-blog-web (running)
    served by devopsy-news  news-prod  vd-news-web (running) (its labels fail the check)
project users' containers whose Traefik labels lib/vet does not take, each held as serving every custom domain:
  devopsy-news  news-prod  vd-news-web (running)
`; got != want {
		t.Errorf("domains claims:\n%s\nwant:\n%s", got, want)
	}
	if out, err := docker("exec", h.name, "groupadd", "devopsy-projects"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if out := h.sh(dir, nil, `devopsy check 2>&1`); !strings.Contains(out, "check: warning: these project users' containers have Traefik labels lib/vet does not take") ||
		!strings.Contains(out, "\n  devopsy-news  news-prod  vd-news-web (running)\n") {
		t.Errorf("check:\n%s", out)
	}
}
