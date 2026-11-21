//go:build e2e

package tests

import (
	"fmt"
	"strings"
	"testing"
)

// BUG (review round 3): tombstones escape the cap. A project at the cap
// that judges a file of fresh custom domains (the door's judge request
// starts nothing, and a wildcard TXT record verifies any number of names)
// drops its old ones to tombstones naming it, and a tombstone goes only
// once no start of the project's from before the drop runs. One start the
// project keeps running (an attached `docker compose up`, a build that
// never ends) holds generation 0 for good, so every drop after it stays:
// mnt/claims grows by the cap at each judge, without bound, and every
// project's vet parses all of it and probes each of its entries, until
// vets of other projects run past the door's bound. Here the cap is 1 and
// five judges of fresh hosts leave four tombstones of shop's.
func TestVetTombstonesBoundedByCap(t *testing.T) {
	h := take(t, scripts)
	var steps []vetStep
	const n = 5
	for i := 1; i <= n; i++ {
		host := fmt.Sprintf("x%d.example.net", i)
		steps = append(steps, vetStep{cap: 1, file: siteFile("shop-prod", host), dns: map[string]string{host: shopID}, held: []string{"shop 0"}})
	}
	got := runVetCases(t, h, []vetCase{{name: "fresh hosts judged at the cap", file: siteFile("shop-prod", "x1.example.net"), steps: steps}})
	log := got[0]
	last := log[strings.LastIndex(log, "claims:\n")+len("claims:\n"):]
	tombs := 0
	for _, l := range strings.Split(strings.TrimSpace(last), "\n") {
		if strings.Contains(l, " - - from shop ") {
			tombs++
		}
	}
	if tombs > 1 {
		t.Errorf("after %d judges of fresh hosts at a cap of 1, a start of generation 0 still running, mnt/claims holds %d tombstones of shop's, more than the cap:\n%s", n, tombs, log)
	}
}
