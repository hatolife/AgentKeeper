# 初期実装の検証結果

## 2026-12-04

対象: main 464b02b のGoソース、および本コミットで追加した試験。
GitHub連携で取得したソースをローカルLinux amd64環境で展開し、Git blob SHAを照合した。Go 1.23.2を使用。

| 試験 | 結果 |
|---|---|
| go test ./... | PASS |
| go vet ./... | PASS |
| go test -race ./... | PASS |
| go build ./cmd/agentkeeper | PASS |
| fake Codex + 一時Gitリポジトリ + 独立検証コマンドの通し試験 | PASS |
| WorkerとSupervisorの別セッション保持 | PASS |
| 明示停止・再開の永続化 | PASS |
| Codex子プロセスのキャンセル | PASS |

追加した自動回帰試験は cmd/agentkeeper/main_test.go と internal/codex/exec_test.go。
実際のOpenAI推論は呼び出していない。GitHub Actionsはワークフロー登録済みだが、確認時点で実行履歴が0件のためCI成功とは扱わない。必要に応じてActionsのCIから手動実行する。
実認証・Discord・ハードウェア・Dockerは #10、#11 で別途検証する。

## 2026-12-04: #13 汎用エージェント対応
- main 4128efc までの変更をローカルに再現し、GoソースのGit blob SHAを照合。全パッケージの go test / go vet / go test -race / go build PASS。
- 本コミットで追加するTestMixedAgentsを含む同じ試験もPASS。外部CLI Workerのセッション再開→Codex Supervisorの独立レビュー→完了を確認。
- プロファイル不一致時の誤再開拒否、対象のみのWAIT_HUMAN、旧セッション履歴と目的・報告の保存、他プロファイルのセッションID非送信、外部CLIへの環境変数の制限、JSONL異常応答拒否をfakeで確認。
- 実際のOpenCode/Codexへの接続、OS権限隔離、利用料金は未検証（#14/#11）。外部CLIの設定フラグは隔離の実装を代替しない。

## 2026-12-04: #7/#10 障害注入と全体統合

対象: main 17c1673。GitHub連携で取得した全Goファイルとgo.modのGit blob SHAを分離したローカルコピーと照合。Go 1.23.2 / Linux amd64。

| 試験 | 結果 |
|---|---|
| go test -count=1 ./...（全16パッケージ、うち1パッケージは試験なし） | PASS |
| go vet ./... | PASS |
| go test -count=1 -race ./... | PASS |
| go build ./cmd/...（5コマンド） | PASS |
| Discord未認可・過去指示・Bot/編集指示拒否、停止永続化、429/503復旧 | PASS（fake HTTP） |
| 無活動・復旧・Controller停滞・HTTPS heartbeat | PASS（fake） |
| 停止・再起動時の結果不明操作の照合、保存セッション復元、依存タスク継続 | PASS |
| 接続前障害、利用枠の一時不足、誤完了、独立タスクの継続 | PASS（fake） |
| セッション/JSONL不正拒否、開始前失敗分類、役割別Unix socket | PASS（fake） |
| Hardware Agentの許可操作・不正要求・重複・復旧 | PASS（fake） |
| ControllerプロセスSIGKILL後に再起動、保存済みWorkerセッションを保持してSupervisor照合・独立検証から完了 | PASS（ローカル実プロセス、fake Codexとfake検証） |

回帰試験を internal/engine/recovery_test.go に追加。試験の利用枠不足はfake WorkerがRetryを返すケースであり、実提供元の制限応答分類・回復時間を保証しない。SIGKILL試験は実ハードウェアへの副作用を伴わず、再開経路だけを確認した。

### 負荷測定
Linux amd64の単体Controller、1秒ポーリング、5秒監視閾値、未登録タスク、外部接続なし、起動後1秒から約10.05秒測定。/procのVmRSSは6984–7088 KiB、CPU tick差5（100 ticks/s、1コア基準約0.5%）。非圧縮ビルド9067760 bytes。SIGTERMで終了コード0。短時間の試験環境での参考値であり、実モデル・Docker・長期稼働の負荷ではない。

