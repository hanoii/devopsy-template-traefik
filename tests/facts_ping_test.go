package tests

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Review round 1 (Mythos), a bug: the ping's router (devopsy-ping, which
// deploy writes with the rule Host(`ping.invalid`)) is a router with a host
// like any site's to lib/facts, so `domains` without a project lists
// ping.invalid among the hosts Traefik routes: it checks its DNS and its
// certificate, says to point its DNS at the server and to run --retry, puts
// it in the --probe line, and with --retry asks Traefik for a certificate
// for it on every run; never valid, it also keeps the retry request from
// ever being removed. The retry's own routers and the wildcard's probe are
// left out already; the ping's is not.
//
// lib/facts --all lists the hosts of sites, never the name Traefik's ping
// answers on. No build tag: it runs the script's jq filter on routers as
// Traefik's API gives them, with no Docker.
func TestFactsLeaveThePingOut(t *testing.T) {
	t.Parallel()
	jq, err := exec.LookPath("jq")
	if err != nil {
		t.Skip("jq is needed")
	}
	script, err := os.ReadFile(filepath.Join(repoRoot, ".devopsy", "lib", "facts"))
	if err != nil {
		t.Fatal(err)
	}
	// The filter as the script holds it: from the line filter=' to the line
	// that closes its quote.
	_, rest, ok := strings.Cut(string(script), "\nfilter='\n")
	filter, _, closed := strings.Cut(rest, "\n'\n")
	if !ok || !closed {
		t.Fatal("lib/facts holds no filter='...' to run")
	}
	routers := `[
		{"name": "shop@docker", "rule": "Host(` + "`shop.example.com`" + `)", "entryPoints": ["websecure"], "service": "shop", "tls": {"certResolver": "le-http01"}},
		{"name": "devopsy-ping@file", "rule": "Host(` + "`ping.invalid`" + `)", "entryPoints": ["private"], "service": "ping@internal"}
	]`
	cmd := exec.Command(jq, "-s", "--arg", "ip", "192.0.2.1", "--arg", "default", "le-http01",
		"--arg", "retries", "", "--arg", "all_hosts", "1", filter, "--args")
	cmd.Stdin = strings.NewReader(routers + "\n{}\n")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("the filter: %v", err)
	}
	var facts struct{ Hosts []struct{ Host string } }
	if err := json.Unmarshal(out, &facts); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var hosts []string
	for _, h := range facts.Hosts {
		hosts = append(hosts, h.Host)
	}
	if got := strings.Join(hosts, " "); got != "shop.example.com" {
		t.Errorf("the hosts Traefik routes: %q, want only shop.example.com", got)
	}
}
