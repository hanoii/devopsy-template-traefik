//go:build e2e

package tests

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// from runs curl in a container on network (the server host's), as a
// visitor or a proxy there would: its output.
func (h host) from(network string, args ...string) string {
	h.t.Helper()
	return h.sh("/", nil, `net=$1; shift; docker run --rm -q --network "$net" curlimages/curl:8.15.0 -sk --max-time 20 "$@"`,
		append([]string{network}, args...)...)
}

// header is the value whoami echoed for name, empty when it got none.
func header(echo, name string) string {
	m := regexp.MustCompile(`(?mi)^` + regexp.QuoteMeta(name) + `: (.*?)\r?$`).FindStringSubmatch(echo)
	if m == nil {
		return ""
	}
	return m[1]
}

// The tunnel entrypoint trusts its network's connectors: the visitor's
// IP from CF-Connecting-IP and its X-Forwarded-Proto. Any other network
// is refused, a host with no router too, so nothing there gets round
// Cloudflare's rules. A visitor's Forwarded never reaches a site, on the
// tunnel or on websecure. The connectors reach Traefik as traefik.tunnel
// and as origin.tunnel.
func TestTunnelTrust(t *testing.T) {
	h := traefik(t)
	h.site("tun", "tun.example.com", []string{"routers.<name>.entrypoints=tunnel"}, "")
	h.site("direct", "direct.example.com", nil, "")
	visitor := []string{"-H", "Host: tun.example.com", "-H", "CF-Connecting-IP: 192.0.2.44", "-H", "X-Forwarded-Proto: https",
		"-H", "Forwarded: host=evil.example.com;proto=http", "http://traefik.tunnel:8081/"}

	echo := h.from("tunnel", visitor...)
	if header(echo, "X-Real-Ip") != "192.0.2.44" || header(echo, "X-Forwarded-Proto") != "https" || header(echo, "Forwarded") != "" {
		t.Errorf("through the tunnel:\n%s", echo)
	}
	if echo := h.from("tunnel", "-H", "Host: tun.example.com", "http://origin.tunnel:8081/"); !strings.Contains(echo, "Host: tun.example.com") {
		t.Errorf("through the tunnel as origin.tunnel:\n%s", echo)
	}
	for _, name := range []string{"tun.example.com", "nothing.example.com"} {
		if out := h.from("traefik", "-o", "/dev/null", "-w", "%{http_code}", "-H", "Host: "+name, "http://traefik:8081/"); out != "403" {
			t.Errorf("%s from the traefik network: %s", name, out)
		}
	}
	echo = h.sh("/", nil, `curl -sk --resolve direct.example.com:443:127.0.0.1 -H 'Forwarded: host=evil.example.com;proto=http' https://direct.example.com/`)
	if header(echo, "Forwarded") != "" || !strings.Contains(echo, "Host: direct.example.com") {
		t.Errorf("on websecure:\n%s", echo)
	}
	// Sites name no entrypoint: web and websecure, never the tunnel's.
	var r struct{ EntryPoints []string }
	if err := json.Unmarshal([]byte(h.api("/api/http/routers/websecure-direct@docker")), &r); err != nil || strings.Join(r.EntryPoints, ",") != "websecure" {
		t.Errorf("direct's router: %v %v", err, r)
	}
	if out, err := h.shErr("/", nil, `curl -sf http://127.0.0.1:8080/api/http/routers/tunnel-direct@docker`); err == nil {
		t.Errorf("direct is on the tunnel: %s", out)
	}
}