### セキュリティの初期確認
- Discordの制御元を固定し、任意メンション・秘密情報の既定送信を無効化。
- Composeは非root、cap_drop ALL、read_only、no-new-privileges。Docker socketを共有せず、Controllerの秘密と役割別HOMEを分け、Supervisorの作業領域はRO。静的確認であり、実コンテナでの強制・CLIサンドボックスは未確認。
- 外部CLI/信頼済み検証コマンドは管理者が固定する。Workerは同一プロジェクト内のGit共通領域を共有するので、異なる信頼境界のプロジェクトは同居させない。信頼済み検証が対象コードを直接実行するとControllerの秘密に触れ得るため、実行試験は認証情報のない別環境で行う。
- GitHub自動公開は明示有効化時のみ。独立検証済みコミットとIssueの一致を確認。自動マージなし。

実Docker起動・再作成・systemd、実Codex/OpenCode/GitHub/Discord/外部監視、KeyCore試験機、長期稼働・実機停止安全性は未検証。#9/#11/#12/#14で受入を継続する。

## 2026-12-04: #9 分離プロセス統合試験

対象: main 4a958c9。全Goソースとgo.modのblob SHAを照合したLinux amd64 / Go 1.23.2環境で、go test -count=1 ./..., go vet ./..., go test -race -count=1 ./..., go build ./... および5コマンドのCGO_ENABLED=0ビルドを実施しPASS。

実際のController、agent-proxy、Worker/Supervisor用agent-endpointを非root UID 65534で起動し、fake Codex・一時Gitリポジトリ・独立検証コマンドを用いて次を確認した。

- 初回Workerターン終了後にWorkerセッションIDを保存。
- 一時停止を永続化し、両endpointプロセスを停止・再起動。
- 一時停止中に作業を進めず、再開後に同一WorkerセッションIDを引き継いで次のターンを実行。
- Supervisorの別セッションで独立検証を経て完了。元リポジトリの作業ツリーは変更されていない。

結果: PASS。これは実行ファイル間の通信・再起動を検証したものであり、Dockerコンテナの再作成・実CLI認証・実機操作の成功を意味しない。Docker環境での再現手順は deploy/smoke-compose.sh。Docker未導入のため同スクリプトの実起動試験は未実施。

## 2026-12-04: #9 実Docker Compose回帰試験

対象 main 80acfaa、GitHub Actions Ubuntu runner。CIのtestとdocker-smokeジョブがともに成功。
- 実行: https://github.com/hatolife/AgentKeeper/actions/runs/47255655111
- Dockerジョブ: https://github.com/hatolife/AgentKeeper/actions/runs/47255655111/job/144782161601
- Docker Composeビルド、非rootのWorker/Supervisor起動、Controllerの一時コンテナ実行、役割別セッションの保持、停止の永続化、両endpointコンテナの停止・強制再作成、再開と独立検証による完了: PASS。
- 最終ログ: PASS: isolated fake agents, session resume, pause and container recreation.
- 本番認証・実機は未使用。U9310実機のホスト再起動、systemd、自動復旧、実CLIサンドボックスの受入は #11 に残す。

## 2026-12-04: #14/#15 追加実装の検証

- OpenCode 2.4.3の実CLI引数互換性: PASS。https://github.com/hatolife/AgentKeeper/actions/runs/47255974051
- main 912fe6b: ネットワークを遮断したDocker内で実OpenCode CLIとローカル固定応答APIを使い、初回・同一IDのresume・前回の会話を含むAPI要求・独立Supervisorの構造化結果を確認: PASS。https://github.com/hatolife/AgentKeeper/actions/runs/47256715831 （job 144785704955）。実クラウドモデル未使用。
- main 641983c: FWのサイズ・SHA256・私有一時ファイル・操作ID・Unix socket受け渡し、過大入力とホストパス拒否、実コンテナの非root/CapEff/NoNewPrivs/ROマウント・役割別秘密/ソケット隔離、Go CI: PASS。https://github.com/hatolife/AgentKeeper/actions/runs/47256511768
- 実クラウド認証、対象ホストのネットワーク/CLI固有の権限、安全な物理書込み、長期稼働は未検証。#11/#12の受入項目として記録する。

## 2026-12-04: #12 準備スクリプト回帰試験

main 77c57e3、CI https://github.com/hatolife/AgentKeeper/actions/runs/47257226265 のtest・docker-smoke両ジョブがPASS。新規専用領域作成、既存領域拒否、管理者所有の設定、preflightを実Composeスモークに組み込んだ。実運用ホストへの導入、認証、実機は未実施。

