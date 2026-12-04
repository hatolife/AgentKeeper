# AgentKeeper

Keep agents working.

クラウドAIによる開発・実機試験を継続する、軽量な自律開発オーケストレーター。現在は開発初期。

## 設計と計画

- [作業規約](AGENTS.md)
- [構想](docs/CONCEPT.md)
- [実装計画](docs/IMPLEMENTATION_PLAN.md)
- [マイルストーン](docs/MILESTONES.md)
- [人間向け作業依頼書](docs/HUMAN_REQUESTS.md)

## チケット

| ID | マイルストーン | 内容 | 依存 |
|---|---|---|---|
| [0001](../../issues/1) | M1 | Go基盤・設定・CI | M0 |
| [0002](../../issues/2) | M1 | 永続状態機械とキュー | 0001 |
| [0003](../../issues/3) | M1 | 自動継続エンジン | 0002 |
| [0004](../../issues/4) | M2 | Codex実行・セッション | 0001, 0003 |
| [0005](../../issues/5) | M2 | 判断プロトコル | 0003, 0004 |
| [0006](../../issues/6) | M2 | GitHub・worktree | 0002, 0005 |
| [0007](../../issues/7) | M3 | 監視・Discord | 0002, 0003 |
| [0008](../../issues/8) | M3 | Hardware Agent | 0001, 0002 |
| [0009](../../issues/9) | M4 | Docker・運用 | 0004, 0007, 0008 |
| [0010](../../issues/10) | M4 | 統合・障害注入 | 0005–0009 |
| [0011](../../issues/11) | M5 | 実環境受入 | 0009, 0010, 0012 |
| [0012](../../issues/12) | M5 | 人間の準備作業 | M0 |

進捗・再開位置の原本は各Issueとそのコメント。実装チケットは0012を待たず進める。

## 開発

Go 1.23以上。現時点のCLIは設定検証のみ。実際の自律運転は後続Issueで実装する。

~~~sh
go test ./...
go vet ./...
go build ./cmd/agentkeeper
./agentkeeper -config configs/example.json
~~~

設定ファイルにトークンや認証情報を書かない。
