# WBSの継続開発導入（#25）

## 2026-12-18の現状

- Debian 13.8、4論理CPU、使用可能メモリ約4.6 GiB、swapなし、ext4空き約4 GiB。KeyCoreの4ユニットは稼働中。既存運用を維持し、WBS用の作業領域と認証を分離する。
- AgentKeeperのmainは `389d1f0`、PR #24は `2d41093`。稼働バイナリは `3781f92` を起点とするdirty build。既存作業コピーの変更・未追跡ファイル26点はPR先端の同名ファイルと内容が一致した。バイナリ自体の再現比較は未実施。
- WBSのmainは調査開始時点で `10de3f5a8b0037a4d5c133da30f0cdcfdbf282fc2ea8db3f15c7802cba26849c`。Gitのオブジェクト形式はSHA-256。既存AgentKeeperとKeyCoreはSHA-1を使う。
- 初回の候補はWBS-127（同期参照の静的調査）。WBS-144はWindowsとUnityの検証枠。WBSの個票・担当・依存が正本。

## 実施順と受入条件

| 段階 | 作業と受入条件 |
|---|---|
| M6 | PR #24の差分、CI、実機との差分を照合。独立コミット検証でSHA-1とSHA-256を試験。WBSのサービスと状態を独立配置。 |
| M7 | 版別Markdownの状態・担当・依存を読み、重複と既存担当への割り込みを防ぐ。個票と候補一覧を同一コミットで変更。 |
| M8 | Codex一枠から開始。並列数設定、変更範囲の排他とリソース制限、再試行と引き継ぎを試験。 |
| M9 | WorkerのコミットをSupervisorがレビューし、別権限で検証。統合を直列に行い、最新main上の再検証と非強制push、リモートの照合後に完了。 |
| M10 | 割り当て可能な候補がなくなったら計画と実装を比較し、不足を票に分ける。目的・依存・完了条件を記録する。 |
| M11 | 日本語の定型報告、空き枠理由、利用枠・ディスク監視、停止と再開。Discordは通知先承認の範囲内で導入。 |
| M12 | ClaudeにはCreatorとGUI外観を渡し、対話セッション経由の依頼・成果物受領を整備。UnityとVRChatの実測は別票で扱う。 |
| M13 | 再起動、異常終了、通信切断、利用上限、競合、ディスク不足からの復旧と長時間運転を試験。 |

初回受入ではWBSの実タスクのコミット、Supervisorレビュー、独立検証、リモートmainの照合、後続実タスクの自動開始をそれぞれ記録する。初期は既存のWorker、Supervisor、永続状態とworktreeを再利用する。

## Debianへの独立導入

ファイルの配置は `/var/lib/agentkeeper-wbs` と `/etc/agentkeeper-wbs`。既存プロファイルとUID、状態、ソケットを分ける。新規準備ではユニットを作成し、起動とenableは受入に合わせて実施する。

管理者が信頼するAgentKeeperのチェックアウトでビルドする。

~~~sh
mkdir -p bin-wbs
for name in agentkeeper agent-endpoint hardware-agent opencode-bridge; do
	go build -trimpath -o "bin-wbs/$name" "./cmd/$name" || exit
done
go build -trimpath -ldflags=-X=main.socketRoot=/run/agentkeeper-wbs-agents -o bin-wbs/agent-proxy ./cmd/agent-proxy
sudo sh deploy/prepare-native.sh --wbs "$PWD/bin-wbs" "$(readlink -f "$(command -v codex)")"
~~~

1. Controller専用のGitHub認証を設定し、`ak-wbs-controller` で `/var/lib/agentkeeper-wbs/project/repo` にWBSをcloneする。 `git -C /var/lib/agentkeeper-wbs/project/repo config core.sharedRepository group` を同じUIDで設定し、`rev-parse --show-object-format` が `sha256` を返すことを確認する。
2. `/etc/agentkeeper-wbs/controller.json` と `agents.env` のモデルを一致させる。 `/var/lib/agentkeeper-wbs/install/tools/codex login --device-auth` を `sudo -H -u ak-wbs-worker` と `sudo -H -u ak-wbs-supervisor` からそれぞれ実行し、各HOMEで `codex login status` を確認する。
3. 対象タスクの合格条件を確認する固定コマンドを `/var/lib/agentkeeper-wbs/install/trusted/commit-verifier/check-commit` にroot所有0755で配置する。隔離検証はネットワークを使用できない。WBSの全回帰を採用する場合はGo 1.26と.NET SDK 10、依存キャッシュ、実行時の一時領域とタイムアウトを受け入れ環境で確認する。
4. 下記を実行後、両endpointがsandboxの起動時検査に通ったことをログから確認する。手動投入はController停止中に行う。Workerの検証済みコミットからmainへの統合は現段階では別操作（M9）。

