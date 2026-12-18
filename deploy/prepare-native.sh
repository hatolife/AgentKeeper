#!/bin/sh
set -eu

# 管理者による明示的な新規導入専用。既存アカウントや状態を変更しない。
[ "$(id -u)" -eq 0 ] || { echo 'Administrator required.' >&2; exit 1; }
profile=native
if [ "${1:-}" = --wbs ]; then
	profile=wbs
	shift
fi
[ "$#" -eq 2 ] || { echo 'Usage: sudo sh deploy/prepare-native.sh [--wbs] /absolute/binary-dir /absolute/codex' >&2; exit 1; }
bins=$1
codex=$2
case "$bins:$codex" in /*:/*) ;; *) exit 1;; esac
for tool in install getent groupadd useradd usermod setfacl git systemctl python3; do command -v "$tool" >/dev/null; done
for name in agentkeeper agent-proxy agent-endpoint hardware-agent opencode-bridge; do
	[ -f "$bins/$name" ] && [ -x "$bins/$name" ] || { echo "Missing binary: $name" >&2; exit 1; }
done
if [ "$profile" = wbs ]; then
	[ "$("$bins/agent-proxy" -print-socket-root)" = /run/agentkeeper-wbs-agents ] ||
		{ echo 'Build the WBS proxy with -ldflags=-X=main.socketRoot=/run/agentkeeper-wbs-agents.' >&2; exit 1; }
fi
[ -f "$codex" ] && [ -x "$codex" ] || { echo 'Missing approved Codex executable.' >&2; exit 1; }
# 公式standaloneの付属実行ファイルとリソースの相対配置を維持する。
codex=$(readlink -f -- "$codex")
package=
candidate=$(dirname -- "$(dirname -- "$codex")")
if [ "$codex" = "$candidate/bin/codex" ] && [ -f "$candidate/codex-package.json" ]; then
	package=$candidate
	python3 - "$package" <<'PY'
import os, pathlib, stat, sys
root = pathlib.Path(sys.argv[1])
for directory, dirs, files in os.walk(root, followlinks=False):
    for name in dirs + files:
        path = pathlib.Path(directory) / name
        mode = path.lstat().st_mode
        if stat.S_ISLNK(mode):
            target = pathlib.Path(os.readlink(path))
            if target.is_absolute() or not (path.parent / target).resolve(strict=True).is_relative_to(root):
                sys.exit("Refusing external Codex package link: " + str(path))
        elif not (stat.S_ISREG(mode) or stat.S_ISDIR(mode)):
            sys.exit("Refusing special Codex package file: " + str(path))
PY
fi
repo=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
root=/var/lib/agentkeeper-$profile
opt=$root/install
etc=/etc/agentkeeper-$profile
agents=agentkeeper-agents
[ "$profile" != wbs ] || agents=agentkeeper-wbs-agents
render(){
	sed -e "s/agentkeeper-native/agentkeeper-$profile/g" \
	    -e "s/ak-native/ak-$profile/g" \
	    -e "s/agentkeeper-agents/$agents/g" "$1"
}
for path in "$root" "$opt" "$etc" "/run/$agents"; do
	[ ! -e "$path" ] && [ ! -L "$path" ] || { echo "Refusing existing path: $path" >&2; exit 1; }
done
for role in controller worker supervisor; do
	if getent passwd "ak-$profile-$role" >/dev/null || getent group "ak-$profile-$role" >/dev/null; then echo "Existing role: $role" >&2; exit 1; fi
	for dir in /etc/systemd/system /usr/lib/systemd/system /lib/systemd/system; do
		[ ! -e "$dir/agentkeeper-$profile-$role.service" ] && [ ! -L "$dir/agentkeeper-$profile-$role.service" ] || exit 1
	done
done
if [ "$profile" = wbs ]; then
	for path in /run/agentkeeper-wbs-verify; do
		[ ! -e "$path" ] && [ ! -L "$path" ] || exit 1
	done
	for dir in /etc/systemd/system /usr/lib/systemd/system /lib/systemd/system; do
		for suffix in .socket @.service; do
			path="$dir/agentkeeper-wbs-verify$suffix"
			[ ! -e "$path" ] && [ ! -L "$path" ] || exit 1
		done
	done
fi
if getent group "ak-$profile-project" >/dev/null; then echo 'Existing project group.' >&2; exit 1; fi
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
groupadd --system "ak-$profile-project"
for role in controller worker supervisor; do
	useradd --system -U -M -d "$root/$role/home" -s /usr/sbin/nologin "ak-$profile-$role"
done
usermod -a -G "ak-$profile-project,ak-$profile-worker,ak-$profile-supervisor" "ak-$profile-controller"
usermod -a -G "ak-$profile-project" "ak-$profile-worker"
usermod -a -G "ak-$profile-project" "ak-$profile-supervisor"
install -d -o root -g root -m 0755 "$root" "$opt" "$opt/bin" "$opt/tools"
install -d -o root -g "ak-$profile-controller" -m 0750 "$etc" "$opt/trusted"
for role in controller worker supervisor; do
	install -d -o root -g "ak-$profile-$role" -m 0750 "$root/$role"
	install -d -o "ak-$profile-$role" -g "ak-$profile-$role" -m 0700 "$root/$role/home"
done
install -d -o "ak-$profile-controller" -g "ak-$profile-controller" -m 0700 "$root/controller/state" "$root/controller/secrets"
install -d -o root -g "ak-$profile-controller" -m 0750 "$root/controller/profiles" "$root/controller/profiles/worker" "$root/controller/profiles/supervisor"
install -d -o "ak-$profile-controller" -g "ak-$profile-project" -m 0770 "$root/project" "$root/project/repo" "$root/project/trees"
for path in "$root/project" "$root/project/repo" "$root/project/trees"; do
	chmod 2770 "$path"
	setfacl -m d:u::rwx,d:g::rwx,d:o::--- "$path"
done
# 共有を許可するGit領域をこの専用project配下に限定する。
for role in worker supervisor; do
	gitconfig="$root/$role/home/.gitconfig"
	printf '[safe]\n\tdirectory = %s/project/repo\n\tdirectory = %s/project/trees/*\n' "$root" "$root" > "$gitconfig"
	chown "ak-$profile-$role:ak-$profile-$role" "$gitconfig"
	chmod 0600 "$gitconfig"
done
for name in agentkeeper agent-proxy agent-endpoint hardware-agent opencode-bridge; do
	install -o root -g root -m 0755 "$bins/$name" "$opt/bin/$name"
done
if [ -n "$package" ]; then
	cp -a --no-preserve=ownership,xattr "$package" "$opt/tools/codex-package"
	chown -hR root:root "$opt/tools/codex-package"
	chmod -R a+rX,go-w,u-s,g-s "$opt/tools/codex-package"
	ln -s codex-package/bin/codex "$opt/tools/codex"
else
	install -o root -g root -m 0755 "$codex" "$opt/tools/codex"
fi
render "$repo/configs/native.example.json" >"$etc/controller.json"
chgrp "ak-$profile-controller" "$etc/controller.json"
chmod 0640 "$etc/controller.json"
render "$repo/deploy/native/agents.env.example" >"$etc/agents.env"
chmod 0600 "$etc/agents.env"
for role in controller worker supervisor; do
	unit="/etc/systemd/system/agentkeeper-$profile-$role.service"
	render "$repo/deploy/native/agentkeeper-native-$role.service" >"$unit"
	if [ "$profile" = wbs ]; then
		sed -i '/^\[Service\]$/a InaccessiblePaths=-/var/lib/agentkeeper-native -/etc/agentkeeper-native -/run/agentkeeper-agents' "$unit"
	fi
	chmod 0644 "$unit"
done
if [ "$profile" = wbs ]; then
	controller_unit=/etc/systemd/system/agentkeeper-wbs-controller.service
	sed -i -e 's/^Wants=network-online.target /&agentkeeper-wbs-verify.socket /' \
	       -e 's/^After=network-online.target /&agentkeeper-wbs-verify.socket /' \
	       -e '/^ExecStart=/s/$/ -verify-commit/' "$controller_unit"
	install -d -o root -g root -m 0755 "$opt/trusted/commit-verifier"
	install -o root -g root -m 0755 "$repo/deploy/native/verify-commit.py" "$opt/trusted/commit-verifier/verify-commit"
	printf '%s\n' '#!/bin/sh' "exec $opt/trusted/commit-verifier/verify-commit --socket /run/agentkeeper-wbs-verify/control.sock" >"$opt/trusted/verify"
	chmod 0755 "$opt/trusted/verify"
	for suffix in .socket @.service; do
		unit="/etc/systemd/system/agentkeeper-wbs-verify$suffix"
		render "$repo/deploy/native/agentkeeper-verify$suffix.example" |
			sed -e 's@/run/agentkeeper-verify/@/run/agentkeeper-wbs-verify/@g' \
			    -e '/^InaccessiblePaths=/s@$@ -/var/lib/agentkeeper-native -/etc/agentkeeper-native -/run/agentkeeper-agents@' >"$unit"
		chmod 0644 "$unit"
	done
fi
systemctl daemon-reload
printf '%s\n' 'Prepared native candidate. Services are NOT enabled or started.'
printf '%s\n' 'Configure models, dedicated authentication, shared Git project and independent verifier; run acceptance before enabling.'
