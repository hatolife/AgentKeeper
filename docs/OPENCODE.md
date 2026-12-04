# OpenCode接続（#14）

## 構築・設定
- 対象CLIはOpenCode V2系。初期互換性試験は公式npmパッケージ @opencode/cli@2.4.3 に固定する。run --standalone --format json、--session、--model、--agentの対応をCIで確認する。
- go build -o /opt/agentkeeper/bin/opencode-bridge ./cmd/opencode-bridge
- AgentKeeperのworker_agentまたはsupervisor_agentをdriver: commandとし、commandに上記絶対パス、homeに役割専用の絶対パス、providerとmodelに許可済みの実際のIDを設定する。
- OpenCode本体は作業リポジトリの外に置き、管理者が固定したPATHから起動する。
- 各役割専用HOMEでOpenCodeの認証とグローバル設定を準備する。configs/opencode/{worker,supervisor}.example.json を専用HOME/config/opencode/opencode.json にコピーし、提供元・モデルのプレースホルダーを承認済みIDへ置換する（XDG_CONFIG_HOMEはHOME/configに固定）。Workerのシェル許可はGo向けの狭いサンプルであり、対象プロジェクトに合わせて管理者が追加する。Supervisorはshell/editをポリシーでも拒否する。未承認のweb/MCP/subagent・外部ディレクトリを禁止する。設定の適用と実際の権限は受入試験で確認する。agentkeeper-worker / agentkeeper-supervisor という名前のprimary agentを定義し、Supervisorは読み取り専用、Workerは許可した作業領域のみ操作可能とする。
- OpenCodeの権限設定だけに依存せず、役割別のOS・コンテナ隔離でファイルアクセス、実機アクセス、認証情報、ネットワークを制限する。isolation_configuredは管理者による設定済みの申告であり、隔離機能そのものではない。
- 設定の参考: https://opencode.ai/docs/cli/commands/ 、https://opencode.ai/docs/permissions/ 。CLI版による設定構文の差は実機で確認する。
- ブリッジはプロジェクト設定、Claude Code設定の取り込み、自動更新を無効にする環境変数を指定する。対象バージョンで実際に効くことを受入試験で確認する。--auto等の自動権限承認は使用しない。

## 継続・引き継ぎ
OpenCodeのsessionIDをAgentKeeper側で記録し、次のターンに--sessionで渡す。異なるプロバイダやモデルには既存のセッションIDを渡さず、共通の引き継ぎ情報とworktreeから新規開始する。セッション履歴を含む専用HOMEは永続化する。
途中のツール実行後に最終結果がない、JSONが不正、セッションIDが変化、エラーイベントまたはCLI終了失敗の場合、成功結果を返さない。最終step_finishが欠落しても、最後のtextが役割に対応した完全なJSONで終了コードが0の場合は許容する。

## 費用・データ
無料モデルや無料枠は永続とは限らない。GLM-5.4は固定・無料前提にしない。利用者が提供元・モデル・データ送信条件と費用を明示確認し、課金が必要なモデルへの自動切替を禁止する。プロバイダの認証情報は専用HOME内に保管し、コミットしない。親のGitHubトークン等は子に渡さない。

## 試験
模擬CLIで起動引数、stdin、環境変数、セッション再開、終了失敗、イベント不整合、途中のツール実行、Worker/Supervisor結果の区別を確認済み。実サービスの接続・課金・権限・隔離は未検証。#11で実際のOpenCode版を固定して確認する。

## CLI互換性確認

`deploy/check-opencode-cli.sh` は固定したCLIのバージョンとrunの引数だけを確認し、推論や認証を行わない。実サービスの応答形式や権限は別途実接続試験が必要。公式CLIのCI向けstandalone指定を採用する。参考: https://opencode.ai/docs/cli/commands/ 、https://opencode.ai/docs/policies/ 、https://opencode.ai/docs/agents/ 。

2026-12-04: 実CLI 2.4.3で外部通信を遮断した固定応答API試験に成功。初回・同一sessionIDによる再開・前回の会話を含むAPI要求・独立Supervisorの構造化結果を確認した。実行: https://github.com/hatolife/AgentKeeper/actions/runs/47256715831 。#14の接続実装と非課金試験は完了。実提供元への認証、課金条件、実モデルを用いたツール権限動作および運用ホスト固有の隔離確認は#11 C10（採用時）で受入する。
