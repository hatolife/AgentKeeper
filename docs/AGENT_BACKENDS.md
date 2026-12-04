# エージェント共通化・マルチモデル設計

## 方針
AgentKeeperの継続制御、レビュー、状態機械、実機操作は特定ベンダーに依存しない。モデルとエージェント実行環境（CLI/harness）を区別する。初期はCodexを既定とし、管理者のプロジェクト設定でWorker/Supervisorを別々に選択できるようにする。OpenCodeはGLM、Qwen等を利用する追加候補。Claude Code、Gemini CLI等は必要時に追加し、全製品の先行実装はしない。

## 境界
共通実行要求は役割、作業ディレクトリ、セッションID、指示、結果スキーマ、活動イベント、キャンセル。出力はセッションIDと構造化結果。エージェントの自己申告で権限付与・完了とせず、既存の独立検証を維持する。セッションはドライバー・提供元・モデル・認証/保存領域等のプロファイルと組にして記録し、異種セッションの誤再開を拒否する。切替時は同一セッションIDを使い回さず、Git差分、タスク、完了条件、残作業、試験証拠を引き継ぐ新セッションを作る。自動切替の実装は別途必要性を評価する。

## 運用と費用
既定はCodexのChatGPT認証。管理者が明示したバックエンドのみ利用する。無料/定額/従量課金を区別し、利用枠の回復を待つか承認済みの別作業を進める。料金増加、無断の有料切替、外部送信先拡大、サービス制限回避は禁止。GLM-5.4はZ.aiのモデルでCoding Planで提供されるが、恒久的な無料エージェント利用は確認していない。無料モデルの提供条件・保存/学習方針は採用前に確認する。
- https://docs.z.ai/guides/llm/glm-5.4
- https://opencode.ai/docs/cli/
- https://opencode.ai/docs/permissions/
- https://opencode.ai/docs/console/models/

## 安全性
外部CLIは管理者が登録した固定の実行ファイルのみ。Issueやモデルは実行コマンド、プロバイダー、権限を選択できない。認証情報をエージェント間で共有しない。新しい提供元への送信はプロジェクトごとに許可する。外部ドライバーはWorkerの作業範囲・Supervisorのread-onlyをコンテナやOSの権限で保証する必要がある。AgentKeeperが外部CLIのサンドボックス機能を自動保証できるわけではない。ホストのDocker socket、秘密、実機への直接権限を渡さない。提供元の設定・課金条件は管理者が管理する。

## 設定と引き継ぎ
`configs/agents.example.json` は設定形式の例であり、OpenCodeブリッジは #14 で実装済み。既存設定で worker_agent/supervisor_agent を省略すると従来のCodex設定を使用する。各プロファイルのドライバー、実行ファイル、保存領域、提供元、モデルの組を識別子として記録する。異なるプロファイルは既存セッションを再開できない。旧状態の未識別セッションは従来設定のCodexに限り引き継ぐ。
外部コマンドは絶対パス、明示的なprovider/model、専用HOME、管理者によるOS隔離の事前設定（isolation_configured）を必要とする。フラグ自体は隔離を実施しないため、実運用時は隔離を検証する。OpenCodeブリッジの実装と利用手順は [OPENCODE.md](OPENCODE.md) を参照。プロファイルの変更はサービス停止後、必要なタスクごとに以下のように明示する。

~~~sh
agentkeeper -config config.local.json -mode handoff -task-id example-1 -role worker -instruction '新しいエージェントへの情報送信を許可。直近の報告とGit差分から継続。'
~~~

以前のセッションIDとプロファイルはローカルの履歴に保存され、新しいエージェントには送信しない。目的、完了条件、報告、再開指示は維持する。結果不明の操作があるタスクは先に照合する。未完了タスクのプロファイル不一致は実行前に拒否し、WAIT_HUMANへ移行して他タスクを継続する。handoff後に -mode retry -task-id ID で再投入する。

## 外部CLIプロトコル v1
stdin は1行のJSONオブジェクト (version, role, workspace, session_id, provider, model, prompt, schema)。stdout は次のJSONL。stderrは公開ログに転送しない。
~~~json
{"type":"session","session_id":"external-session-id"}
{"type":"activity","activity":"running"}
{"type":"result","message":{"outcome":"continue","report":"残作業の説明","recommendation":"次の操作","progress":true}}
~~~
Supervisorのmessageは action/instruction/reason。sessionイベントは一度だけ、resultより先に出す。再開時は要求のIDと一致させる。結果不正・異常終了・タイムアウトは成功とみなさない。外部コマンドは管理者の設定で起動し、秘密情報の継承は限定する。

起動前の接続失敗等について、信頼済みブリッジは最初のイベントとして `{"type":"not_started"}` を返せる。処理を開始していないことが確実な場合に限定する。セッションや活動イベント後には許可しない。結果不明を安全な再試行に変換しないこと。

Controllerは構造化応答の必須キー、型、重複、null、未知キーを検査し、確定したセッションIDと最終結果が一致しない場合に成功扱いしない。not_startedは単独イベントで正常終了した場合に限って開始前失敗とする。後続イベントや異常終了がある場合は結果不明として処理する。
