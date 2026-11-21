//go:build e2e

package tests

import (
	"strings"
	"testing"
)

// The project a custom domain passed from is told so at its next start
// for as long as its own site still serves the domain: that the domain
// is no longer its own, that the site that runs keeps serving it, and to
// release without it, which is what lets the other project's site go
// live.
//
// BUG (review round 3): the vet knows the old holder only by its entry
// on the line (from), which goes the moment the new holder's run finds
// no start of the old holder's from before the move, most often in the
// very start that moved the domain, its rerun. From then on, the new
// holder still waiting on the old holder's containers, the old holder
// reads "in use by another project on this server", whose only fix is to
// set its own TXT record: nothing says its release must drop the domain,
// so the two projects wait on each other with no word of what ends it.
func TestVetOldHolderToldToLetGo(t *testing.T) {
	h := take(t, scripts)
	const host = "shop.example.net"
	mine := vetBox{user: "devopsy-blog", compose: "blog-prod", name: "blog-prod-web-1", state: "running", hosts: []string{host}}
	got := runVetCases(t, h, []vetCase{{
		name: "the old holder's start once its starts from before the move ended, its site still serving the domain",
		// shop took the domain over from blog, and its run found no start
		// of blog's left: the entry is gone, and shop waits on blog's site.
		claims: host + " shop " + shopID + " waiting\n",
		file:   siteFile("blog-prod", host),
		steps:  []vetStep{{project: "blog", dns: map[string]string{host: shopID}, containers: []vetBox{mine}}},
	}})
	if !strings.Contains(got[0], host+" is no longer this project's") {
		t.Errorf("the project the domain passed from, its site still serving it, is not told the domain is no longer its own:\n%s", got[0])
	}
}