~~~sh
sudo sh deploy/preflight-native.sh --wbs
sudo systemctl start agentkeeper-wbs-verify.socket agentkeeper-wbs-worker.service agentkeeper-wbs-supervisor.service
sudo journalctl -u agentkeeper-wbs-worker -u agentkeeper-wbs-supervisor -n 40 --no-pager
sudo -H -u ak-wbs-controller /var/lib/agentkeeper-wbs/install/bin/agentkeeper -mode enqueue -config /etc/agentkeeper-wbs/controller.json -task-file /absolute/path/to/controller-readable-task.json
sudo systemctl start agentkeeper-wbs-controller.service
~~~

受入確認後は `sudo systemctl enable agentkeeper-wbs-controller.service` で起動時に自動開始する。Controllerが他のユニットを起動する。ログは `journalctl -u 'agentkeeper-wbs-*'` を使う。ディスクは `df -h /var/lib/agentkeeper-wbs`、プロセスの現在値は `systemctl show agentkeeper-wbs-controller -p MemoryCurrent -p CPUUsageNSec -p TasksCurrent` で確認する。

停止は `sudo systemctl stop agentkeeper-wbs-controller.service`。完全停止時はその後にWorker・Supervisor・検証ソケットも停止する。詳細は稼働中も上記Controller CLIの `-mode status` で読める。状態の出力には内部情報が含まれるため、専用UIDで確認する。再開は `sudo systemctl start agentkeeper-wbs-controller.service`。更新前に設定、状態、Git共有領域、worktree、専用HOMEを権限付きで保存する。全WBSサービスを停止してから新バイナリを配置し、同じpreflightを通す。失敗時は停止して旧バイナリへ戻し、状態互換性を確認する。新規構築はこの手順で独立配置し、既存状態を復元する場合はstop中にUID、ACL、Gitパスを照合する。

## Claudeの受け渡し

個人契約の公式Claude Codeを対話実行する。Claudeには該当個票、起点SHA、変更可能なファイル、依頼対象画面、現状画像、完了条件を渡す。成果物は個票にローカルコミットと画像の保存先、確認済み環境を記録し、Codexが差分と検証を確認して統合する。画像・ログに秘密情報を含めない。対話の依頼と成果物を扱い、AgentKeeperがClaudeの認証を仲介する構成は保留する。 [Anthropicの認証・製品組み込み条件](https://code.claude.com/docs/en/legal-and-compliance)。

## Markdown候補の照合（#26）

`agentkeeper -mode wbs-candidates -workspace /path/to/WorldBreathStudio` はHEADの完全なコミットIDを固定し、`plan/README.md` の「並行可能な作業」と、そこから参照される版別個票の担当・状態をJSONで返す。作業中などで個票の状態が合わない場合は「確認待ち」を返す。Unity等の実行条件、依存関係、作業枠、他ブランチの変更は割り当て前に別途確認する。照合では状態やGitを更新しない。

## 2026-12-18の受入記録

- KeyCoreのController、Worker、Supervisor、検証ソケットは作業の前後でactiveかつenabled。Controllerと両endpointのPIDは変化なし。既存の設定・状態・認証・バイナリに変更なし。
- PR #24は `7dbf7f8` でmainへ統合。ローカルのGo test、vet、raceと、CIのnative・Docker smokeに合格。Codex CLI互換性検査のDocker内namespace作成は既知の失敗があり、非特権ホスト上の検査は成功。
- WBS-127を WBS main の `b87d012` へ反映。実Codexによる静的調査と別セッションのレビューを行い、SHA-256 bundleをネットワーク分離した別checkoutに展開して相対リンクと個票を照合した。Unity・VRChatは未実施。Unity実機はWBS-172。
- 同一ユーザーの一時systemdサービス `agentkeeper-wbs-staging` で、実Codex Worker、読み取り専用Supervisor、bubblewrap内の相対リンク検査を通した。担当・受け渡しのタスクが17:15:12 JSTにcompletedとなり、WBS-172の試験準備は17:15:13 JSTに同じControllerから自動開始。担当・受け渡しの差分は最新mainで確認し、手動で `00449da` へ反映。自動開始はキューの完了判定直後に起き、main反映はその後。ユーザーサービスは試験で20分の上限を設定した。
- WBS本番用の専用UID、systemdユニット、専用認証の実配置は管理者作業待ち。mainの自動統合と起動後の長期運用は受入前。進行は #25 と #26〜#32 に記録する。
- WBS-172の試験準備は17:17:18 JSTにWorker、Supervisor、隔離検査を通過。実機の前提と観測手順を WBS main の `059be52` に反映し、同じSHA-256 bundleの別checkoutで検証に合格。Unity実行は保留。候補一覧のWBS-144、WBS-172はともにWindowsとUnityが必要。
- 同じユーザーsystemdの試験サービスを再起動し、ControllerのPIDが切り替わり、2件のcompletedと失敗0件が持続することを確認。起動中の `-mode status` で状態を取得した。OS再起動と別UIDの本番復旧は未試験。
