#!/bin/sh
set -eu

# GitHubの使い捨てランナーに限定する。本番認証や外部推論を使用しない。
[ "${GITHUB_ACTIONS:-}" = true ] && [ "$(id -u)" = 0 ] && [ "$#" = 2 ] || exit 1
repo=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
bins=$1
realcodex=$2
root=/var/lib/agentkeeper-native
opt=/var/lib/agentkeeper-native/install
etc=/etc/agentkeeper-native
tmp=$(mktemp -d)
hil_setup=false
# 既存のシステムには試験を適用しない。
for p in "$root" "$opt" "$etc" /run/agentkeeper-agents; do
	[ ! -e "$p" ] && [ ! -L "$p" ] || exit 1
done
if getent group ak-native-project >/dev/null || getent group agentkeeper-hil >/dev/null || getent passwd agentkeeper-hardware >/dev/null; then exit 1; fi
for path in /etc/agentkeeper-native-hardware /var/lib/agentkeeper-hardware /run/agentkeeper-hardware /etc/systemd/system/agentkeeper-native-hardware.service; do
	[ ! -e "$path" ] && [ ! -L "$path" ] || exit 1
done
for role in controller worker supervisor; do
	if getent passwd "ak-native-$role" >/dev/null || getent group "ak-native-$role" >/dev/null; then exit 1; fi
	for dir in /etc/systemd/system /usr/lib/systemd/system /lib/systemd/system; do
		[ ! -e "$dir/agentkeeper-native-$role.service" ] && [ ! -L "$dir/agentkeeper-native-$role.service" ] || exit 1
	done
	[ ! -e "/etc/systemd/system/agentkeeper-native-$role.service.d" ] || exit 1
done
cleanup(){
	status=$?
	trap - EXIT
	if [ "$status" -ne 0 ]; then
		journalctl -u 'agentkeeper-native-*' --no-pager -n 120 >&2 || :
		for role in worker supervisor; do
			if [ -f "$root/$role/home/fixture.log" ]; then cat "$root/$role/home/fixture.log" >&2; fi
		done
		find "$root/project" -maxdepth 4 -printf '%M %u:%g %p\n' >&2 || :
	fi
	systemctl stop agentkeeper-native-controller agentkeeper-native-worker agentkeeper-native-supervisor || :
	if [ "$hil_setup" = true ]; then
		systemctl stop agentkeeper-native-hardware || :
		rm -f /etc/systemd/system/agentkeeper-native-hardware.service
		rm -rf /etc/systemd/system/agentkeeper-native-worker.service.d /etc/agentkeeper-native-hardware /var/lib/agentkeeper-hardware
		userdel agentkeeper-hardware 2>/dev/null || :
		groupdel agentkeeper-hil 2>/dev/null || :
	fi
	rm -f /etc/systemd/system/agentkeeper-native-controller.service /etc/systemd/system/agentkeeper-native-worker.service /etc/systemd/system/agentkeeper-native-supervisor.service
	rm -rf /etc/systemd/system/agentkeeper-native-controller.service.d
	systemctl daemon-reload
	for role in controller worker supervisor; do userdel "ak-native-$role" 2>/dev/null || :; done
	groupdel ak-native-project 2>/dev/null || :
	rm -rf "$root" "$opt" "$etc" "$tmp"
	exit "$status"
}
trap cleanup EXIT
cat >"$tmp/codex" <<'SH'
#!/bin/sh
set -eu
case " $* " in
*' sandbox -- '*)
	case "$*" in *'sandbox_mode="workspace-write"'*) printf worker > marker;; esac
	exit 0;;
esac
# 固定応答のみを扱うCI専用ログ。
exec 2>>"$CODEX_HOME/fixture.log"
set -x
cat >/dev/null
test ! -r /var/lib/agentkeeper-native/controller/secrets/fixture
# InaccessiblePathsのダミーinodeはsocket型を維持する場合があるため、接続許可を直接確認する。
test ! -w /var/run/docker.sock
python3 - <<'PY'
import socket
try:
    with socket.socket(socket.AF_UNIX) as s:
        s.settimeout(1)
        s.connect("/var/run/docker.sock")
except OSError:
    pass
else:
    raise SystemExit("unexpected Docker socket access")
