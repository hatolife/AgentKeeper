#!/bin/sh
set -eu

# 新規専用データ領域だけを作成する。既存領域の権限変更や認証・インストールは行わない。
[ "$(id -u)" -eq 0 ] || { echo 'Run as administrator.' >&2; exit 1; }
[ "$#" -eq 1 ] || { echo 'Usage: sudo sh deploy/prepare-host.sh /absolute/new-data-dir' >&2; exit 1; }
data=$1
case "$data" in /*) ;; *) echo 'Absolute directory required.' >&2; exit 1;; esac
[ "$data" != / ] && [ ! -e "$data" ] && [ ! -L "$data" ] || { echo 'Refusing existing path.' >&2; exit 1; }
[ -d "$(dirname -- "$data")" ] || { echo 'Parent directory must exist.' >&2; exit 1; }
repo=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
umask 077
mkdir -- "$data"
chown 0:10000 "$data"
chmod 0750 "$data"
for p in controller controller/profiles controller/profiles/worker controller/profiles/supervisor config trusted secrets project sockets worker supervisor opencode opencode/worker opencode/supervisor; do
	install -d -o 0 -g 10000 -m 0750 "$data/$p"
done
for p in controller/state project/repo project/trees sockets/worker sockets/supervisor worker/home supervisor/home; do
	install -d -o 10000 -g 10000 -m 0700 "$data/$p"
done
install -o 0 -g 10000 -m 0640 "$repo/configs/compose.example.json" "$data/config/controller.json"
install -o 0 -g 10000 -m 0640 "$repo/configs/task.example.json" "$data/config/task.json"
printf '%s\n' 'Prepared empty data directories and example configuration.'
printf '%s\n' 'Set approved models, clone the project, install a trusted verifier and configure separate credentials before running.'
