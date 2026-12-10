//go:build e2e

package tests

import (
	"strings"
	"testing"
)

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
