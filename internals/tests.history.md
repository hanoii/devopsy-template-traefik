History, not rules: `internals/tests.md` wins where they differ.

- The tests run on the real devopsy and a real Docker, never fakes (decided): the template's contract with devopsy is what breaks when devopsy changes, and a fake would pass there.
- The vet's cases ran on a driver of their own until 2026-11-21 (`vetDriver`), which ran `lib/vet.jq`'s phases as `lib/vet` does and the door's bump and rerun: it had drifted from `lib/vet` in when it read the claims again after a DNS lookup and in its exit after a bump, so the cases run `lib/vet` itself, and no longer see its lock, stamp, counters and probes or its first write of a move, only what it asks of Docker, says, prints and leaves in `mnt/claims`.
