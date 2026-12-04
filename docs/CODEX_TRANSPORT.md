# Codex通信方式

初期実装は公式の非対話CLIを利用する。app-serverを優先候補としていたが、試用可能な初版を短時間で得るため、JSONLのcodex execを採用する。Transportインターフェースを維持して後からapp-serverへ差し替えられる。

- 公式資料: https://developers.openai.com/codex/noninteractive
- CLIリファレンス: https://developers.openai.com/codex/cli/reference
- app-serverの背景: https://developers.openai.com/blog/codex-as-a-platform

新規はexec、継続は明示的なUUIDでresume。thread.startedで永続状態にセッションを記録し、turn.completedと終了コード、構造化結果を確認する。Workerはworkspace-write、Supervisorはread-only。承認ポリシーneverで許可外操作を拒否し、ChatGPT認証に限定する。APIキーやDiscordトークンを子へ渡さない。CODEX_HOMEを専用領域にする。プロジェクトを無条件にtrustしない。正式な認証と実CLIの版別引数互換性は0011で確認する。

初期実装ではCLIのJSONLイベントによる活動通知を提供する。アクティブターンへの追加指示・詳細な承認イベント・再接続はapp-serverの追加候補。AI応答は完了判定や権限付与の根拠にしない。独立チェックと外部の安全境界が必要。
