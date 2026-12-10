//go:build e2e

package tests

import (
	"fmt"
	"strings"
	"testing"
)

// The hold, as app-stop checked it by hand: a site naming hold@file is
// held through its app's stop, and nothing else is.

var hold = []string{"routers.<name>.middlewares=hold@file"}

// closing is a site that closes its port on SIGTERM and exits four
// seconds later, as an app finishing what is in flight does: Traefik
// keeps its router meanwhile, so a request meets the closed port (502).
var closing = []string{"busybox:1.37", "sh", "-c",
	`mkdir -p /www && echo ok >/www/index.html && httpd -f -p 80 -h /www & pid=$!
	trap 'kill $pid; sleep 4; exit 0' TERM
	wait $pid; wait $pid`}

// Router gone: a stopped container has none; the catch-all holds its
// host until it is back.
func TestHoldRouterGone(t *testing.T) {
	h := traefik(t)
	h.site("gone", "gone.example.com", hold, "")
	heldThrough(t, "https://gone.example.com/", h.during("https://gone.example.com/", "docker stop gone && sleep 6 && docker start gone"))
}

// Stops right after starts: every request held, never a 404 (a stop
// while the reader slept, Traefik's API a moment behind). Overlapping
// requests of one visitor, in rounds this quick, can use up its one redirect
// for a 502 no probe meets, so the page, a 307 with no Location, is allowed.
func TestHoldQuickRounds(t *testing.T) {
	h := traefik(t)
	h.site("rounds", "rounds.example.com", hold, "")
	var answers []answer
	for _, a := range h.during("https://rounds.example.com/",
		"for i in 1 2 3 4 5 6; do docker stop rounds; sleep 0.$i; docker start rounds; sleep $((i % 3)); done; sleep 2") {
		if a.Code != 307 || a.Location != "" {
			answers = append(answers, a)
		}
	}
	heldThrough(t, "https://rounds.example.com/", answers)
}

// The 502 at the stop: the router still there, its port closed.
func TestHoldClosedPort(t *testing.T) {
	h := traefik(t)
	h.site("closing", "closing.example.com", append([]string{"services.<name>.loadbalancer.server.port=80"}, hold...), closing[0], closing[1:]...)
	heldThrough(t, "https://closing.example.com/", h.during("https://closing.example.com/", "docker stop closing && sleep 3 && docker start closing"))
}

// A HostRegexp router is remembered by no read: its 502 while the app
// closes its port is held all the same, probed through every entrypoint
// (once the container is gone its host gets the usual 404: docs/hold.md).
func TestHoldHostRegexp(t *testing.T) {
	h := traefik(t)
	h.site("regexp", "HostRegexp(`^regexp[.]example[.]com$`)", append([]string{"services.<name>.loadbalancer.server.port=80"}, hold...), closing[0], closing[1:]...)
	out := h.sh("/", nil, `docker kill -s TERM regexp >/dev/null && sleep 0.5
		curl -sk -o /dev/null --max-time 60 --resolve regexp.example.com:443:127.0.0.1 -w '%{http_code} %{time_total} %{redirect_url}' https://regexp.example.com/ >/tmp/regexp &
		docker wait regexp >/dev/null && docker start regexp >/dev/null && wait && cat /tmp/regexp`)
	if a := parseAnswer(out); a.Code != 307 || a.Location != "https://regexp.example.com/" || a.Time < 2 {
		t.Errorf("%+v, want held until the start, then a 307 to the same URL", a)
	}
}

