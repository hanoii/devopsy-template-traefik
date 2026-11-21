//go:build e2e

package tests

import (
	"encoding/json"
	"testing"
)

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

// Review (round 1, Opus), a bug kept failing: lib/vet keeps the door's
// file, the project's rendered compose file with its environment's
// values, in a temporary directory (cat >"$t/file") removed only by its
// EXIT trap, which a SIGKILL never runs; the door kills a vet's process
// group with SIGKILL at its bound and when a release is cancelled
// (claimCut, runSaid), so each such kill leaves a project's environment
// on the host's disk, where the door keeps none (an unlinked file).
func TestVetReviewKilledLeavesNoFile(t *testing.T) {
	h, dir := project(t, "vetkill", map[string]string{"PROXY_BASE_DOMAIN": "vm1.example.com"})
	h.sh(dir, nil, `devopsy t vet_settings`)
	door := "/home/devopsy/vetkilldoor"
	h.sh("/", nil, `rm -rf "$1" && mkdir -p "$1/generations" && printf '%s\n' "$2" >"$1/live-users"`, door, "devopsy-shop shop "+shopID)
	t.Cleanup(func() { _, _ = docker("exec", h.name, "sh", "-c", `pkill -f 'sleep 600[2]'; true`) })
	const host = "shop.example.net"
	f := siteFile("shop-prod", host)
	f["services"].(map[string]any)["web"].(map[string]any)["environment"] = map[string]any{"APP_SECRET": "s3cret-of-shop"}
	data, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	// The vet waits for mnt/claims.lock, held, on a line of shop's waiting.
	h.sh(dir, nil, `printf '%s shop %s waiting\n' "$1" "$2" >.devopsy/mnt/claims`, host, shopID)
	if out, err := docker("exec", "-d", "-u", "devopsy", "-w", dir, h.name, "flock", ".devopsy/mnt/claims.lock", "sleep", "6002"); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	h.sh("/", nil, `for i in $(seq 100); do pgrep -f 'sleep 600[2]' >/dev/null && exit 0; sleep 0.1; done; exit 1`)
	env := map[string]string{"DEVOPSY_DOOR_PROJECT": "shop", "DEVOPSY_DOOR_PROJECT_ID": shopID, "DEVOPSY_DOOR_JOINABLE": "traefik",
		"DEVOPSY_DOOR_USERS": door + "/live-users", "DEVOPSY_DOOR_GENERATIONS": door + "/generations"}
	// Killed as the door kills it, its process group with SIGKILL, once it
	// says it waits; then nothing of the file may be left in its TMPDIR.
	out, said, code := h.run(dir, env, string(data), `T=$(mktemp -d)
cat >"$T.in"
TMPDIR=$T setsid .devopsy/lib/vet <"$T.in" >/dev/null 2>"$T.err" &
p=$!
i=0
until grep -qs 'waiting for' "$T.err"; do i=$((i + 1)); [ "$i" -lt 400 ] || { cat "$T.err" >&2; exit 3; }; sleep 0.05; done
kill -9 "-$p" || exit 4
wait "$p" 2>/dev/null
rm -f "$T.in" "$T.err"
rc=0
grep -rl s3cret-of-shop "$T" && rc=1
rm -rf "$T"
exit "$rc"`)
	if code != 0 {
		t.Errorf("a vet killed by its process group left the project's environment on disk (exit %d): %s%s", code, out, said)
	}
}
