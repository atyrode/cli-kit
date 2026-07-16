# Agent notes

Rules any agent (or human) must follow when working on this repository.

## Never move or delete a published tag

Go modules are immutable: the first time anyone fetches a version,
proxy.golang.org and the sum.golang.org checksum database record its hash
**forever**. Re-pointing or deleting a tag afterwards permanently breaks
every consumer's build of that version with a checksum mismatch — there is
no undo. If a tag is bad, leave it and cut the next patch.

Day-to-day, consumers should track commits (`go get
github.com/atyrode/cli-kit@<sha>` → pseudo-versions); cut real tags only at
milestones.

## Consumers to keep green

- [atyrode/code](https://github.com/atyrode/code) — uses the core +
  `clikit/ollama`.
- `atyrode-tui` in [atyrode/dotfiles](https://github.com/atyrode/dotfiles)
  (`pkgs/atyrode-tui`) — uses the core + `clikit/omp`. Its Nix build pins a
  vendorHash, so any version bump there also needs a vendorHash bump.

A breaking API change means updating both consumers; while both are owned by
the same author that is one afternoon, but do it deliberately.

## Layering rule

The root `clikit` package stays free of model runners and subprocesses:
omp/ollama coupling lives only in the opt-in `omp/` and `ollama/`
subpackages. Anything generic enough for two tools belongs in the core;
anything tool-specific belongs with its tool.