// A site's stop on a plain HTTP entrypoint, the tunnel's or the private
// one a proxy in front uses, its port closed and then its router gone:
// held until the start. The probes come from Traefik's loopback, past
// each entrypoint's allow list: refused, a 403 would read as the site
// being up. Its router is on both, as on a tunnel-only server, which
// Traefik splits into tunnel-<name> and private-<name>: the hold still
// finds the container carrying <name>, or the router gone would get the
// removed site's 404.
func TestHoldThroughTunnelAndPrivate(t *testing.T) {
	h := traefik(t)
	h.front("front", "X-Front-Ip")
	for _, ep := range []struct{ name, network, url string }{
		{"tunnel", "tunnel", "http://traefik.tunnel:8081/"},
		{"private", "traefik", "http://traefik:8083/"},
	} {
		labels := []string{"routers.<name>.entrypoints=tunnel,private", "services.<name>.loadbalancer.server.port=80"}
		for _, c := range []struct {
			name, stop string
			gone       bool
		}{
			{ep.name + "closing", `docker kill -s TERM "$1" >/dev/null && sleep 0.5`, false},
			{ep.name + "gone", `docker stop "$1" >/dev/null`, true},
		} {
			h.site(c.name, c.name+".example.com", append(labels, hold...), closing[0], closing[1:]...)
			h.sh("/", nil, c.stop, c.name)
			// Traefik drops a stopped site's router a moment later: until then a
			// request goes to its address, unheld.
			if c.gone {
				h.unrouted(c.name + "@docker")
			}
			out := h.sh("/", nil, `
				docker run --rm -q --network "$2" curlimages/curl:8.15.0 -s -o /dev/null --max-time 60 -H "Host: $1.example.com" \
					-w '%{http_code} %{time_total} %{redirect_url}' "$3" >/tmp/through &
				docker wait "$1" >/dev/null; sleep 4; docker start "$1" >/dev/null; wait; cat /tmp/through`, c.name, ep.network, ep.url)
			if a := parseAnswer(out); a.Code != 307 || a.Time < 2 || !strings.Contains(a.Location, c.name+".example.com") {
				t.Errorf("%s: %+v, want held until the start, then a 307 to the same URL", c.name, a)
			}
		}
	}
}

