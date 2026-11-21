//go:build e2e

package tests

import (
	"fmt"
	"strings"
	"testing"
)

// lastClaims is mnt/claims as a case's last step left it, from the
// driver's output.
func lastClaims(out string) string {
	i := strings.LastIndex(out, "claims:\n")
	if i < 0 {
		return ""
	}
	return out[i+len("claims:\n"):]
}

// mnt/claims does not grow with every domain a project ever held: what
// the limit drops (a tombstone, `host - - from <project> <id>`) goes once
// no start of the project begun before the drop runs.
//
// Fails today, a bug: a tombstone is drained only once its project's
// counter is past its number, and a counter is bumped only for a line
// another project waits on, so the tombstones of a project nobody takes a
// domain from stay for good. A project with one wildcard TXT record adds
// as many lines as the limit with each start or judge of new names,
// without bound, and every project's vet reads them all under
// mnt/claims.lock.
func TestVetDroppedDomainsGo(t *testing.T) {
	h := take(t, scripts)
	var steps []vetStep
	for i := 1; i <= 4; i++ {
		a, b := fmt.Sprintf("a%d.example.net", i), fmt.Sprintf("b%d.example.net", i)
		steps = append(steps, vetStep{cap: 2, file: siteFile("shop-prod", a, b), containers: []vetBox{},
			dns: map[string]string{a: shopID, b: shopID}})
	}
	got := runVetCases(t, h, []vetCase{
		{name: "a project changing its domains at the limit, four times", file: siteFile("shop-prod", "a1.example.net"), steps: steps},
	})[0]
	left := lastClaims(got)
	for _, gone := range []string{"a1.example.net", "b1.example.net", "a2.example.net", "b2.example.net"} {
		if strings.Contains(left, gone) {
			t.Errorf("mnt/claims still holds %s, dropped two starts ago with no start of the project running:\n%s", gone, left)
		}
	}
}
