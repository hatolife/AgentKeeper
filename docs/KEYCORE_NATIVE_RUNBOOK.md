# KeyCore native 運用の受入と復旧

2026-12-05 JST 時点で準備中。AgentKeeper [#11](https://github.com/hatolife/AgentKeeper/issues/11) を再開記録に使う。KeyCore では `issue/*.md` が正本で、作業範囲は0014のA〜Gの実機不要部分。0064配下とH/Iは対象外。

## 配置と現状

| 用途 | パス |
|---|---|
| 稼働中のスモーク構成 | `/etc/agentkeeper-native/controller.json` |
| スモークの状態 | `/var/lib/agentkeeper-native/controller/state` |
| KeyCore 準備用構成 | `/etc/agentkeeper-native/keycore-staged.json` |
| KeyCore 専用状態 | `/var/lib/agentkeeper-native/controller/keycore-state` |
| KeyCore 専用 clone と worktree | `/var/lib/agentkeeper-native/project/keycore/{repo,trees}` |

準備用構成は検証済みで、専用状態は pause・空キュー。clone は GitHub で照合した KeyCore の `b51cd673e595fad9430adc61fcd6e00d84df0a7c` をローカルの既存コミットから取得した。人間用 checkout の未コミット変更は取り込まない。Controller はスモーク構成で稼働中。準備用構成は同じ Discord 設定を参照するため、同時に起動すると指示が競合する。

Controller と Worker の共有プロジェクト領域は書込み可能で、Supervisor の systemd マウントは読み取り専用。別UIDでの共有 worktree 作成・読取りを確認済み。KeyCore に切り替える際は、両 endpoint の `-workspace-root`、Controller の `-workspace` と `state_dir` のほか、unit の書込み許可と Git `safe.directory` を専用パスに絞って照合する。旧 worktree を使ったセッションは専用状態へコピーしない。

## 受入と開始

1. [GitHub 連携](GITHUB_TASKS.md) の C03/C04 を専用試験リポジトリで実施する。対象限定の Issues 読み取りトークンは Controller 専用の `/var/lib/agentkeeper-native/controller/secrets/github-token` に所有者 `ak-native-controller:ak-native-controller`、モード `0600` で保存する。取り込み拒否、編集・ラベル除去・閉鎖後の保留を確認してから、同じ試験リポジトリに限定した Contents/PR 書込み権限で非強制 push、PR 再利用、依存成果物の引継ぎを試す。
2. KeyCore の `scripts/upstream-lock.sh` に一致する Pico SDK・picotool を用意する。固定版 Pico Fido、GCC/Clang、Chromium/Playwright、TPM2-TSS、ARM GCC を用意し、ローカルの基準試験を記録する。ファームウェア生成では出力とSHA256を保存し、実機試験は0064配下に記録する。
3. 検証コマンドは管理者所有とし、Controller から別 UID の検証サービスへ対象 SHA のソースを渡す。2026-12-05 の手動検証では `systemd-run` の `DynamicUser=yes`、`PrivateNetwork=yes`、`PrivateDevices=yes`、`ProtectHome=yes`、`ProtectSystem=strict` と AgentKeeper 設定・状態・ソケットの遮断を使い、展開前後で同一アーカイブ SHA256 を確認した。接続の受入では、Worker が変更できない試験条件、固定された対象 SHA、終了コード、時間制限と終了時の回収を照合する。既存の `install/trusted/verify` はスモーク用。
4. チケット一覧の生成結果を `python3 scripts/update-issue-index.py --check` で確認する。最新の0014と個別チケットを照合して、優先課題を小さい完了条件に切り分ける。優先候補は0082の製品管理操作と0019のSS44側統合。最新チケットでは48KiB通常保存と移行に実績がある。先行タスクの成果物に依存する場合は、その検証済みコミットを後続ブランチに含める。
5. 現行のローカル `enqueue` は単発登録。チケットの差分照合・重複防止・安全な再開、検証済みコミットのPR公開、チケットの記録更新を接続してから、本番タスクを解禁する。単一 Worker で実タスクのPR作成と、人間の継続指示を挟まない後続タスク開始を観測する。自動マージとmainへの直接 push は無効。
6. 受入後に3 unitを enable し、運用データの保全、復旧、長期観測を行う。24時間以上の観測を別途記録する。

## 停止と復旧

稼働中は認可済みの [Discord 指示](DISCORD.md) を使う。`status`、`tasks`、`detail ID` で状況を確認する。`pause` は現在の操作の終了後に新規操作を止め、`stop` は実行中の操作を取り消して停止を永続化する。副作用の結果が不明なら、対象コミット、PR、試験結果を照合してから `retry ID` を使う。追加指示は非実行中タスクへ `instruct ID 指示`、停止解除は `resume`。

ホスト側で停止する場合は Controller、Worker、Supervisor の順で `systemctl stop` する。停止中に `agentkeeper -config <対象設定> -mode status` で状態を確認できる。設定、state、認証を含むロール別 HOME、Git 共通領域と全 worktree を所有者・ACL込みでアクセス制限された場所へ保全する。復元時は元と同じパスとプロファイルを照合し、Worker・Supervisor、Controller の順で起動する。意図的な停止の解除は明示指示で行う。既存スモークへ戻す場合は旧ユニット設定と旧構成を選び、KeyCore 専用状態は保全する。

## ARM依存と取り込みの追加受入

固定版上流とビルド済みpicotool 2.1.1は、`/var/lib/agentkeeper-native/install/keycore-arm` の `upstream/`、`picotool/` に管理者所有で配置した。専用checkoutの指定コミットから展開したクリーンな作業領域で `scripts/fetch-upstream.sh`、`scripts/verify-upstream-archive.py`、`scripts/build-auth.sh` を使用した。picotoolは既存の生成手順に従い `PICOTOOL_NO_LIBUSB=ON` でビルドした。

一時の独立検証unitは固定依存とpicotoolのディレクトリだけを読み取り専用bindし、Controllerの設定・状態・ロールソケットのパスを遮断した。ネットワークを分離した状態でPico integratedのUF2生成と終了コード0を確認した。通常環境と隔離環境でUF2のSHA256は異なる。通常ビルドのELFに一時作業パスの文字列が含まれることを確認した。

C03は専用の `hatolife/AgentKeeper-Test` と別の停止済みstateに対し、`github-sync` を使って確認した。許可されたIssueのみが登録され、再同期の重複はなく、許可作者不一致・ラベル除去・閉鎖・編集は実行資格を失う。C04は対象限定の書込み承認後に、別の試験用stateと試験用ブランチで実施する。

### Controller と隔離検証サービスの接続

`deploy/native/verify-commit.py` を管理者所有の `install/trusted/verify-commit` に配置し、サーバー用の同じプログラムと管理者が固定した試験を `install/trusted/commit-verifier/{verify-commit,check-commit}` に配置する。socket と service の例は `deploy/native/agentkeeper-verify*.example` にある。Controller の `-verify-command` にクライアントを指定する。ローカルタスクでは `-verify-commit` も指定する。検証対象の SHA を持たない要求は失敗する。

クライアントは対象コミットの履歴を Git bundle として送信する。検証サービスが別 UID、ネットワーク隔離、専用の一時領域で SHA を再照合してから展開し、固定の試験のみを実行する。Controllerは成功応答を受けた後に作業ツリーを再照合する。bundle は64 MiBまで。上流依存を検証で使う場合は管理者所有の固定版ディレクトリを読み取り専用で bind し、試験コマンドのタイムアウトと一時領域の容量を実測に合わせる。異なる用途は別のソケットと固定試験を用意する。

### チケット登録候補の生成

`deploy/keycore-tasks.py` は KeyCore clone、フル SHA、管理者管理の JSON 計画を引数に取る。計画は `ticket`（4桁の文字列）、`priority`（0〜100）、`objective`、`acceptance` と任意の `depends`（チケット番号の配列）を持つ行の配列。完了状態と親チケットは対象 SHA の `issue/` を正本とし、完了済みと0064配下を実行候補から除外する。依存関係はチケットの親子関係から推測せず、作業を止める前提だけを計画に明記する。

`--state` に同じ構成の状態スナップショットを渡すと、登録済みの ID を除外し、検証済みコミットを持つ依存タスクを判定に使う。出力 `ready` の各要素は既存の `-mode enqueue -task-file` に対応する。受入条件にはチケットの進捗記録と一覧再生成を含む。常駐 Controller では `keycore.planner` と `keycore.plan_file` に管理者管理ファイルの絶対パスを指定する。`base_ref` のコミットを読み、`-verify-commit` を必須として定期取り込みする。判定失敗時はKeyCoreタスクを保留する。進捗はWorkerが専用ブランチ上でチケットに記録し、Controllerが正本を直接書き替える設定は持たない。公開と本番への反映は別途受け入れる。