// A site whose router has a TLS label of its own (tls=true, or the
// tls.certresolver a site picks its resolver with) is held through its
// 502 and let go once its app answers again, whether its router names
// websecure or no entrypoint. Naming none, it is on private too, whose
// plain HTTP a TLS router never answers: the hold never probes it there,
// or the probe would meet the private catch-all, down, and the visitor
// would get the page while the site is up.
func TestHoldTLSRouter(t *testing.T) {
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

// A site whose router answers plain HTTP without its app, as a
// redirectscheme middleware does, is held through its 502 on websecure
// all the same, whether its router names web and websecure or no
// entrypoint. Naming none, it is on private too, and its copies sort
// private-<name> first, so the errors path probes through private: plain
// HTTP from Traefik's loopback, X-Forwarded-Proto http, which the
// redirect answers at once, the app down, and the visitor is let go
// before the site is back.
//
// Fails today, the second case (review round 2): the errors path picks
// the first of the host's entrypoints by router name, never the one the
// visitor came on.
func TestHoldRedirectScheme(t *testing.T) {
	h := traefik(t)
	for _, c := range []struct {
		name   string
		labels []string
	}{
		{"redirnamed", []string{"routers.<name>.entrypoints=web,websecure"}},
		{"redirdefault", nil},
	} {
		labels := append([]string{"middlewares.<name>-https.redirectscheme.scheme=https", "routers.<name>.middlewares=hold@file,<name>-https",
			"services.<name>.loadbalancer.server.port=80"}, c.labels...)
		h.site(c.name, c.name+".example.com", labels, closing[0], closing[1:]...)
		out := h.sh("/", nil, `docker kill -s TERM "$1" >/dev/null && sleep 0.5
			curl -sk -o /dev/null --max-time 40 --resolve "$1.example.com:443:127.0.0.1" -w '%{http_code} %{time_total} %{redirect_url}' "https://$1.example.com/" >"/tmp/$1" &
			docker wait "$1" >/dev/null && docker start "$1" >/dev/null && wait; cat "/tmp/$1"`, c.name)
		if a := parseAnswer(out); a.Code != 307 || a.Location != "https://"+c.name+".example.com/" || a.Time < 2 {
			t.Errorf("%s: %+v, want held until the start, then a 307 to the same URL", c.name, a)
		}
	}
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

// What is not held answers at once: a host never routed, a site without
// hold@file (its 404 and its 502 as before), a visitor asking not to be
// held; and a 502 the probe does not meet (a POST its app answers 502)
// is sent on once, then gets the page.
func TestHoldNot(t *testing.T) {
	h := traefik(t)
	h.site("plain", "plain.example.com", nil, "")
	h.site("plaindead", "plaindead.example.com", []string{"services.<name>.loadbalancer.server.port=81"}, "")
	h.site("dead", "dead.example.com", append([]string{"services.<name>.loadbalancer.server.port=81"}, hold...), "")
	h.site("postfail", "postfail.example.com", append([]string{"services.<name>.loadbalancer.server.port=80"}, hold...), "caddy:2-alpine", "sh", "-c",
		`printf '%s\n' ':80 {' '@post method POST' 'respond @post 502' 'respond 200' '}' >/tmp/Caddyfile && exec caddy run --config /tmp/Caddyfile`)
	h.site("stopped", "stopped.example.com", hold, "")
	h.sh("/", nil, "docker stop plain stopped >/dev/null")
	h.unrouted("plain@docker")
	h.unrouted("stopped@docker")
	// The hold answers X-Devopsy-Hold: no at once, from its own reads of
	// the routers, which may come a moment after the API's change.
	h.waitFor("the hold's read of stopped's router gone", func() bool {
		return h.request("https://stopped.example.com/", "-H", "X-Devopsy-Hold: no").Code == 503
	})

	for _, c := range []struct {
		name  string
		url   string
		extra []string
		code  int
		max   float64 // seconds
	}{
		{"never routed", "https://nowhere.example.com/", nil, 404, 1},
		// Within the reads due after a change of routers (settleWait).
		{"without hold@file, its router gone", "https://plain.example.com/", nil, 404, 6},
		{"without hold@file, its port closed", "https://plaindead.example.com/", nil, 502, 1},
		{"not held, its port closed", "https://dead.example.com/", []string{"-H", "X-Devopsy-Hold: no"}, 307, 1},
		{"not held, its router gone", "https://stopped.example.com/", []string{"-H", "X-Devopsy-Hold: no"}, 503, 6},
	} {
		a := h.request(c.url, c.extra...)
		if a.Code != c.code || a.Time > c.max || a.Location != "" {
			t.Errorf("%s: %+v, want %d within %gs and no Location", c.name, a, c.code, c.max)
		}
	}
	if a := h.request("https://postfail.example.com/form"); a.Code != 200 {
		t.Errorf("postfail's GET: %+v", a)
	}
	// As a browser follows it: the POST once again, then the page.
	if out := h.sh("/", nil, `curl -sk -L -d a=1 -o /tmp/postfail --resolve postfail.example.com:443:127.0.0.1 \
		-w '%{http_code} %{num_redirects} %{time_total} [%{redirect_url}]' https://postfail.example.com/form && grep -q 'Back in a moment' /tmp/postfail && echo ' page'`); !strings.HasPrefix(out, "307 1 0.") || !strings.HasSuffix(strings.TrimSpace(out), "[] page") {
		t.Errorf("a POST its app answers 502, followed: %s", out)
	}
	// The page, and the hold's mark domains reads.
	out := h.sh("/", nil, `curl -sk -D - --resolve dead.example.com:443:127.0.0.1 -H 'X-Devopsy-Hold: no' https://dead.example.com/`)
	if !strings.Contains(strings.ToLower(out), "x-devopsy-hold: down") || !strings.Contains(out, "Back in a moment") {
		t.Errorf("the page:\n%s", out)
	}
}

// A site removed (--destroy, a down) is held by neither way in, since nothing
// is left to bring its router back: a visitor gets the 404 once Traefik's API
// shows the router gone, and one held on the 502 at its stop is sent back to
// the URL once the container is removed, there to get the 404.
func TestHoldRemoved(t *testing.T) {
	h := traefik(t)
	h.site("removed", "removed.example.com", hold, "")
	h.site("rmclosing", "rmclosing.example.com", append([]string{"services.<name>.loadbalancer.server.port=80"}, hold...), closing[0], closing[1:]...)

	h.sh("/", nil, "docker rm -f removed >/dev/null")
	h.unrouted("removed@docker")
	// Within the reads due after a change of routers (settleWait).
	if a := h.request("https://removed.example.com/"); a.Code != 404 || a.Time > 6 {
		t.Errorf("removed, its router gone: %+v, want 404 within 6s", a)
	}

	// The 502 at the stop, then the container removed as a down does it,
	// the time counted from its removal.
	out := h.sh("/", nil, `docker kill -s TERM rmclosing >/dev/null && sleep 0.5
		curl -sk -o /dev/null --max-time 120 --resolve rmclosing.example.com:443:127.0.0.1 -w '%{http_code} %{redirect_url}' https://rmclosing.example.com/ >/tmp/rmclosing &
		docker wait rmclosing >/dev/null && docker rm rmclosing >/dev/null && start=$(date +%s); wait; echo "$(cat /tmp/rmclosing) $(( $(date +%s) - start ))"`)
	var code, took int
	var location string
	if fmt.Sscan(out, &code, &location, &took); code != 307 || location != "https://rmclosing.example.com/" || took > 8 {
		t.Errorf("removed at its stop: %q, want a 307 to the same URL within 8s of the removal", out)
	}
	h.unrouted("rmclosing@docker")
	if a := h.request("https://rmclosing.example.com/"); a.Code != 404 || a.Time > 6 {
		t.Errorf("removed at its stop, followed: %+v, want 404 within 6s", a)
	}
}

// What a site answers passes the hold's errors middleware as it comes: a
// streamed response in its pieces, a WebSocket's upgrade.
func TestHoldPassesThrough(t *testing.T) {
	h := traefik(t)
	h.site("stream", "stream.example.com", append([]string{"services.<name>.loadbalancer.server.port=80"}, hold...), "busybox:1.37", "sh", "-c",
		`mkdir -p /www/cgi-bin && printf '#!/bin/sh\necho "Content-Type: text/plain"\necho\necho one\nsleep 2\necho two\n' >/www/cgi-bin/stream &&
		chmod 755 /www/cgi-bin/stream && exec httpd -f -p 80 -h /www`)
	h.site("ws", "ws.example.com", hold, "")
	// Seconds from the request to each line.
	out := h.sh("/", nil, `start=$(date +%s%N); curl -skN --resolve stream.example.com:443:127.0.0.1 https://stream.example.com/cgi-bin/stream |
		while IFS= read -r l; do echo "$(( ($(date +%s%N) - start) / 100000000 )) $l"; done`)
	var first, second int
	var a, b string
	if n, _ := fmt.Sscan(out, &first, &a, &second, &b); n != 4 || a != "one" || b != "two" || first > 10 || second-first < 15 {
		t.Errorf("the stream, tenths of a second per line:\n%s", out)
	}
	out, _ = h.shErr("/", nil, `curl -sk -i -N --http1.1 --max-time 3 --resolve ws.example.com:443:127.0.0.1 -H 'Connection: Upgrade' -H 'Upgrade: websocket' \
		-H 'Sec-WebSocket-Version: 13' -H 'Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==' https://ws.example.com/echo`)
	if !strings.HasPrefix(out, "HTTP/1.1 101") {
		t.Errorf("the WebSocket's upgrade:\n%s", out)
	}
}

// holdingCompose is isolatedCompose with an app that closes its port on SIGTERM
// and exits four seconds later, held through its stop (hold@file), as the
// templates' apps are.
func holdingCompose(name, hostname string) string {
	return fmt.Sprintf(`services:
  web:
    image: busybox:1.37
    command:
      - sh
      - -c
      - |
        mkdir -p /www && echo ok >/www/index.html && httpd -f -p 80 -h /www & pid=$$!
        trap 'kill $$pid; sleep 4; exit 0' TERM
        wait $$pid; wait $$pid
    stop_grace_period: 15s
    labels:
      - traefik.enable=true
      - traefik.http.routers.%[1]s.rule=Host(%[2]s)
      - traefik.http.routers.%[1]s.middlewares=hold@file
      - traefik.http.services.%[1]s.loadbalancer.server.port=80
      - traefik.docker.network=%[1]s_proxy
    networks: [private, proxy]
networks:
  private: {internal: true}
  proxy: {name: %[1]s_proxy}
`, name, "`"+hostname+"`")
}

// A site on its own network is held through its recreate, as a release does it:
// its port closed, then its router gone, then a new container with a new address.
// Traefik stays on the network throughout, since a container naming it is always
// on it, so attach never disconnects it.
func TestHoldThroughRecreateOnOwnNetwork(t *testing.T) {
	h := traefik(t)
	h.compose("hr-iso", holdingCompose("hr-iso", "hr-iso.example.com"))
	h.routed("hr-iso@docker")
	h.waitFor("Traefik on the site", func() bool { return joined(h.proxyNetworks(), "hr-iso_proxy") })
	h.waitFor("the site answers", func() bool { return h.request("https://hr-iso.example.com/").Code == 200 })

	id := func() string { return strings.TrimSpace(h.sh("/", nil, `docker inspect -f '{{.Id}}' hr-iso-web-1`)) }
	before := id()
	heldThrough(t, "https://hr-iso.example.com/", h.during("https://hr-iso.example.com/",
		"cd /home/devopsy/sites/hr-iso && docker compose -p hr-iso up -d --force-recreate web && sleep 2"))
	if id() == before {
		t.Errorf("the same container %s: nothing was recreated", before)
	}
	if !joined(h.proxyNetworks(), "hr-iso_proxy") {
		t.Errorf("Traefik off the site's network after its recreate: %s", h.proxyNetworks())
	}
	if logs := h.sh("/", nil, "docker logs traefik-attach-1 2>&1"); strings.Contains(logs, "disconnected hr-iso_proxy") {
		t.Errorf("attach left the network during the site's recreate:\n%s", logs)
	}
}
