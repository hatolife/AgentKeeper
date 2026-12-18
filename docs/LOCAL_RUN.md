# 初期CLIの試用

このページは初期のローカル直接起動を試すための手順。GitHub連携・Discord・実機操作・役割別コンテナ構成は実装済みで、実運用構成は[DEPLOYMENT.md](DEPLOYMENT.md)を参照する。直接起動は役割別OS隔離を保証しないため、管理者が信頼する専用テストリポジトリでのみ使用する。実際にモデルを呼ぶのは明示的なrunモードだけ。

~~~sh
go build ./cmd/agentkeeper
./agentkeeper -mode enqueue -task-file configs/task.example.json
./agentkeeper -mode status
./agentkeeper -mode run -workspace /path/to/trusted-repo -codex-home /private/codex-home -verify-command /trusted/bin/check-task
~~~

専用CODEX_HOMEで公式CLIのChatGPT認証を済ませる。検証コマンドは作業リポジトリの外側に配置し、AIから変更不能にする。コマンドはstdinのタスクJSONを受け、独立した合格基準に対して終了コード0のみを合格とする。検証対象のコードは隔離環境で実行すること。照合コマンド未設定の場合、中断した副作用は自動再実行せず保留する。進捗コマンドは客観的な状態に対応する短い文字列（例: 成果物・テスト証跡のハッシュ）をstdoutに出す。未設定時は一定ターンでレビューを要求する。いずれも管理者設定でありIssue本文やモデル出力で変更しない。

statusは常駐稼働中にも利用できる。pause/resume/retryは常駐プロセス停止時のみ利用可能（排他ロック）。稼働中の遠隔指示は認可済みDiscord制御を使用する。停止時に実行中だった操作は次回起動で照合待ちへ移す。状態ディレクトリや認証ディレクトリを公開しない。

ローカルタスクをコミット単位で検証するには、`worktree_root` を設定し、run に `-verify-commit` を付ける。タスクの完了条件に、Workerによる試験、コミット、作業ツリーのクリーン化を明記する。依存タスクの検証済みコミットが作業ブランチに含まれている必要がある。既存の検証済みコミットを持たないタスクから依存関係を引き継ぐ場合は、別の状態領域で検証済みの依存タスクから開始する。

GitHubタスクと上記設定のローカルタスクでは、固定検証コマンドが `AGENTKEEPER_VERIFY_COMMIT` で対象SHAを受け取る。そのSHAから隔離環境にソースを展開して検証する。Controllerは検証前後で作業ブランチとクリーン状態を確認し、成功したSHAを状態に保存する。ローカルタスクのGitHub公開は別途必要。
