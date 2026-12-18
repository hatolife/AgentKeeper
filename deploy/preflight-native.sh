#!/bin/sh
set -eu

# 読取り専用の事前検査。認証、推論、設定変更、機器操作を行わない。
[ "$(id -u)" = 0 ] || { echo 'Administrator required for permission checks.' >&2; exit 1; }
profile=native
if [ "${1:-}" = --wbs ]; then
	profile=wbs
	shift
fi
[ "$#" -eq 0 ] || exit 1
root=/var/lib/agentkeeper-$profile
opt=$root/install
etc=/etc/agentkeeper-$profile
fail(){ printf 'FAIL: %s\n' "$1" >&2; exit 1; }
for cmd in systemctl systemd-analyze git python3 getfacl runuser; do command -v "$cmd" >/dev/null || fail "missing $cmd"; done
for role in controller worker supervisor; do
	id "ak-$profile-$role" >/dev/null || fail "missing $role account"
	[ "$(stat -c '%U:%G:%a' "$root/$role/home")" = "ak-$profile-$role:ak-$profile-$role:700" ] || fail "unsafe $role home"
	[ -f "/etc/systemd/system/agentkeeper-$profile-$role.service" ] || fail "missing $role unit"
done
[ "$(stat -c '%U:%G:%a' "$etc")" = "root:ak-$profile-controller:750" ] || fail 'unsafe configuration directory'
[ "$(stat -c '%U:%G:%a' "$etc/agents.env")" = root:root:600 ] || fail 'unsafe agents.env'
[ "$(stat -c '%U:%G:%a' "$etc/controller.json")" = "root:ak-$profile-controller:640" ] || fail 'unsafe controller.json'
[ -x "$opt/trusted/verify" ] && [ "$(stat -c %u "$opt/trusted/verify")" = 0 ] || fail 'root-managed verifier required'
[ -e "$root/project/repo/.git" ] || fail 'project Git repository required'
for role in worker supervisor; do
	runuser -u "ak-$profile-$role" -- test ! -r "$etc/controller.json" || fail "$role can read controller configuration"
	runuser -u "ak-$profile-$role" -- test ! -x "$root/controller/secrets" || fail "$role can access controller secrets"
done
runuser -u "ak-$profile-controller" -- git -C "$root/project/repo" rev-parse --verify HEAD >/dev/null || fail 'project repository not readable by controller'
shared=$(runuser -u "ak-$profile-controller" -- git -C "$root/project/repo" config --local --get core.sharedRepository || :)
case "$shared" in 1|group|0660|660) ;; *) fail 'configure project core.sharedRepository=group';; esac
# シェルとして環境ファイルを実行せず、固定の単純な設定書式を照合する。
python3 - "$etc" "$opt" <<'PY'
import json, os, pathlib, re, stat, sys
etc, opt = map(pathlib.Path, sys.argv[1:])
cfg = json.loads((etc / "controller.json").read_text())
env = {}
for line in (etc / "agents.env").read_text().splitlines():
    if not line or line.startswith("#"):
        continue
    k, sep, v = line.partition("=")
    if not sep or k in env or not re.fullmatch(r"AK_(WORKER|SUPERVISOR)_(DRIVER|PROVIDER|MODEL|COMMAND)", k):
        sys.exit("FAIL: invalid agents.env key")
    if not v or not re.fullmatch(r"[A-Za-z0-9_./:@+-]+", v):
        sys.exit("FAIL: empty or invalid agents.env value")
    env[k] = v
for role in ("worker", "supervisor"):
    p = cfg[role + "_agent"]
    prefix = "AK_" + role.upper() + "_"
    if p["driver"] != "command" or p["command"] != str(opt / "bin" / "agent-proxy") or not p.get("isolation_configured"):
        sys.exit("FAIL: controller must use separated proxy profiles")
    if p["provider"] != env.get(prefix + "PROVIDER") or p["model"] != env.get(prefix + "MODEL") or "REPLACE_WITH_APPROVED" in p["model"]:
        sys.exit("FAIL: provider/model mismatch")
    command = pathlib.Path(env.get(prefix + "COMMAND", ""))
    if env.get(prefix + "DRIVER") not in ("codex", "command") or (env.get(prefix + "DRIVER") == "codex" and p["provider"] != "openai"):
        sys.exit("FAIL: invalid agent driver/provider")
    if not command.is_absolute() or not command.is_file() or not os.access(command, os.X_OK):
        sys.exit("FAIL: approved CLI missing")
    for parent in [command.resolve(), *command.resolve().parents]:
        st = parent.stat()
        if st.st_uid != 0 or st.st_mode & 0o022:
            sys.exit("FAIL: agent executable and parents must be root-managed: " + str(parent) + " uid=" + str(st.st_uid) + " mode=" + oct(stat.S_IMODE(st.st_mode)))
PY
if [ "$profile" = wbs ]; then
	[ -x "$opt/trusted/commit-verifier/check-commit" ] &&
		[ "$(stat -c '%u:%a' "$opt/trusted/commit-verifier/check-commit")" = 0:755 ] ||
		fail 'install the root-owned WBS verification command (0755)'
	systemd-analyze verify /etc/systemd/system/agentkeeper-wbs-verify.socket
fi
systemd-analyze verify /etc/systemd/system/agentkeeper-"$profile"-*.service
printf '%s\n' 'PASS: native configuration and ownership preflight. Start services separately to verify sandbox.'
