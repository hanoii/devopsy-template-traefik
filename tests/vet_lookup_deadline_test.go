//go:build e2e

package tests

import (
	"encoding/json"
	"testing"
)

// A DNS lookup past its own deadline (timeout, dnswait + 20 seconds) is
// a lookup that timed out, for now: each host's answer "timed out", the
// refusal the project's, of the moment, and no container left running.
//
// The bug (review, round 2, kept failing): lib/vet's ask_dns reads
// timeout's 124 as the deadline, but timeout never exits 124 there. Its
// TERM goes to docker run, which passes it to the container, whose sh is
// its process 1 with no trap and takes none; timeout then KILLs docker
// run (-k 2) and exits 137, which ask_dns takes for a failed lookup, the
// admin's (exit 2), its detail empty, and the container runs on.
func TestVetLookupPastItsDeadline(t *testing.T) {
	h, dir := project(t, "vetdeadline", map[string]string{"PROXY_BASE_DOMAIN": "vm1.example.com"})
	h.sh(dir, nil, `devopsy t vet_settings`)
	door := "/home/devopsy/vetdeadlinedoor"
	h.sh("/", nil, `rm -rf "$1" && mkdir -p "$1/generations" && printf '%s\n' "$2" >"$1/live-users"`, door, "devopsy-shop shop "+shopID)
	const image = "vet-doh-stub:deadline"
	t.Cleanup(func() {
		_, _ = docker("exec", h.name, "sh", "-c", `docker rm -f $(docker ps -aq --filter ancestor="$1") >/dev/null 2>&1; docker image rm -f "$1" >/dev/null 2>&1; true`, "sh", image)
	})
	const host = "slow.example.net"
	// The stub's curl takes no --max-time: it outlives the lookup's
	// deadline, as a container that starts late or a curl that hangs would.
	vetStub(h, dir, image, map[string]string{host: "sleep 600"})
	data, err := json.Marshal(siteFile("shop-prod", host))
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"DEVOPSY_DOOR_PROJECT": "shop", "DEVOPSY_DOOR_PROJECT_ID": shopID, "DEVOPSY_DOOR_JOINABLE": "traefik",
		"DEVOPSY_DOOR_USERS": door + "/live-users", "DEVOPSY_DOOR_GENERATIONS": door + "/generations"}
	out, said, code := h.run(dir, env, string(data), `.devopsy/lib/vet`)
	if code != 1 || out != "problems 1\n" {
		t.Errorf("a lookup past its deadline: exit %d, stdout %q, stderr:\n%s\nwant exit 1, problems 1, the lookup timed out for now", code, out, said)
	}
	if left, _ := docker("exec", h.name, "docker", "ps", "-q", "--filter", "ancestor="+image); left != "" {
		t.Errorf("a lookup past its deadline left its container running: %s", left)
	}
}