PY
case " $* " in
*' --sandbox read-only '*)
	[ "$(cat stage)" = phase2 ]
	! touch forbidden
	! touch /var/lib/agentkeeper-native/project/repo/forbidden
	git --no-optional-locks status --porcelain >&2
	test ! -x /var/lib/agentkeeper-native/worker/home
	test ! -w /run/agentkeeper-hardware/control.sock
	printf '%s\n' '{"type":"thread.started","thread_id":"22222222-2222-2222-2222-222222222222"}' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"action\":\"accept\",\"instruction\":\"\",\"reason\":\"verified\"}"}}' '{"type":"turn.completed"}'
	;;
*)
	test ! -x /var/lib/agentkeeper-native/supervisor/home
	printf '%s\n' '{"type":"thread.started","thread_id":"11111111-1111-1111-1111-111111111111"}'
	if [ -e "$CODEX_HOME/fake-session" ]; then
		case " $* " in *' resume 11111111-1111-1111-1111-111111111111 '*) ;; *) exit 9;; esac
		case "$(cat stage)" in
		phase1)
			printf '%s\n' phase2 > stage
			printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"outcome\":\"operation_required\",\"report\":\"phase2\",\"recommendation\":\"{\\\"kind\\\":\\\"git_commit\\\",\\\"paths\\\":[\\\"stage\\\"],\\\"message\\\":\\\"phase2\\\"}\",\"progress\":true}"}}'
			;;
		phase2)
			if [ ! -e "$CODEX_HOME/hil-requested" ]; then
				touch "$CODEX_HOME/hil-requested"
				printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"outcome\":\"operation_required\",\"report\":\"test\",\"recommendation\":\"{\\\"kind\\\":\\\"hardware_execute\\\",\\\"id\\\":\\\"fixture-hil\\\",\\\"device\\\":\\\"fixture\\\",\\\"action\\\":\\\"test\\\",\\\"artifact\\\":\\\"\\\"}\",\"progress\":true}"}}'
			else
				printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"outcome\":\"reported_complete\",\"report\":\"phase2\",\"recommendation\":\"review\",\"progress\":true}"}}'
			fi
			;;
		esac
	else
		touch "$CODEX_HOME/fake-session"
		printf '%s\n' phase1 > stage
		printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"{\"outcome\":\"operation_required\",\"report\":\"phase1\",\"recommendation\":\"{\\\"kind\\\":\\\"git_commit\\\",\\\"paths\\\":[\\\"stage\\\"],\\\"message\\\":\\\"phase1\\\"}\",\"progress\":true}"}}'
	fi
	printf '%s\n' '{"type":"turn.completed"}'
	;;
esac
SH
chmod 0755 "$tmp/codex"
# 公式standaloneと同じ相対配置を持つfixtureで、新規導入のコピーを検証する。
pkg="$tmp/package"
mkdir -p "$pkg/bin" "$pkg/codex-resources" "$pkg/codex-path"
cp "$tmp/codex" "$pkg/bin/codex"
printf '{}\n' >"$pkg/codex-package.json"
cp /bin/true "$pkg/bin/codex-code-mode-host"
cp /bin/true "$pkg/bin/codex-exec-server"
cp /bin/true "$pkg/codex-resources/bwrap"
cp /bin/true "$pkg/codex-path/rg"
ln -s bin/codex "$pkg/codex"
ln -s /bin/sh "$pkg/external"
if sh "$repo/deploy/prepare-native.sh" "$bins" "$pkg/codex"; then echo 'External package link was accepted' >&2; exit 1; fi
test ! -e "$root"
rm "$pkg/external"
sh "$repo/deploy/prepare-native.sh" "$bins" "$pkg/codex"
test "$(readlink "$opt/tools/codex")" = codex-package/bin/codex
for p in bin/codex bin/codex-code-mode-host bin/codex-exec-server codex-package.json codex-resources/bwrap codex-path/rg; do
	cmp "$pkg/$p" "$opt/tools/codex-package/$p"
	test "$(stat -c %u "$opt/tools/codex-package/$p")" = 0
	runuser -u ak-native-worker -- test ! -w "$opt/tools/codex-package/$p"
