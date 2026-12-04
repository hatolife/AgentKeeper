#!/bin/sh
set -eu

# 実行中の権限・名前空間制約を読み取るだけの診断。設定変更やAI推論は行わない。
printf '%s\n' 'AgentKeeper Codex sandbox diagnostics'
uname -sr
id
for key in kernel/unprivileged_userns_clone user/max_user_namespaces kernel/apparmor_restrict_unprivileged_userns; do
	path=/proc/sys/$key
	if [ -r "$path" ]; then printf '%s=' "$key"; cat "$path"; fi
done
if [ -r /proc/self/attr/current ]; then printf 'LSM profile: '; cat /proc/self/attr/current || :; fi
grep -E '^(NoNewPrivs|CapEff|Seccomp|Seccomp_filters):' /proc/self/status || :
if command -v bwrap >/dev/null; then bwrap --version; else echo 'bubblewrap unavailable'; fi
if command -v unshare >/dev/null; then
	if unshare --user --map-root-user /bin/true; then
		echo 'User namespace probe: PASS'
	else
		echo 'User namespace probe: FAIL (kernel/runtime/LSM constraint possible)'
	fi
else
	echo 'unshare unavailable'
fi
printf '%s\n' 'Read-only diagnostic; actual Codex role sandbox test remains authoritative.'
