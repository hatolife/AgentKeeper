#!/bin/sh
set -eu

# 管理者による明示的な新規導入専用。既存アカウントや状態を変更しない。
[ "$(id -u)" -eq 0 ] || { echo 'Administrator required.' >&2; exit 1; }
[ "$#" -eq 2 ] || { echo 'Usage: sudo sh deploy/prepare-native.sh /absolute/binary-dir /absolute/codex' >&2; exit 1; }
bins=$1
codex=$2
case "$bins:$codex" in /*:/*) ;; *) exit 1;; esac
for tool in install getent groupadd useradd usermod setfacl git systemctl python3; do command -v "$tool" >/dev/null; done
for name in agentkeeper agent-proxy agent-endpoint hardware-agent opencode-bridge; do
	[ -f "$bins/$name" ] && [ -x "$bins/$name" ] || { echo "Missing binary: $name" >&2; exit 1; }
done
[ -f "$codex" ] && [ -x "$codex" ] || { echo 'Missing approved Codex executable.' >&2; exit 1; }
repo=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
root=/var/lib/agentkeeper-native
opt=/var/lib/agentkeeper-native/install
etc=/etc/agentkeeper-native
for path in "$root" "$opt" "$etc" /run/agentkeeper-agents; do
	[ ! -e "$path" ] && [ ! -L "$path" ] || { echo "Refusing existing path: $path" >&2; exit 1; }
done
for role in controller worker supervisor; do
	if getent passwd "ak-native-$role" >/dev/null || getent group "ak-native-$role" >/dev/null; then echo "Existing role: $role" >&2; exit 1; fi
	for dir in /etc/systemd/system /usr/lib/systemd/system /lib/systemd/system; do
		[ ! -e "$dir/agentkeeper-native-$role.service" ] && [ ! -L "$dir/agentkeeper-native-$role.service" ] || exit 1
	done
done
if getent group ak-native-project >/dev/null; then echo 'Existing project group.' >&2; exit 1; fi
# 実行ファイルを置く親ディレクトリの管理権限を作成前に検査する。
python3 - <<'PY'
import pathlib, sys
for raw in ("/var/lib", "/etc", "/etc/systemd/system"):
    p = pathlib.Path(raw)
    if p.resolve() != p:
        sys.exit("Refusing symlinked installation parent: " + raw)
    for parent in (p, *p.parents):
        st = parent.stat()
        if st.st_uid != 0 or st.st_mode & 0o022:
            sys.exit("Refusing writable installation parent: " + str(parent))
PY
umask 077
groupadd --system ak-native-project
for role in controller worker supervisor; do
	useradd --system -U -M -d "$root/$role/home" -s /usr/sbin/nologin "ak-native-$role"
done
usermod -a -G ak-native-project,ak-native-worker,ak-native-supervisor ak-native-controller
usermod -a -G ak-native-project ak-native-worker
usermod -a -G ak-native-project ak-native-supervisor
install -d -o root -g root -m 0755 "$root" "$opt" "$opt/bin" "$opt/tools"
install -d -o root -g ak-native-controller -m 0750 "$etc" "$opt/trusted"
for role in controller worker supervisor; do
	install -d -o root -g "ak-native-$role" -m 0750 "$root/$role"
	install -d -o "ak-native-$role" -g "ak-native-$role" -m 0700 "$root/$role/home"
done
install -d -o ak-native-controller -g ak-native-controller -m 0700 "$root/controller/state" "$root/controller/secrets"
install -d -o root -g ak-native-controller -m 0750 "$root/controller/profiles" "$root/controller/profiles/worker" "$root/controller/profiles/supervisor"
install -d -o ak-native-controller -g ak-native-project -m 0770 "$root/project" "$root/project/repo" "$root/project/trees"
for path in "$root/project" "$root/project/repo" "$root/project/trees"; do
	chmod 2770 "$path"
	setfacl -m d:u::rwx,d:g::rwx,d:o::--- "$path"
done
# 共有を許可するGit領域をこの専用project配下に限定する。
for role in worker supervisor; do
	gitconfig="$root/$role/home/.gitconfig"
	printf '[safe]\n\tdirectory = %s/project/repo\n\tdirectory = %s/project/trees/*\n' "$root" "$root" > "$gitconfig"
	chown "ak-native-$role:ak-native-$role" "$gitconfig"
	chmod 0600 "$gitconfig"
done
for name in agentkeeper agent-proxy agent-endpoint hardware-agent opencode-bridge; do
	install -o root -g root -m 0755 "$bins/$name" "$opt/bin/$name"
done
install -o root -g root -m 0755 "$codex" "$opt/tools/codex"
install -o root -g ak-native-controller -m 0640 "$repo/configs/native.example.json" "$etc/controller.json"
install -o root -g root -m 0600 "$repo/deploy/native/agents.env.example" "$etc/agents.env"
for role in controller worker supervisor; do
	install -o root -g root -m 0644 "$repo/deploy/native/agentkeeper-native-$role.service" "/etc/systemd/system/agentkeeper-native-$role.service"
done
systemctl daemon-reload
printf '%s\n' 'Prepared native candidate. Services are NOT enabled or started.'
printf '%s\n' 'Configure models, dedicated authentication, shared Git project and independent verifier; run acceptance before enabling.'
