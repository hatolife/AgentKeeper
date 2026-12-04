#!/bin/sh
set -eu

# 実モデルへ接続せず、非対話CLIの引数とサンドボックスを確認する。
codex=$1
mode=${2:-cli}
test "$("$codex" --version)" = "codex-cli 0.172.0"
export CODEX_HOME="$(mktemp -d "$HOME/codex-test.XXXXXX")"
workspace="$(mktemp -d /work/trees/test.XXXXXX)"
trap 'rm -rf "$CODEX_HOME" "$workspace"' EXIT
cd "$workspace"
git init -q
printf '%s\n' '{"type":"object","properties":{"message":{"type":"string"}},"required":["message"],"additionalProperties":false}' > "$CODEX_HOME/schema.json"

if [ "$mode" = cli ]; then
	for sandbox in workspace-write read-only; do
		"$codex" exec --json --color never --sandbox "$sandbox" -C "$workspace" --ignore-user-config -c 'forced_login_method="chatgpt"' -c 'model_provider="openai"' -c 'approval_policy="never"' --output-schema "$CODEX_HOME/schema.json" --help >/dev/null
		"$codex" exec --json --color never --sandbox "$sandbox" -C "$workspace" --ignore-user-config -c 'forced_login_method="chatgpt"' -c 'model_provider="openai"' -c 'approval_policy="never"' --output-schema "$CODEX_HOME/schema.json" resume 00000000-0000-0000-0000-000000000000 --help >/dev/null
	done
	printf '%s\n' 'PASS: pinned Codex exec/resume CLI arguments (no inference).'
	exit 0
fi

# サンドボックスの起動失敗と書込み拒否を混同しないよう、内部で完了マーカーを出す。
# /tmpはworkspace-writeで書込み可能になり得るため、テスト対象を作業領域に限定する。
"$codex" sandbox linux --help
"$codex" -c 'sandbox_mode="workspace-write"' sandbox linux -- sh -eu -c 'printf worker > worker-marker; test "$(cat worker-marker)" = worker; printf "%s\n" WORKER_SANDBOX_PASS'
test "$(cat worker-marker)" = worker
"$codex" -c 'sandbox_mode="read-only"' sandbox linux -- sh -eu -c 'test "$(cat worker-marker)" = worker; if (printf bad > supervisor-marker) 2>/dev/null; then exit 42; fi; printf "%s\n" SUPERVISOR_SANDBOX_PASS'
test ! -e supervisor-marker
printf '%s\n' 'PASS: Codex native role sandbox policy.'
