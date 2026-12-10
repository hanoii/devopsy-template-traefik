//go:build e2e

package tests

import (
	"strings"
	"testing"
)

// A site whose router has a TLS label of its own (tls=true, or the
// tls.certresolver a site picks its resolver with) is held through its
// 502 and let go once its app answers again, whether its router names
// websecure or no entrypoint.
//
// BUG (review, round 1): naming no entrypoint, the router is now on
// private too, and the hold probes a 502's URL through the first of the
// router's entrypoints with a probe (hold.go, ServeHTTP: "the router
// serves it the same on any of them"), which is private, its copy sorting
// first in the API. A TLS router never matches private's plain HTTP, so
// the probe meets the private catch-all, which answers it down for a host
// present: the visitor is never sent back, and gets the page after 90 s
// while the site is up. The same site naming websecure alone passes.
func TestReviewHoldTLSRouterOnDefaultEntrypoints(t *testing.T) {
	h := traefik(t)
	for _, c := range []struct {
		name   string
		labels []string
	}{
		{"tlsnamed", []string{"routers.<name>.entrypoints=websecure"}},
		{"tlsdefault", nil},
	} {
		labels := append([]string{"routers.<name>.tls=true", "services.<name>.loadbalancer.server.port=80"}, c.labels...)
		h.site(c.name, c.name+".example.com", append(labels, hold...), closing[0], closing[1:]...)
		out := h.sh("/", nil, `docker kill -s TERM "$1" >/dev/null && sleep 0.5
			curl -sk -o /dev/null --max-time 40 --resolve "$1.example.com:443:127.0.0.1" -w '%{http_code} %{time_total} %{redirect_url}' "https://$1.example.com/" >"/tmp/$1" &
			docker wait "$1" >/dev/null && docker start "$1" >/dev/null && wait; cat "/tmp/$1"`, c.name)
		if a := parseAnswer(out); a.Code != 307 || a.Location != "https://"+c.name+".example.com/" || a.Time < 2 {
			t.Errorf("%s: %+v, want held until the start, then a 307 to the same URL", c.name, a)
		}
	}
}

// The private entrypoint as published by default, on the host's loopback:
// a request from the host itself is refused, since it reaches Traefik
// from its network's gateway, never from Traefik's own loopback, the one
// address let in with no proxy listed.
//
// From a proxy listed with a header of its own, a request without that
// header keeps the X-Forwarded-For it came with, where websecure, which
// does not trust that proxy for forwarded headers, drops it: the private
// entrypoint's static trust covers every private range, whatever header a
// proxy was added with.
func TestReviewPrivateFromHostAndForwardedFor(t *testing.T) {
	h := traefik(t)
	h.site("privxff", "privxff.example.com", nil, "")
	if code := h.sh("/", nil, `curl -s -o /dev/null -w '%{http_code}' -H 'Host: privxff.example.com' http://127.0.0.1:8083/`); code != "403" {
		t.Errorf("from the host's loopback, no proxy listed: %s, want 403", code)
	}

	subnet := strings.TrimSpace(h.sh("/", nil, `docker network inspect -f '{{range .IPAM.Config}}{{.Subnet}}{{end}}' traefik`))
	h.sh(proxy, nil, `devopsy proxies add front X-Front-Ip "$1"`, subnet)
	t.Cleanup(func() {
		_, _ = h.shErr(proxy, nil, "devopsy proxies | grep -q '^front[[:space:]]' && devopsy proxies remove front")
	})
	h.routed("privxff@docker")
	secure := h.from("traefik", "--connect-to", "privxff.example.com:443:traefik:443", "-H", "X-Forwarded-For: 192.0.2.66", "https://privxff.example.com/")
	private := h.from("traefik", "-H", "Host: privxff.example.com", "-H", "X-Forwarded-For: 192.0.2.66", "http://traefik:8083/")
	if strings.Contains(header(secure, "X-Forwarded-For"), "192.0.2.66") {
		t.Errorf("on websecure, a proxy with a header of its own passed X-Forwarded-For on:\n%s", secure)
	}
	// BUG (review, round 1), low: on private the same request's
	// X-Forwarded-For reaches the site, leftmost, as its visitor's.
	if strings.Contains(header(private, "X-Forwarded-For"), "192.0.2.66") {
		t.Errorf("on private, a proxy with a header of its own passed X-Forwarded-For on without its header:\n%s", private)
	}
	h.sh(proxy, nil, "devopsy proxies remove front")
}
