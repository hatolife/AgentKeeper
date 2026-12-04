#!/bin/sh
set -eu

# 一時領域と実Codexのみでエンドポイントの起動時検査を確認する。
endpoint=$1
codex=$2
root="$(mktemp -d "${AK_CODEX_TEST_ROOT:-$HOME}/agentkeeper-endpoint.XXXXXX")"
pid=
cleanup() {
	if [ -n "$pid" ]; then kill "$pid" 2>/dev/null || :; wait "$pid" 2>/dev/null || :; fi
	rm -rf "$root"
}
trap cleanup EXIT
mkdir -m 700 "$root/trees" "$root/tmp"
export TMPDIR="$root/tmp"
for role in worker supervisor; do
	mkdir -m 700 "$root/$role" "$root/$role/home"
	HOME="$root/$role/home" "$endpoint" -role "$role" -provider openai -model smoke -workspace-root "$root/trees" -home "$root/$role/home" -command "$codex" -socket "$root/$role/control.sock" >"$root/$role/log" 2>&1 &
	pid=$!
	i=0
	while [ ! -S "$root/$role/control.sock" ]; do
		if ! kill -0 "$pid" 2>/dev/null; then cat "$root/$role/log" >&2; exit 1; fi
		i=$((i+1))
		if [ "$i" -ge 30 ]; then cat "$root/$role/log" >&2; exit 1; fi
		sleep 1
	done
	kill "$pid"
	wait "$pid"
	pid=
	printf '%s\n' "PASS: real Codex $role endpoint startup (no inference)."
done
# 安全な起動検査が失敗した場合にソケットを公開しないことも確認する。
printf '%s\n' '#!/bin/sh' 'exit 1' > "$root/failure"
chmod 700 "$root/failure"
if HOME="$root/worker/home" "$endpoint" -role worker -provider openai -model smoke -workspace-root "$root/trees" -home "$root/worker/home" -command "$root/failure" -socket "$root/worker/rejected.sock"; then
	echo 'Unexpected startup with failed sandbox' >&2
	exit 1
fi
test ! -e "$root/worker/rejected.sock"
printf '%s\n' 'PASS: failed sandbox prevents endpoint startup.'
