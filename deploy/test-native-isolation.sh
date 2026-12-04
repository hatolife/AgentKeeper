#!/bin/sh
set -eux

# CIの使い捨てLinuxランナー専用。実認証・推論・既存プロジェクトを利用しない。
[ "${GITHUB_ACTIONS:-}" = true ] || { echo 'Disposable GitHub Actions runner required.' >&2; exit 1; }
[ "$(id -u)" -eq 0 ] || { echo 'Root needed to create isolated fixture accounts.' >&2; exit 1; }
[ "$#" -eq 2 ] || exit 1
root=$(mktemp -d /var/tmp/agentkeeper-native.XXXXXX)
worker=akw$$
supervisor=aks$$
controller=akc$$
group=akg$$
cleanup(){
	for u in "$worker" "$supervisor" "$controller"; do
		if id "$u" >/dev/null 2>&1; then userdel "$u" || :; fi
	done
	groupdel "$group" 2>/dev/null || :
	rm -rf "$root"
}
trap cleanup EXIT
# 既存アカウントを操作しない。
for u in "$worker" "$supervisor" "$controller"; do
	if id "$u" >/dev/null 2>&1; then trap - EXIT; exit 1; fi
done
if getent group "$group" >/dev/null; then trap - EXIT; exit 1; fi
groupadd "$group"
for u in "$worker" "$supervisor" "$controller"; do
	useradd -M -U -d "$root/$u" -s /bin/sh -G "$group" "$u"
	install -d -o "$u" -g "$u" -m 0700 "$root/$u"
done
chmod 0755 "$root"
install -m 0755 "$1" "$root/endpoint"
install -m 0755 "$2" "$root/codex"
# 各ロールのHOMEとControllerの秘密は異なるUIDで分離する。
printf '%s\n' synthetic > "$root/$controller/secret"
chown "$controller:$controller" "$root/$controller/secret"
chmod 0600 "$root/$controller/secret"
for u in "$worker" "$supervisor"; do
	runuser -u "$u" -- test ! -r "$root/$controller/secret"
	other=$worker
	[ "$u" != "$worker" ] || other=$supervisor
	runuser -u "$u" -- test ! -x "$root/$other"
done
# 作業ファイルは共有グループで読めるが、Supervisorには書込み権限を与えない。
install -d -o "$worker" -g "$group" -m 0750 "$root/work"
chmod 2750 "$root/work"
runuser -u "$worker" -g "$group" -- sh -c 'umask 027; printf fixture > "$1/marker"; chgrp "$2" "$1/marker"; chmod 0640 "$1/marker"' sh "$root/work" "$group"
stat -c "%A %U:%G %n" "$root/work" "$root/work/marker"
runuser -u "$supervisor" -g "$group" -- id
runuser -u "$supervisor" -g "$group" -- test -r "$root/work/marker"
runuser -u "$supervisor" -g "$group" -- test ! -w "$root/work/marker"
runuser -u "$supervisor" -g "$group" -- test ! -w "$root/work"
# 実CLIのnative sandboxとendpoint起動を各専用UIDのHOMEで確認する。
cp "$(dirname "$0")/check-codex-endpoint.sh" "$root/check.sh"
chmod 0755 "$root/check.sh"
for u in "$worker" "$supervisor"; do
	runuser -u "$u" -g "$group" -- env -i PATH=/usr/bin:/bin HOME="$root/$u" AK_CODEX_TEST_ROOT="$root/$u" LANG=C.UTF-8 sh "$root/check.sh" "$root/endpoint" "$root/codex"
done
printf '%s\n' 'PASS: native fixture separate UIDs, private homes, controller secret, read-only shared workspace and real Codex startup.'
