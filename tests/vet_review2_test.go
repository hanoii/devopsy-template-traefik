//go:build e2e

package tests

import (
	"encoding/json"
	"testing"
)

// A vet the door ends in the middle of its DNS lookup, as the door ends
// one at its bound or when a release is cancelled (SIGTERM to its process
// group, SIGKILL a second later to what is left), ends on the SIGTERM:
// its group is gone within that second, its EXIT trap has run, so its
// temporary directory is removed, and the lookup's container is gone
// with it.
//
// The bug (review, round 2): the lookup is the vet's one long stretch,
// and there the SIGTERM ends nothing. lib/vet's sh waits for timeout,
// which waits for docker run, which passes the signal to the container,
// whose sh is its process 1 with no trap and so takes none: the vet's
// own TERM trap runs only once the lookup returns, the door's SIGKILL
// comes first, the temporary directory stays, and the container runs on
// to its own deadline with nothing left to read its answer.
func TestVetEndedInLookup(t *testing.T) {
	h, dir := project(t, "vetended", map[string]string{"PROXY_BASE_DOMAIN": "vm1.example.com"})
	h.sh(dir, nil, `devopsy t vet_settings`)
	door := "/home/devopsy/vetendeddoor"
	h.sh("/", nil, `rm -rf "$1" && mkdir -p "$1/generations" && printf '%s\n' "$2" >"$1/live-users"`, door, "devopsy-shop shop "+shopID)
	const image = "vet-doh-stub:ended"
	t.Cleanup(func() {
		_, _ = docker("exec", h.name, "sh", "-c", `docker rm -f $(docker ps -aq --filter ancestor="$1") >/dev/null 2>&1; docker image rm -f "$1" >/dev/null 2>&1; true`, "sh", image)
	})
	const host = "slow.example.net"
	vetStub(h, dir, image, map[string]string{host: "sleep 600"})
	data, err := json.Marshal(siteFile("shop-prod", host))
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"DEVOPSY_DOOR_PROJECT": "shop", "DEVOPSY_DOOR_PROJECT_ID": shopID, "DEVOPSY_DOOR_JOINABLE": "traefik",
		"DEVOPSY_DOOR_USERS": door + "/live-users", "DEVOPSY_DOOR_GENERATIONS": door + "/generations"}
	// Its exit: 1 when the group outlived the door's second, 2 when its
	// temporary directory stayed, 4 when the lookup's container still
	// ran two seconds on, added up.
	out, said, code := h.run(dir, env, string(data), `T=$(mktemp -d)
cat >"$T.in"
TMPDIR=$T setsid .devopsy/lib/vet <"$T.in" >/dev/null 2>"$T.err" &
p=$!
i=0
until [ -n "$(docker ps -q --filter ancestor="$1")" ]; do i=$((i + 1)); [ "$i" -lt 400 ] || { cat "$T.err" >&2; exit 64; }; sleep 0.05; done
kill -TERM "-$p" || exit 65
rc=0
i=0
while kill -0 "-$p" 2>/dev/null; do i=$((i + 1)); [ "$i" -lt 20 ] || { rc=1; break; }; sleep 0.05; done
kill -9 "-$p" 2>/dev/null
wait "$p" 2>/dev/null
rm -f "$T.in" "$T.err"
[ -z "$(ls -A "$T")" ] || rc=$((rc + 2))
rm -rf "$T"
i=0
while [ -n "$(docker ps -q --filter ancestor="$1")" ]; do i=$((i + 1)); [ "$i" -lt 40 ] || { rc=$((rc + 4)); break; }; sleep 0.05; done
exit "$rc"`, image)
	if code >= 64 || code < 0 {
		t.Fatalf("the vet was not ended in its DNS lookup (exit %d): %s%s", code, out, said)
	}
	if code&1 != 0 {
		t.Errorf("a vet sent SIGTERM in its DNS lookup still ran a second later, when the door sends SIGKILL")
	}
	if code&2 != 0 {
		t.Errorf("a vet ended in its DNS lookup left its temporary directory: its EXIT trap did not run")
	}
	if code&4 != 0 {
		t.Errorf("a vet ended in its DNS lookup left the lookup's container running")
	}
}
