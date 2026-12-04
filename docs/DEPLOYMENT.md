# Linux / Docker Compose運用

## 初期構成
Controller、Worker、Supervisorを別コンテナに分ける。Controllerはタスク状態、GitHub/Discord認証、独立検証を管理し、エージェントはUnix socketで呼び出す。Worker/Supervisorは役割ごとに別の認証・セッションHOMEを持つ。Supervisorの作業ツリーは読み取り専用。Docker socket、特権コンテナ、公開ポート、USB全体のマウントは使用しない。WorkerとControllerが対象プロジェクトのGit共通ディレクトリを共有するため、初期版の隔離単位はプロジェクトであり、相互に不信な複数プロジェクトを同じ実行環境に混在させない。

## 管理者の準備

新規専用データ領域に限り `sudo sh deploy/prepare-host.sh /var/lib/agentkeeper` でディレクトリと設定例を作成できる。既存領域は拒否する。設定後は `deploy/preflight.sh` で読取り専用の事前確認を行う。受入項目は [ACCEPTANCE.md](ACCEPTANCE.md)。
1. Docker Engine/ComposeとGitをインストールする。リポジトリ外の絶対パスをAK_DATA_DIR、管理者が用意した公式CLI専用ディレクトリをAK_TOOLS_DIRに指定する。CLIはLinux用のバージョン固定済み実行ファイル（必要ならランタイムを含む）を準備する。自動インストール・APIキー課金は行わない。
2. AK_DATA_DIRに下記ディレクトリを作る。コンテナ内UID/GIDは10000。永続領域は必要な役割だけに読み書きさせ、秘密と設定は他の役割に公開しない。設定、信頼済み検証コマンド、CLIを管理者管理下に置く。既存リポジトリや個人ファイルを一括chownしない。
   - controller/state, controller/profiles/worker, controller/profiles/supervisor
   - config, trusted, secrets
   - project/repo, project/trees
   - sockets/worker, sockets/supervisor
   - worker/home, supervisor/home
3. project/repoに対象のGitリポジトリを用意する。project/treesは空の専用ディレクトリ。Git作業領域、controller/state、両役割のHOME、ソケット親はUID10000が書き込めること。ソケット親はgroup/world書き込み不可。設定/検証/秘密はControllerのみから読めるようにし、秘密ファイルは0600にする。秘密はGit管理外。
4. configs/compose.example.jsonをconfig/controller.jsonとしてコピーし、両役割のprovider/modelを設定する。ComposeのAK_WORKER_PROVIDER/MODELとAK_SUPERVISOR_PROVIDER/MODELと一致させる。必要時はGitHub・Discord設定を追加する。
5. trusted/verifyを管理者が用意する。成功条件を独立に検証し、未検証なら非0で終了すること。Controllerの中で対象リポジトリの任意スクリプトやビルドを実行しない。検証コードは信頼済みの固定プログラムとし、不信な成果物の実行試験は認証のない隔離環境で行う。必要な場合は信頼済みprogress/reconcileを追加し、Composeコマンドに設定する。
6. Codexの場合は各役割専用の /agent/home をCODEX_HOMEとして正規のChatGPT認証を済ませる。OpenCodeの場合はdocs/OPENCODE.mdに従い役割別の専用HOMEと認証・権限設定を用意し、対応するDRIVER=command、COMMAND=/usr/local/bin/opencode-bridgeに設定する。モデル・提供元は明示承認したものだけを利用する。実際のCLIのサンドボックスがコンテナで機能することを確認し、失敗してもサンドボックス無効化やprivilegedへの変更で回避しない。

## 起動・操作
次のコマンドは準備完了後、リポジトリルートで管理者が実行する。環境変数はGit管理外の.env等で管理し、実際の提供元・モデルを指定する。

~~~sh
docker compose config --quiet
docker compose build controller
docker compose up -d --no-build worker supervisor
docker compose run --rm --no-deps controller agentkeeper -config /ak/config/controller.json -mode enqueue -task-file /ak/config/task.json
docker compose up -d --no-build controller
docker compose ps
docker compose logs -f controller
~~~

config/task.jsonはローカル登録タスクの例（configs/task.example.jsonを参照）。GitHubタスク連携時は手動投入不要。Worker固有のビルドツールは管理者が別の派生イメージとして追加する。基本イメージはGoバイナリ、Git、SSHクライアント、CA証明書、Codex用bubblewrapを含むが、KeyCore専用のSDKやクロスコンパイラは含まない。

## 再構築と復旧
- コンテナ再作成前にControllerを停止する。作業中断時は状態機械が結果不明を照合する。セッション・作業ツリー・状態ディレクトリは削除しない。
- pause/resume/handoff等のCLI操作はController停止中にdocker compose run --rm --no-deps controller agentkeeper -config /ak/config/controller.json -mode ... を使う。稼働中は認可済みDiscord制御を利用する。
- 実行開始前の接続失敗はnot_startedとして再試行できる。開始後の通信途絶は結果不明として照合する。
- 役割のCLI、認証、HOME、バックエンドを変更する場合、同じprovider/modelでも必ず明示的なhandoffでセッションを切り替える。旧セッションIDの異種再利用は禁止。
- 外部heartbeatでホスト全体の異常を確認する。compose再構築を外部から実行することは初期版の範囲外。
- ホスト再起動時の自動起動はdeploy/agentkeeper-compose.serviceを管理者が環境に合わせて設置する。初期ビルドは事前実行。ホストのsystemdだけにDocker操作権限を与える。

