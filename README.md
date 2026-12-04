# AgentKeeper

Keep agents working.

クラウドAIによる開発・実機試験を継続する、軽量な自律開発オーケストレーター。初期実装とCI検証を実施済み。実運用環境の受入前。

## 設計と計画

- [作業規約](AGENTS.md)
- [構想](docs/CONCEPT.md)
- [実装計画](docs/IMPLEMENTATION_PLAN.md)
- [マイルストーン](docs/MILESTONES.md)
- [人間向け作業依頼書](docs/HUMAN_REQUESTS.md)
- [マルチエージェント設計](docs/AGENT_BACKENDS.md)
- [GitHub連携](docs/GITHUB_TASKS.md)
- [監視・Discord](docs/DISCORD.md)

- [OpenCode接続](docs/OPENCODE.md)
- [Hardware Agent](docs/HARDWARE_AGENT.md)
- [Docker運用](docs/DEPLOYMENT.md)
- [Native systemd代替構成](docs/NATIVE_DEPLOYMENT.md)
- [実環境受入チェックリスト](docs/ACCEPTANCE.md)

## チケット

| ID | マイルストーン | 内容 | 依存 |
|---|---|---|---|
| [0001](https://github.com/hatolife/AgentKeeper/issues/1) | M1 | Go基盤・設定・CI | M0 |
| [0002](https://github.com/hatolife/AgentKeeper/issues/2) | M1 | 永続状態機械とキュー | 0001 |
| [0003](https://github.com/hatolife/AgentKeeper/issues/3) | M1 | 自動継続エンジン | 0002 |
| [0004](https://github.com/hatolife/AgentKeeper/issues/4) | M2 | Codex実行・セッション | 0001, 0003 |
| [0005](https://github.com/hatolife/AgentKeeper/issues/5) | M2 | 判断プロトコル | 0003, 0004 |
| [0006](https://github.com/hatolife/AgentKeeper/issues/6) | M2 | GitHub・worktree | 0002, 0005 |
| [0007](https://github.com/hatolife/AgentKeeper/issues/7) | M3 | 監視・Discord | 0002, 0003 |
| [0008](https://github.com/hatolife/AgentKeeper/issues/8) | M3 | Hardware Agent | 0001, 0002 |
| [0009](https://github.com/hatolife/AgentKeeper/issues/9) | M4 | Docker・運用 | 0004, 0007, 0008 |
| [0010](https://github.com/hatolife/AgentKeeper/issues/10) | M4 | 統合・障害注入 | 0005–0009 |
| [0011](https://github.com/hatolife/AgentKeeper/issues/11) | M5 | 実環境受入 | 0009, 0010, 0012 |
| [0012](https://github.com/hatolife/AgentKeeper/issues/12) | M5 | 人間の準備作業 | M0 |
| [0013](https://github.com/hatolife/AgentKeeper/issues/13) | M2 | エージェント共通化・役割別選択 | 0004, 0005 |
| [0014](https://github.com/hatolife/AgentKeeper/issues/14) | M4 | OpenCode・GLM等の接続 | 0013 |
| [0015](https://github.com/hatolife/AgentKeeper/issues/15) | M3 | 安全なFW成果物受け渡し | 0008, 0009 |
| [品質強化](https://github.com/hatolife/AgentKeeper/issues/16) | M4 | 信頼性・セキュリティ回帰 | 0010 |
| [実Codex互換性](https://github.com/hatolife/AgentKeeper/issues/17) | M4 | Linuxサンドボックス互換性・native代替 | 0004, 0009 |
| [固定操作](https://github.com/hatolife/AgentKeeper/issues/18) | M4 | Worker限定Git/HIL操作 | 0008, 0015, 0017 |

| [Codexパッケージ配置](https://github.com/hatolife/AgentKeeper/issues/20) | M5 | 同梱ランタイムを保持するnative導入・回帰 | 0017, 0011 |
| [委任・Discord診断](https://github.com/hatolife/AgentKeeper/issues/21) | M5 | Supervisorの委任と安全な詳細通知 | 0005, 0007, 0011 |

進捗・再開位置の原本は各Issueとそのコメント。実装チケットは0012を待たず進める。

## 開発

Go 1.23以上。CLIのタスク登録、状態永続化、自動継続、Codex Worker/Supervisor実行、独立検証、停止・再開を実装済み。実行方法は [LOCAL_RUN.md](docs/LOCAL_RUN.md)、検証結果は [TEST_RESULTS.md](docs/TEST_RESULTS.md) を参照。Dockerのfake実コンテナ回帰試験、OpenCode実CLIの固定応答API試験、native systemd統合と実Codex起動試験は成功。既定Docker内での実Codex sandbox起動は名前空間制約により失敗するため、native代替を用意した。Debian 13.8実ホストでCodex 0.174.0のChatGPT認証・Discord双方向操作・実AIによるファイル生成と独立検証・完了通知のスモーク試験に成功（#11）。実GitHub連携・実行中の遠隔停止・未認可拒否・実機と長期運用の受入は未完了。

~~~sh
go test ./...
go vet ./...
go build ./cmd/agentkeeper
./agentkeeper -config configs/example.json
~~~

設定ファイルにトークンや認証情報を書かない。