## 2026-12-04: #17 Codex実CLIとnative sandbox

- 90f5286: 実Codex 0.172.0のexec/resume引数はPASS。native sandboxはbubblewrap不足でFAIL。https://github.com/hatolife/AgentKeeper/actions/runs/47257611598
- 276dc21: bubblewrap追加、実配置に近いHOME/作業ルートで再試験。引数PASS、native sandbox FAIL（bwrap: No permissions to create new namespace）。Go/fake Docker回帰PASS。https://github.com/hatolife/AgentKeeper/actions/runs/47257847251
- 233a507: Codex endpoint起動時の認証不要の隔離検査と失敗時起動拒否、fake回帰、非特権ホストでの追加診断を実装。CI https://github.com/hatolife/AgentKeeper/actions/runs/47258243301 と https://github.com/hatolife/AgentKeeper/actions/runs/47258243329 は結果確認待ち。安全境界の変更なし。#17で継続。

- 45698f2: Codex 0.172.0のplatform-neutral sandbox構文へ修正。実Docker内は名前空間拒否でFAIL、非特権Linux runnerではWorker書込み・Supervisor書込み禁止の両方がPASS。Go/fake Docker回帰PASS。https://github.com/hatolife/AgentKeeper/actions/runs/47258469362 と https://github.com/hatolife/AgentKeeper/actions/runs/47258469345 。ネイティブendpointの起動確認を追加する。

- 8d6d238: 実Codexで非特権ホスト上のWorker/Supervisor endpoint起動、失敗時ソケット非公開を確認（推論なし）: PASS。既定Docker内のみ名前空間制約でFAIL。https://github.com/hatolife/AgentKeeper/actions/runs/47258738471/job/144792602776 。一般CI https://github.com/hatolife/AgentKeeper/actions/runs/47258738492 PASS。対象ホストでの安全な配置は#17で継続。

## 2026-12-04: #16 信頼済み検証コマンドのパス照合

main 26cf6f3、workspaceと実行ファイルの指定パス・シンボリックリンク解決後の両方を照合し、作業領域配下への参照を拒否。Verify/Reconcile/Progressの5ケース回帰と全Go/fake Docker試験がPASS（https://github.com/hatolife/AgentKeeper/actions/runs/47258878008）。管理者が信頼済み実行ファイルと親ディレクトリを変更不能に保つ必要は引き続きある。#16の他の品質項目は未完了。

## 2026-12-04: #16 異常入力・模擬連続処理・カバレッジ

main 71282ca、CI https://github.com/hatolife/AgentKeeper/actions/runs/47259337002 のtest/docker-smoke両ジョブPASS。
- 全体statement coverage 61.4%、engine 75.9%、state 59.7%、codex 82.0%、agent 67.7%。網羅性の保証ではない。
- Codexイベントと汎用agentイベントのfuzz試験は各5秒指定、実ログの実行回数291598件・154880件（合計446478件）、両方PASS。
- 64タスク・Worker128ターン・Supervisor64ターン、16タスクごとに状態を再オープンする模擬連続処理PASS。処理時間約582ms、試験内GC後heap 184664→217248 bytes、終了時goroutine 2。短時間fake試験の測定値でありプロセスRSS、長期リーク、実モデル性能を保証しない。
- 24時間以上の実運用受入、実サービス認証、対象ホスト、実機は別途未完了。

## 2026-12-04: #16 最終品質レビュー（追加）