## 実機操作（任意）
docs/HARDWARE_AGENT.mdとdeploy/agentkeeper-hardware.serviceを参照。管理者が非root専用アカウント、機器識別、固定アダプター、DeviceAllow/udev認可、専用グループを設定してから使用する。初期systemdユニットはDevicePolicy=closedで、USBを無条件に許可しない。
compose.hardware.yamlを追加した場合のみWorkerへ限定ソケットを公開する。AK_HARDWARE_GIDはホスト側専用グループの数値GID。SupervisorやControllerに実機ソケットをマウントしない。通常開発にはハードウェアサービスは不要。

## 試験
deploy/smoke-compose.shは専用の一時ディレクトリ・専用Composeプロジェクト・fake CLIだけを使用し、セッション再開、pause保持、コンテナ再作成、独立検証を確認する。LinuxホストでDocker、Git、Python3を利用可能な管理者が明示的に実行する。実AI認証や実機は使わない。
GitHub ActionsのUbuntu runnerで実Docker Composeによるfakeスモーク試験が成功した（[実行結果](https://github.com/hatolife/AgentKeeper/actions/runs/47255655111)）。本番ホスト上のsystemd起動、Codex/OpenCode実接続・実CLI隔離は#11で受入確認する。

## Codexのネイティブサンドボックス互換性 (#17)

Codex 0.172.0 の実CLI引数試験は成功。Ubuntu CI上の既定Docker制限ではbubblewrapによる名前空間作成が拒否された（[試験結果](https://github.com/hatolife/AgentKeeper/actions/runs/47257847251)）。bubblewrapは基本イメージに追加済み。agent-endpointのCodexドライバーは起動時に認証不要の固定コマンドを実行して、Workerの書込み・Supervisorの書込み拒否を役割ごとに検査する。検査失敗時は起動せず、Controller側は接続前失敗として扱う。OpenCode等のcommandドライバーの設定には影響しない。

実環境のCodex運用開始前に、管理者はホストのカーネル・コンテナランタイム・名前空間制約を確認する。特権化、seccomp/AppArmor全解除、サンドボックス無効化は自動で行わない。非特権ホスト上でのnative隔離も候補として認証不要の診断を実施するが、別構成への変更・安全境界の変更は別途評価する。実サンドボックス試験が通らなければ本番Codexタスクを開始しない。

2026-12-04: 同一CLIは非特権Ubuntuホストのnative sandboxで両役割の書込み制約に成功した。既定Docker内では依然として名前空間拒否。ホストでの単体検証は本番の役割別OS隔離を保証しない。専用ホスト側endpointの運用構成への変更は、隔離境界を別途確認してから選択する。現在の既定Composeの安全設定は維持する。

## 更新前バックアップと復元

- 管理者はControllerを停止し、実行中の操作を終了・照合してから両endpointを停止する。状態が不明な操作を完了扱いにしない。
- 専用データ領域の状態・役割別HOME・プロファイル・Git共通ディレクトリとworktree・設定・信頼済みコマンドを、所有者とパーミッションを維持するバックアップに保存する。認証情報を含むのでアクセスを制限し、暗号化された保管先を使用する。使用中のUnix socketは復元対象外。
- 実行バイナリ/CLIのバージョン、イメージ、設定とバックアップ時のコミットを記録する。復元時は既存領域を自動上書きせず、別の専用領域で内容と権限を検証する。Git worktreeが参照する共通ディレクトリとセッションのパス・役割別HOME・プロファイルの整合性を確認する。パス変更やプロファイル変更には照合と明示handoffが必要。
- preflight、隔離検査、fakeスモークを通過後に管理者が復元先で起動を許可する。再開時に照合待ちの操作を確認する。本番データのバックアップ/復元試験は実運用受入で行う。

### ネイティブ実行の候補（未採用）

CIの使い捨てランナーに限り `deploy/test-native-isolation.sh` で異なる専用UID、私有HOME、Controllerの秘密からの分離、Supervisorの作業領域書込み拒否、実Codexの起動検査を確認する。これは実運用向けインストーラーではない。共有Git worktreeの権限継承、ソケット接続権限、systemdの追加隔離、外部通信、認証は別途検証する。既定のコンテナ設定を弱めたり、本番ホストにアカウントを自動作成したりしない。

ネイティブ候補のCIでは別UID、役割別0700 HOME、Controllerの私有秘密、読み取り専用の共有ファイル、実Codex両役割の起動に成功した（https://github.com/hatolife/AgentKeeper/actions/runs/47272240518）。既定Docker側の名前空間拒否は未解決のため同ワークフロー全体はFAIL。対象ホストで共有Git領域、役割別ソケット、systemdの隔離と復旧を確認するまで本番構成には採用しない。

同時起動時もControllerの各ソケットへの接続と役割間の相互接続拒否が確認できた（https://github.com/hatolife/AgentKeeper/actions/runs/47272686857/job/144838850690）。代替配置を採用する場合は役割別UIDとソケット専用グループを維持し、Controllerだけを両ソケットの許可グループへ追加する。共有プロジェクト用グループはソケット用グループと区別し、Supervisorの書込み禁止はファイル権限に加え読取り専用マウント等で維持する。実際のGit worktree作成・セッションのパス・systemdによる再起動と停止、認証境界を対象ホスト上で検証する。テスト用スクリプトは本番に実行しない。

管理者が明示的に選択するnative systemdの新規導入候補を [NATIVE_DEPLOYMENT.md](NATIVE_DEPLOYMENT.md) に追加した。Docker既定構成は変更しない。CIと対象ホストの受入成功を採用条件とする。
