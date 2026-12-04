#!/bin/sh
set -eu

# モデルを呼ばず、固定CLIの引数互換性を検証する。
command -v opencode >/dev/null
version=$(opencode --version)
printf '%s\n' "$version"
case "$version" in *2.4.3*) ;; *) echo 'Expected OpenCode 2.4.3' >&2; exit 1;; esac
help=$(opencode run --help)
for flag in --standalone --format --session --model --agent; do
	printf '%s\n' "$help" | grep -F -- "$flag" >/dev/null
done
printf '%s\n' 'PASS: pinned OpenCode CLI run flags (no inference).'