- a5479e6: エージェントの必須JSONフィールド、null、重複、セッションIDの変更・未確認結果、not_started後のイベント/異常終了、Codex完了後イベントの拒否。CI PASS: https://github.com/hatolife/AgentKeeper/actions/runs/47271428043
- 5b743b2: 未登録・未完了・循環依存の状態表示、独立タスクと依存解放の回帰。CI PASS: https://github.com/hatolife/AgentKeeper/actions/runs/47271527703
- 62dd3c9, 8ae614f: Controller Gitフック/fsmonitor無効化、環境変数限定、秘密ファイルのsymlink照合。CI PASS: https://github.com/hatolife/AgentKeeper/actions/runs/47271923187
- ed83f4e: replace refs無効化、隠蔽indexフラグ拒否、GitHubトークンの秘密ファイル検証統合。CI PASS: https://github.com/hatolife/AgentKeeper/actions/runs/47272168190
- 25e760b: claim直後・独立検証開始前の取消を検出。一般CI（test、vet、race、build、coverage、fuzz、fake耐久、実Docker fake回帰）PASS: https://github.com/hatolife/AgentKeeper/actions/runs/47272415938
- 初期品質回帰の対象は上記と前回の短時間fake試験、状態遷移・結果不明操作・完了判定・セッション・導入/更新/復元手順のレビュー。実運用の安全性を保証する監査ではない。共有Git領域と検証コマンドを完全な不信コード実行境界にしないこと、認証情報のない独立環境でコミットを検証することは#11/#17の受入条件に残す。

## 2026-12-04: #17 別UIDの実Codex隔離候補

- 8337e7e: 使い捨てUbuntu runnerで役割別UID/私有HOME、Controllerの秘密ファイル読取り拒否、Supervisorの共有ファイル/ディレクトリ書込み拒否、実Codex 0.172.0の両役割起動を確認: PASS（https://github.com/hatolife/AgentKeeper/actions/runs/47272240518）。
- ec7303f: 同時起動した実Codex endpointのソケットへのController接続と、Worker/Supervisor間の相互接続拒否を確認: PASS（https://github.com/hatolife/AgentKeeper/actions/runs/47272686857/job/144838850690）。実モデルを呼ばない不正version要求を使用。一般CIもPASS（https://github.com/hatolife/AgentKeeper/actions/runs/47272686861）。
- 同じCodexの既定Docker内native sandboxは名前空間拒否でFAIL。互換性CI全体をPASS扱いしない。別UIDによる試験構成は本番採用未承認。systemdの追加隔離、実際の共有Git worktreeの権限、外部通信、認証、実ホストの復旧は未検証。


## 2026-12-04: #17 native systemd実装・CI受入

- 8339211: 管理者が明示実行する新規導入、既存領域拒否、root管理の実行ファイル、preflight、役割別systemd unitを実装。Ubuntu CIの実systemdで共有Git commit、停止保持・同一session resume、独立レビュー、Controller強制終了後の再起動、実Codex 0.172.0両endpoint起動（推論なし）PASS: https://github.com/hatolife/AgentKeeper/actions/runs/47274821718/job/144845919585 。一般CI PASS: https://github.com/hatolife/AgentKeeper/actions/runs/47274821765
- f02ed9e: 既定Dockerの制約を変更しない診断スクリプトと運用判断手順を追加。既定Dockerでの実Codex namespace生成拒否は残存。
- 5c8283d: optional Hardware Agentのsystemd実起動・Worker固定fake操作・役割分離PASS: https://github.com/hatolife/AgentKeeper/actions/runs/47275272987
- 05951c0: 実Codexの内部sandboxの追加診断でGit commitとHIL socket接続はDENIED（https://github.com/hatolife/AgentKeeper/actions/runs/47275430839/job/144847923253）。起動試験と操作能力は別。制限を緩めないため#18を実装。

## 2026-12-04: #18 Worker固定操作

- 732a405: 明示許可の固定Git/HIL操作、構造化要求検証、拒否試験、実systemd上のfake AIによる操作要求からcommit・HIL試験・セッション再開・独立レビューまでPASS: https://github.com/hatolife/AgentKeeper/actions/runs/47276465410/job/144851303708 。一般Go/Docker CI PASS: https://github.com/hatolife/AgentKeeper/actions/runs/47276465405
- 実Codex内部sandboxの直接操作は引き続き拒否。Workerサービスの固定機能を用いる。実モデルに固定要求を生成させる試験、実運用ホスト固有の検査、実機・長期稼働は#11に残す。

- 76c9793: 専用projectのGit共通領域照合とHIL応答の機器・操作・digest一致、HIL永続記録の確認を追加。native systemd CI PASS: https://github.com/hatolife/AgentKeeper/actions/runs/47276750057/job/144852252440 。一般CI PASS: https://github.com/hatolife/AgentKeeper/actions/runs/47276750036 。実Codex互換性CIは既定Docker内native sandbox probeのみFAIL: https://github.com/hatolife/AgentKeeper/actions/runs/47276750019 。
