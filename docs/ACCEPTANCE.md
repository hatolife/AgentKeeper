# 実環境受入チェックリスト (#11, #12)

初期実装の完了と、実環境の受入完了を区別する。必須試験の未実施をPASS扱いしない。

## 外部認証不要の検証
- [x] Go単体・race・vet・ビルド。
- [x] Docker実起動・セッション再開・pause保持・再作成（fake）。
- [x] コンテナの非root・権限・ROマウント・役割別ソケット/秘密隔離。
- [x] 実OpenCode CLI 2.4.3の非対話・再開・構造化結果・独立Supervisor（外部通信なしの固定応答API）。
- [x] 新規専用領域の準備、既存領域拒否、preflightとDockerの連携。
- [x] 実Codex 0.172.0のCLI起動・非対話引数（推論なし）。
- [x] 実Codex native sandboxでWorker書込み・Supervisor書込み拒否、両endpoint起動（非特権Ubuntuホスト、推論なし）。
- [x] 別UIDの実Codex起動、私有HOME・秘密・共有ファイル権限、同時起動endpointの役割別ソケット接続制限（使い捨てUbuntu CI）。
- [x] 管理者が選択できるnative systemd導入・preflight・役割別UID/隔離・共有Git・停止/再開・異常終了復旧・実Codex endpoint起動（#17、CI、推論なし）。
- [x] Worker固定操作によるGit commitとHIL固定試験、許可されていない操作の拒否（#18、fake AI・実systemd）。
- [ ] 対象実運用ホスト固有の名前空間/権限検査と配置選択はC01/C02で確認する。既定CI Dockerでの実Codex起動はFAIL。
- [x] FWのハッシュ・サイズ・固定操作・ID照合・受け渡し（fake、実機なし）。

試験証跡: [TEST_RESULTS.md](TEST_RESULTS.md)。

## 実運用ホストの準備 (#12)
専用Linux機を準備し、Docker/Composeまたは [NATIVE_DEPLOYMENT.md](NATIVE_DEPLOYMENT.md) のnative systemd配置を選択する。以下はDockerの場合。新規専用データ領域が存在しない場合のみ次を実行する。

~~~sh
sudo sh deploy/prepare-host.sh /var/lib/agentkeeper
~~~

既存領域は拒否する。途中失敗時も自動削除しない。管理者が固定CLIを専用ツール領域に準備し、対象Gitリポジトリをproject/repoに配置する。実行UID/GIDは10000。既存の個人ファイルを一括chownしない。モデル・提供元と独立検証コマンドを設定し、[DEPLOYMENT.md](DEPLOYMENT.md) に従って環境変数を設定する。管理者権限が必要な場合は環境変数を明示的に引き継いで実行する。

~~~sh
sh deploy/preflight.sh
~~~

- [ ] B01: Linux機、電源復帰、自動スリープ無効、ネットワーク。
- [ ] B02: 専用領域・固定CLI・独立検証・preflight PASS。
- [ ] B03: Codexの役割別ChatGPT認証、実CLI版と利用枠。
- [ ] B04: Discord Bot認証・非公開チャンネル・許可ID。
- [ ] B05: GitHub対象限定トークン、ラベル、許可作者、ブランチ保護。
- [ ] B06: 試験機の物理接続、識別、復旧FW、電気・安全要件。
- [ ] B07: 外部死活監視と障害通知（無人運転時）。
- [ ] B08: OpenCodeを採用する場合だけ承認済み提供元・モデル、料金、データ方針、役割別認証。

秘密はIssueに貼らない。

## 実環境受入 (#11)

| ID | 試験 | 合格条件 |
|---|---|---|
| C01 | 実運用ホストの配置と隔離 | Dockerならdeploy/smoke-compose.sh、nativeなら導入preflight・role隔離・起動前検査。既定Dockerの実Codex起動が拒否された場合はnativeを選択し、拒否された隔離を緩めない |
| C02 | 実Codex接続 | 専用試験リポジトリで初回と同一IDのresume、構造化結果、実サンドボックス確認、固定Git操作要求によるcommit確認 |
| C03 | 実GitHub取り込み | 許可済みIssueのみ実行、未許可・編集・ラベル除去を保留 |
| C04 | GitHub公開（任意） | 明示publishのみ、検証済みブランチ・PR、重複なし、自動マージなし |
| C05 | Discord | 認可されたstatus/pause/stop/resume、未認可拒否、異常・復旧通知 |
| C06 | 外部監視 | 許可された試験停止による途絶・復帰通知 |
| C07 | 実機 | 許可済み試験機だけをprobe→安全確認→FW書込み→状態照合。機器・形式・範囲を固定アダプターで検証。実AIの固定HIL要求・結果不明時の同一ID照会も確認 |
| C08 | 障害復旧 | 通信途絶、プロセス異常、結果不明、再起動時の再実行制御と独立作業継続 |
| C09 | ホスト再起動 | systemd/Compose再開、停止状態・セッション・worktree保持 |
| C10 | 実OpenCode（任意） | 承認済み提供元で新規/resume、role権限、OS/通信隔離、料金条件 |
| C11 | 長期稼働 | 最低24時間の停止・復旧・負荷・介入回数を記録。168時間は追加評価 |

実モデル・実機・ホスト再起動は管理者が許可した試験環境でのみ行う。認証や物理作業待ちでも、独立して可能な受入を継続する。

記録: 環境(OS/Docker/CLI版/CPU/RAM)、コミット、試験ID、日時、確認方法、PASS/FAIL/BLOCKED/SKIP（未採用の任意機能のみ）、秘密を除いた証拠、残作業と再開位置。
