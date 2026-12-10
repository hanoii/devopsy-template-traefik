//go:build e2e

package tests

import (
	"regexp"
	"strings"
	"testing"
)

// A cache in front of a tunneled server takes the alias origin on the
// tunnel network of its own server, where the connectors send
// http://origin.tunnel:8081 (docs/private.md, In front of a tunneled
// server): there origin.tunnel names the cache alone.
//
// BUG (review, round 1, second reviewer): Traefik takes origin on the
// tunnel network of every server, so on the cache's server, a devopsy
// server running this template too, the cache shares the name with that
// server's Traefik: Docker's DNS answers origin.tunnel with both, and the
// connectors' requests reach Traefik past the cache.
func TestReviewOriginAliasShared(t *testing.T) {
	h := traefik(t)
	h.sh("/", nil, `docker run -d --name origincache --network tunnel --network-alias origin busybox:1.37 sleep 600 >/dev/null`)
	t.Cleanup(func() { _, _ = h.shErr("/", nil, `docker rm -f origincache >/dev/null`) })
	cache := strings.TrimSpace(h.sh("/", nil, `docker inspect -f '{{(index .NetworkSettings.Networks "tunnel").IPAddress}}' origincache`))
	out := h.sh("/", nil, `docker run --rm --network tunnel busybox:1.37 nslookup -type=a origin.tunnel 127.0.0.11 2>&1 || true`)
	var got []string
	for _, m := range regexp.MustCompile(`(?m)^Address:\s+([0-9.]+)\s*$`).FindAllStringSubmatch(out, -1) {
		got = append(got, m[1])
	}
	if strings.Join(got, " ") != cache {
		t.Errorf("origin.tunnel: %v, want the cache's %s alone\n%s", got, cache, out)
	}
}

// PROXY_PRIVATE_PORT on an address of the server's own, the proxy listed
// by its range: a request from that range gets in (a 404, no router for
// its host), on IPv4 and on IPv6, which check_settings takes
// ([fd00::2]:8083). Each address is on the host's lo and the request is
// sent from it, so its source is that address.
//
// BUG (review, round 1, second reviewer): Traefik's networks are IPv4
// only, so Docker publishes an IPv6 address through its userland proxy,
// and Traefik sees every connection come from the network's gateway,
// never the proxy's address: private-allow refuses the proxy (403). The
// IPv4 control, published through Docker's NAT, keeps the source and
// gets in. Would a gateway's range be listed, everything on the address
// would get in instead.
func TestReviewPrivateIPv6(t *testing.T) {
	h, dir := project(t, "privv6", nil)
	if out, err := docker("exec", h.name, "sh", "-c", `sysctl -qw net.ipv6.conf.all.disable_ipv6=0 net.ipv6.conf.lo.disable_ipv6=0 &&
		ip addr add 10.99.0.2/32 dev lo && ip -6 addr add fd00:99::2/128 dev lo`); err != nil {
		t.Fatalf("addresses on lo: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		_, _ = docker("exec", h.name, "sh", "-c", `ip addr del 10.99.0.2/32 dev lo; ip -6 addr del fd00:99::2/128 dev lo`)
	})
	for _, c := range []struct{ port, rng, url string }{
		{"10.99.0.2:8083", "10.99.0.0/24", "http://10.99.0.2:8083/"},
		{"[fd00:99::2]:8083", "fd00:99::/64", "http://[fd00:99::2]:8083/"},
	} {
		env := map[string]string{"PROXY_PRIVATE_PORT": c.port}
		h.sh(dir, env, "devopsy deploy")
		h.sh(dir, env, `devopsy proxies add front X-Front-Ip "$1"`, c.rng)
		code := h.sh("/", nil, `for i in $(seq 40); do
				c=$(curl -s -g -o /dev/null -w '%{http_code}' --max-time 5 -H 'Host: nothing.example.com' "$1") && [ "$c" != 000 ] && break
				sleep 0.25
			done; echo "$c"`, c.url)
		if strings.TrimSpace(code) != "404" {
			t.Errorf("%s, the proxy listed as %s: %s, want 404 (in, no router)", c.port, c.rng, code)
		}
		h.sh(dir, env, "devopsy proxies remove front")
	}
}
