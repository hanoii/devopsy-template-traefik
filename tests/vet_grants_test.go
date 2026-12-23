//go:build e2e

package tests

import (
	"fmt"
	"strings"
	"testing"
)

// A grant beside the claims a project already has: one changed while
// another project waits on the domain, one removed again, one on a domain
// the limit drops, and a mnt/grants edited by hand.
func TestVetGrantsAndClaims(t *testing.T) {
	h := take(t, scripts)
	const host = "shop.example.net"
	shopFile := siteFile("shop-prod", host)
	blogFile := siteFile("blog-prod", host)
	toShop := host + " shop " + shopID + "\n"
	toBlog := host + " blog " + blogID + "\n"
	cases := []vetCase{
		// A domain granted back to the project it passed from, while the
		// project it was granted to still waits on it: it moves back, and
		// the project that waited is refused from then on.
		{name: "a grant changed back while the other project waits", claims: host + " blog " + blogID + " waiting passed shop " + shopID + "\n",
			file: shopFile, steps: []vetStep{
				{grants: toShop, containers: []vetBox{{user: "devopsy-shop", compose: "shop-prod", name: "shop-prod-web-1", state: "running", hosts: []string{host}}}},
				{project: "blog", file: blogFile, grants: toShop, dns: map[string]string{host: blogID}},
			},
			want: `--- 1
devopsy: shop.example.net is now this project's, taken over from project blog
bump blog 0
again
exit 3
(the door runs it again)
asks containers
exit 0
claims:
  shop.example.net shop ` + shopID + `
--- 2
devopsy: error: shop.example.net is not this project's to serve on this server
problems 1
exit 1
claims:
  shop.example.net shop ` + shopID + `
`},
		// A grant to no project refuses the project that has the domain;
		// with the grant removed it has it again, with no lookup, until
		// another project's record takes it.
		{name: "no project's, then the record's again", claims: toShop, file: shopFile, steps: []vetStep{
			{grants: host + " - -\n", dns: map[string]string{host: shopID}},
			{},
			{project: "blog", file: blogFile, dns: map[string]string{host: blogID}},
		},
			want: `--- 1
devopsy: error: shop.example.net is not this project's to serve on this server
problems 1
exit 1
claims:
  shop.example.net shop ` + shopID + `
--- 2
exit 0
claims:
  shop.example.net shop ` + shopID + `
--- 3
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
		// A project at its limit lets go of a domain granted to another
		// project, which then takes it on the grant, its record never asked.
		{name: "a domain granted away, let go at the limit, taken on the grant", claims: toShop, file: siteFile("shop-prod", "new.example.net"), steps: []vetStep{
			{cap: 1, grants: toBlog, dns: map[string]string{"new.example.net": shopID}},
			{cap: 1, project: "blog", file: blogFile, grants: toBlog},
		},
			want: `--- 1
asks containers
asks dns new.example.net
devopsy: warning: shop.example.net is no longer kept for this project: no environment serves it, and the project is at this server's limit of 1 domain
devopsy: error: new.example.net cannot go live here yet: the project is at this server's limit of 1 domain, counting 1 domain it let go
bump shop 0
exit 3
claims:
  shop.example.net - - from shop ` + shopID + ` <=0
--- 2
asks containers
devopsy: shop.example.net is this project's, as this server's admin granted it
exit 0
claims:
  shop.example.net blog ` + blogID + `
`},
		// mnt/grants edited by hand into a form the command does not write
		// (a domain twice, tabs, a carriage return, a comment, a capital, a
		// wildcard, a dot at the end) refuses every start with a custom
		// domain, the project's own verified one included, as the admin's;
		// empty lines, more spaces and no last line break are read.
		{name: "a record of grants of no form the command writes", claims: toShop, file: shopFile, steps: []vetStep{
			{grants: toShop + toShop},
			{grants: host + "\tshop\t" + shopID + "\n"},
			{grants: host + " shop " + shopID + "\r\n"},
			{grants: "# granted by hand\n" + toShop},
			{grants: "Shop.example.net shop " + shopID + "\n"},
			{grants: "*.example.net - -\n"},
			{grants: host + ". - -\n"},
			{grants: "\n\n" + host + "   shop   " + shopID},
		},
			want: func() string {
				var b strings.Builder
				for i := 1; i <= 7; i++ {
					fmt.Fprintf(&b, "--- %d\ndevopsy: error: this server's check of the project's Traefik labels cannot read its record of granted domains (mnt/grants)\nexit 2\nclaims:\n  %s", i, toShop)
				}
				return b.String() + "--- 8\nexit 0\nclaims:\n  " + toShop
			}()},
	}
	got := runVetCases(t, h, cases)
	for i, c := range cases {
		if got[i] != c.want {
			t.Errorf("%s:\n%s\nwant:\n%s", c.name, got[i], c.want)
		}
	}
}

// grantProject is a copy of the template with the vet's settings and a
// project user's id where devopsy keeps it (app's, in idDir), for `domains
// grant`.
func grantProject(t *testing.T, name, idDir, id string) (host, string) {
	t.Helper()
	h, dir := project(t, name, map[string]string{"PROXY_BASE_DOMAIN": "vm1.example.com"})
	h.sh(dir, nil, `devopsy t vet_settings`)
	h.sh("/", nil, `mkdir -p "$1" && printf '%s' "$2" >"$1/devopsy-app"`, idDir, id)
	t.Cleanup(func() { h.sh("/", nil, `rm -f "$1/devopsy-app"`, idDir) })
	return h, dir
}

// Bug: `domains grant` writes whatever the project's id file holds, never
// checked as an id (lib/vet's --grant, lib/vet.jq's mode grant), so an id
// file that holds no id (devopsy-cli's docs/project-users.md: "an id file
// that holds no id of that form is an error") leaves a line in mnt/grants
// that neither a start nor `domains grant` reads again: every project's
// start with a custom domain is refused as the admin's, and `domains grant
// --dns` cannot take the line out. A grant that cannot be read back must
// be refused, mnt/grants left as it was.
func TestVetGrantRefusesAnIDOfNoForm(t *testing.T) {
	for name, id := range map[string]string{"empty": "", "short": "5f3a9c1e7d2b4a6\n", "two lines": shopID + "\nother.example.net app " + shopID + "\n"} {
		t.Run(name, func(t *testing.T) {
			h, dir := grantProject(t, "vetgrantid", "/home/devopsy/.config/devopsy/door/ids", id)
			_, said, code := h.run(dir, nil, "", `devopsy domains grant granted.example.net app`)
			if code == 0 {
				t.Errorf("domains grant passed on an id of no form (%q): %s", id, said)
			}
			if got, _ := h.shErr(dir, nil, `cat .devopsy/mnt/grants 2>/dev/null`); got != "" {
				t.Errorf("mnt/grants after a grant refused:\n%s", got)
			}
			if _, said, code := h.run(dir, nil, "", `devopsy domains grant granted.example.net --dns`); code != 0 {
				t.Errorf("domains grant --dns after it: exit %d: %s", code, said)
			}
		})
	}
}

// Bug: `domains grant` reads the project's id under XDG_CONFIG_HOME or
// ~/.config alone (lib/vet's --grant), while devopsy keeps the door's
// directory under DEVOPSY_HOME first (devopsy-cli's doorDirShell,
// internal/remote/keys.go), so on a server whose deploy user sets
// DEVOPSY_HOME no project can be granted a domain, or a grant takes an id
// left under ~/.config.
func TestVetGrantReadsTheIDUnderDevopsyHome(t *testing.T) {
	h, dir := grantProject(t, "vetgranthome", "/home/devopsy/devopsy-home/door/ids", shopID)
	_, said, code := h.run(dir, map[string]string{"DEVOPSY_HOME": "/home/devopsy/devopsy-home"}, "", `.devopsy/lib/vet --grant granted.example.net app`)
	if code != 0 {
		t.Errorf("lib/vet --grant with DEVOPSY_HOME set: exit %d: %s", code, said)
	}
	if got, _ := h.shErr(dir, nil, `cat .devopsy/mnt/grants 2>/dev/null`); got != "granted.example.net app "+shopID+"\n" {
		t.Errorf("mnt/grants:\n%s", got)
	}
}

// `domains grant` and the lock of mnt/claims: refused, with nothing
// written, while a start holds the lock past its wait; grants made at
// once each land; a write cut short before (mnt/grants.tmp left) is in
// no later one's way.
func TestVetGrantsUnderTheLock(t *testing.T) {
	h, dir := grantProject(t, "vetgrantlock", "/home/devopsy/.config/devopsy/door/ids", shopID)
	t.Cleanup(func() { _, _ = h.shErr("/", nil, `pkill -f 'sleep 600[2]'; true`) })
	if out, err := docker("exec", "-d", "-u", "devopsy", "-w", dir, h.name, "flock", ".devopsy/mnt/claims.lock", "sleep", "6002"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	h.sh("/", nil, `for i in $(seq 100); do pgrep -f 'sleep 600[2]' >/dev/null && exit 0; sleep 0.1; done; exit 1`)
	if _, said, code := h.run(dir, nil, "", `devopsy domains grant granted.example.net app`); code == 0 || !strings.Contains(said, "busy") {
		t.Errorf("domains grant with the lock held: exit %d: %s", code, said)
	}
	if got, _ := h.shErr(dir, nil, `cat .devopsy/mnt/grants 2>/dev/null`); got != "" {
		t.Errorf("mnt/grants after a grant refused:\n%s", got)
	}
	h.sh("/", nil, `pkill -f 'sleep 600[2]'; for i in $(seq 100); do pgrep -f 'sleep 600[2]' >/dev/null || exit 0; sleep 0.1; done; exit 1`)

	h.sh(dir, nil, `echo 'cut short' >.devopsy/mnt/grants.tmp
for i in 1 2 3 4 5 6 7 8; do devopsy domains grant "d$i.example.net" app >/dev/null 2>&1 & done; wait`)
	want := ""
	for i := 1; i <= 8; i++ {
		want += fmt.Sprintf("d%d.example.net app %s\n", i, shopID)
	}
	if got := h.sh(dir, nil, `cat .devopsy/mnt/grants`); got != want {
		t.Errorf("mnt/grants after 8 grants at once:\n%s\nwant:\n%s", got, want)
	}
}
