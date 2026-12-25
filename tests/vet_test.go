//go:build e2e

package tests

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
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
	readCap  int // seconds, 600 when 0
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
	add("a read timeout at the cap", base(map[string]any{r + "respondingtimeouts.readtimeout": "10m"}))
	add("a read timeout within a cap raised", base(map[string]any{r + "respondingtimeouts.readtimeout": "1h"}))
	cases[len(cases)-1].readCap = 3600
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
		svc+"the Traefik names shop-prod-auth and shop-prod must each be named shop-prod_<something>")
	add("an older name's reference", base(map[string]any{r + "middlewares": "hold@file,shop-prod-hsts"}),
		svc+"the Traefik middleware shop-prod-hsts must be named shop-prod_<something>")
	add("an older name of a router and its service", rename(base(map[string]any{s + "loadbalancer.server.port": nil, "traefik.http.services.shop-prod-web.loadbalancer.server.port": "80"}), "web", "shop-prod_web", "shop-prod-web"),
		svc+"the Traefik router and service shop-prod-web must be named shop-prod_<something>")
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
		"project shop has no project id on this server, so its custom domains cannot be verified", "admin")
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
	// A read timeout: a duration of seconds, minutes or hours, never 0 (no
	// limit), at most the server's cap (PROXY_VET_READ_TIMEOUT).
	for _, d := range []string{"0s", "600", "06s", "1.5m", "10ms", "1d", "s", "", "1234567890s"} {
		add("read timeout "+d, base(map[string]any{r + "respondingtimeouts.readtimeout": d}),
			svc+r+"respondingtimeouts.readtimeout must be a duration above 0, as 600s, 10m or 1h")
	}
	add("a read timeout over the cap", base(map[string]any{r + "respondingtimeouts.readtimeout": "601s"}),
		svc+r+"respondingtimeouts.readtimeout asks for 601s, and this server allows a router's read timeout of 600s at most")
	add("a read timeout over a cap lowered", base(map[string]any{r + "respondingtimeouts.readtimeout": "2m"}),
		svc+r+"respondingtimeouts.readtimeout asks for 2m, and this server allows a router's read timeout of 60s at most")
	cases[len(cases)-1].readCap = 60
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
		r + "tls.options", r + "respondingtimeouts.writetimeout",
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
	add("a dotted capital I", base(map[string]any{"traef\u0130k.http.routers.shop-prod_web.rule": "x"}),
		svc+`the label traef\xc4\xb0k.http.routers.shop-prod_web.rule holds a character that is not a plain letter, digit or sign`)
	add("a key of another prefix with a control character", base(map[string]any{"com.example.\x1bnote": "x"}))
	add("a key of another prefix that is not ASCII", base(map[string]any{"org.example.caf\u00e9": "x"}))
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
	// A name starting with an entrypoint's, the names Traefik gives its
	// copies of another project's routers on it.
	for _, c := range []struct{ name, ep string }{{"web-shop", "web"}, {"websecure-shop", "websecure"}, {"tunnel-shop-prod", "tunnel"}} {
		f := base(nil)
		f["name"] = c.name
		add("name "+c.name, f, fmt.Sprintf("this compose file's name, %s, is not one this server takes", c.name))
	}

	// Every case one start of lib/vet's (runVetCases), the project shop
	// with its own line in the live users, no DNS record anywhere; what it
	// says, each message's first line, its problems line and its exit, 2
	// for the admin's.
	var steps []vetCase
	for _, c := range cases {
		steps = append(steps, vetCase{name: c.name, file: c.file, steps: []vetStep{{base: &c.base, joinable: c.joinable, id: &c.id, readCap: c.readCap}}})
	}
	got := runVetCases(t, h, steps)
	for i, c := range cases {
		var want strings.Builder
		problems, admin := 0, false
		for _, w := range c.want {
			if w == "admin" {
				admin = true
				continue
			}
			want.WriteString("devopsy: error: " + w + "\n")
			if !strings.HasPrefix(w, "this server's check") {
				problems++
			}
		}
		switch {
		case admin:
			want.WriteString("exit 2\n")
		case problems > 0:
			fmt.Fprintf(&want, "problems %d\nexit 1\n", problems)
		default:
			want.WriteString("exit 0\n")
		}
		var said strings.Builder
		for _, line := range strings.Split(got[i], "\n") {
			if strings.HasPrefix(line, "devopsy: error: ") || strings.HasPrefix(line, "problems ") || strings.HasPrefix(line, "exit ") {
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
// compose.yaml defines for sites, tunnel and private alone on a server whose
// sites are all tunneled (PROXY_TUNNEL_ONLY), the curl image compose.yaml's, the
// environment's uid, the base domain, the cap on custom domains and the
// one on a router's read timeout, in seconds.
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
		env                   map[string]string
		base, hcap, rcap, eps string
	}{
		{nil, "\n", "20\n", "600\n", defined("ENTRYPOINTS")},
		{map[string]string{"PROXY_BASE_DOMAIN": "vm1.example.com", "PROXY_VET_HOSTS": "7", "PROXY_VET_READ_TIMEOUT": "15m"}, "vm1.example.com\n", "7\n", "900\n", defined("ENTRYPOINTS")},
		{map[string]string{"PROXY_TUNNEL_ONLY": "true", "PROXY_BASE_DOMAIN": "vm1.example.com", "PROXY_VET_READ_TIMEOUT": "2h"}, "vm1.example.com\n", "20\n", "7200\n", "tunnel\nprivate\n"},
	} {
		h.sh(dir, c.env, `devopsy t vet_settings`)
		for file, want := range map[string]string{
			"entrypoints": c.eps, "resolvers": defined("CERTIFICATESRESOLVERS"), "curl-image": curl[1] + "\n",
			"uid": uid, "base-domain": c.base, "hosts-cap": c.hcap, "read-timeout-cap": c.rcap,
		} {
			if got := h.sh(dir, nil, "cat .devopsy/mnt/vet/"+file); got != want {
				t.Errorf("%v: mnt/vet/%s: %q, want %q", c.env, file, got, want)
			}
		}
	}
	// The tunnel and the private entrypoint left: a router naming another is told to use them.
	whoami, err := os.ReadFile(filepath.Join("testdata", "vet", "whoami-base.json"))
	if err != nil {
		t.Fatal(err)
	}
	door := map[string]string{"DEVOPSY_DOOR_PROJECT": "shop", "DEVOPSY_DOOR_JOINABLE": "traefik", "DEVOPSY_DOOR_PROJECT_ID": "5f3a9c1e7d2b4a60"}
	if _, said, code := h.run(dir, door, string(whoami), ".devopsy/lib/vet"); code != 1 || !strings.Contains(said, "this server has no entrypoint websecure for a project") || !strings.Contains(said, "use one or more of: tunnel, private\n") {
		t.Errorf("a router naming websecure on a tunnel-only server: exit %d, said:\n%s", code, said)
	}
}

// lib/vet as the door runs it: the file on stdin, its verdict in its exit,
// only a problems line on stdout, and its messages said through
// devopsy's --say, each laid out as devopsy's own lines; what the admin
// must fix exits 2, with nothing on stdout and no fix, which the project
// user could not use; a closed stdout leaves
// nothing of the file on disk.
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

	// A router that names none of its container's two services is offered
	// only the project's own: another project's is refused on its own.
	data, err = json.Marshal(labels(vetFile(t, "whoami-base"), "web", map[string]any{"traefik.http.services.blog-prod_web.loadbalancer.server.port": "80"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, said, code := vet(door, string(data)); code != 1 || !strings.Contains(said, "devopsy: | add traefik.http.routers.shop-prod_web.service=shop-prod_web\n") {
		t.Errorf("two services, one another project's: exit %d, said:\n%s", code, said)
	}

	// Its stdout a pipe closed before it prints, as when the door is gone:
	// the print ends it, and its temporary directory is removed all the
	// same.
	if left := h.sh(dir, door, `T=$(mktemp -d) && printf '%s' "$1" >"$T.in" && mkfifo "$T.p" && exec 4<>"$T.p" 5>"$T.p" 4<&- &&
		{ TMPDIR=$T .devopsy/lib/vet <"$T.in" >&5 2>/dev/null || true; } && ls -A "$T" && rm -rf "$T" "$T.in" "$T.p"`, refused); left != "" {
		t.Errorf("a vet whose stdout was closed left its temporary directory: %s", left)
	}

	// The admin's: no id for a custom domain, nor the door's list of live
	// users, a file that is no JSON, a setting gone, jq gone.
	noID := map[string]string{"DEVOPSY_DOOR_PROJECT": "shop", "DEVOPSY_DOOR_JOINABLE": "traefik"}
	admin := func(what string, env map[string]string, stdin string) {
		t.Helper()
		out, said, code := vet(env, stdin)
		if code != 2 || out != "" || !strings.HasPrefix(said, "devopsy: error: ") || strings.Contains(said, "to fix it") {
			t.Errorf("%s: exit %d, stdout %q, stderr:\n%s", what, code, out, said)
		}
	}
	admin("no id", noID, custom)
	// It names the project as --project-users add takes it (shop), never the
	// compose file's name (shop-prod), for the admin it is passed on to.
	if _, said, _ := vet(noID, custom); !strings.Contains(said, "devopsy: error: project shop has no project id on this server, so its custom domains cannot be verified\n") {
		t.Errorf("no id, not naming the project shop:\n%s", said)
	}
	admin("no live users", door, custom)
	admin("an id of no form", map[string]string{"DEVOPSY_DOOR_JOINABLE": "traefik", "DEVOPSY_DOOR_PROJECT_ID": "5f3a9c1e"}, refused)
	admin("an id of 16 characters, not all hex", map[string]string{"DEVOPSY_DOOR_JOINABLE": "traefik", "DEVOPSY_DOOR_PROJECT_ID": "5f3a9c1e7d2b4a6g"}, refused)
	// An id of no form is said as such, never as no id.
	if _, said, _ := vet(map[string]string{"DEVOPSY_DOOR_PROJECT": "shop", "DEVOPSY_DOOR_JOINABLE": "traefik", "DEVOPSY_DOOR_PROJECT_ID": "5f3a9c1e"}, custom); !strings.HasPrefix(said,
		"devopsy: error: this server's check of the project's Traefik labels got a project id of no form it knows\n") {
		t.Errorf("an id of no form, for a custom domain:\n%s", said)
	}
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
	// The admin's own command keeps the fix.
	if _, said, code := h.run(dir, nil, "", `devopsy domains block shop.example.net`); code != 2 || !strings.Contains(said, "install jq on this server") {
		t.Errorf("domains block with jq gone: exit %d:\n%s", code, said)
	}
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
// harness prints of them (want).
type vetCase struct {
	name   string
	claims string
	// counters: "<project> <n>" lines, n unreadable for a counter the
	// deploy user cannot read.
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
	readCap  int // mnt/vet/read-timeout-cap, in seconds: 600 when 0
	file     map[string]any
	users    []string // vetUsers when nil
	grants   string   // mnt/grants, none when empty
	// dns: a host's TXT values at _devopsy.<host>, joined by commas, or
	// timeout or servfail; a host not here has no record.
	dns        map[string]string
	containers []vetBox // the door's containers (ps -a)
	held       []string // "<project> <n>": a start holds generation n
	locked     []string // "<project> <n>": generation n's lock file, which the deploy user cannot open
	lockClaims *string  // mnt/claims as another vet writes it while this one asks DNS
	// lockCounters: "<project> <n>", the door's counters as other starts
	// leave them while this one asks DNS, in the lookup after lockClaims'
	// when the step has both.
	lockCounters []string
	rerun        bool // the door's rerun (DEVOPSY_DOOR_RERUN=1), its one run
	sayFails     bool // lib/vet's stderr is /dev/full, so devopsy --say fails
	// dockerFails: docker's ps or inspect, after its output, exits 1 with
	// this on stderr.
	dockerFails map[string]string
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

// fakeDocker is the docker of the vet's cases, bound over the host's in a
// mount namespace of their own: what the step's directory (FAKE_STEP)
// answers, each request said in FAKE_LOG. ps lists one id per container
// of the step's, inspect gives their lines, image inspect finds the curl
// image, and run is the DNS lookup, its hosts after the script and
// its wait, each answered from the step's records, else with no record,
// and mnt/claims (FAKE_CLAIMS) replaced by the step's lockclaims first,
// else, in a lookup with none left, the counters (under FAKE_GENS) set
// to the step's lockcounters.
// ps and inspect then exit 1, saying fails.<command> on stderr, when the
// step has it.
const fakeDocker = `#!/bin/sh
s=$FAKE_STEP
case $1 in
  ps)
    echo "asks containers" >>"$FAKE_LOG"
    awk '{ print "c" NR }' "$s/containers"
    [ ! -e "$s/fails.ps" ] || { cat "$s/fails.ps" >&2; exit 1; }
    ;;
  inspect)
    cat "$s/containers"
    [ ! -e "$s/fails.inspect" ] || { cat "$s/fails.inspect" >&2; exit 1; }
    ;;
  image) ;;
  run)
    while [ "$1" != -c ]; do shift; done
    shift 4
    echo "asks dns $*" >>"$FAKE_LOG"
    if [ -e "$s/lockclaims" ]; then
      mv "$s/lockclaims" "$FAKE_CLAIMS"
    elif [ -e "$s/lockcounters" ]; then
      while read -r q n; do echo "$n" >"$FAKE_GENS/$q/counter"; done <"$s/lockcounters"
      rm "$s/lockcounters"
    fi
    tab=$(printf '\t')
    for h; do
      grep "^$h$tab" "$s/dns" || printf '%s\t0\t{"Status":3}\n' "$h"
    done
    ;;
  *) echo "fake docker: $*" >&2; exit 99 ;;
esac
`

// vetCases runs one case's steps, its directory $1, through lib/vet
// itself as the door runs it (doorRun): a copy of the checkout's lib/ and
// a mnt/ of its own, the step's settings, live users and held
// generations (a shell holding each lock file shared), the real devopsy
// saying its words. Its log: what the vet asked, said and printed, its
// exit, the door's rerun, then mnt/claims, by step.
const vetCases = `set -eu
c=$1
p=$c/proj/.devopsy
mkdir -p "$p/mnt/vet" "$c/gens"
cp -R /src/.devopsy/lib "$p/"
printf 'web\nwebsecure\ntunnel\n' >"$p/mnt/vet/entrypoints"
printf 'le-http01\nle-dns01-selfhosted\nle-dns01-cloudflare\n' >"$p/mnt/vet/resolvers"
echo vet-doh-stub:1 >"$p/mnt/vet/curl-image"
id -u >"$p/mnt/vet/uid"
[ ! -s "$c/claims" ] || cp "$c/claims" "$p/mnt/claims"
while read -r q n; do
  mkdir -p "$c/gens/$q"
  echo "$n" >"$c/gens/$q/counter"
  [ "$n" != unreadable ] || chmod 000 "$c/gens/$q/counter"
done <"$c/counters"
log=$c/log
: >"$log"
k=1
while [ -e "$c/$k/env" ]; do
  s=$c/$k
  . "$s/env"
  printf '%s\n' "$base" >"$p/mnt/vet/base-domain"
  echo "$cap" >"$p/mnt/vet/hosts-cap"
  echo "$readcap" >"$p/mnt/vet/read-timeout-cap"
  cp "$s/users" "$c/users"
  rm -f "$p/mnt/grants"
  [ ! -s "$s/grants" ] || cp "$s/grants" "$p/mnt/grants"
  pids=
  while read -r q n; do
    mkdir -p "$c/gens/$q"
    f=$c/gens/$q/$n
    : >>"$f"
    sh -c 'exec 9<"$1" && flock -s 9 && exec sleep 600' sh "$f" &
    pids="$pids $!"
    until ! flock -n -x "$f" true; do sleep 0.01; done
  done <"$s/held"
  while read -r q n; do
    mkdir -p "$c/gens/$q"
    : >>"$c/gens/$q/$n"
    chmod 000 "$c/gens/$q/$n"
  done <"$s/locked"
  file=$c/file.json
  [ ! -e "$s/file.json" ] || file=$s/file.json
  echo "--- $k" >>"$log"
  err=$log
  [ ! -e "$s/sayfails" ] || err=/dev/full
  rerun=
  [ ! -e "$s/rerun" ] || rerun=1
  DEVOPSY_DOOR_PROJECT=$project DEVOPSY_DOOR_PROJECT_ID=$id DEVOPSY_DOOR_JOINABLE=$joinable \
    DEVOPSY_DOOR_USERS=$c/users DEVOPSY_DOOR_GENERATIONS=$c/gens \
    FAKE_STEP=$s FAKE_LOG=$log FAKE_CLAIMS=$p/mnt/claims FAKE_GENS=$c/gens DOOR_LOG=$log DOOR_RERUN=$rerun \
    sh "$c/../door.sh" "$p/lib/vet" <"$file" >/dev/null 2>>"$err" || true
  for pid in $pids; do { kill "$pid" && wait "$pid"; } 2>/dev/null || true; done
  echo "claims:" >>"$log"
  [ ! -e "$p/mnt/claims" ] || sed 's/^/  /' "$p/mnt/claims" >>"$log"
  k=$((k + 1))
done
`

// runVetCases runs each case through lib/vet itself (vetCases), on jq
// 1.6 and the latest, which must print the same, and gives each case's
// log, the details of each message left out (their first lines kept).
// Each jq runs in a mount namespace of its own, as root, with it bound
// over the host's jq and fakeDocker over its docker, then as the deploy
// user, the cases in parallel: lib/vet sets its own PATH.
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
	put("cases/door.sh", []byte(doorRun))
	put("cases.sh", []byte(vetCases))
	put("docker", []byte(fakeDocker))
	for i, c := range cases {
		d := fmt.Sprintf("cases/%03d/", i)
		put(d+"file.json", jsonOf(c.file))
		put(d+"claims", []byte(c.claims))
		put(d+"counters", []byte(c.counters))
		for k, s := range c.steps {
			n := fmt.Sprintf("%s%d/", d, k+1)
			project, id, base, joinable, hcap, rcap := "shop", shopID, "vm1.example.com", "traefik", 20, 600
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
			if s.readCap != 0 {
				rcap = s.readCap
			}
			put(n+"env", []byte(fmt.Sprintf("project=%s id=%s base=%s joinable=%s cap=%d readcap=%d\n", shQuote(project), shQuote(id), shQuote(base), shQuote(joinable), hcap, rcap)))
			if s.file != nil {
				put(n+"file.json", jsonOf(s.file))
			}
			users := s.users
			if users == nil {
				users = vetUsers
			}
			put(n+"users", lines(users))
			put(n+"grants", []byte(s.grants))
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
			put(n+"dns", lines(dns))
			var boxes []string
			for _, b := range s.containers {
				boxes = append(boxes, b.json(t))
			}
			put(n+"containers", lines(boxes))
			put(n+"held", lines(s.held))
			put(n+"locked", lines(s.locked))
			if s.lockClaims != nil {
				put(n+"lockclaims", []byte(*s.lockClaims))
			}
			if s.lockCounters != nil {
				put(n+"lockcounters", lines(s.lockCounters))
			}
			if s.sayFails {
				put(n+"sayfails", nil)
			}
			if s.rerun {
				put(n+"rerun", nil)
			}
			for cmd, said := range s.dockerFails {
				put(n+"fails."+cmd, []byte(said))
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("docker", "exec", "-i", h.name, "sh", "-c", `set -eu
		d=$(mktemp -d) && cd "$d" && cat >all.tar
		for jq in jq-1.6 jq-1.8.1; do
		  mkdir "$jq" && tar -xf all.tar -C "$jq" && chmod 755 "$jq/docker"
		done
		chown -R devopsy:devopsy "$d"
		for jq in jq-1.6 jq-1.8.1; do
		  unshare -m sh -c 'mount --bind "$1/docker" /usr/bin/docker && mount --bind "/usr/local/bin/$2" /usr/bin/jq &&
		    cd "$1" && HOME=/home/devopsy exec setpriv --reuid devopsy --regid devopsy --init-groups \
		    sh -c "ls -d \"\$PWD\"/cases/[0-9]* | xargs -P 8 -n 1 sh cases.sh"' sh "$d/$jq" "$jq" >"$jq.out" 2>&1 &
		done
		wait
		for jq in jq-1.6 jq-1.8.1; do
		  [ ! -s "$jq.out" ] || { echo "$jq:"; cat "$jq.out"; exit 1; }
		  for c in "$jq"/cases/[0-9]*; do
		    echo "=== ${c##*/}"
		    grep -v '^devopsy: | ' "$c/log" | sed "s|$d/$jq/cases/[0-9]*/||g"
		  done >"$jq.all"
		done
		if cmp -s jq-1.6.all jq-1.8.1.all; then cat jq-1.6.all; else echo "jq-1.6 and jq-1.8.1 differ:"; diff jq-1.6.all jq-1.8.1.all || true; fi
		cd / && rm -rf "$d"`)
	var stdout, stderr strings.Builder
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(tarball.Bytes()), &stdout, &stderr
	err := cmd.Run()
	out := stdout.String()
	if err != nil || strings.HasPrefix(out, "jq-1.6 and") {
		t.Fatalf("%v: %s%s", err, out, stderr.String())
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
// the old holder's starts are refused from the move on, told the domain
// is no longer its own while the new holder waits on it; the cap drops
// what no environment serves, as tombstones a next claimant waits on,
// which go once no start of the dropper's from before the drop runs and
// count toward the dropper's cap until then.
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
asks containers
devopsy: shop.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
exit 0
claims:
  shop.example.net shop ` + shopID + `
--- 2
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
devopsy: error: shop.example.net is not verified as this project's yet
problems 1
exit 1
claims:
--- 2
asks dns shop.example.net
devopsy: error: shop.example.net is not verified as this project's yet
problems 1
exit 1
claims:
`},
		{name: "a second project's first claim of a held host", claims: host + " shop " + shopID + "\n", file: blogFile, steps: []vetStep{
			{project: "blog", dns: map[string]string{host: shopID + "," + blogID}},
		},
			want: `--- 1
asks dns shop.example.net
devopsy: error: shop.example.net is in use by another project on this server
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
devopsy: error: shop.example.net is in use by another project on this server
problems 1
exit 1
claims:
  shop.example.net shop ` + shopID + `
`},
		// The old holder is told the domain is no longer its own for as long
		// as the new holder waits on it, its entry drained or not, and reads
		// it as another project's once the new holder no longer waits.
		{name: "a move, the old holder's containers running, stopped, gone, and its starts meanwhile", claims: host + " blog " + blogID + "\n", file: shopFile, steps: []vetStep{
			{dns: map[string]string{host: shopID}, containers: []vetBox{box("blog", "blog-prod", "running", host)}},
			{project: "blog", file: blogFile, dns: map[string]string{host: shopID}, containers: []vetBox{box("blog", "blog-prod", "running", host)}},
			{containers: []vetBox{box("blog", "blog-prod", "exited", host), box("shop", "shop-prod", "running", host)}},
			{},
			{project: "blog", file: blogFile, dns: map[string]string{host: shopID}},
		},
			want: `--- 1
asks dns shop.example.net
devopsy: shop.example.net is now this project's, taken over from project blog
bump blog 0
again
exit 3
(the door runs it again)
asks containers
devopsy: error: shop.example.net cannot go live here yet: project blog's containers are still set to serve it
exit 3
claims:
  shop.example.net shop ` + shopID + ` waiting passed blog ` + blogID + `
--- 2
asks dns shop.example.net
devopsy: error: service web: shop.example.net is no longer this project's: its DNS record now names another project on this server
problems 1
exit 1
claims:
  shop.example.net shop ` + shopID + ` waiting passed blog ` + blogID + `
--- 3
asks containers
devopsy: error: shop.example.net cannot go live here yet: project blog's containers are still set to serve it
exit 3
claims:
  shop.example.net shop ` + shopID + ` waiting passed blog ` + blogID + `
--- 4
asks containers
exit 0
claims:
  shop.example.net shop ` + shopID + `
--- 5
asks dns shop.example.net
devopsy: error: shop.example.net is in use by another project on this server
problems 1
exit 1
claims:
  shop.example.net shop ` + shopID + `
`},
		// The server's admin's grant goes before DNS, which is never asked.
		{name: "a granted host, with no record", file: shopFile, steps: []vetStep{
			{grants: host + " shop " + shopID + "\n"},
			{},
		},
			want: `--- 1
asks containers
devopsy: shop.example.net is this project's, as this server's admin granted it
exit 0
claims:
  shop.example.net shop ` + shopID + `
--- 2
exit 0
claims:
  shop.example.net shop ` + shopID + `
`},
		{name: "a host granted to another project, or to none, its record this one's", claims: host + " shop " + shopID + "\n", file: shopFile, steps: []vetStep{
			{dns: map[string]string{host: shopID}, grants: host + " blog " + blogID + "\n"},
			{dns: map[string]string{host: shopID}, grants: host + " - -\n"},
			{project: "news", file: newsFile, dns: map[string]string{host: newsID}, grants: host + " blog " + blogID + "\n"},
			{dns: map[string]string{host: shopID}},
		},
			want: `--- 1
devopsy: error: shop.example.net is not this project's to serve on this server
problems 1
exit 1
claims:
  shop.example.net shop ` + shopID + `
--- 2
devopsy: error: shop.example.net is not this project's to serve on this server
problems 1
exit 1
claims:
  shop.example.net shop ` + shopID + `
--- 3
devopsy: error: shop.example.net is not this project's to serve on this server
problems 1
exit 1
claims:
  shop.example.net shop ` + shopID + `
--- 4
exit 0
claims:
  shop.example.net shop ` + shopID + `
`},
		// A grant moves a host as a record does, waiting on the old holder's
		// containers, and the old holder's record takes nothing back.
		{name: "a granted move, the old holder's record still its own", claims: host + " blog " + blogID + "\n", file: shopFile, steps: []vetStep{
			{dns: map[string]string{host: blogID}, grants: host + " shop " + shopID + "\n", containers: []vetBox{box("blog", "blog-prod", "running", host)}},
			{project: "blog", file: blogFile, dns: map[string]string{host: blogID}, grants: host + " shop " + shopID + "\n"},
			{grants: host + " shop " + shopID + "\n"},
		},
			want: `--- 1
devopsy: shop.example.net is now this project's, taken over from project blog
bump blog 0
again
exit 3
(the door runs it again)
asks containers
devopsy: error: shop.example.net cannot go live here yet: project blog's containers are still set to serve it
exit 3
claims:
  shop.example.net shop ` + shopID + ` waiting passed blog ` + blogID + `
--- 2
devopsy: error: shop.example.net is not this project's to serve on this server
problems 1
exit 1
claims:
  shop.example.net shop ` + shopID + ` waiting passed blog ` + blogID + `
--- 3
asks containers
exit 0
claims:
  shop.example.net shop ` + shopID + `
`},
		// A host this project waits on, then granted away, is not cleared for
		// it by a start that takes another host.
		{name: "a waiting host granted away, beside a new one", claims: host + " shop " + shopID + " waiting passed blog " + blogID + "\n",
			file: siteFile("shop-prod", host, "new.example.net"), steps: []vetStep{
				{dns: map[string]string{"new.example.net": shopID}, grants: host + " blog " + blogID + "\n"},
			},
			want: `--- 1
asks dns new.example.net
asks containers
devopsy: new.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
devopsy: error: shop.example.net is not this project's to serve on this server
problems 1
exit 1
claims:
  new.example.net shop ` + shopID + `
  shop.example.net shop ` + shopID + ` waiting passed blog ` + blogID + `
`},
		// A grant holds the project's id: a later project of the same name,
		// with another, needs its own record.
		{name: "a grant to a project gone since", file: shopFile, steps: []vetStep{
			{grants: host + " shop 0000000000000000\n"},
			{grants: host + " shop\n"},
		},
			want: `--- 1
asks dns shop.example.net
devopsy: error: shop.example.net is not verified as this project's yet
problems 1
exit 1
claims:
--- 2
devopsy: error: this server's check of the project's Traefik labels cannot read its record of granted domains (mnt/grants)
exit 2
claims:
`},
		{name: "a move whose words cannot be said, its bump printed all the same", claims: host + " blog " + blogID + "\n", file: shopFile, steps: []vetStep{
			{dns: map[string]string{host: shopID}, sayFails: true},
		},
			want: `--- 1
asks dns shop.example.net
bump blog 0
exit 2
claims:
  shop.example.net shop ` + shopID + ` waiting passed blog ` + blogID + ` from blog ` + blogID + ` <=0
`},
		{name: "the old holder's starts after the move", claims: host + " shop " + shopID + " waiting from blog " + blogID + " <=0\n", file: blogFile, steps: []vetStep{
			{project: "blog", dns: map[string]string{host: shopID}},
			{project: "blog", file: siteFile("blog-prod", "blog.example.net"), dns: map[string]string{"blog.example.net": blogID}},
		},
			want: `--- 1
asks dns shop.example.net
devopsy: error: service web: shop.example.net is no longer this project's: its DNS record now names another project on this server
problems 1
exit 1
claims:
  shop.example.net shop ` + shopID + ` waiting from blog ` + blogID + ` <=0
--- 2
asks dns blog.example.net
asks containers
devopsy: blog.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
exit 0
claims:
  blog.example.net blog ` + blogID + `
  shop.example.net shop ` + shopID + ` waiting from blog ` + blogID + ` <=0
`},
		// The old holder's record beside the new holder's moves nothing back,
		// and the refusal says the record names both.
		{name: "the old holder's record set back, first beside the new holder's", claims: host + " shop " + shopID + " waiting from blog " + blogID + " <=0\n", file: blogFile, steps: []vetStep{
			{project: "blog", dns: map[string]string{host: blogID + "," + shopID}},
			{project: "blog", dns: map[string]string{host: blogID}},
		},
			want: `--- 1
asks dns shop.example.net
devopsy: error: service web: shop.example.net is no longer this project's: its DNS record names both this project and another project on this server
problems 1
exit 1
claims:
  shop.example.net shop ` + shopID + ` waiting from blog ` + blogID + ` <=0
--- 2
asks dns shop.example.net
devopsy: shop.example.net is now this project's, taken over from project shop
bump shop 0
again
exit 3
(the door runs it again)
asks containers
exit 0
claims:
  shop.example.net blog ` + blogID + `
`},
		{name: "a moved host the old holder no longer waits on", claims: host + " shop " + shopID + "\n", file: blogFile, steps: []vetStep{
			{project: "blog", dns: map[string]string{host: shopID}},
		},
			want: `--- 1
asks dns shop.example.net
devopsy: error: shop.example.net is in use by another project on this server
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
devopsy: shop.example.net is now this project's, taken over from project blog
bump blog 3
again
exit 3
(the door runs it again)
devopsy: error: shop.example.net cannot go live here yet: project blog is in the middle of a command begun before the domain became this project's
exit 3
claims:
  shop.example.net shop ` + shopID + ` waiting passed blog ` + blogID + ` from blog ` + blogID + ` <=3
--- 2
asks containers
exit 0
claims:
  shop.example.net shop ` + shopID + `
`},
		// A generation's lock file the probe cannot open reads as held, for
		// now, and the shell's own words about it never reach the project.
		{name: "an old holder's lock file the probe cannot open", claims: host + " blog " + blogID + "\n", counters: "blog 3\n", file: shopFile, steps: []vetStep{
			{dns: map[string]string{host: shopID}, locked: []string{"blog 3"}},
		},
			want: `--- 1
asks dns shop.example.net
devopsy: shop.example.net is now this project's, taken over from project blog
bump blog 3
again
exit 3
(the door runs it again)
devopsy: error: shop.example.net cannot go live here yet: project blog is in the middle of a command begun before the domain became this project's
exit 3
claims:
  shop.example.net shop ` + shopID + ` waiting passed blog ` + blogID + ` from blog ` + blogID + ` <=3
`},
		{name: "two moves of one start", claims: "a.example.net blog " + blogID + "\nb.example.net news " + newsID + "\n",
			file: siteFile("shop-prod", "a.example.net", "b.example.net"), steps: []vetStep{
				{dns: map[string]string{"a.example.net": shopID, "b.example.net": shopID}},
			},
			want: `--- 1
asks dns a.example.net b.example.net
devopsy: a.example.net is now this project's, taken over from project blog
devopsy: b.example.net is now this project's, taken over from project news
bump blog 0
bump news 0
again
exit 3
(the door runs it again)
asks containers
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
devopsy: shop.example.net is now this project's, taken over from project shop
bump shop 0
again
exit 3
(the door runs it again)
devopsy: error: shop.example.net cannot go live here yet: project blog is in the middle of a command begun before the domain became this project's
exit 3
claims:
  shop.example.net news ` + newsID + ` waiting passed shop ` + shopID + ` from blog ` + blogID + ` <=3
--- 2
asks containers
exit 0
claims:
  shop.example.net news ` + newsID + `
`},
		{name: "the cap's drop, then a tombstone inherited", claims: "a.example.net shop " + shopID + "\nb.example.net shop " + shopID + "\n",
			file: siteFile("shop-prod", "c.example.net"), steps: []vetStep{
				{cap: 2, dns: map[string]string{"c.example.net": shopID}},
				{project: "blog", file: siteFile("blog-prod", "a.example.net"), dns: map[string]string{"a.example.net": blogID}, held: []string{"shop 0"}},
				{project: "blog", file: siteFile("blog-prod", "a.example.net")},
				{cap: 2, dns: map[string]string{"c.example.net": shopID}},
			},
			want: `--- 1
asks containers
asks dns c.example.net
devopsy: warning: a.example.net is no longer kept for this project: no environment serves it, and the project is at this server's limit of 2 domains
devopsy: warning: b.example.net is no longer kept for this project: no environment serves it, and the project is at this server's limit of 2 domains
devopsy: error: c.example.net cannot go live here yet: the project is at this server's limit of 2 domains, counting 2 domains it let go
bump shop 0
exit 3
claims:
  a.example.net - - from shop ` + shopID + ` <=0
  b.example.net - - from shop ` + shopID + ` <=0
--- 2
asks dns a.example.net
devopsy: a.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
devopsy: error: a.example.net cannot go live here yet: project shop is in the middle of a command begun before the domain became this project's
exit 3
claims:
  a.example.net blog ` + blogID + ` waiting from shop ` + shopID + ` <=0
  b.example.net - - from shop ` + shopID + ` <=0
--- 3
asks containers
exit 0
claims:
  a.example.net blog ` + blogID + `
--- 4
asks dns c.example.net
asks containers
devopsy: c.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
exit 0
claims:
  a.example.net blog ` + blogID + `
  c.example.net shop ` + shopID + `
`},
		// The limit counts the domains a project let go until no start of
		// its from before then runs, so a start held for good cannot let go
		// one domain after another: a new domain past it is refused for now.
		{name: "the domains a project let go count toward its limit until no start of its from before then runs", file: siteFile("shop-prod", "x1.example.net"), steps: []vetStep{
			{cap: 1, dns: map[string]string{"x1.example.net": shopID}},
			{cap: 1, file: siteFile("shop-prod", "x2.example.net"), dns: map[string]string{"x2.example.net": shopID}, held: []string{"shop 0"}},
			{cap: 1, file: siteFile("shop-prod", "x3.example.net"), dns: map[string]string{"x3.example.net": shopID}, held: []string{"shop 0"}},
			{cap: 1, file: siteFile("shop-prod", "x3.example.net"), dns: map[string]string{"x3.example.net": shopID}},
		},
			want: `--- 1
asks dns x1.example.net
asks containers
devopsy: x1.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
exit 0
claims:
  x1.example.net shop ` + shopID + `
--- 2
asks containers
asks dns x2.example.net
devopsy: warning: x1.example.net is no longer kept for this project: no environment serves it, and the project is at this server's limit of 1 domain
devopsy: error: x2.example.net cannot go live here yet: the project is at this server's limit of 1 domain, counting 1 domain it let go
bump shop 0
exit 3
claims:
  x1.example.net - - from shop ` + shopID + ` <=0
--- 3
asks dns x3.example.net
devopsy: error: x3.example.net cannot go live here yet: the project is at this server's limit of 1 domain, counting 1 domain it let go
exit 3
claims:
  x1.example.net - - from shop ` + shopID + ` <=0
--- 4
asks dns x3.example.net
asks containers
devopsy: x3.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
exit 0
claims:
  x3.example.net shop ` + shopID + `
`},
		// A domain let go that no run stamped or bumped (a vet ended
		// between its write and its verdict, a door cut before its bumps,
		// a bump whose mutex wait ran out) counts toward the limit only
		// until a try: the try refused for the limit stamps it and bumps
		// its counter, and the next one, with nothing running, takes the
		// new domain. Else, a run refused for the limit writing nothing,
		// the domain would count for good.
		{name: "a domain let go that no run stamped is stamped by the try the limit refuses", claims: "x1.example.net - - from shop " + shopID + "\n",
			file: siteFile("shop-prod", "x2.example.net"), steps: []vetStep{
				{cap: 1, dns: map[string]string{"x2.example.net": shopID}},
				{cap: 1, dns: map[string]string{"x2.example.net": shopID}},
			},
			want: `--- 1
asks dns x2.example.net
devopsy: error: x2.example.net cannot go live here yet: the project is at this server's limit of 1 domain, counting 1 domain it let go
bump shop 0
exit 3
claims:
  x1.example.net - - from shop ` + shopID + ` <=0
--- 2
asks dns x2.example.net
asks containers
devopsy: x2.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
exit 0
claims:
  x2.example.net shop ` + shopID + `
`},
		{name: "a domain let go that no run bumped is bumped by the try the limit refuses", claims: "x1.example.net - - from shop " + shopID + " <=0\n",
			file: siteFile("shop-prod", "x2.example.net"), steps: []vetStep{
				{cap: 1, dns: map[string]string{"x2.example.net": shopID}},
				{cap: 1, dns: map[string]string{"x2.example.net": shopID}},
			},
			want: `--- 1
asks dns x2.example.net
devopsy: error: x2.example.net cannot go live here yet: the project is at this server's limit of 1 domain, counting 1 domain it let go
bump shop 0
exit 3
claims:
  x1.example.net - - from shop ` + shopID + ` <=0
--- 2
asks dns x2.example.net
asks containers
devopsy: x2.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
exit 0
claims:
  x2.example.net shop ` + shopID + `
`},
		// The stamp of a domain let go is the project's counter as read
		// after the entry's write, never the one the limit's count read
		// before it: the project's starts that took a generation between
		// the two may have read the domain as its own, and a stamp below
		// them would let the next project to take the domain go live
		// beside their containers. Here the limit's count reads the
		// counter at 1, for the domain let go before (t), then another
		// environment's run lets a go (the first lookup) and the project's
		// starts take the counter to 4 (the second), and b, let go under
		// the lock after that, is stamped 4.
		{name: "a domain let go is stamped with the counter read after its write, not the limit's", claims: "a.example.net shop " + shopID + "\nb.example.net shop " + shopID +
			"\nt.example.net - - from shop " + shopID + " <=0\n", counters: "shop 1\n",
			file: siteFile("shop-prod", "a.example.net", "n.example.net"), steps: []vetStep{
				{cap: 2, dns: map[string]string{"a.example.net": shopID, "n.example.net": shopID},
					lockClaims:   ptr("a.example.net - - from shop " + shopID + " <=1\nb.example.net shop " + shopID + "\nt.example.net - - from shop " + shopID + " <=0\n"),
					lockCounters: []string{"shop 4"}},
			},
			want: `--- 1
asks containers
asks dns n.example.net
asks dns a.example.net
devopsy: warning: b.example.net is no longer kept for this project: no environment serves it, and the project is at this server's limit of 2 domains
devopsy: error: a.example.net and n.example.net cannot go live here yet: the project is at this server's limit of 2 domains, counting 1 domain it let go
bump shop 4
exit 3
claims:
  b.example.net - - from shop ` + shopID + ` <=4
`},
		{name: "the cap with another environment's hosts", claims: "a.example.net shop " + shopID + "\nb.example.net shop " + shopID + "\n",
			file: siteFile("shop-prod", "c.example.net"), steps: []vetStep{
				{cap: 2, containers: []vetBox{box("shop", "shop-staging", "running", "a.example.net", "b.example.net")}},
			},
			want: `--- 1
asks containers
devopsy: error: project shop would have 3 custom domains, and this server allows a project 2
problems 1
exit 1
claims:
  a.example.net shop ` + shopID + `
  b.example.net shop ` + shopID + `
`},
		{name: "a domain waiting, the limit lowered below what the project holds", claims: host + " shop " + shopID + " waiting\n" +
			"b.example.net shop " + shopID + "\nc.example.net shop " + shopID + "\n", file: shopFile, steps: []vetStep{
			{cap: 2},
		},
			want: `--- 1
asks containers
asks containers
devopsy: warning: b.example.net is no longer kept for this project: no environment serves it, and the project is at this server's limit of 2 domains
devopsy: warning: c.example.net is no longer kept for this project: no environment serves it, and the project is at this server's limit of 2 domains
bump shop 0
exit 0
claims:
  b.example.net - - from shop ` + shopID + ` <=0
  c.example.net - - from shop ` + shopID + ` <=0
  shop.example.net shop ` + shopID + `
`},
		{name: "stale lines at a write", claims: "g.example.net gone 2222222222222222\n" + host + " old 1111111111111111 from blog " + blogID + " <=2\n", counters: "blog 5\n",
			file: siteFile("shop-prod", "x.example.net"), steps: []vetStep{
				{dns: map[string]string{"x.example.net": shopID}, held: []string{"blog 2"}},
			},
			want: `--- 1
asks dns x.example.net
asks containers
devopsy: x.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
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
asks containers
devopsy: x.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
exit 0
claims:
  shop.example.net blog ` + blogID + ` waiting from news ` + newsID + ` <=7
  x.example.net shop ` + shopID + `
`},
		{name: "a vet killed between its two writes", claims: host + " shop " + shopID + " waiting from blog " + blogID + "\n", counters: "blog 2\n", file: shopFile, steps: []vetStep{
			{},
		},
			want: `--- 1
bump blog 2
again
exit 3
(the door runs it again)
asks containers
exit 0
claims:
  shop.example.net shop ` + shopID + `
`},
		// The door's rerun never asks for another: a domain still waiting
		// on a bump the door has yet to make is refused for now, saying why.
		{name: "the door's rerun, a bump still to come", claims: host + " shop " + shopID + " waiting from blog " + blogID + "\n", counters: "blog 2\n", file: shopFile, steps: []vetStep{
			{rerun: true},
		},
			want: `--- 1
devopsy: error: shop.example.net cannot go live here yet: project blog is in the middle of a command begun before the domain became this project's
bump blog 2
exit 3
claims:
  shop.example.net shop ` + shopID + ` waiting from blog ` + blogID + ` <=2
`},
		{name: "a counter of 18 digits, as the door writes one", claims: host + " shop " + shopID + " waiting from blog " + blogID + "\n", counters: "blog 999999999999999998\n", file: shopFile, steps: []vetStep{
			{},
		},
			want: `--- 1
bump blog 999999999999999998
again
exit 3
(the door runs it again)
asks containers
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
devopsy: error: shop.example.net is not verified as this project's yet
problems 1
exit 1
claims:
  shop.example.net shop 0000000000000001 from blog 0000000000000002 <=1
--- 2
asks dns shop.example.net
asks containers
devopsy: shop.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
exit 0
claims:
  shop.example.net shop ` + shopID + `
`},
		{name: "a tombstone's bump in a refusal of the project's, which asks no rerun", claims: "t.example.net - - from blog " + blogID + " <=2\n", counters: "blog 2\n",
			file: siteFile("shop-prod", "a.example.net", "b.example.net"), steps: []vetStep{
				{dns: map[string]string{"a.example.net": shopID}},
			},
			want: `--- 1
asks dns a.example.net b.example.net
asks containers
devopsy: a.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
devopsy: error: b.example.net is not verified as this project's yet
bump blog 2
problems 1
exit 1
claims:
  a.example.net shop ` + shopID + `
  t.example.net - - from blog ` + blogID + ` <=2
`},
		// A counter that cannot be read is the admin's, said in the vet's
		// words alone, the tool's as their detail.
		{name: "a counter that cannot be read", claims: host + " blog " + blogID + "\n", counters: "blog unreadable\n", file: shopFile, steps: []vetStep{
			{dns: map[string]string{host: shopID}},
		},
			want: `--- 1
asks dns shop.example.net
devopsy: error: this server's check of the project's Traefik labels cannot read gens/blog/counter
exit 2
claims:
  shop.example.net shop ` + shopID + ` waiting passed blog ` + blogID + ` from blog ` + blogID + `
`},
		{name: "a container gone between the listing and its inspect", claims: host + " shop " + shopID + " waiting\n", file: shopFile, steps: []vetStep{
			{containers: []vetBox{box("blog", "blog-prod", "running", "blog.example.net")}, dockerFails: map[string]string{"inspect": "Error response from daemon: No such container: c2\n"}},
		},
			want: `--- 1
asks containers
exit 0
claims:
  shop.example.net shop ` + shopID + `
`},
		{name: "the door's containers unreadable, docker saying nothing", claims: host + " shop " + shopID + " waiting\n", file: shopFile, steps: []vetStep{
			{containers: []vetBox{box("blog", "blog-prod", "running", "blog.example.net")}, dockerFails: map[string]string{"inspect": ""}},
		},
			want: `--- 1
asks containers
devopsy: error: this server's check of the project's Traefik labels could not read this server's containers
exit 2
claims:
  shop.example.net shop ` + shopID + ` waiting
`},
		{name: "DNS failing", file: siteFile("shop-prod", "a.example.net", "b.example.net"), steps: []vetStep{
			{dns: map[string]string{"a.example.net": "timeout", "b.example.net": "servfail"}},
		},
			want: `--- 1
asks dns a.example.net b.example.net
devopsy: error: a.example.net could not be verified for now: the server's DNS lookup failed
devopsy: error: b.example.net could not be verified for now: its DNS failed
exit 3
claims:
`},
		{name: "another project's container the label-shape check fails", claims: host + " shop " + shopID + " waiting\n", file: shopFile, steps: []vetStep{
			{containers: []vetBox{{user: "devopsy-blog", compose: "blog-prod", name: "blog-prod-web-1", state: "running",
				labels: map[string]any{"traefik.enable": "true", "traefik.http.services.blog-prod_web.loadbalancer.server.url": "http://203.0.113.10/"}}}},
		},
			want: `--- 1
asks containers
devopsy: error: shop.example.net cannot be verified for now: the server's admin has to look at another project's containers first
exit 2
claims:
  shop.example.net shop ` + shopID + ` waiting
`},
		{name: "another project's container with no Traefik label but a key that is not ASCII, serving no host", claims: host + " shop " + shopID + " waiting\n", file: shopFile, steps: []vetStep{
			{containers: []vetBox{{user: "devopsy-blog", compose: "blog-prod", name: "blog-prod-app-1", state: "running",
				labels: map[string]any{"org.example.caf\u00e9": "x"}}}},
		},
			want: `--- 1
asks containers
exit 0
claims:
  shop.example.net shop ` + shopID + `
`},
		{name: "two projects swapping hosts", claims: "a.example.net shop " + shopID + " waiting\nb.example.net blog " + blogID + " waiting\n",
			file: siteFile("shop-prod", "a.example.net"), steps: []vetStep{
				{containers: []vetBox{box("blog", "blog-prod", "running", "a.example.net"), box("shop", "shop-prod", "running", "b.example.net")}},
			},
			want: `--- 1
asks containers
devopsy: error: a.example.net and b.example.net are changing hands between this project and project blog, and each waits for the other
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
[ ! -e "/answers/$n.sleep" ] || sleep "$(cat "/answers/$n.sleep")"
if [ -e "/answers/$n" ]; then cat "/answers/$n"; else printf '{"Status":3}'; fi
`

// vetStub builds the curl image's stub (stubCurl) on h as image, with
// answers (host: the TXT value, an exit as "rc <n>", a wait as "sleep
// <seconds>" before no record, or the resolver's status as "status <n>"),
// and names it to the vet of the project in dir.
func vetStub(h host, dir, image string, answers map[string]string) {
	h.t.Helper()
	var files []string
	for host, a := range answers {
		if rc, ok := strings.CutPrefix(a, "rc "); ok {
			files = append(files, "_devopsy."+host+".rc", rc)
		} else if s, ok := strings.CutPrefix(a, "sleep "); ok {
			files = append(files, "_devopsy."+host+".sleep", s)
		} else if st, ok := strings.CutPrefix(a, "status "); ok {
			files = append(files, "_devopsy."+host, `{"Status":`+st+`}`)
		} else {
			files = append(files, "_devopsy."+host, fmt.Sprintf(`{"Status":0,"Answer":[{"name":"_devopsy.%s.","type":16,"TTL":300,"data":"\"%s\""}]}`, host, a))
		}
	}
	h.sh(dir, nil, `image=$1 && d=$(mktemp -d) && mkdir "$d/answers" && printf '%s' "$2" >"$d/curl" && chmod 755 "$d/curl" && shift 2 &&
		while [ $# -ge 2 ]; do printf '%s' "$2" >"$d/answers/$1"; shift 2; done &&
		printf 'FROM busybox:1.37\nCOPY curl /usr/local/bin/curl\nCOPY answers /answers\n' >"$d/Dockerfile" &&
		docker build -q -t "$image" "$d" >/dev/null && rm -rf "$d" && echo "$image" >.devopsy/mnt/vet/curl-image`,
		append([]string{image, stubCurl}, files...)...)
}

// slowLookup is a vet of project shop on a host of its own whose DNS
// lookup never ends by itself, its one host answered by a stub's curl
// that sleeps and takes no --max-time, as a container that starts late
// or a curl that hangs would: the project's directory, the door's
// environment, the file serving that host, its service's environment
// holding a secret of the project's, and the stub's image, named for the
// test. At its end, a container of that image still running is a lookup
// that outlived its vet, said as the test's failure, then removed.
func slowLookup(t *testing.T, name string) (h host, dir string, env map[string]string, file, image string) {
	t.Helper()
	h, dir = project(t, name, map[string]string{"PROXY_BASE_DOMAIN": "vm1.example.com"})
	h.sh(dir, nil, `devopsy t vet_settings`)
	door := "/home/devopsy/" + name + "door"
	h.sh("/", nil, `rm -rf "$1" && mkdir -p "$1/generations" && printf '%s\n' "$2" >"$1/live-users"`, door, "devopsy-shop shop "+shopID)
	image = "vet-doh-stub:" + name
	t.Cleanup(func() {
		if left, _ := docker("exec", h.name, "docker", "ps", "-q", "--filter", "ancestor="+image); left != "" {
			t.Errorf("a DNS lookup's container outlived its vet: %s", left)
		}
		_, _ = docker("exec", h.name, "sh", "-c", `docker rm -f $(docker ps -aq --filter ancestor="$1") >/dev/null 2>&1; docker image rm -f "$1" >/dev/null 2>&1; true`, "sh", image)
	})
	const slow = "slow.example.net"
	vetStub(h, dir, image, map[string]string{slow: "sleep 600"})
	f := siteFile("shop-prod", slow)
	f["services"].(map[string]any)["web"].(map[string]any)["environment"] = map[string]any{"APP_SECRET": "s3cret-of-shop"}
	data, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	env = map[string]string{"DEVOPSY_DOOR_PROJECT": "shop", "DEVOPSY_DOOR_PROJECT_ID": shopID, "DEVOPSY_DOOR_JOINABLE": "traefik",
		"DEVOPSY_DOOR_USERS": door + "/live-users", "DEVOPSY_DOOR_GENERATIONS": door + "/generations"}
	return h, dir, env, string(data), image
}

// A vet the door ends in the middle of its DNS lookup, its one long
// stretch, at its bound or when a release is cancelled: the door sends
// its process group SIGTERM, then SIGKILL a second later to what is
// left. On the SIGTERM the vet's own shell is gone within that second,
// its EXIT trap having removed its temporary directory, and the
// lookup's docker run and container end within two seconds more. Killed outright, it leaves nothing of the
// project's environment on disk all the same, its directory holding no
// more of the file than vet.jq reads, and the lookup's timeout and
// docker run, in its group, end with it; the container, which a SIGKILL
// of the group never reaches, runs on to its own deadline, removed here.
func TestVetKilled(t *testing.T) {
	h, dir, env, file, image := slowLookup(t, "vetkilled")
	// The vet in a process group of its own, as the door runs it, its
	// TMPDIR $T, once its lookup's container runs; 64 and up for a
	// vet that never got there.
	const started = `T=$(mktemp -d)
cat >"$T.in"
TMPDIR=$T setsid .devopsy/lib/vet <"$T.in" >/dev/null 2>"$T.err" &
p=$!
i=0
until [ -n "$(docker ps -q --filter ancestor="$1")" ]; do i=$((i + 1)); [ "$i" -lt 400 ] || { cat "$T.err" >&2; exit 64; }; sleep 0.05; done
`
	// Ended as the door ends it. Its exit: 1 when the vet's own shell
	// outlived the door's second, 2 when its temporary directory stayed
	// once the shell was gone, 4 when the lookup's processes (timeout,
	// docker run) or its container still ran two seconds on, added up.
	// The second bounds only what the vet does itself; the lookup's
	// processes wait on Docker tearing the container down, and get the
	// container's bound. A process ended stays a zombie until it is
	// waited for.
	out, said, code := h.run(dir, env, file, started+`kill -TERM "-$p" || exit 65
rc=0
i=0
while ps -o stat= -p "$p" | grep -qv '^Z'; do i=$((i + 1)); [ "$i" -lt 20 ] || { rc=1; break; }; sleep 0.05; done
[ -z "$(ls -A "$T")" ] || rc=$((rc + 2))
i=0
while ps -eo pgid=,stat= | awk -v g="$p" '$1 == g && $2 !~ /^Z/ { n++ } END { exit !n }' || [ -n "$(docker ps -q --filter ancestor="$1")" ]; do
  i=$((i + 1)); [ "$i" -lt 40 ] || { rc=$((rc + 4)); break; }; sleep 0.05
done
kill -9 "-$p" 2>/dev/null
wait "$p" 2>/dev/null
rm -f "$T.in" "$T.err"
rm -rf "$T"
exit "$rc"`, image)
	if code >= 64 || code < 0 {
		t.Fatalf("the vet was not ended in its DNS lookup (exit %d): %s%s", code, out, said)
	}
	if code&1 != 0 {
		t.Errorf("a vet sent SIGTERM in its DNS lookup still ran a second later, when the door sends SIGKILL")
	}
	if code&2 != 0 {
		t.Errorf("a vet ended in its DNS lookup left its temporary directory: its EXIT trap did not run")
	}
	if code&4 != 0 {
		t.Errorf("a vet ended in its DNS lookup left the lookup's docker run or its container running two seconds on")
	}

	// Killed outright. Its exit: 1 when the project's environment is on
	// disk, 2 when the lookup's docker run still ran 10 seconds on, added
	// up.
	out, said, code = h.run(dir, env, file, started+`kill -9 "-$p" || exit 65
wait "$p" 2>/dev/null
rm -f "$T.in" "$T.err"
rc=0
grep -rl s3cret-of-shop "$T" && rc=1
rm -rf "$T"
i=0
while pgrep -f 'docker run --rm --pull neve[r]' >/dev/null; do i=$((i + 1)); [ "$i" -lt 100 ] || { pgrep -af 'docker run --rm --pull neve[r]'; rc=$((rc + 2)); break; }; sleep 0.1; done
docker rm -f $(docker ps -q --filter ancestor="$1") >/dev/null 2>&1
exit "$rc"`, image)
	if code >= 64 || code < 0 {
		t.Fatalf("the vet was not killed in its DNS lookup (exit %d): %s%s", code, out, said)
	}
	if code&1 != 0 {
		t.Errorf("a vet killed by its process group left the project's environment on disk: %s%s", out, said)
	}
	if code&2 != 0 {
		t.Errorf("a vet killed by its process group left its DNS lookup running: %s%s", out, said)
	}
}

// A DNS lookup past its own deadline (timeout's, dnswait + 20 seconds)
// is one that timed out: each of its hosts timed out, the refusal one of
// the moment, and no container of the lookup's left running.
func TestVetLookupDeadline(t *testing.T) {
	h, dir, env, file, image := slowLookup(t, "vetdeadline")
	out, said, code := h.run(dir, env, file, `.devopsy/lib/vet`)
	if first, _, _ := strings.Cut(said, "\n"); code != 3 || out != "" ||
		first != "devopsy: error: slow.example.net could not be verified for now: the server's DNS lookup failed" {
		t.Errorf("a lookup past its deadline: exit %d, stdout %q, stderr:\n%s\nwant exit 3, the lookup failed for now", code, out, said)
	}
	if left, _ := docker("exec", h.name, "docker", "ps", "-q", "--filter", "ancestor="+image); left != "" {
		t.Errorf("a lookup past its deadline left its container running: %s", left)
	}
}

// doorRun is the door's part around a vet, as devopsy's door does it:
// the file on stdin, given to each run of the vet ($1); after each run,
// its bump lines honoured for live projects, the counter under
// DEVOPSY_DOOR_GENERATIONS made greater than the line's number; and the
// vet run once more, with DEVOPSY_DOOR_RERUN=1, when it printed an again
// line, whatever its exit, with only bump, again and problems lines on
// stdout, an again in that rerun asking nothing more. The last run's
// stdout and exit, and in DOOR_LOG, when set, each run's stdout and exit
// as it ends. DOOR_RERUN set makes the first run that rerun.
const doorRun = `f=$(mktemp)
cat >"$f"
rerun=false
[ -z "${DOOR_RERUN:-}" ] || rerun=true
while :; do
  rc=0
  if [ "$rerun" = true ]; then
    DEVOPSY_DOOR_RERUN=1 "$1" <"$f" >"$f.out" || rc=$?
  else
    "$1" <"$f" >"$f.out" || rc=$?
  fi
  [ -z "${DOOR_LOG:-}" ] || { cat "$f.out"; echo "exit $rc"; } >>"$DOOR_LOG"
  again=false
  broken=false
  while read -r w p n; do
    case $w in
      bump)
        grep -q "^[^ ]* $p " "$DEVOPSY_DOOR_USERS" || continue
        d=$DEVOPSY_DOOR_GENERATIONS/$p
        mkdir -p "$d"
        c=$(cat "$d/counter" 2>/dev/null || echo 0)
        [ "$c" -gt "$n" ] || echo $((n + 1)) >"$d/counter"
        ;;
      again) again=true ;;
      problems) ;;
      *) broken=true ;;
    esac
  done <"$f.out"
  [ "$again" = true ] && [ "$rerun" = false ] && [ "$broken" = false ] || break
  rerun=true
  echo "(the door runs it again)" >&2
done
cat "$f.out"
rm -f "$f" "$f.out"
exit "$rc"
`

// lib/vet's custom domains as the door runs it, through a real devopsy,
// flock and Docker, the TXT records answered by a stub of the curl image:
// a first claim, a move whose old holder's start is in flight, then whose
// containers serve the host, the bump and the rerun; what is for now (DNS
// that fails, the lock busy) and what is the admin's (the image gone, a
// list of users without the project, a container of a user the list
// leaves out, another project's container the label-shape check fails);
// the listing of domains claims and check's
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
	stub := func(answers map[string]string) { vetStub(h, dir, "vet-doh-stub:1", answers) }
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
		out, got, c := h.run(dir, env, stdin, doorRun, ".devopsy/lib/vet")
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
	vet("the move, shop's start in flight", blog, file("blog-prod", host), 3, "", `devopsy: `+host+` is now this project's, taken over from project shop
(the door runs it again)
devopsy: error: `+host+` cannot go live here yet: project shop is in the middle of a command begun before the domain became this project's
devopsy: | `+host+` is verified as this project's, and nothing has to change for it in this project
devopsy: | try again once that command has ended, usually within minutes: trying again does no harm
devopsy: | if it never ends, the server's admin can end it
`)
	claims(host + " blog " + blogID + " waiting passed shop " + shopID + " from shop " + shopID + " <=0\n")
	if got := h.sh("/", nil, `cat "$1/generations/shop/counter"`, door); got != "1\n" {
		t.Errorf("shop's counter after the bump: %q", got)
	}
	vet("shop's own start, after the move", shop, file("shop-prod", host), 1, "problems 1\n", "")
	h.sh("/", nil, `pkill -f 'sleep 600[1]'; for i in $(seq 100); do pgrep -f 'sleep 600[1]' >/dev/null || exit 0; sleep 0.1; done; exit 1`)
	vet("the move, shop's container", blog, file("blog-prod", host), 3, "", `devopsy: error: `+host+` cannot go live here yet: project shop's containers are still set to serve it
devopsy: | shop-prod: vd-shop-web (running)
devopsy: | `+host+` is verified as this project's, and nothing has to change for it in this project
devopsy: | until then `+host+` keeps answering from shop's site, and this environment runs as before
devopsy: | it goes live here the first time after shop has released without `+host+`: trying again does no harm
devopsy: | if shop never does, the server's admin can take those containers down
devopsy: | to fix it:
devopsy: | to release this environment meanwhile, remove `+host+` from it (PROXY_DOMAINS in a devopsy template, else the router's rule)
`)
	claims(host + " blog " + blogID + " waiting passed shop " + shopID + "\n")
	h.sh("/", nil, `docker rm -f vd-shop-web >/dev/null`)
	vet("the move done", blog, file("blog-prod", host), 0, "", "")
	claims(host + " blog " + blogID + "\n")

	// For now: DNS that fails, the server's or the domain's, the lock held
	// past its wait.
	stub(map[string]string{"slow.example.net": "rc 28", "bad.example.net": "status 2", "new.example.net": shopID, "stray.example.net": shopID})
	vet("DNS failing", shop, file("shop-prod", "slow.example.net"), 3, "", `devopsy: error: slow.example.net could not be verified for now: the server's DNS lookup failed
devopsy: | it asked for the TXT record at _devopsy.slow.example.net and got no answer (timed out after 20 seconds)
devopsy: | this says nothing about the record or the project: try again in a few minutes, which does no harm
devopsy: | if it keeps failing, tell the server's admin that this server cannot reach its DNS resolver (1.1.1.1)
`)
	vet("the domain's DNS failing", shop, file("shop-prod", "bad.example.net"), 3, "", `devopsy: error: bad.example.net could not be verified for now: its DNS failed
devopsy: | the server asked for the TXT record at _devopsy.bad.example.net, and the domain's DNS answered with an error (SERVFAIL)
devopsy: | this is about the domain's DNS, not this project or this server: try again in a few minutes, which does no harm
devopsy: | if it keeps failing, whoever manages the domain's DNS can look into it
devopsy: | to see what the domain's DNS answers, its status in the header:
devopsy: | $ dig TXT _devopsy.bad.example.net @1.1.1.1
`)
	if out, err := docker("exec", "-d", "-u", "devopsy", "-w", dir, h.name, "flock", ".devopsy/mnt/claims.lock", "sleep", "6001"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	h.sh("/", nil, `for i in $(seq 100); do pgrep -f 'sleep 600[1]' >/dev/null && exit 0; sleep 0.1; done; exit 1`)
	vet("the lock busy", shop, file("shop-prod", "new.example.net"), 3, "", `devopsy: waiting for this server's check of other projects' domains, 10 seconds at most
devopsy: error: this server's check of domains is busy for now with other projects' work, and did not get its turn in 10 seconds
devopsy: | this says nothing about this project: try again in a minute, which does no harm
`)
	h.sh("/", nil, `pkill -f 'sleep 600[1]'; for i in $(seq 100); do pgrep -f 'sleep 600[1]' >/dev/null || exit 0; sleep 0.1; done; exit 1`)

	// The admin's: the image gone, a list of users without the project,
	// another project's container whose labels fail the check.
	h.sh(dir, nil, `echo vet-doh-stub:gone >.devopsy/mnt/vet/curl-image`)
	vet("the image gone", shop, file("shop-prod", "new.example.net"), 2, "", "")
	h.sh(dir, nil, `echo vet-doh-stub:1 >.devopsy/mnt/vet/curl-image`)
	vet("no line for the project", env("other", "fedcba9876543210"), file("other-prod", "new.example.net"), 2, "", "")
	// A container of a user the list of project users leaves out (one
	// removed with its containers left, or made before project ids) is the
	// admin's to end, and the domain waits on it until it is gone.
	container("vd-gone-web", "devopsy-gone", "gone-prod", "traefik.enable=true", "traefik.http.routers.gone-prod_web.rule=Host(`stray.example.net`)",
		"traefik.http.services.gone-prod_web.loadbalancer.server.port=80")
	vet("a container of no project user's", shop, file("shop-prod", "stray.example.net"), 2, "", `devopsy: stray.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
devopsy: error: stray.example.net cannot be verified for now: the server's admin has to look at another project's containers first
devopsy: | this says nothing about the domain or this project
`)
	h.sh("/", nil, `docker rm -f vd-gone-web >/dev/null`)
	vet("that container gone", shop, file("shop-prod", "stray.example.net"), 0, "", "")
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
  stray.example.net  shop `+shopID+`
    served by devopsy-news  news-prod  vd-news-web (running) (its labels fail the check)
project users' containers whose Traefik labels lib/vet does not take, each held as serving every custom domain:
  devopsy-news  news-prod  vd-news-web (running)
`; got != want {
		t.Errorf("domains claims:\n%s\nwant:\n%s", got, want)
	}

	// domains grant: the project's id from devopsy's, the domain served
	// with no lookup, the listing, then a block,
	// an unblock and a revoke, which takes the project's claim too.
	stub(nil)
	h.sh("/", nil, `mkdir -p ~/.config/devopsy/door/ids && echo "$1" >~/.config/devopsy/door/ids/devopsy-shop`, shopID)
	t.Cleanup(func() { h.sh("/", nil, `rm -f ~/.config/devopsy/door/ids/devopsy-shop`) })
	h.sh("/", nil, `docker rm -f vd-news-web >/dev/null`)
	const granted = "granted.example.net"
	h.sh(dir, nil, `devopsy domains grant "$1" shop`, granted)
	if got := h.sh(dir, nil, `cat .devopsy/mnt/grants; stat -c %a .devopsy/mnt/grants`); got != granted+" shop "+shopID+"\n600\n" {
		t.Errorf("mnt/grants: %s", got)
	}
	vet("a granted domain", shop, file("shop-prod", granted), 0, "", "devopsy: "+granted+" is this project's, as this server's admin granted it\n")
	vet("a domain granted to another project", blog, file("blog-prod", granted), 1, "problems 1\n", `devopsy: error: `+granted+` is not this project's to serve on this server
devopsy: | service web, label traefik.http.routers.blog-prod_web.rule
devopsy: | this server's admin decides which project serves it, whatever its DNS record says
devopsy: | a site that already serves it keeps running, but nothing of this environment starts again with it: no release, no rollback
devopsy: | to fix it, do one of these:
devopsy: | 1. remove `+granted+` from this environment (PROXY_DOMAINS in a devopsy template, else the label's rule) and release
devopsy: | 2. if the domain is this project's, ask the server's admin to grant it to project blog
`)
	if out := h.sh(dir, nil, `devopsy domains claims`); !strings.HasSuffix(out, "(mnt/grants):\n  "+granted+"  shop "+shopID+"\n") {
		t.Errorf("domains claims:\n%s", out)
	}
	// What the admin can run next is offered as a command to copy, without an
	// address, which devopsy's --say adds; a project user is offered none.
	offers := func(said string, cmds ...string) {
		t.Helper()
		var got []string
		for _, l := range strings.Split(said, "\n") {
			if _, c, ok := strings.Cut(l, "$ devopsy "); ok {
				got = append(got, c)
			}
		}
		if strings.Join(got, "\n") != strings.Join(cmds, "\n") {
			t.Errorf("offered %q, want %q:\n%s", got, cmds, said)
		}
	}
	_, said, code := h.run(dir, nil, "", `devopsy domains block "$1"`, granted)
	if code != 0 {
		t.Fatalf("domains block: exit %d: %s", code, said)
	}
	// The block drops the grant: it says so, and offers it again by its project.
	offers(said, "domains unblock "+granted, "domains grant "+granted+" shop")
	if !strings.Contains(said, "devopsy: | its grant to project shop is removed\n") {
		t.Errorf("a block of a granted domain does not say the grant is gone:\n%s", said)
	}
	if _, said, _ = h.run(dir, nil, "", `devopsy domains block "$1"`, granted); strings.Contains(said, "grant to project") {
		t.Errorf("a block of a blocked domain says a grant is gone:\n%s", said)
	}
	offers(said, "domains unblock "+granted, "domains grant "+granted+" {project}")
	vet("a blocked domain", shop, file("shop-prod", granted), 1, "problems 1\n", "")
	refused := func(args ...string) string {
		t.Helper()
		_, said, code := h.run(dir, nil, "", `devopsy domains "$@"`, args...)
		if code != 1 {
			t.Errorf("domains %q: exit %d: %s", args, code, said)
		}
		return said
	}
	offers(refused("revoke", granted), "domains unblock "+granted)
	h.sh(dir, nil, `devopsy domains unblock "$1"`, granted)
	vet("a domain unblocked, the project's still", shop, file("shop-prod", granted), 0, "", "")
	refused("unblock", granted)
	refused("revoke", granted)
	h.sh(dir, nil, `devopsy domains grant "$1" shop`, granted)
	offers(refused("unblock", granted), "domains revoke "+granted)
	h.sh(dir, nil, `devopsy domains revoke "$1"`, granted)
	if got := h.sh(dir, nil, `grep "^$1 " .devopsy/mnt/claims`, granted); got != granted+" - - from shop "+shopID+"\n" {
		t.Errorf("mnt/claims after a revoke: %s", got)
	}
	if _, said, code := h.run(dir, nil, "", `devopsy domains claims`); code != 0 {
		t.Errorf("domains claims after a revoke: exit %d: %s", code, said)
	}
	vet("a domain revoked, with no TXT record", shop, file("shop-prod", granted), 1, "problems 1\n", "")
	for _, args := range [][]string{{granted}, {granted, "nobody"}, {granted, "../shop"}, {granted, "--none"}, {"*.example.net", "shop"}, {"x.vm1.example.com", "shop"}} {
		if _, said, code := h.run(dir, nil, "", `devopsy domains grant "$@"`, args...); code == 0 {
			t.Errorf("domains grant %q passed: %s", args, said)
		}
	}
	for _, args := range [][]string{{"block"}, {"block", "*.example.net"}, {"block", granted, "shop"}, {"unblock"}, {"revoke"}, {"revoke", granted, "shop"}} {
		if _, said, code := h.run(dir, nil, "", `devopsy domains "$@"`, args...); code == 0 {
			t.Errorf("domains %q passed: %s", args, said)
		}
	}
	if got := h.sh(dir, nil, `cat .devopsy/mnt/grants`); got != "" {
		t.Errorf("mnt/grants after a revoke and the refusals: %s", got)
	}
	container("vd-news-web", "devopsy-news", "news-prod", "traefik.enable=true", "traefik.http.services.news-prod_web.loadbalancer.server.url=http://203.0.113.10/")
	if out, err := docker("exec", h.name, "groupadd", "devopsy-projects"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if out := h.sh(dir, nil, `devopsy check 2>&1`); !strings.Contains(out, "check: warning: these project users' containers have Traefik labels lib/vet does not take") ||
		!strings.Contains(out, "\n  devopsy-news  news-prod  vd-news-web (running)\n") {
		t.Errorf("check:\n%s", out)
	}
}
