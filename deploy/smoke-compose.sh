#!/bin/sh
set -eu

# 本番の状態や認証を使用せず、専用の一時領域で再構築試験を行う。
[ "$(id -u)" -eq 0 ] || { echo 'Run as a host administrator (temporary test directory only).' >&2; exit 1; }
command -v docker >/dev/null
command -v git >/dev/null
command -v python3 >/dev/null
docker compose version >/dev/null
repo=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
tmp=$(mktemp -d)
project=agentkeeper-smoke-$$
export AK_DATA_DIR="$tmp/data" AK_TOOLS_DIR="$tmp/tools"
export AK_WORKER_DRIVER=codex AK_SUPERVISOR_DRIVER=codex
export AK_WORKER_PROVIDER=openai AK_SUPERVISOR_PROVIDER=openai
export AK_WORKER_MODEL=smoke AK_SUPERVISOR_MODEL=smoke
export AK_WORKER_COMMAND=/opt/agentkeeper/tools/codex AK_SUPERVISOR_COMMAND=/opt/agentkeeper/tools/codex
cat >"$tmp/override.yaml" <<YAML
services:
  controller: {image: '$project:local'}
  worker: {image: '$project:local'}
  supervisor: {image: '$project:local'}
YAML
compose() { docker compose --project-name "$project" --env-file /dev/null -f "$repo/compose.yaml" -f "$tmp/override.yaml" "$@"; }
cleanup() {
	status=$?
	trap - EXIT HUP INT TERM
	if [ "$status" -ne 0 ]; then compose logs --no-color >&2 || :; fi
	compose down --remove-orphans >/dev/null 2>&1 || :
	docker image rm "$project:local" >/dev/null 2>&1 || :
	rm -rf -- "$tmp"
	exit "$status"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
sh "$repo/deploy/prepare-host.sh" "$AK_DATA_DIR"
if sh "$repo/deploy/prepare-host.sh" "$AK_DATA_DIR"; then echo "Existing path was accepted" >&2; exit 1; fi
mkdir "$AK_TOOLS_DIR"
cp "$repo/configs/compose.example.json" "$AK_DATA_DIR/config/controller.json"
sed -i 's/REPLACE_WITH_APPROVED_MODEL/smoke/g' "$AK_DATA_DIR/config/controller.json"
cat >"$AK_DATA_DIR/config/task.json" <<'JSON'
{"id":"smoke","title":"Compose smoke","objective":"write stage marker","acceptance":"independent marker check"}
JSON
cat >"$AK_DATA_DIR/trusted/verify" <<'SH'
#!/bin/sh
[ "$(cat stage)" = phase2 ]
SH
cat >"$AK_DATA_DIR/trusted/progress" <<'SH'
#!/bin/sh
cat stage
SH
cat >"$AK_TOOLS_DIR/codex" <<'SH'
#!/bin/sh
set -eu
# fake CLIは起動前プローブに対して期待する状態を再現する。実隔離は別CIで検証する。
case " $* " in
*' sandbox linux '*)
	case "$*" in *'sandbox_mode="workspace-write"'*) printf worker > marker;; esac
	exit 0;;
esac
cat >/dev/null
case " $* " in
*' --sandbox read-only '*)
	[ "$(cat stage)" = phase2 ]
	[ ! -e "$CODEX_HOME/fake-session" ]
	printf '%s\n' '{"type":"thread.started","thread_id":"22222222-2222-2222-2222-222222222222"}' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"action\":\"accept\",\"instruction\":\"\",\"reason\":\"verified\"}"}}' '{"type":"turn.completed"}'
	;;
