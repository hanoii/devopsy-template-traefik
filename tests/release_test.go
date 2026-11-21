//go:build e2e

package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// target is the deploy user's own host as a server: what a release to it
// goes through is a release to any server (an upload over SSH, the
// activation, shared/, the run step).
const target = "@devopsy@localhost:prod"

// The template released as to a server, on a scripts host: what only a
// release does. check refuses a setting before the switch, the previous
// release staying current; mnt's entries go to Traefik's user on every
// release; the vet runs from the current release, as the admin names it,
// on the settings its deploy wrote, the curl image it names fetched; the proxy role is the host's one; a site's import gets the
// base domain Traefik exports; --reload applies a changed setting.
func TestRelease(t *testing.T) {
	h, dir := project(t, "traefik", nil)
	t.Cleanup(func() { _, _ = h.shErr(dir, nil, "devopsy "+target+" --destroy --yes") })
	vars := map[string]string{"PROXY_LE_ACME_EMAIL": "admin@example.com", "PROXY_PUBLIC_IP": "203.0.113.10", "PROXY_BASE_DOMAIN": "vm1.example.com"}
	h.sh(dir, vars, "devopsy "+target+" --vars set PROXY_LE_ACME_EMAIL PROXY_PUBLIC_IP PROXY_BASE_DOMAIN")
	h.sh(dir, nil, "devopsy "+target+" --release --yes")
	base := "/home/devopsy/traefik/prod"
	first := strings.TrimSpace(h.sh(base, nil, "basename $(readlink -f current)/.."))

	whoami, err := os.ReadFile(filepath.Join("testdata", "vet", "whoami-base.json"))
	if err != nil {
		t.Fatal(err)
	}
	if out, said, code := h.run("/", map[string]string{"DEVOPSY_DOOR_JOINABLE": "traefik"}, string(whoami), base+"/current/.devopsy/lib/vet"); code != 0 || out != "" {
		t.Errorf("the vet of the release: exit %d, stdout %q, stderr:\n%s", code, out, said)
	}
	// The image the vet's DNS runs in (the tools profile's curl), which it
	// never pulls, is on the host: the release fetched it.
	if out, err := h.shErr(base, nil, `docker image inspect --format x "$(cat shared/mnt/vet/curl-image)"`); err != nil {
		t.Errorf("the vet's curl image after a release: %v: %s", err, out)
	}

	// mnt's entries are Traefik's user's; a file put there by hand (as
	// root) is given to it too, by the next activation (the --reload
	// below).
	// The uid the server gave the environment, which every service runs as.
	uid := strings.TrimSpace(h.sh(base, nil, `docker inspect -f '{{.Config.User}}' traefik-prod-traefik-1`))
	if owners := h.sh(base, nil, `stat -c '%u:%g %n' shared/mnt/letsencrypt shared/mnt/acmedns`); strings.Count(owners, uid+" ") != 2 {
		t.Errorf("mnt's owners after a release:\n%s", owners)
	}
	if out, err := docker("exec", h.name, "touch", base+"/shared/mnt/letsencrypt/by-hand.json"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	// A setting check refuses: the release fails before its switch.
	h.sh(dir, map[string]string{"PROXY_CERTRESOLVER": "letsencrypt"}, "devopsy "+target+" --vars set PROXY_CERTRESOLVER")
	if out, err := h.shErr(dir, nil, "devopsy "+target+" --release --yes"); err == nil || !strings.Contains(out, "PROXY_CERTRESOLVER must be") {
		t.Errorf("a release with a bad resolver: %v\n%s", err, out)
	}
	if now := strings.TrimSpace(h.sh(base, nil, "basename $(readlink -f current)/..")); now != first {
		t.Errorf("current moved to %s from %s", now, first)
	}
	if ps := h.sh(dir, nil, "devopsy "+target+" ps --format '{{.Service}} {{.State}}'"); !strings.Contains(ps, "traefik running") {
		t.Errorf("Traefik not running after the refusal:\n%s", ps)
	}
	h.sh(dir, nil, "devopsy "+target+" --vars unset PROXY_CERTRESOLVER")

	// A second proxy on the host is refused.
	other := project2(t, h, "traefik2")
	if out, err := h.shErr(other, vars, "devopsy "+target+" --vars set PROXY_LE_ACME_EMAIL && devopsy "+target+" --release --yes"); err == nil || !strings.Contains(out, "role proxy is held by traefik-prod") {
		t.Errorf("a second proxy: %v\n%s", err, out)
	}

	// A site importing the base domain gets Traefik's at its release (its
	// own URL the site's env capability builds from it).
	site := "/home/devopsy/site"
	h.sh("/", nil, `mkdir -p "$1/.devopsy" && cd "$1/.devopsy" && printf '%s\n' 'project: site' 'defaults:' '  mode: image' '  release: up -d --wait' 'environments:' '  prod: {}' >config.yaml &&
		printf '%s\n' 'services:' '  web:' '    image: traefik/whoami:v1.11' '    labels:' '      - devopsy.import.PROXY_BASE_DOMAIN=proxy/BASE_DOMAIN' '    networks: [traefik]' 'networks:' '  traefik:' '    external: true' >compose.yaml`, site)
	t.Cleanup(func() { _, _ = h.shErr(site, nil, "devopsy "+target+" --destroy --yes") })
	h.sh(site, nil, "devopsy "+target+" --release --yes")
	if env := h.sh("/home/devopsy/site/prod", nil, "cat current/../devopsy-target.env"); !strings.Contains(env, "PROXY_BASE_DOMAIN='vm1.example.com'") {
		t.Errorf("the site's imports:\n%s", env)
	}

	// --reload applies a changed setting (reload: deploy).
	h.sh(dir, map[string]string{"PROXY_READ_TIMEOUT": "7s"}, "devopsy "+target+" --vars set PROXY_READ_TIMEOUT && devopsy "+target+" --reload")
	if env := h.sh(dir, nil, "devopsy "+target+" exec -T traefik env"); !strings.Contains(env, "READTIMEOUT=7s") {
		t.Errorf("Traefik's environment after --reload:\n%s", env)
	}
	if owner := h.sh(base, nil, `stat -c '%u:%g' shared/mnt/letsencrypt/by-hand.json`); strings.TrimSpace(owner) != uid {
		t.Errorf("a file put in by hand: %s", owner)
	}
}

// project2 is another copy of the template on h, beside a test's own.
func project2(t *testing.T, h host, name string) string {
	t.Helper()
	dir, err := newProject(h.name, name, nil)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// Traefik released as to a server, so under its compose project there, traefik-prod,
// not the tests' traefik: the network-scoped names, attach's project and its script
// through current. A site routes and Traefik joins its network, a connector gets
// through the tunnel's entrypoint, a release changing lib/attach reaches attach, and
// a rollback brings back the script and goes on working.
func TestReleasedTraefikRoutes(t *testing.T) {
	h, dir := project(t, "traefik", nil)
	const target = "@devopsy@localhost:prod"
	t.Cleanup(func() { _, _ = h.shErr(dir, nil, "devopsy "+target+" --destroy --yes") })
	vars := map[string]string{"PROXY_LE_ACME_EMAIL": "admin@example.com", "PROXY_PUBLIC_IP": "203.0.113.10"}
	h.sh(dir, vars, "devopsy "+target+" --vars set PROXY_LE_ACME_EMAIL PROXY_PUBLIC_IP")
	h.sh(dir, nil, "devopsy "+target+" --release --yes")
	h.routed("devopsy-api@file")
	onSite := func(network string) bool {
		return joined(h.networksOf("traefik-prod-traefik-1"), network)
	}
	h.isolated("rl-iso", "rl-iso.example.com")
	h.waitFor("Traefik on the site", func() bool { return onSite("rl-iso_proxy") })
	h.waitFor("the site", func() bool { return h.request("https://rl-iso.example.com/").Code == 200 })
	if code := h.from("tunnel", "-o", "/dev/null", "-w", "%{http_code}", "-H", "Host: nothing.example.com", "http://traefik.tunnel:8081/"); code != "404" {
		t.Errorf("a connector on the tunnel's entrypoint: %s, want 404", code)
	}

	script := func() string { return h.sh("/", nil, `docker exec traefik-prod-attach-1 tail -n 1 /attach`) }
	h.sh(dir, nil, `printf '# changed\n' >>.devopsy/lib/attach`)
	h.sh(dir, nil, "devopsy "+target+" --release --yes")
	if got := script(); !strings.Contains(got, "# changed") {
		t.Errorf("attach after a release changing its script: %s", got)
	}
	h.isolated("rm-iso", "rm-iso.example.com")
	h.waitFor("Traefik on a site after the release", func() bool { return onSite("rm-iso_proxy") })

	h.sh(dir, nil, "devopsy "+target+" --rollback --yes")
	if got := script(); strings.Contains(got, "# changed") {
		t.Errorf("attach after the rollback: %s", got)
	}
	h.isolated("rn-iso", "rn-iso.example.com")
	h.waitFor("Traefik on a site after the rollback", func() bool { return onSite("rn-iso_proxy") })
	h.waitFor("every site after the rollback", func() bool {
		return h.request("https://rl-iso.example.com/").Code == 200 && h.request("https://rn-iso.example.com/").Code == 200
	})
}
