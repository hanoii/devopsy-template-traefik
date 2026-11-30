History, not rules: AGENTS.md's Checks win where they differ.

- The old AGENTS.md was split into a short root and areas on 2026-11-03, and `TestAgentsNamesWhatExists` came with it, so a rename that leaves the rules behind fails.
- No CI warning on the root's size (decided 2026-11-03): devopsy-cli's Workflow keeps a root under about 250 lines, as a guide.
- The vet's cases got a docker of their own (`fakeDocker`) on 2026-11-21, when they moved from a driver of the vet's loop on jq alone to `lib/vet` itself: a table of starts needs DNS answers and other projects' containers per step, which a real Docker would make slow, and every other part of what they run is real (devopsy, flock, the lock files, jq 1.6 and the latest).
