//go:build e2e

package tests

import "testing"

// What a project waits on or is counted for ends by its own tries
// alone, with nothing running and no other project's start to stamp or
// bump for it: a domain it let go whose record also names another
// project, a domain waiting that its file no longer serves, a domain let
// go whose project's counter is gone, and a domain of a project gone that
// still waited on a live one.
func TestVetDrains(t *testing.T) {
	h := take(t, scripts)
	const host = "shop.example.net"
	shop := map[string]string{"x2.example.net": shopID}
	cases := []vetCase{
		// The limit counts a domain let go by the project's own entry
		// alone: another project's entry beside it, its counter not past
		// it, holds nothing of this project's, and is bumped all the same.
		{name: "a domain let go that another project's start still holds counts by the project's own entry", counters: "shop 1\nblog 5\n",
			claims: "x1.example.net - - from shop " + shopID + " <=0 from blog " + blogID + " <=5\n",
			file:   siteFile("shop-prod", "x2.example.net"), steps: []vetStep{
				{cap: 1, dns: shop},
			},
			want: `--- 1
asks dns x2.example.net
asks containers
devopsy: x2.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
bump blog 5
exit 0
claims:
  x1.example.net - - from blog ` + blogID + ` <=5
  x2.example.net shop ` + shopID + `
`},
		// A domain waiting that the file serves no more is let go at the
		// limit, counts until the try after, and goes.
		{name: "a domain waiting, let go at the limit, counts until the next try", claims: "x1.example.net shop " + shopID + " waiting from blog " + blogID + "\n",
			file: siteFile("shop-prod", "x2.example.net"), steps: []vetStep{
				{cap: 1, dns: shop},
				{cap: 1, dns: shop},
			},
			want: `--- 1
asks containers
asks dns x2.example.net
devopsy: warning: x1.example.net is no longer kept for this project: no environment serves it, and the project is at this server's limit of 1 domain
devopsy: error: x2.example.net cannot go live here yet: the project is at this server's limit of 1 domain, counting 1 domain it let go
bump blog 0
bump shop 0
exit 3
claims:
  x1.example.net - - from blog ` + blogID + ` <=0 from shop ` + shopID + ` <=0
--- 2
asks dns x2.example.net
asks containers
devopsy: x2.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
exit 0
claims:
  x2.example.net shop ` + shopID + `
`},
		// A counter that is gone reads as 0, and the bump makes it again.
		{name: "a domain let go whose project's counter is gone", claims: "x1.example.net - - from shop " + shopID + " <=3\n",
			file: siteFile("shop-prod", "x2.example.net"), steps: []vetStep{
				{cap: 1, dns: shop},
				{cap: 1, dns: shop},
			},
			want: `--- 1
asks dns x2.example.net
devopsy: error: x2.example.net cannot go live here yet: the project is at this server's limit of 1 domain, counting 1 domain it let go
bump shop 3
exit 3
claims:
  x1.example.net - - from shop ` + shopID + ` <=3
--- 2
asks dns x2.example.net
asks containers
devopsy: x2.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
exit 0
claims:
  x2.example.net shop ` + shopID + `
`},
		// A project gone leaves its waiting domain to whoever verifies it
		// next, who waits on the live project it passed from and no longer
		// on the one gone.
		{name: "a waiting domain of a project gone, taken with the live project's entry", counters: "blog 1\n",
			claims: host + " gone 2222222222222222 waiting passed blog " + blogID + " from blog " + blogID + " <=1\n",
			file:   siteFile("shop-prod", host), steps: []vetStep{
				{dns: map[string]string{host: shopID}},
			},
			want: `--- 1
asks dns shop.example.net
devopsy: shop.example.net is verified as this project's: keep its DNS record as long as the site uses the domain
bump blog 1
again
exit 3
(the door runs it again)
asks containers
exit 0
claims:
  shop.example.net shop ` + shopID + `
`},
	}
	got := runVetCases(t, h, cases)
	for i, c := range cases {
		if got[i] != c.want {
			t.Errorf("%s:\n%s\nwant:\n%s", c.name, got[i], c.want)
		}
	}
}
