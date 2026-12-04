#!/bin/sh
set -eu

# 管理者による実行前の読取り専用確認。秘密ファイルの中身は出力しない。
: "${AK_DATA_DIR:?export AK_DATA_DIR first}"
: "${AK_TOOLS_DIR:?export AK_TOOLS_DIR first}"
case "$AK_DATA_DIR" in /*) ;; *) echo 'AK_DATA_DIR must be absolute.' >&2; exit 1;; esac
case "$AK_TOOLS_DIR" in /*) ;; *) echo 'AK_TOOLS_DIR must be absolute.' >&2; exit 1;; esac
repo=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
fail() { printf 'FAIL: %s\n' "$1" >&2; exit 1; }
command -v docker >/dev/null || fail 'Docker not installed'
docker compose version >/dev/null || fail 'Compose unavailable'
command -v git >/dev/null || fail 'Git not installed'
[ -d "$AK_TOOLS_DIR" ] || fail 'trusted CLI directory missing'
for p in controller/state controller/profiles/worker controller/profiles/supervisor config trusted secrets project/repo project/trees sockets/worker sockets/supervisor worker/home supervisor/home; do
	[ -d "$AK_DATA_DIR/$p" ] || fail "missing data directory: $p"
done
for p in controller/state project/repo project/trees sockets/worker sockets/supervisor worker/home supervisor/home; do
	[ "$(stat -c %u:%g "$AK_DATA_DIR/$p")" = 10000:10000 ] || fail "wrong runtime directory ownership: $p"
done
[ -f "$AK_DATA_DIR/config/controller.json" ] || fail 'controller configuration missing'
if grep -q 'REPLACE_WITH_APPROVED_' "$AK_DATA_DIR/config/controller.json"; then fail 'set explicitly approved provider/model'; fi
[ -x "$AK_DATA_DIR/trusted/verify" ] || fail 'trusted independent verifier missing'
[ -e "$AK_DATA_DIR/project/repo/.git" ] || fail 'project Git repository missing'
for role in worker supervisor; do
	case "$role" in
		worker) driver=${AK_WORKER_DRIVER:-codex}; cmd=${AK_WORKER_COMMAND:-/opt/agentkeeper/tools/codex};;
		supervisor) driver=${AK_SUPERVISOR_DRIVER:-codex}; cmd=${AK_SUPERVISOR_COMMAND:-/opt/agentkeeper/tools/codex};;
	esac
	case "$driver:$cmd" in
		codex:/opt/agentkeeper/tools/*) [ -x "$AK_TOOLS_DIR/${cmd#/opt/agentkeeper/tools/}" ] || fail "$role Codex executable missing";;
		command:/usr/local/bin/opencode-bridge) [ -x "$AK_TOOLS_DIR/opencode" ] || fail "$role OpenCode executable missing";;
		command:/opt/agentkeeper/tools/*) [ -x "$AK_TOOLS_DIR/${cmd#/opt/agentkeeper/tools/}" ] || fail "$role agent executable missing";;
		*) fail "$role command outside documented locations";;
	esac
done
cd "$repo"
docker compose config --quiet
printf '%s\n' 'PASS: basic host and Compose preflight. No inference, credentials validation or device operation performed.'