// The private entrypoint takes a proxy in front on another server: only
// the ranges of `devopsy proxies` and Traefik's loopback get in, by the
// connection's address, so neither a site's container nor the host, as
// published by default, can use it. From a proxy, the visitor's IP comes
// from its header and its X-Forwarded-Proto is kept, the entrypoint being
// plain HTTP; a visitor's Forwarded never reaches the site, nor, from a
// proxy naming a header of its own, a client's X-Forwarded-For. Every
// router naming no entrypoint is on it, one naming its own is not. A
// proxy removed is refused again, with no restart of its own.
func TestPrivate(t *testing.T) {
	h := traefik(t)
	h.site("priv", "priv.example.com", nil, "")
	h.site("secureonly", "secureonly.example.com", []string{"routers.<name>.entrypoints=websecure"}, "")
	code := func(network, host string) string {
		return h.from(network, "-o", "/dev/null", "-w", "%{http_code}", "-H", "Host: "+host, "http://traefik:8083/")
	}
	if c := code("traefik", "priv.example.com"); c != "403" {
		t.Errorf("with no proxy: %s, want 403", c)
	}
	if c := h.sh("/", nil, `curl -s -o /dev/null -w '%{http_code}' -H 'Host: priv.example.com' http://127.0.0.1:8083/`); c != "403" {
		t.Errorf("from the host, through the default loopback publish: %s, want 403", c)
	}

	h.front("front", "CF-Connecting-IP")
	h.routed("priv@docker")

	echo := h.from("traefik", "-H", "Host: priv.example.com", "-H", "CF-Connecting-IP: 192.0.2.77", "-H", "X-Forwarded-Proto: https",
		"-H", "X-Forwarded-Host: evil.example.com", "-H", "Forwarded: host=evil.example.com;proto=http", "http://traefik:8083/")
	if header(echo, "X-Real-Ip") != "192.0.2.77" || header(echo, "X-Forwarded-For") != "192.0.2.77" || header(echo, "X-Forwarded-Proto") != "https" ||
		header(echo, "X-Forwarded-Host") != "priv.example.com" || header(echo, "Forwarded") != "" {
		t.Errorf("from the proxy:\n%s", echo)
	}
	echo = h.from("traefik", "-H", "Host: priv.example.com", "-H", "X-Forwarded-For: 192.0.2.66", "http://traefik:8083/")
	if strings.Contains(header(echo, "X-Forwarded-For"), "192.0.2.66") {
		t.Errorf("from the proxy without its header, a client's X-Forwarded-For passed on:\n%s", echo)
	}
	if c := code("tunnel", "priv.example.com"); c != "403" {
		t.Errorf("from outside the proxy's range: %s, want 403", c)
	}
	if c := code("traefik", "secureonly.example.com"); c != "404" {
		t.Errorf("a router naming websecure alone: %s, want 404", c)
	}

	started := h.sh(proxy, nil, `docker inspect -f '{{.State.StartedAt}}' "$(devopsy ps -q traefik)"`)
	h.sh(proxy, nil, `devopsy proxies add front2 X-Front-Ip 198.51.100.0/24`)
	t.Cleanup(func() {
		_, _ = h.shErr(proxy, nil, "devopsy proxies | grep -q '^front2[[:space:]]' && devopsy proxies remove front2")
	})
	h.sh(proxy, nil, "devopsy proxies remove front")
	h.waitFor("the proxy removed refused", func() bool { return code("traefik", "priv.example.com") == "403" })
	if now := h.sh(proxy, nil, `docker inspect -f '{{.State.StartedAt}}' "$(devopsy ps -q traefik)"`); now != started {
		t.Error("a proxy added or removed beside another restarted Traefik")
	}
	h.sh(proxy, nil, "devopsy proxies remove front2")
}

// On private, a proxy naming X-Real-Ip or X-Forwarded-For gives its
// visitor, Traefik keeping both headers from the private ranges: the
// app gets that visitor alone, never what a client put before it.
func TestPrivateForwardedForAndRealIP(t *testing.T) {
	h := traefik(t)
	h.site("privip", "privip.example.com", nil, "")
	for _, c := range []struct {
		header  string
		request []string
	}{
		{"X-Real-Ip", []string{"-H", "X-Real-Ip: 192.0.2.81", "-H", "X-Forwarded-For: 6.6.6.6"}},
		{"X-Forwarded-For", []string{"-H", "X-Forwarded-For: 6.6.6.6, 192.0.2.81", "-H", "X-Real-Ip: 6.6.6.6"}},
	} {
		h.front("front", c.header)
		h.routed("privip@docker")
		var echo string
		h.waitFor("the proxy let in", func() bool {
			echo = h.from("traefik", append(c.request, "-H", "Host: privip.example.com", "http://traefik:8083/")...)
			return strings.Contains(echo, "Host: privip.example.com")
		})
		if header(echo, "X-Real-Ip") != "192.0.2.81" || header(echo, "X-Forwarded-For") != "192.0.2.81" {
			t.Errorf("a proxy naming %s:\n%s", c.header, echo)
		}
		h.sh(proxy, nil, "devopsy proxies remove front")
	}
}

// A site with a TLS label needs a second router, without TLS, on private
// (docs/private.md), named <name>-private: private-<name> is the name
// Traefik gives its copy of the TLS router there, and Traefik keeps
// either one from a build to the next.
func TestPrivateSecondRouter(t *testing.T) {
	h := traefik(t)
	h.front("front", "X-Front-Ip")
	h.site("second", "second.example.com", []string{
		"routers.<name>.tls=true",
		"routers.<name>-private.rule=Host(`second.example.com`)",
		"routers.<name>-private.entrypoints=private",
	}, "")
	builds(t, h, "second-private", "second.example.com")
}

// builds: hostname answers a proxy on private through router, each time
// Traefik builds its routers, which a site added makes it do.
func builds(t *testing.T, h host, router, hostname string) {
	t.Helper()
	for i, other := range []string{"", "b", "c", "d", "e"} {
		if other != "" {
			h.site(router+other, router+other+".example.com", nil, "")
		}
		code := h.from("traefik", "-o", "/dev/null", "-w", "%{http_code}", "-H", "Host: "+hostname, "http://traefik:8083/")
		if code != "200" {
			t.Errorf("build %d: %s on private through %s, want 200", i, code, router)
		}
	}
}

// devopsy proxies add warns of a range sharing addresses with one of
// Docker's networks or pools, whose containers would be the proxy, and
// adds it all the same; a range outside them gets no warning.
func TestProxiesDockerOverlap(t *testing.T) {
	h := traefik(t)
	subnet := strings.TrimSpace(h.sh("/", nil, `docker network inspect -f '{{range .IPAM.Config}}{{.Subnet}}{{end}}' traefik`))
	t.Cleanup(func() {
		_, _ = h.shErr(proxy, nil, "for p in inside outside; do devopsy proxies | grep -q \"^$p[[:space:]]\" && devopsy proxies remove $p; done")
	})
	out := h.sh(proxy, nil, `devopsy proxies add inside X-Front-Ip "$1" 2>&1`, subnet)
	if !strings.Contains(out, "the range "+subnet+" of inside shares addresses with Docker's") {
		t.Errorf("a range of Docker's: no warning\n%s", out)
	}
	out = h.sh(proxy, nil, `devopsy proxies add outside X-Front-Ip 198.51.100.7/32 2001:db8::/32 2>&1`)
	if strings.Contains(out, "shares addresses") {
		t.Errorf("a range outside Docker's warned\n%s", out)
	}
	if list := h.sh(proxy, nil, "devopsy proxies"); !strings.Contains(list, "inside") || !strings.Contains(list, "outside") {
		t.Errorf("both added:\n%s", list)
	}
}

