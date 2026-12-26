# git hooks: auto-install elisac

These hooks rebuild + reinstall the Go compiler to `~/.elisac/elisac-stage0`
on every history change (commit / merge / branch switch), so the canonical
binary on PATH never lags the source tree. The self-hosted compiler installs
beside it as `elisac-stage1` (from Elisa-compiler, `scripts/install_stage1.sh`),
so the name on a command line says which compiler ran. There is no bare
`elisac`: scripts name the stage they want. A warm rebuild takes about a second.
On a build failure the last-good binary is kept and errors go to
`/tmp/elisac-autoinstall.log`.
A rebuild has the limits of `make build`: it is stopped after 30 seconds, or
after an hour where `scripts/rebuild_deadline.py` finds the tree or its caches
cold. Set `ELISA_STAGE0_HOOK_TIMEOUT` (seconds) for one limit of your own that
holds for every build. A timeout or build failure
keeps the last-good binary and prints that it is older than the commit; rerun
`compiler/githooks/install-elisac.sh` to bring it up to date.

Git does not enable a repo's tracked hooks automatically (for security).
Enable them once per clone:

    git config core.hooksPath compiler/githooks
