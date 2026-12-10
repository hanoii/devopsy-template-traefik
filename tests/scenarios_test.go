//go:build e2e

package tests

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// proxy is the Traefik of each server host, deployed by the first test
// that takes the host as a server's is: `devopsy deploy` in its project,
// compose project traefik, its ports the host's 80, 443 and
// 127.0.0.1:8080.
const proxy = "/home/devopsy/traefik"

var (
	deployedMu sync.Mutex
	deployed   = map[string]error{}
)

// traefik takes a server host, its Traefik deployed: a scenario's first
// call.
func traefik(t *testing.T) host {
	t.Helper()
	h := take(t, servers)
	deployedMu.Lock()
	err, ok := deployed[h.name]
	deployedMu.Unlock()
	if !ok {
		if _, err = newProject(h.name, "traefik", nil); err == nil {
			if out, derr := h.shErr(proxy, nil, "devopsy deploy"); derr != nil {
				err = fmt.Errorf("devopsy deploy on %s: %v\n%s", h.name, derr, out)
			}
		}
		deployedMu.Lock()
		deployed[h.name] = err
		deployedMu.Unlock()
		if err == nil {
			// Its router is the last thing deploy writes (api_access),
			// read by Traefik a moment after deploy returns.
			h.routed("devopsy-api@file")
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// site runs a container routed through h's Traefik for hostname (a
// Host() rule, or the rule itself when it has a parenthesis), on the
// traefik network, with labels added under traefik.http. (<name> its
// name); removed when the test ends. image runs args, or traefik/whoami
// without.
func (h host) site(name, hostname string, labels []string, image string, args ...string) {
	h.t.Helper()
	rule := fmt.Sprintf("Host(`%s`)", hostname)
	if strings.Contains(hostname, "(") {
		rule = hostname
	}
	cmd := []string{"docker", "run", "-d", "--name", name, "--network", "traefik", "-l", "traefik.enable=true",
		"-l", fmt.Sprintf("traefik.http.routers.%s.rule=%s", name, rule)}
	for _, l := range labels {
		cmd = append(cmd, "-l", fmt.Sprintf("traefik.http.%s", strings.ReplaceAll(l, "<name>", name)))
	}
	if image == "" {
		image = "traefik/whoami:v1.11"
	}
	cmd = append(append(cmd, image), args...)
	h.sh("/", nil, `"$@" >/dev/null`, cmd...)
	h.t.Cleanup(func() { _, _ = h.shErr("/", nil, `docker rm -f "$1" >/dev/null`, name) })
	h.routed(name + "@docker")
}

// waitFor polls cond until it holds, for what Traefik or attach does a moment
// after what it reacts to.
func (h host) waitFor(what string, cond func() bool) {
	h.t.Helper()
	for end := time.Now().Add(30 * time.Second); !cond(); time.Sleep(250 * time.Millisecond) {
		if time.Now().After(end) {
			h.t.Fatalf("never: %s", what)
		}
	}
}

// routed waits for router to be in Traefik's API (it reads the
// containers a moment after they start), or one of the copies Traefik
// makes of it per entrypoint, <entrypoint>-<router>, when its entrypoints
// have middlewares of their own.
func (h host) routed(router string) {
	h.t.Helper()
	h.waitFor("router "+router+" in Traefik's API", func() bool {
		var routers []struct{ Name, Status string }
		// The API may not answer yet: deploy opens it to the host once
		// Traefik runs (api_access).
		out, err := h.shErr("/", nil, `curl -sf "http://127.0.0.1:8080/api/http/routers?per_page=1000"`)
		if err != nil || json.Unmarshal([]byte(out), &routers) != nil {
			return false
		}
		for _, r := range routers {
			if named(r.Name, router) {
				return true
			}
		}
		return false
	})
}

// front adds a proxy for the traefik network's subnet, so a container
// there is the proxy in front, and removes it when the test ends.
func (h host) front(name, header string) {
	h.t.Helper()
	subnet := strings.TrimSpace(h.sh("/", nil, `docker network inspect -f '{{range .IPAM.Config}}{{.Subnet}}{{end}}' traefik`))
	h.sh(proxy, nil, `devopsy proxies add "$1" "$2" "$3"`, name, header, subnet)
	h.t.Cleanup(func() {
		_, _ = h.shErr(proxy, nil, `devopsy proxies | grep -q "^$1[[:space:]]" && devopsy proxies remove "$1"`, name)
	})
}

// named: name is Traefik's for router, or for one of its copies per
// entrypoint, <entrypoint>-<router>, which Traefik makes when the router's
// entrypoints have middlewares of their own.
func named(name, router string) bool {
	for _, ep := range []string{"", "web-", "websecure-", "tunnel-", "private-"} {
		if name == ep+router {
			return true
		}
	}
	return false
}

// entrypoints: those of router and of its copies per entrypoint (routed),
// sorted.
func (h host) entrypoints(router string) []string {
	h.t.Helper()
	var routers []struct {
		Name        string
		EntryPoints []string
	}
	if err := json.Unmarshal([]byte(h.api("/api/http/routers?per_page=1000")), &routers); err != nil {
		h.t.Fatal(err)
	}
	var eps []string
	for _, r := range routers {
		if named(r.Name, router) {
			eps = append(eps, r.EntryPoints...)
		}
	}
	sort.Strings(eps)
	return eps
}

// unrouted waits for router and its copies per entrypoint (routed) to
// leave Traefik's API (a container stopped).
func (h host) unrouted(router string) {
	h.t.Helper()
	h.waitFor("router "+router+" out of Traefik's API", func() bool {
		out, err := h.shErr("/", nil, `curl -sf "http://127.0.0.1:8080/api/http/routers?per_page=1000"`)
		var routers []struct{ Name string }
		if err != nil || json.Unmarshal([]byte(out), &routers) != nil {
			return false
		}
		for _, r := range routers {
			if named(r.Name, router) {
				return false
			}
		}
		return true
	})
}

// api is Traefik's API at path, from the host.
func (h host) api(path string) string {
	h.t.Helper()
	return h.sh("/", nil, `curl -sf "http://127.0.0.1:8080$1"`, path)
}

// request is one visitor's request to url on the host's ports, host
// resolved to the host itself: the code, its time and Location, with
// curl's extra arguments.
type answer struct {
	Code     int
	Time     float64
	Location string
}

func (h host) request(url string, extra ...string) answer {
	h.t.Helper()
	host := regexp.MustCompile(`^https?://([^/:]+)`).FindStringSubmatch(url)[1]
	out := h.sh("/", nil, `url=$1 host=$2; shift 2
		curl -sk -o /dev/null --max-time 120 --resolve "$host:443:127.0.0.1" --resolve "$host:80:127.0.0.1" \
			-w '%{http_code} %{time_total} %{redirect_url}' "$@" "$url"`, append([]string{url, host}, extra...)...)
	return parseAnswer(out)
}

func parseAnswer(line string) answer {
	var a answer
	fmt.Sscan(line, &a.Code, &a.Time, &a.Location)
	return a
}

// during makes a visitor's request to url every 0.2 s, from a second
// before action (a shell script on the server host) until a second after
// it, and returns their answers.
func (h host) during(url, action string) []answer {
	h.t.Helper()
	host := regexp.MustCompile(`^https?://([^/:]+)`).FindStringSubmatch(url)[1]
	out := h.sh("/", nil, `url=$1 host=$2 action=$3
		out=$(mktemp) stop=$(mktemp -u)
		(while [ ! -e "$stop" ]; do
			curl -sk -o /dev/null --max-time 120 --resolve "$host:443:127.0.0.1" 				-w '%{http_code} %{time_total} %{redirect_url}
' "$url" >>"$out" &
			sleep 0.2
		done; wait) &
		loop=$!
		sleep 1
		sh -c "$action" >/dev/null 2>&1
		sleep 1
		touch "$stop"
		wait "$loop"
		cat "$out"`, url, host, action)
	var answers []answer
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		answers = append(answers, parseAnswer(line))
	}
	return answers
}

// heldThrough fails unless every answer is the site's 200 or the hold's
// 307 to url, and some were held.
func heldThrough(t *testing.T, url string, answers []answer) {
	t.Helper()
	held := 0
	for _, a := range answers {
		switch {
		case a.Code == 307 && a.Location == url:
			held++
		case a.Code != 200:
			t.Errorf("%+v", a)
		}
	}
	if held == 0 {
		t.Errorf("none held of %d", len(answers))
	}
}

// Traefik as deploy leaves it: every service healthy, every router and
// middleware enabled (the hold's YAML among them, as Traefik reads it),
// no error in its log but ACME's (no certificate can be issued here),
// http redirected, a site routed.
func TestStart(t *testing.T) {
	h := traefik(t)
	h.site("start", "start.example.com", nil, "")

	// Every file deploy wrote is a link Traefik lists, never renamed over (write_dynamic).
	if out := h.sh(proxy, nil, `find .devopsy/mnt/dynamic -name '*.yaml' ! -type l`); out != "" {
		t.Errorf("not written by write_dynamic: %s", out)
	}
	ps := h.sh(proxy, nil, `docker ps --filter label=com.docker.compose.project=traefik --format '{{.Names}} {{.Status}}'`)
	for _, line := range strings.Split(strings.TrimSpace(ps), "\n") {
		if !strings.Contains(line, "(healthy)") {
			t.Errorf("not healthy: %s", line)
		}
	}
	for _, kind := range []string{"routers", "middlewares", "services"} {
		var items []struct{ Name, Status string }
		if err := json.Unmarshal([]byte(h.api("/api/http/"+kind+"?per_page=1000")), &items); err != nil {
			t.Fatal(err)
		}
		names := map[string]bool{}
		for _, it := range items {
			names[it.Name] = true
			if it.Status != "enabled" {
				t.Errorf("%s %s: %s", kind, it.Name, it.Status)
			}
		}
		want := map[string][]string{
			"routers":     {"hold@file", "hold-websecure@file", "hold-tunnel@file", "devopsy-api@file", "start@docker"},
			"middlewares": {"hold@file", "hold-wait@file", "hold-websecure@file", "hold-tunnel@file", "forwarded@file", "tunnel-allow@file"},
			"services":    {"hold@file"},
		}[kind]
		for _, n := range want {
			if !names[n] {
				t.Errorf("no %s %s", kind, n)
			}
		}
	}
	logs := h.sh(proxy, nil, `docker logs traefik-traefik-1 2>&1`)
	for _, line := range strings.Split(logs, "\n") {
		if (strings.Contains(line, " ERR ") || strings.Contains(line, "level=error")) && !strings.Contains(strings.ToLower(line), "acme") {
			t.Errorf("Traefik's log: %s", line)
		}
	}
	if a := h.request("http://start.example.com/x"); a.Code != 301 && a.Code != 308 || a.Location != "https://start.example.com/x" {
		t.Errorf("http: %+v", a)
	}
	if a := h.request("https://start.example.com/"); a.Code != 200 {
		t.Errorf("https: %+v", a)
	}
}

// lib/facts on a running Traefik's routers: per host whether it is
// routed, its resolver and how its certificate is issued; one JSON
// document whatever a project's rule says.
func TestFacts(t *testing.T) {
	h := traefik(t)
	h.site("facts-http", "facts-http.example.com", nil, "")
	h.site("facts-tunnel", "facts-tunnel.example.com", []string{"routers.<name>.entrypoints=tunnel"}, "")
	// A proxy in front uses the private entrypoint: still only through the tunnel.
	h.site("facts-both", "facts-both.example.com", []string{"routers.<name>.entrypoints=tunnel,private"}, "")
	// A stray quote in a rule once broke the document for the whole server.
	h.site("facts-quote", `facts-"quote.example.com`, nil, "")
	h.sh(proxy, nil, `touch .devopsy/mnt/dynamic/devopsy-retry-facts-http.example.com.yaml`)
	t.Cleanup(func() {
		_, _ = h.shErr(proxy, nil, `rm -f .devopsy/mnt/dynamic/devopsy-retry-facts-http.example.com.yaml`)
	})

	var facts struct {
		Retries []string
		Hosts   []struct {
			Host, Resolver, Method string
			Routed                 bool
			Entrypoints            []string
		}
	}
	out := h.sh(proxy, nil, `devopsy t '"$dir/lib/facts" --all' 2>/dev/null`)
	if err := json.Unmarshal([]byte(out), &facts); err != nil {
		t.Fatalf("facts --all: %v\n%s", err, out)
	}
	byHost := map[string]int{}
	for i, h := range facts.Hosts {
		byHost[h.Host] = i
	}
	for host, want := range map[string]string{
		"facts-http.example.com":   "routed le-http01 http",
		"facts-tunnel.example.com": "routed  tunnel",
		"facts-both.example.com":   "routed  tunnel",
		`facts-"quote.example.com`: "routed le-http01 http",
	} {
		i, ok := byHost[host]
		if !ok {
			t.Errorf("no %s in %s", host, out)
			continue
		}
		h := facts.Hosts[i]
		if got := fmt.Sprintf("%s %s %s", map[bool]string{true: "routed"}[h.Routed], h.Resolver, h.Method); got != want {
			t.Errorf("%s: %q, want %q", host, got, want)
		}
	}
	if len(facts.Retries) != 1 || facts.Retries[0] != "facts-http.example.com" {
		t.Errorf("retries: %v", facts.Retries)
	}

	// Named hosts, one not routed.
	out = h.sh(proxy, nil, `devopsy t '"$dir/lib/facts" FACTS-HTTP.example.com nowhere.example.com' 2>/dev/null`)
	if err := json.Unmarshal([]byte(out), &facts); err != nil || len(facts.Hosts) != 2 ||
		facts.Hosts[0].Host != "facts-http.example.com" || !facts.Hosts[0].Routed || facts.Hosts[1].Routed {
		t.Errorf("facts of two hosts: %v\n%s", err, out)
	}
}

// lib/retry writes a router asking for the certificates again; a host
// like *.example.org stays a word even where a file matches it (set -f).
func TestRetry(t *testing.T) {
	h := traefik(t)
	h.site("retry", "www.retry.example.org", []string{"routers.<name>.tls.domains[0].main=*.retry.example.org"}, "")
	h.sh(proxy, nil, `touch www.retry.example.org`)
	h.sh(proxy, nil, `devopsy t '"$dir/lib/retry" globs "*.retry.example.org" www.retry.example.org'`)
	t.Cleanup(func() { _, _ = h.shErr(proxy, nil, `devopsy t '"$dir/lib/retry" globs --done'`) })
	out := h.sh(proxy, nil, `cat .devopsy/mnt/dynamic/devopsy-retry-globs.yaml`)
	if !strings.Contains(out, "- main: '*.retry.example.org'\n") || !strings.Contains(out, "- main: 'www.retry.example.org'\n") ||
		!strings.Contains(out, "certResolver: le-http01") {
		t.Fatalf("the retry file:\n%s", out)
	}
	h.sh(proxy, nil, `devopsy t '"$dir/lib/retry" globs --done'`)
	if _, err := h.shErr(proxy, nil, `test -e .devopsy/mnt/dynamic/devopsy-retry-globs.yaml`); err == nil {
		t.Error("--done left the file")
	}
}

// Which resolver a router gets: none named, the entrypoint's
// (PROXY_CERTRESOLVER's); an empty one (compose's ${VAR:+...} unset) or
// tls=true alone, none; each of the three by name, defined from their
// dashed names in Traefik's environment. (An unknown one Traefik only
// logs: check refuses it.)
func TestResolvers(t *testing.T) {
	h := traefik(t)
	cases := map[string]struct {
		label    string
		resolver string
	}{
		"res-default":    {"", "le-http01"},
		"res-empty":      {"routers.<name>.tls.certresolver=", ""},
		"res-tls":        {"routers.<name>.tls=true", ""},
		"res-http":       {"routers.<name>.tls.certresolver=le-http01", "le-http01"},
		"res-selfhosted": {"routers.<name>.tls.certresolver=le-dns01-selfhosted", "le-dns01-selfhosted"},
		"res-cloudflare": {"routers.<name>.tls.certresolver=le-dns01-cloudflare", "le-dns01-cloudflare"},
	}
	for name, c := range cases {
		var labels []string
		if c.label != "" {
			labels = []string{c.label}
		}
		h.site(name, name+".example.com", labels, "")
	}
	for name, c := range cases {
		var r struct {
			Status string
			TLS    *struct{ CertResolver string }
		}
		out := h.api("/api/http/routers/websecure-" + name + "@docker")
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
		got := ""
		if r.TLS != nil {
			got = r.TLS.CertResolver
		}
		if r.Status != "enabled" || got != c.resolver {
			t.Errorf("%s: %s, resolver %q, want %q:\n%s", name, r.Status, got, c.resolver, out)
		}
	}
}
