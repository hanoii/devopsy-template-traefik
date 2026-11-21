//go:build e2e

package tests

import "testing"

// Review (round 1, Opus), a bug kept failing: another project's container
// whose labels hold no traefik.* key at all, only a key with a character
// that is not plain ASCII (from its compose file, which the door never
// vets without a traefik.* label, or from its image), fails the
// label-shape check (shapeof's labelproblems, keychars on every key), so
// it counts as serving every custom domain: every other project's first
// claim and every move waits on the admin's code while it exists, a
// container any project user can start through the door.
func TestVetReviewPlainLabelBlocksNoOne(t *testing.T) {
	h := take(t, scripts)
	const host = "shop.example.net"
	cases := []vetCase{
		{name: "another project's container with a non-ASCII key of no traefik.* label", claims: host + " shop " + shopID + " waiting\n",
			file: siteFile("shop-prod", host), steps: []vetStep{
				{clear: []vetBox{{user: "devopsy-blog", compose: "blog-prod", name: "blog-prod-app-1", state: "running",
					labels: map[string]any{"org.example.caf\u00e9": "x"}}}},
			},
			want: `--- 1
asks lock
asks stamp
asks containers2
writes
problems 0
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