// PROXY_PRIVATE_PORT on an address of the server's own: a proxy listed by
// its range gets in through Docker's published port, which keeps its
// address (a 404 for a host with no router, not the allow list's 403).
// The address is on the host's lo, and the request is sent from it. check
// and --status warn while the address is not on the server, and while
// net.ipv4.ip_nonlocal_bind is off, without which Traefik fails to start
// at boot when the address comes up after Docker.
func TestPrivatePublished(t *testing.T) {
	h, dir := project(t, "privpub", map[string]string{"PROXY_PRIVATE_PORT": "10.99.0.2:8083"})
	root := func(args ...string) {
		t.Helper()
		if out, err := docker(append([]string{"exec", h.name}, args...)...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
	}
	missing, nonlocal := "10.99.0.2 is not on this server", "net.ipv4.ip_nonlocal_bind is off"
	said := func(want ...string) {
		t.Helper()
		out, err := h.shErr(dir, nil, "devopsy check 2>&1")
		status, _ := h.shErr(dir, nil, "devopsy --status 2>&1")
		for _, w := range []string{missing, nonlocal} {
			if err != nil || strings.Contains(out, w) != contains(want, w) || strings.Contains(status, w) != contains(want, w) {
				t.Errorf("want %q said %v: %v\ncheck:\n%s\nstatus:\n%s", w, contains(want, w), err, out, status)
			}
		}
	}
	root("sysctl", "-qw", "net.ipv4.ip_nonlocal_bind=0")
	said(missing, nonlocal)
	root("ip", "addr", "add", "10.99.0.2/32", "dev", "lo")
	t.Cleanup(func() { _, _ = docker("exec", h.name, "ip", "addr", "del", "10.99.0.2/32", "dev", "lo") })
	said(nonlocal)
	root("sysctl", "-qw", "net.ipv4.ip_nonlocal_bind=1")
	said()
	h.sh(dir, nil, "devopsy deploy")
	h.sh(dir, nil, `devopsy proxies add front X-Front-Ip 10.99.0.0/24`)
	code := h.sh("/", nil, `for i in $(seq 40); do
			c=$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 -H 'Host: nothing.example.com' http://10.99.0.2:8083/) && [ "$c" != 000 ] && break
			sleep 0.25
		done; echo "$c"`)
	if strings.TrimSpace(code) != "404" {
		t.Errorf("from the proxy's range: %s, want 404 (in, no router)", code)
	}
}

// A proxy in front probes Traefik's ping on private, the host
// ping.invalid: 200 while it serves; told to stop, 503 while it still
// accepts requests through PROXY_ACCEPT_GRACE, then nothing. At the
// server's shutdown Traefik stops before the sites it routes to
// (devopsy.shutdown.priority). The tunnel entrypoint listens on
// PROXY_TUNNEL_PORT alone, answering there as it does on 8081.
func TestAcceptGrace(t *testing.T) {
	h, dir := project(t, "grace", map[string]string{"PROXY_PRIVATE_PORT": "10.99.0.3:8083", "PROXY_ACCEPT_GRACE": "4s", "PROXY_TUNNEL_PORT": "8091"})
	if out, err := docker("exec", h.name, "ip", "addr", "add", "10.99.0.3/32", "dev", "lo"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	t.Cleanup(func() { _, _ = docker("exec", h.name, "ip", "addr", "del", "10.99.0.3/32", "dev", "lo") })
	h.sh(dir, nil, "devopsy deploy")
	h.sh(dir, nil, "devopsy proxies add front X-Front-Ip 10.99.0.0/24")
	if p := strings.TrimSpace(h.sh(dir, nil, `docker inspect -f '{{index .Config.Labels "devopsy.shutdown.priority"}}' "$(devopsy ps -q traefik)"`)); p != "100" {
		t.Errorf("shutdown priority %q, want 100", p)
	}
	tunnel := strings.TrimSpace(h.sh(dir, nil, `for port in 8091 8081; do
			docker run --rm -q --network tunnel curlimages/curl:8.15.0 -s -o /dev/null -w "$port %{http_code}\n" -H 'Host: nothing.example.com' "http://traefik.tunnel:$port/" || :
		done`))
	if tunnel != "8091 404\n8081 000" {
		t.Errorf("tunnel entrypoint not on PROXY_TUNNEL_PORT alone:\n%s", tunnel)
	}
	// Each code as it changes, a request every 0.1 s, from its first 200
	// until Traefik refuses: the ping's, then the 404 of a host with no
	// router, which only an entrypoint still accepting answers.
	out := strings.TrimSpace(h.sh(dir, nil, `code() { curl -s -o /dev/null -w '%{http_code}' --max-time 2 -H "Host: $1" http://10.99.0.3:8083/ || :; }
		for i in $(seq 100); do [ "$(code ping.invalid)" = 200 ] && break; sleep 0.1; done
		echo "ping $(code ping.invalid)"
		devopsy stop traefik >/dev/null 2>&1 &
		last=
		for i in $(seq 300); do
			p=$(code ping.invalid) o=$(code nothing.example.com)
			[ "$p $o" = "$last" ] || { echo "ping $p other $o"; last="$p $o"; }
			[ "$p" != 000 ] || break
			sleep 0.1
		done
		wait`))
	if !strings.HasPrefix(out, "ping 200\n") || !strings.Contains(out, "ping 503 other 404\n") || !strings.HasSuffix(out, "ping 000 other 000") {
		t.Errorf("not 200, then 503 while serving, then refused:\n%s", out)
	}
}

// devopsy proxies add: requests from a proxy's ranges get the visitor
// from its header, and the forwarded headers as Traefik makes them for a
// direct visitor (a proxy naming a header of its own is not trusted for
// X-Forwarded-For: Traefik builds it from that visitor); from anywhere
// else the proxy's headers are dropped.
func TestProxies(t *testing.T) {
	h := traefik(t)
	h.site("proxied", "proxied.example.com", nil, "")
	subnet := strings.TrimSpace(h.sh("/", nil, `docker network inspect -f '{{range .IPAM.Config}}{{.Subnet}}{{end}}' traefik`))
	h.sh(proxy, nil, `devopsy proxies add edge X-Edge-Ip "$1"`, subnet)
	// Removed below; here too should the test end before.
	t.Cleanup(func() { _, _ = h.shErr(proxy, nil, "devopsy proxies | grep -q edge && devopsy proxies remove edge") })
	h.routed("proxied@docker")
	request := []string{"--connect-to", "proxied.example.com:443:traefik:443", "-H", "X-Edge-Ip: 192.0.2.55", "-H", "X-Forwarded-For: 192.0.2.66",
		"-H", "X-Forwarded-Host: evil.example.com", "-H", "X-Forwarded-Prefix: /evil", "-H", "X-Forwarded-Proto: https", "https://proxied.example.com/"}

	echo := h.from("traefik", request...)
	if header(echo, "X-Real-Ip") != "192.0.2.55" || header(echo, "X-Forwarded-For") != "192.0.2.55" ||
		header(echo, "X-Forwarded-Host") != "proxied.example.com" || header(echo, "X-Forwarded-Prefix") != "" {
		t.Errorf("from the proxy's range:\n%s", echo)
	}
	echo = h.from("tunnel", request...)
	if ip := header(echo, "X-Real-Ip"); ip == "192.0.2.55" || ip == "192.0.2.66" || strings.Contains(header(echo, "X-Forwarded-For"), "192.0.2.") ||
		header(echo, "X-Forwarded-Host") != "proxied.example.com" || header(echo, "X-Forwarded-Prefix") != "" {
		t.Errorf("from outside its range:\n%s", echo)
	}

	// static_env restarts Traefik only when its settings change, and a
	// middleware's file goes once the running Traefik no longer names it.
	started := func() string {
		return h.sh(proxy, nil, `docker inspect -f '{{.State.StartedAt}}' "$(devopsy ps -q traefik)"`)
	}
	before := started()
	if out := h.sh(proxy, nil, "devopsy t static_env"); strings.Contains(out, "restarting") || started() != before {
		t.Errorf("static_env restarted Traefik with nothing changed: %s", out)
	}
	h.sh(proxy, nil, "devopsy proxies remove edge")
	if started() == before {
		t.Error("removing the last proxy did not restart Traefik")
	}
	if out, err := h.shErr(proxy, nil, "cat .devopsy/mnt/dynamic/proxies.yaml"); err == nil {
		t.Errorf("proxies.yaml stayed:\n%s", out)
	}
	if env := h.sh(proxy, nil, "cat .devopsy/mnt/traefik.env"); strings.Contains(env, "proxies@file") {
		t.Errorf("traefik.env still names proxies:\n%s", env)
	}
}

// Who reaches what: the API answers the host only, the Docker socket's
// proxy only Traefik and only for what Traefik reads; every service runs
// read-only, without capabilities, as a user of its own.
func TestReach(t *testing.T) {
	h := traefik(t)
	if code := h.from("traefik", "-o", "/dev/null", "-w", "%{http_code}", "http://traefik:8080/api/rawdata"); code != "403" {
		t.Errorf("the API from the traefik network: %s", code)
	}
	if out, err := h.shErr("/", nil, `docker run --rm -q --network traefik curlimages/curl:8.15.0 -s --max-time 5 http://dockerproxy:2375/v1.47/version`); err == nil {
		t.Errorf("the socket's proxy from the traefik network: %s", out)
	}
	id := strings.TrimSpace(h.sh(proxy, nil, "devopsy ps -q traefik"))
	for path, ok := range map[string]bool{"/v1.47/version": true, "/v1.47/containers/json": true, "/v1.47/containers/" + id + "/json": true,
		"/v1.47/containers/" + id + "/logs?stdout=1": false, "/v1.47/containers/" + id + "/export": false, "/v1.47/images/json": false} {
		_, err := h.shErr(proxy, nil, `devopsy exec -T traefik wget -Y off -q -O /dev/null "http://dockerproxy:2375$1"`, path)
		if (err == nil) != ok {
			t.Errorf("the socket's proxy for Traefik, %s: answered %t", path, err == nil)
		}
	}
	for _, c := range strings.Fields(h.sh("/", nil, `docker ps -q --filter label=com.docker.compose.project=traefik`)) {
		var in []struct {
			Name       string
			Config     struct{ User string }
			HostConfig struct {
				ReadonlyRootfs bool
				CapDrop        []string
				SecurityOpt    []string
			}
		}
		if err := json.Unmarshal([]byte(h.sh("/", nil, `docker inspect "$1"`, c)), &in); err != nil {
			t.Fatal(err)
		}
		h := in[0].HostConfig
		if u := in[0].Config.User; !h.ReadonlyRootfs || strings.Join(h.CapDrop, ",") != "ALL" ||
			!strings.Contains(strings.Join(h.SecurityOpt, ","), "no-new-privileges") || u == "" || strings.HasPrefix(u, "0:") || u == "root" {
			t.Errorf("%s: user %q, %+v", in[0].Name, u, h)
		}
	}
}

// PROXY_TUNNEL_ONLY: a router naming no entrypoint is on the tunnel's
// and the private one, never on web or websecure. A Traefik of its own on
// the scripts host, taken down after.
func TestTunnelOnly(t *testing.T) {
	h, dir := project(t, "tunnelonly", map[string]string{"PROXY_TUNNEL_ONLY": "true"})
	h.sh(dir, nil, "devopsy deploy")
	h.sh("/", nil, "docker run -d --name only --network traefik -l traefik.enable=true -l 'traefik.http.routers.only.rule=Host(`only.example.com`)' traefik/whoami:v1.11 >/dev/null")
	t.Cleanup(func() { _, _ = h.shErr("/", nil, "docker rm -f only") })
	h.routed("only@docker")
	if eps := h.entrypoints("only@docker"); strings.Join(eps, ",") != "private,tunnel" {
		t.Errorf("only's routers: %v", eps)
	}
	if code := h.sh("/", nil, `curl -sk -o /dev/null -w '%{http_code}' --resolve only.example.com:443:127.0.0.1 https://only.example.com/`); code != "404" {
		t.Errorf("on websecure: %s", code)
	}
	if echo := h.sh("/", nil, `docker run --rm -q --network tunnel curlimages/curl:8.15.0 -s -H 'Host: only.example.com' http://traefik.tunnel:8081/`); !strings.Contains(echo, "Host: only.example.com") {
		t.Errorf("through the tunnel:\n%s", echo)
	}
}

// lib/facts reads Traefik's API from inside its container, which gets the
// Docker client's proxy settings when it is created; busybox's wget
// ignores no_proxy, so a proxy there must change nothing (wget -Y off).
// A Traefik of its own, created behind a dead proxy, on the scripts host.
func TestFactsBehindAProxy(t *testing.T) {
	h, dir := project(t, "proxied", nil)
	h.sh("/", nil, `mkdir -p /tmp/proxied && printf '%s\n' '{"proxies":{"default":{"httpProxy":"http://127.0.0.1:9","httpsProxy":"http://127.0.0.1:9","noProxy":""}}}' >/tmp/proxied/config.json`)
	proxied := map[string]string{"DOCKER_CONFIG": "/tmp/proxied"}
	// Deployed first without it: the proxy reaches builds too (devopsy's
	// util image).
	h.sh(dir, nil, "devopsy deploy")
	h.sh(dir, proxied, "devopsy up -d --wait --force-recreate traefik")
	if env := h.sh(dir, nil, "devopsy exec -T traefik env"); !strings.Contains(env, "HTTP_PROXY=http://127.0.0.1:9") {
		t.Fatalf("Traefik not behind the proxy:\n%s", env)
	}
	h.sh("/", nil, `for i in $(seq 120); do curl -sf -o /dev/null http://127.0.0.1:8080/api/http/routers/devopsy-api@file && exit; sleep 0.25; done; exit 1`)
	if out := h.sh(dir, proxied, `devopsy t '"$dir/lib/facts" --all' 2>&1`); !strings.Contains(out, `"hosts"`) {
		t.Fatalf("facts behind a dead proxy:\n%s", out)
	}
}

// A Traefik with acme-dns and a base domain, of its own on the scripts
// host: the wildcard's router answers its one reserved name, nothing
// else; acme-dns answers its zone; every ACME store is 0600, and Traefik
// skips one that is not; deploy stops acme-dns once its profile is off.
func TestAcmeDNSAndWildcard(t *testing.T) {
	h, dir := project(t, "acmedns", map[string]string{"COMPOSE_PROFILES": "acmedns", "PROXY_ACMEDNS_DOMAIN": "acme.example.com",
		"PROXY_ACMEDNS_PORT": "15353", "PROXY_BASE_DOMAIN": "vm1.example.com"})
	if out := h.sh(dir, nil, "devopsy deploy"); !strings.Contains(out, "public wildcard *.vm1.example.com through le-dns01-selfhosted") {
		t.Errorf("deploy:\n%s", out)
	}
	h.sh("/", nil, `for i in $(seq 120); do curl -sf -o /dev/null http://127.0.0.1:8080/api/http/routers/devopsy-public-wildcard@file && exit; sleep 0.25; done; exit 1`)
	for host, want := range map[string]string{"devopsy-wildcard.vm1.example.com": "418", "app.vm1.example.com": "404"} {
		if code := h.sh("/", nil, `curl -sk -o /dev/null -w '%{http_code}' --resolve "$1:443:127.0.0.1" "https://$1/"`, host); code != want {
			t.Errorf("%s: %s, want %s", host, code, want)
		}
	}
	ip := strings.TrimSpace(h.sh(dir, nil, "sed -n 's/^PROXY_ACMEDNS_IP=//p' .devopsy/.env"))
	if soa := h.sh("/", nil, `dig +short -p 15353 "@$1" acme.example.com SOA`, ip); !strings.Contains(soa, "ns-acme.example.com.") {
		t.Errorf("acme-dns at %s: %q", ip, soa)
	}
	if modes := h.sh(dir, nil, `stat -c '%a %n' .devopsy/mnt/letsencrypt/acme-*.json .devopsy/mnt/acmedns/acme-dns.db`); strings.Count(modes, "600 ") != 4 {
		t.Errorf("the stores' modes:\n%s", modes)
	}
	// One too open: Traefik says so and skips that resolver, healthy.
	h.sh(dir, nil, `devopsy t 'in_traefik "chmod 644 /letsencrypt/acme-le-http01.json"' && id=$(devopsy ps -q traefik) && docker restart "$id" >/dev/null &&
		for i in $(seq 120); do docker logs "$id" 2>&1 | grep -q 'too open' && exit; sleep 0.25; done; exit 1`)
	h.sh(dir, nil, `devopsy t 'in_traefik "chmod 600 /letsencrypt/acme-le-http01.json"'`)

	h.sh(dir, nil, "sed -i '/^COMPOSE_PROFILES=/d' .devopsy/.env && devopsy deploy")
	if ps := h.sh(dir, nil, "devopsy ps --format '{{.Service}}'"); strings.Contains(ps, "acmedns") {
		t.Errorf("acme-dns still running:\n%s", ps)
	}
}

// The wildcard URLs kept out of search engines (PROXY_WILDCARD_NOINDEX, on
// by default), with a Traefik of its own and a base domain on the scripts
// host: a wildcard URL's robots.txt disallows everything, even with no
// site behind it, and its every response carries X-Robots-Tag, while a
// custom domain of the same site gets the site's own; turned off, the
// wildcard URL gets the site's own too, and the middleware's file goes.
func TestWildcardNoindex(t *testing.T) {
	h, dir := project(t, "noindex", map[string]string{"PROXY_BASE_DOMAIN": "vm1.example.com"})
	h.sh(dir, nil, "devopsy deploy")
	h.sh("/", nil, "docker run -d -q --name shop --network traefik -l traefik.enable=true "+
		"-l 'traefik.http.routers.shop.rule=Host(`shop-prod.vm1.example.com`) || Host(`shop.example.com`)' traefik/whoami:v1.11 >/dev/null")
	t.Cleanup(func() { _, _ = h.shErr("/", nil, "docker rm -f shop") })
	h.sh("/", nil, `for i in $(seq 120); do curl -sf -o /dev/null http://127.0.0.1:8080/api/http/routers/websecure-shop@docker && exit; sleep 0.25; done; exit 1`)
	// get: the X-Robots-Tag header and the body of url's answer.
	get := func(url string) (tag, body string) {
		t.Helper()
		out := h.sh("/", nil, `host=$(echo "$1" | sed 's|https://||; s|/.*||')
			curl -sk -D - --resolve "$host:443:127.0.0.1" "$1"`, url)
		head, body, _ := strings.Cut(out, "\r\n\r\n")
		if m := regexp.MustCompile(`(?mi)^x-robots-tag: (.*)\r$`).FindStringSubmatch(head); m != nil {
			tag = m[1]
		}
		return tag, body
	}
	const robots = "User-agent: *\nDisallow: /\n"
	const noindex = "noindex, nofollow"
	for _, url := range []string{"https://shop-prod.vm1.example.com/robots.txt", "https://gone.vm1.example.com/robots.txt"} {
		if tag, body := get(url); tag != noindex || body != robots {
			t.Errorf("%s: %q %q", url, tag, body)
		}
	}
	if tag, body := get("https://shop-prod.vm1.example.com/x"); tag != noindex || !strings.Contains(body, "GET /x ") {
		t.Errorf("the wildcard URL's page: %q %q", tag, body)
	}
	if tag, body := get("https://shop.example.com/robots.txt"); tag != "" || !strings.Contains(body, "GET /robots.txt ") {
		t.Errorf("the custom domain's robots.txt: %q %q", tag, body)
	}

	h.sh(dir, nil, "echo PROXY_WILDCARD_NOINDEX=false >>.devopsy/.env && devopsy deploy")
	h.sh("/", nil, `for i in $(seq 120); do curl -sf -o /dev/null http://127.0.0.1:8080/api/http/routers/websecure-shop@docker && exit; sleep 0.25; done; exit 1`)
	if tag, body := get("https://shop-prod.vm1.example.com/robots.txt"); tag != "" || !strings.Contains(body, "GET /robots.txt ") {
		t.Errorf("turned off, the wildcard URL's robots.txt: %q %q", tag, body)
	}
	if out := h.sh(dir, nil, "ls .devopsy/mnt/dynamic"); strings.Contains(out, "noindex") {
		t.Errorf("turned off, its file stays:\n%s", out)
	}
}

// Traefik loads its local plugins when it starts: a change to one alone
// recreates it (the checksum label), and one that does not load stops
// Traefik, so deploy fails rather than leaving every router on it broken
// behind a healthy container.
func TestPlugins(t *testing.T) {
	h, dir := project(t, "plugins", nil)
	h.sh(dir, nil, "devopsy deploy")
	before := h.sh(dir, nil, "devopsy ps -q traefik")
	h.sh(dir, nil, `printf '\n// changed\n' >>.devopsy/plugins-local/src/github.com/hanoii/devopsy-traefik/hold/hold.go && devopsy deploy`)
	if after := h.sh(dir, nil, "devopsy ps -q traefik"); after == before {
		t.Error("a changed plugin did not recreate Traefik")
	}
	h.sh(dir, nil, `printf 'package hold\n\nfunc broken( {\n' >.devopsy/plugins-local/src/github.com/hanoii/devopsy-traefik/hold/broken.go`)
	if out, err := h.shErr(dir, nil, "timeout 180 devopsy deploy"); err == nil {
		t.Errorf("deploy with a broken plugin went through:\n%s", out)
	} else if strings.Contains(out, "Terminated") {
		t.Errorf("deploy with a broken plugin hung:\n%s", out)
	}
}

// PROXY_READ_TIMEOUT bounds reading a request on websecure: an upload
// slower than it is cut, one within it goes through, and a router with a
// read timeout of its own takes the slow one. A Traefik of its own with
// 2 s, on the scripts host.
func TestReadTimeout(t *testing.T) {
	h, dir := project(t, "readtimeout", map[string]string{"PROXY_READ_TIMEOUT": "2s"})
	h.sh(dir, nil, "devopsy deploy")
	h.sh("/", nil, "docker run -d -q --name slow --network traefik -l traefik.enable=true -l 'traefik.http.routers.slow.rule=Host(`slow.example.com`)' traefik/whoami:v1.11 >/dev/null")
	h.sh("/", nil, "docker run -d -q --name own --network traefik -l traefik.enable=true -l 'traefik.http.routers.own.rule=Host(`own.example.com`)' "+
		"-l traefik.http.routers.own.respondingtimeouts.readtimeout=20s traefik/whoami:v1.11 >/dev/null")
	t.Cleanup(func() { _, _ = h.shErr("/", nil, "docker rm -f slow own") })
	for _, r := range []string{"slow", "own"} {
		h.sh("/", nil, `for i in $(seq 120); do curl -sf -o /dev/null http://127.0.0.1:8080/api/http/routers/websecure-$1@docker && exit; sleep 0.25; done; exit 1`, r)
	}
	upload := func(host, rate string) string {
		out, _ := h.shErr("/", nil, `head -c 60000 /dev/zero | curl -sk -o /dev/null -w '%{http_code}' --max-time 30 --limit-rate "$2" -T - \
			--resolve "$1:443:127.0.0.1" "https://$1/"`, host, rate)
		return out
	}
	if code := upload("slow.example.com", "10k"); code == "200" {
		t.Errorf("a 6 s upload went through a 2 s read timeout")
	}
	if code := upload("slow.example.com", "10M"); code != "200" {
		t.Errorf("a quick upload: %s", code)
	}
	if code := upload("own.example.com", "10k"); code != "200" {
		t.Errorf("a 6 s upload to a router with a read timeout of 20 s: %s", code)
	}
}

// The tunnel entrypoint lets a request in by the address it comes from, never a
// header: forged X-Forwarded-For, X-Real-Ip and CF-Connecting-IP naming the
// tunnel's gateway or Traefik's loopback get a 403 from the shared network and
// from a project's own; from the tunnel network a routed host answers and an
// unknown one gets Traefik's 404, not the allow list's 403.
func TestTunnelAllowsByAddress(t *testing.T) {
	h := traefik(t)
	h.site("tunb", "tunb.example.com", []string{"routers.<name>.entrypoints=tunnel"}, "")
	h.isolated("tb-iso", "tb-iso.example.com")
	gw := strings.TrimSpace(h.sh("/", nil, `docker network inspect -f '{{(index .IPAM.Config 0).Gateway}}' tunnel`))
	if gw == "" {
		t.Fatal("no gateway on the tunnel network")
	}

	for host, want := range map[string]string{"tunb.example.com": "200", "nothing.example.com": "404"} {
		if out := h.from("tunnel", "-o", "/dev/null", "-w", "%{http_code}", "-H", "Host: "+host, "http://traefik.tunnel:8081/"); out != want {
			t.Errorf("%s from the tunnel network: %s, want %s", host, out, want)
		}
	}
	for _, forged := range []string{gw, "127.0.0.1"} {
		headers := []string{"-H", "Host: tunb.example.com", "-H", "X-Forwarded-For: " + forged, "-H", "X-Real-Ip: " + forged, "-H", "CF-Connecting-IP: " + forged}
		if out := h.from("traefik", append([]string{"-o", "/dev/null", "-w", "%{http_code}"}, append(headers, "http://traefik:8081/")...)...); out != "403" {
			t.Errorf("forged %s from the shared network: %s, want 403", forged, out)
		}
		url := "http://" + h.address("traefik-traefik-1", "tb-iso_proxy") + ":8081/"
		wget := "wget -S -q -T 3 -O /dev/null --header 'Host: tunb.example.com' --header 'X-Forwarded-For: " + forged +
			"' --header 'X-Real-Ip: " + forged + "' --header 'CF-Connecting-IP: " + forged + "' " + url + " 2>&1 || true"
		if out, err := h.inside("tb-iso-web-1", wget); err != nil || !strings.Contains(out, "403") {
			t.Errorf("forged %s from a project's own network: %v\n%s", forged, err, out)
		}
	}
}

// After a down, `devopsy restart` follows the tunnel network onto whatever subnet is
// free, while another project may hold its old one: that project's containers get the
// allow list's 403 and no trust, and a connector gets through.
func TestTunnelSubnetMadeAgain(t *testing.T) {
	h, dir := ownTraefik(t)
	subnet := func() string {
		return strings.TrimSpace(h.sh("/", nil, `docker network inspect -f '{{range .IPAM.Config}}{{.Subnet}}{{end}}' tunnel`))
	}
	old := subnet()
	h.sh(dir, nil, "devopsy down")
	var taken string
	t.Cleanup(func() {
		_, _ = h.shErr("/", nil, `docker rm -f stale; for n in $(docker network ls -q --filter name=^stale); do docker network rm "$n"; done`)
	})
	for i := 0; i < 20 && taken == ""; i++ {
		n := fmt.Sprintf("stale%d", i)
		h.sh("/", nil, `docker network create --label "com.docker.compose.project=$1" "$1_proxy" >/dev/null`, n)
		if strings.TrimSpace(h.sh("/", nil, `docker network inspect -f '{{range .IPAM.Config}}{{.Subnet}}{{end}}' "$1_proxy"`, n)) == old {
			taken = n
		}
	}
	if taken == "" {
		t.Fatalf("no new network took %s", old)
	}
	h.sh("/", nil, `docker run -d --name stale --network "$1_proxy" -l "traefik.docker.network=$1_proxy" -l "com.docker.compose.project=$1" traefik/whoami:v1.11 >/dev/null`, taken)
	h.sh(dir, nil, "devopsy restart")
	h.routed("devopsy-api@file")
	h.waitFor("Traefik on the project's network", func() bool { return joined(h.proxyNetworks(), taken+"_proxy") })
	if subnet() == old {
		t.Fatalf("the tunnel network is on %s again", old)
	}
	code := h.from(taken+"_proxy", "-o", "/dev/null", "-w", "%{http_code}", "-H", "Host: nothing.example.com", "http://"+h.address("traefik-traefik-1", taken+"_proxy")+":8081/")
	if code != "403" {
		t.Errorf("a project's container on the tunnel's old subnet got %s on the tunnel's entrypoint, want 403", code)
	}
	if code := h.from("tunnel", "-o", "/dev/null", "-w", "%{http_code}", "-H", "Host: nothing.example.com", "http://traefik.tunnel:8081/"); code == "403" {
		t.Errorf("a connector on the tunnel network gets a 403")
	}
}

// Behind an HTTP proxy Docker hands every container the client's settings, and the
// operator lists nothing for Traefik: its entrypoint appends what it reaches directly
// to their list, in both cases, so Traefik sees a site and reaches it while the
// operator's proxy and exceptions stay; attach needs nothing listed; and a deploy
// behind the proxy recreates nothing.
func TestBehindAProxy(t *testing.T) {
	h, dir := ownTraefik(t)
	h.sh("/", nil, `mkdir -p /tmp/proxied && printf '%s\n' '{"proxies":{"default":{"httpProxy":"http://127.0.0.1:9","httpsProxy":"http://127.0.0.1:9","noProxy":"localhost"}}}' >/tmp/proxied/config.json`)
	proxied := map[string]string{"DOCKER_CONFIG": "/tmp/proxied"}
	h.sh(dir, proxied, "devopsy up -d --wait --force-recreate --no-deps attach")
	h.sh(dir, proxied, "devopsy up -d --wait --force-recreate --no-deps traefik")
	h.isolated("px-iso", "px-iso.example.com")
	h.waitFor("the site", func() bool { return h.request("https://px-iso.example.com/").Code == 200 })

	ours := "10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,acmedns.traefik_acmedns,dockerproxy.traefik_dockerproxy,fd00::/8"
	env := h.sh(dir, nil, `devopsy exec -T traefik sh -c "tr '\\0' '\\n' </proc/1/environ"`)
	for _, want := range []string{"HTTP_PROXY=http://127.0.0.1:9", "NO_PROXY=localhost," + ours, "no_proxy=localhost," + ours} {
		if !strings.Contains(env, want+"\n") {
			t.Errorf("Traefik's environment has no %s:\n%s", want, env)
		}
	}
	attach := h.sh("/", nil, `docker inspect -f '{{range .Config.Env}}{{println .}}{{end}}' traefik-attach-1`)
	for _, want := range []string{"NO_PROXY=netproxy\n", "no_proxy=netproxy\n"} {
		if !strings.Contains(attach, want) {
			t.Errorf("attach's environment has no %s:\n%s", want, attach)
		}
	}

	before := h.sh("/", nil, "docker inspect -f '{{.Id}}' traefik-traefik-1")
	h.sh(dir, proxied, "devopsy deploy")
	if after := h.sh("/", nil, "docker inspect -f '{{.Id}}' traefik-traefik-1"); after != before {
		t.Errorf("a deploy behind the proxy recreated Traefik")
	}
}

// contains: list has s.
func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
