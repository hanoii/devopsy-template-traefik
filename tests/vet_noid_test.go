//go:build e2e

package tests

import (
	"encoding/json"
	"strings"
	"testing"
)

// BUG (review round 3): a project with no id yet, whose file serves a
// custom domain, is refused as the admin's with a fix naming the compose
// file's name (shop-prod) as the project to give an id, where
// --project-users add takes the project's (shop): the admin's command,
// copied, names a project that does not exist.
func TestVetNoIDNamesTheProject(t *testing.T) {
	h, dir := project(t, "vetnoid", map[string]string{"PROXY_BASE_DOMAIN": "vm1.example.com"})
	h.sh(dir, nil, `devopsy t vet_settings`)
	data, err := json.Marshal(siteFile("shop-prod", "shop.example.net"))
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"DEVOPSY_DOOR_PROJECT": "shop", "DEVOPSY_DOOR_JOINABLE": "traefik"}
	_, said, code := h.run(dir, env, string(data), `.devopsy/lib/vet`)
	if code != 2 || !strings.Contains(said, "--project-users add for the project shop again") {
		t.Errorf("a custom domain of project shop, which has no id: exit %d, said:\n%s\nwant exit 2, the fix naming the project shop", code, said)
	}
}
