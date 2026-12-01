#!/usr/bin/env bash
# Print the llvm-config of the newest LLVM installed on this machine, or nothing.
#
# The compiler always builds against the newest LLVM it can find. Candidates are
# `llvm-config` and every versioned `llvm-config-<major>` on PATH, Homebrew's llvm
# formula, and Debian/Ubuntu's /usr/lib/llvm-<major> installations. The one whose
# `--version` sorts highest wins, so an older llvm-config earlier on PATH never
# shadows a newer installation.
set -uo pipefail

candidates() {
    command -v llvm-config 2>/dev/null
    local directory
    local IFS=:
    for directory in $PATH; do
        ls -1 "$directory"/llvm-config-[0-9]* 2>/dev/null
    done
    ls -1 /opt/homebrew/opt/llvm/bin/llvm-config /usr/local/opt/llvm/bin/llvm-config \
        /usr/lib/llvm-*/bin/llvm-config 2>/dev/null
}

newest=""
newest_version=""
while IFS= read -r candidate; do
    [[ -x "$candidate" ]] || continue
    version="$("$candidate" --version 2>/dev/null)" || continue
    version="${version%%[!0-9.]*}"
    [[ -n "$version" ]] || continue
    if [[ -z "$newest_version" || "$(printf '%s\n%s\n' "$newest_version" "$version" | sort -V | tail -n 1)" != "$newest_version" ]]; then
        newest="$candidate"
        newest_version="$version"
    fi
done < <(candidates)

[[ -n "$newest" ]] && echo "$newest"
exit 0