*)
	printf '%s\n' '{"type":"thread.started","thread_id":"11111111-1111-1111-1111-111111111111"}'
	if [ -e "$CODEX_HOME/fake-session" ]; then
		case " $* " in *' resume 11111111-1111-1111-1111-111111111111 '*) ;; *) exit 9;; esac
		[ "$(cat stage)" = phase1 ]
		printf '%s\n' phase2 >stage
		printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"outcome\":\"reported_complete\",\"report\":\"phase2\",\"recommendation\":\"review\",\"progress\":true}"}}'
	else
		[ ! -e stage ]
		touch "$CODEX_HOME/fake-session"
		printf '%s\n' phase1 >stage
		printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"outcome\":\"continue\",\"report\":\"phase1\",\"recommendation\":\"continue\",\"progress\":true}"}}'
	fi
	printf '%s\n' '{"type":"turn.completed"}'
	;;
esac
SH
chmod 0755 "$AK_TOOLS_DIR/codex" "$AK_DATA_DIR/trusted/verify" "$AK_DATA_DIR/trusted/progress"
git -c safe.directory="$AK_DATA_DIR/project/repo" -C "$AK_DATA_DIR/project/repo" init -q
git -c safe.directory="$AK_DATA_DIR/project/repo" -C "$AK_DATA_DIR/project/repo" -c user.name=smoke -c user.email=smoke@example.invalid commit -q --allow-empty -m initial
printf "%s\n" synthetic-controller-secret >"$AK_DATA_DIR/secrets/controller-only"
chmod 0600 "$AK_DATA_DIR/secrets/controller-only"
chown -R 10000:10000 "$AK_DATA_DIR/project/repo"
chown 10000:10000 "$AK_DATA_DIR/secrets/controller-only"
sh "$repo/deploy/preflight.sh"
compose build controller
compose up -d --no-build worker supervisor
wait_sockets() {
	i=0
	# 再作成前のソケットが残っていても、実際に接続できるまで待つ。
	while ! python3 - "$AK_DATA_DIR/sockets" <<'PY'
import socket, sys
from pathlib import Path
for role in ("worker", "supervisor"):
    try:
        with socket.socket(socket.AF_UNIX) as s:
            s.settimeout(0.5)
            s.connect(str(Path(sys.argv[1]) / role / "control.sock"))
    except OSError:
        sys.exit(1)
PY
	do
		i=$((i+1)); [ "$i" -lt 30 ] || return 1; sleep 1
	done
}
call() { compose run --rm --no-deps -T controller agentkeeper -config /ak/config/controller.json "$@"; }
step() { call -mode run -once -workspace /work/repo -verify-command /ak/trusted/verify -progress-command /ak/trusted/progress; }
assert_state() {
	python3 - "$AK_DATA_DIR/controller/state/state.json" "$1" "$2" <<'PY'
import json, sys
s=json.load(open(sys.argv[1]))
assert s['paused'] == (sys.argv[2]=='true'), s
assert s['tasks']['smoke']['status']==sys.argv[3], s
PY
}
wait_sockets
# 実コンテナで役割別マウントと最小権限を確認する。
for role in worker supervisor; do
	compose exec -T "$role" sh -eu -c '
		[ "$(id -u)" = 10000 ]
		[ ! -S /var/run/docker.sock ]
		[ ! -e /ak/secrets/controller-only ]
		grep -Eq "^CapEff:[[:space:]]+0+$" /proc/self/status
		grep -Eq "^NoNewPrivs:[[:space:]]+1$" /proc/self/status
	'
done
compose exec -T worker sh -eu -c '[ ! -S /run/agentkeeper-agents/supervisor/control.sock ]; test -w /work/trees; test -w /agent/home'
compose exec -T supervisor sh -eu -c '[ ! -S /run/agentkeeper-agents/worker/control.sock ]; ! touch /work/repo/forbidden; ! touch /work/trees/forbidden; test -w /agent/home'
call -mode enqueue -task-file /ak/config/task.json
step
assert_state false queued
call -mode pause
compose stop worker supervisor
compose up -d --no-build --force-recreate worker supervisor
wait_sockets
step
assert_state true queued
call -mode resume
step
assert_state false review
step
assert_state false completed
printf '%s\n' 'PASS: isolated fake agents, session resume, pause and container recreation.'