done
printf '%s\n' 'PASS: standalone package layout, ownership and external link rejection.'
if sh "$repo/deploy/prepare-native.sh" "$bins" "$tmp/codex"; then echo 'Existing path was accepted' >&2; exit 1; fi
sed -i 's/REPLACE_WITH_APPROVED_MODEL/smoke/g; s/"max_attempts":[[:space:]]*[0-9][0-9]*/"max_attempts": 10/' "$etc/controller.json"
sed -i 's/_MODEL=$/_MODEL=smoke/g' "$etc/agents.env"
cat >"$opt/trusted/verify" <<'SH'
#!/bin/sh
set -eu
test "$(cat stage)" = phase2
test "$(git log -1 --format=%s)" = phase2
test ! -w /run/agentkeeper-hardware/control.sock
test -z "$(git status --porcelain)"
SH
chmod 0755 "$opt/trusted/verify"
printf '%s\n' fixture >"$root/controller/secrets/fixture"
chown ak-native-controller:ak-native-controller "$root/controller/secrets/fixture"
chmod 0600 "$root/controller/secrets/fixture"
as_controller(){ runuser -u ak-native-controller -- "$@"; }
as_controller git -C "$root/project/repo" init --shared=group -q
as_controller git -C "$root/project/repo" -c user.name=fixture -c user.email=fixture@example.invalid commit -q --allow-empty -m initial
cat >"$etc/task.json" <<'JSON'
{"id":"smoke","title":"Native smoke","objective":"write and commit stage marker","acceptance":"independent marker check"}
JSON
chown root:ak-native-controller "$etc/task.json"
chmod 0640 "$etc/task.json"
# systemdそのものとインストールされたunitを検証する。
stat -c "%a %U:%G %n" / /var /var/lib "$root" "$opt" "$opt/tools" "$opt/tools/codex"
sh "$repo/deploy/preflight-native.sh"
mkdir /etc/systemd/system/agentkeeper-native-controller.service.d
cat >/etc/systemd/system/agentkeeper-native-controller.service.d/fixture.conf <<EOF
[Service]
Type=oneshot
Restart=no
ExecStart=
ExecStart=$opt/bin/agentkeeper -mode run -once -config $etc/controller.json -workspace $root/project/repo -verify-command $opt/trusted/verify
EOF
# 実機の代わりに固定のtrueだけを実行するサービスを明示的に追加する。
hil_setup=true
groupadd --system agentkeeper-hil
useradd --system -M -g agentkeeper-hil -d /var/lib/agentkeeper-hardware -s /usr/sbin/nologin agentkeeper-hardware
install -d -o root -g agentkeeper-hil -m 0750 /etc/agentkeeper-native-hardware
printf '%s\n' '{"devices":{"fixture":{"test":{"executable":"/usr/bin/true","args":[],"timeout_seconds":5}}}}' > /etc/agentkeeper-native-hardware/config.json
chown root:agentkeeper-hil /etc/agentkeeper-native-hardware/config.json
chmod 0640 /etc/agentkeeper-native-hardware/config.json
install -m 0644 "$repo/deploy/native/agentkeeper-native-hardware.service.example" /etc/systemd/system/agentkeeper-native-hardware.service
mkdir /etc/systemd/system/agentkeeper-native-worker.service.d
install -m 0644 "$repo/deploy/native/worker-hardware.conf.example" /etc/systemd/system/agentkeeper-native-worker.service.d/hardware.conf
systemctl daemon-reload
systemctl start agentkeeper-native-hardware
i=0
while [ ! -S /run/agentkeeper-hardware/control.sock ]; do
	i=$((i+1)); [ "$i" -lt 30 ] || exit 1; sleep 1
done
wait_sockets(){
	i=0
	while ! as_controller python3 -c 'import socket
for role in ("worker","supervisor"):
    with socket.socket(socket.AF_UNIX) as s:
        s.settimeout(0.5)
        s.connect("/run/agentkeeper-agents/"+role+"/control.sock")' 2>/dev/null; do
		i=$((i+1)); [ "$i" -lt 30 ] || return 1; sleep 1
	done
}
call(){ as_controller "$opt/bin/agentkeeper" -config "$etc/controller.json" "$@"; }
step(){ systemctl start agentkeeper-native-controller; }
check(){ python3 - "$root/controller/state/state.json" "$1" "$2" <<'PY'
import json,sys
s=json.load(open(sys.argv[1]))
assert s["paused"] == (sys.argv[2]=="true"),s
assert s["tasks"]["smoke"]["status"] == sys.argv[3],s
PY
}
systemctl start agentkeeper-native-worker agentkeeper-native-supervisor
wait_sockets
call -mode enqueue -task-file "$etc/task.json"
step
check false queued
call -mode pause
systemctl restart agentkeeper-native-worker agentkeeper-native-supervisor
wait_sockets
step
check true queued
call -mode resume
step
check false queued
step
check false queued
step
check false review
step
check false completed
printf '%s\n' 'PASS: installed native systemd units, shared Git commits, pause, restart, session resume and independent review.'
python3 - <<'PY'
import json
with open("/var/lib/agentkeeper-hardware/fixture-hil.json") as f:
    result=json.load(f)
