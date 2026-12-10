//go:build e2e

package tests

import (
	"encoding/json"
	"strings"
	"testing"
)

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

// A visitor who came to the proxy in front over HTTPS (its
// X-Forwarded-Proto, which private keeps) is sent back, once the site
// answers again, to the https URL it asked for, whether the hold caught
// its port closed (the errors middleware) or its router gone (the
// catch-all): a 307 to http:// sends a POST's body in the clear to the
// proxy, whose redirect to https then makes it a GET.
func TestHoldPrivateKeepsScheme(t *testing.T) {
	h := traefik(t)
	h.front("front", "X-Front-Ip")
	for _, c := range []struct {
		name, stop string
		gone       bool
	}{
		{"schemeclosing", `docker kill -s TERM "$1" >/dev/null && sleep 0.5`, false},
		{"schemegone", `docker stop "$1" >/dev/null`, true},
	} {
		h.site(c.name, c.name+".example.com", append([]string{"services.<name>.loadbalancer.server.port=80"}, hold...), closing[0], closing[1:]...)
		h.sh("/", nil, c.stop, c.name)
		if c.gone {
			h.unrouted(c.name + "@docker")
		}
		out := h.sh("/", nil, `
			docker run --rm -q --network traefik curlimages/curl:8.15.0 -s -o /dev/null --max-time 60 -H "Host: $1.example.com" \
				-H 'X-Forwarded-Proto: https' -H 'X-Front-Ip: 192.0.2.80' \
				-w '%{http_code} %{time_total} %{redirect_url}' http://traefik:8083/ >/tmp/scheme &
			docker wait "$1" >/dev/null; sleep 4; docker start "$1" >/dev/null; wait; cat /tmp/scheme`, c.name)
		if a := parseAnswer(out); a.Code != 307 || a.Time < 2 || a.Location != "https://"+c.name+".example.com/" {
			t.Errorf("%s: %+v, want held until the start, then a 307 to https://%s.example.com/", c.name, a, c.name)
		}
	}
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
// (docs/private.md). Named private-<name>, it has the name Traefik gives
// its copy of the TLS router on private: the site must answer the proxy
// all the same, every time Traefik builds its routers.
//
// BUG (review round 2): Traefik keeps one of the two routers named
// private-<name>, either one from a build to the next, so the site
// answers the proxy or gets the catch-all's 404 by chance. Nothing says
// so: docs/private.md names no safe name, and nothing refuses the name.
func TestPrivateSecondRouterName(t *testing.T) {
	h := traefik(t)
	h.front("front", "X-Front-Ip")
	h.site("second", "second.example.com", []string{
		"routers.<name>.tls=true",
		"routers.private-<name>.rule=Host(`second.example.com`)",
		"routers.private-<name>.entrypoints=private",
	}, "")
	builds(t, h, "second", "second.example.com")
}

// A router on private alone, named private-<name> for another
// container's router <name> (another project's: internals/vet.md takes
// `<compose name>_<word>` for a name Traefik never makes up), never
// takes that router's place on private.
//
// BUG (review round 2): it has the name of Traefik's copy of <name> on
// private, and Traefik keeps either one, so the other site is off
// private by chance. The same holds on main for web-, websecure- and
// tunnel-; private adds a prefix, and splits every router of a
// tunnel-only server, which had one entrypoint before.
func TestPrivateOtherRouterName(t *testing.T) {
	h := traefik(t)
	h.front("front", "X-Front-Ip")
	h.site("victim_web", "victim.example.com", nil, "")
	h.site("private-victim_web", "other.example.com", []string{"routers.<name>.entrypoints=private"}, "")
	builds(t, h, "victim_web", "victim.example.com")
}

// builds: hostname answers a proxy on private through router's copy
// there, a router without TLS, each time Traefik builds its routers,
// which a site added makes it do.
func builds(t *testing.T, h host, router, hostname string) {
	t.Helper()
	for i, other := range []string{"", "b", "c", "d", "e"} {
		if other != "" {
			h.site(router+other, router+other+".example.com", nil, "")
		}
		var r struct {
			Rule string    `json:"rule"`
			TLS  *struct{} `json:"tls"`
		}
		_ = json.Unmarshal([]byte(h.api("/api/http/routers/private-"+router+"@docker")), &r)
		code := h.from("traefik", "-o", "/dev/null", "-w", "%{http_code}", "-H", "Host: "+hostname, "http://traefik:8083/")
		if code != "200" {
			t.Errorf("build %d: %s on private, want 200; private-%s is %s, TLS %v", i, code, router, r.Rule, r.TLS != nil)
		}
	}
}