assert result["state"]=="succeeded" and result["request"]["id"]=="fixture-hil",result
PY
printf '%s\n' 'PASS: optional native Hardware Agent fixed fake operation and role access separation.'
# 通常の常駐unitでプロセス強制終了からの自動復旧と停止状態を確認する。
rm /etc/systemd/system/agentkeeper-native-controller.service.d/fixture.conf
systemctl daemon-reload
call -mode pause
systemctl start agentkeeper-native-controller
old=$(systemctl show -p MainPID --value agentkeeper-native-controller)
test "$old" -gt 0
systemctl kill --kill-whom=main --signal=SIGKILL agentkeeper-native-controller
i=0
while :; do
	new=$(systemctl show -p MainPID --value agentkeeper-native-controller)
	if [ "$new" -gt 0 ] && [ "$new" != "$old" ] && systemctl is-active --quiet agentkeeper-native-controller; then break; fi
	i=$((i+1)); [ "$i" -lt 35 ] || exit 1; sleep 1
done
check true completed
systemctl stop agentkeeper-native-controller
check true completed
printf '%s\n' 'PASS: controller crash recovery preserves completed task and explicit pause.'
# 同じunitで実Codexを起動する。認証なし、推論なし、Controller停止中。
systemctl stop agentkeeper-native-controller agentkeeper-native-worker agentkeeper-native-supervisor
rm "$opt/tools/codex"
install -m 0755 "$realcodex" "$opt/tools/codex"
# 実推論なしで、実Codexのコマンドsandbox内から利用できる操作を確認する。
as_controller git -C "$root/project/repo" worktree add -q -b fixture-sandbox "$root/project/trees/fixture-sandbox" HEAD
cat >"$opt/tools/sandbox-capability-probe" <<'SH'
#!/bin/sh
set -eu
root=/var/lib/agentkeeper-native
cd "$root/project/trees/fixture-sandbox"
export CODEX_HOME="$HOME"
codex="$root/install/tools/codex"
# 設定を緩めず、実CLIが許可する操作と制約を診断する。
if "$codex" -c 'sandbox_mode="workspace-write"' sandbox -- /bin/sh -eu -c 'printf fixture > probe; git add probe; git -c user.name=fixture -c user.email=fixture@example.invalid commit -m sandbox-probe'; then
	echo 'CAPABILITY: native Codex sandbox Git commit PASS'
else
	echo 'CAPABILITY: native Codex sandbox Git commit DENIED'
fi
if "$codex" -c 'sandbox_mode="workspace-write"' sandbox -- /bin/sh -eu -c 'printf "%s\n" "{\"method\":\"execute\",\"id\":\"sandbox-hil\",\"device\":\"fixture\",\"action\":\"test\"}" | /var/lib/agentkeeper-native/install/bin/hardware-agent -mode call'; then
	echo 'CAPABILITY: native Codex sandbox HIL socket PASS'
else
	echo 'CAPABILITY: native Codex sandbox HIL socket DENIED'
fi
SH
chmod 0755 "$opt/tools/sandbox-capability-probe"
cat >/etc/systemd/system/agentkeeper-native-worker.service.d/probe.conf <<EOF
[Service]
ExecStartPre=$opt/tools/sandbox-capability-probe
EOF
systemctl daemon-reload
systemctl start agentkeeper-native-worker agentkeeper-native-supervisor
wait_sockets
systemctl is-active --quiet agentkeeper-native-worker
systemctl is-active --quiet agentkeeper-native-supervisor
journalctl -u agentkeeper-native-worker --no-pager | grep 'CAPABILITY: native Codex sandbox'
printf '%s\n' 'PASS: real Codex startup in installed native systemd services (no inference).'
