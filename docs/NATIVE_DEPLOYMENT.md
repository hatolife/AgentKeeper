# Native systemd導入候補 (#17)

既定Docker内のCodex sandboxがbubblewrapの名前空間作成拒否で起動できない場合の代替案。Docker側の安全設定を変えない。Linux専用ホストに3つの専用UIDで実行する。実運用への採用は管理者が決定し、対象ホストで受入する。単一の信頼済みプロジェクト用で、任意の不信プロジェクトをマルチテナント隔離する仕組みではない。

## 構成

| サービス | 書込み領域 | 接続 |
|---|---|---|
| Controller | controller/state・home、共有project | 両endpoint、承認済みGitHub/Discord |
| Worker | worker/home、共有project | 自分のsocket、承認済みAI |
| Supervisor | supervisor/homeのみ | 自分のsocket、承認済みAI |

systemdのProtectSystem=strict・限定ReadWritePaths、専用UID、NoNewPrivileges、空のcapability、PrivateDevices/PrivateTmp/ProtectHomeを使用する。Supervisorの共有projectは読取り専用。ControllerとWorkerはGit共通領域を共有するので信頼境界ではない。秘密はController専用領域、各エージェントの認証は専用HOME。ソケットは各roleグループで制限し、Controllerのみ両roleグループへ参加する。Docker等の管理ソケットを隠す。ホスト全体の読取り隔離、ネットワーク送信先制御、独立した不信コードの実行は別途管理者が設計する。専用ホスト以外へ安易に導入しない。

## 新規導入（管理者が明示的に実行）

Debian/Ubuntuのsystemd、Git（safe.directoryのディレクトリ/*指定対応版）、acl、bubblewrap、Python3を準備する。公式CLIを固定バージョンで取得・確認する。権限を変えるホストのsysctl、AppArmor、seccompの設定変更はこのスクリプトでは行わない。

~~~sh
mkdir -p bin
for name in agentkeeper agent-proxy agent-endpoint hardware-agent opencode-bridge; do
	go build -trimpath -o "bin/$name" "./cmd/$name"
done
sudo sh deploy/prepare-native.sh "$(pwd)/bin" /absolute/path/to/approved/codex
~~~

公式standalone版は `bin/codex` の実体を指定する。`codex-package.json` を持つ同梱パッケージは相対配置ごとroot管理領域へコピーする（#20）。単独バイナリも互換用に受け付けるが、付属ランタイムが必要なCLIを単体で持ち出さない。

固定の新規パスは /var/lib/agentkeeper-native（実行ファイルは install/ 以下のroot管理領域）、/etc/agentkeeper-native。既存パス・既存UID名・既存unitを拒否し、自動削除や既存プロジェクトのchownを行わない。サービスはまだ起動・enableしない。途中失敗時は作成済み項目を管理者が確認する。再実行で上書きしない。

専用project/repoに対象Gitを用意する。Controller専用UIDでclone/initし、core.sharedRepository=groupを設定する。project/treesは新規空ディレクトリ。Gitの共有グループとデフォルトACLを保持する。Workerが作成したファイルの権限がControllerの検証を妨げる場合は完了扱いせず調査する。

~~~sh
sudo -u ak-native-controller -H git -C /var/lib/agentkeeper-native/project/repo config core.sharedRepository group
~~~

/etc/agentkeeper-native/controller.jsonの両roleのprovider/modelと、agents.envの対応値を一致させる。agents.envは単純なKEY=VALUE形式、モデルは空のままでは起動不可。Codexは専用HOMEをCODEX_HOMEにして公式のChatGPTログインを各roleで行う。OpenCode等を使用する場合も管理者がroot所有のCLIと役割別設定を用意する。Controllerの独立検証はroot管理の /var/lib/agentkeeper-native/install/trusted/verify を作成する。検証コマンドで不信なリポジトリのコードをController権限で実行しない。

~~~sh
sudo sh deploy/preflight-native.sh
sudo systemctl start agentkeeper-native-worker agentkeeper-native-supervisor
sudo systemctl status agentkeeper-native-worker agentkeeper-native-supervisor
~~~

両endpointの起動時sandbox検査が成功し、対象ホストのrole隔離試験が通るまではControllerを開始しない。初回のタスクは専用の無害な試験リポジトリとし、実サービス送信・課金は承認範囲内のみ。

~~~sh
sudo systemctl start agentkeeper-native-controller
sudo journalctl -u agentkeeper-native-controller -f
~~~

## 停止・復旧

管理者が明示的に停止する場合はControllerから停止し、必要に応じendpointを止める。停止/再開・handoffのCLIはController停止中に専用UIDで実行する。状態ファイルやHOMEを削除しない。systemdは異常終了を再起動するが、管理者の明示的stopは再起動しない。sandbox検査が失敗するとendpointは起動を拒否する。

~~~sh
sudo systemctl stop agentkeeper-native-controller
sudo -u ak-native-controller -H /var/lib/agentkeeper-native/install/bin/agentkeeper -config /etc/agentkeeper-native/controller.json -mode status
sudo systemctl stop agentkeeper-native-worker agentkeeper-native-supervisor
~~~

起動時の自動復帰は対象ホスト受入後にのみ管理者が3 unitをenableする。バックアップは[DEPLOYMENT.md](DEPLOYMENT.md)と同様、パス、UID/GID、ACL、状態、専用HOME、Git共通領域、設定を保存する。既存のDocker運用からの移行ではプロファイルと作業パスの変化を明示handoffし、古いセッションを誤再開しない。nativeサービスに実機デバイスを直接公開しない。Hardware Agentの限定socketを接続する場合は別の管理者設定と受入が必要。

## 検証

`deploy/test-native-systemd.sh` は使い捨てCI runner専用。インストール・既存領域拒否・systemdサービス・Git worktree・模擬セッション再開・停止保持・独立レビュー・実Codex起動を検証する。実認証、実モデル、物理機器は使用しない。CI成功の確認前に本番利用可能とは扱わない。

## Docker内の起動制約の調査方針

既定Composeのcap_drop、no-new-privileges、seccomp、AppArmor等は変更しない。Docker公式資料では名前空間操作がcapabilityとseccompにより制限されること、UbuntuではAppArmorの非特権userns制約があり得ることが説明されている。対象ホストでの原因は診断なしに断定しない。

- https://docs.docker.com/engine/security/seccomp/
- https://docs.docker.com/engine/security/non-events/
- https://docs.docker.com/engine/security/rootless/troubleshoot/
- https://www.freedesktop.org/software/systemd/man/latest/systemd.exec.html

`deploy/diagnose-codex-sandbox.sh` を非rootの対象環境（ホスト、または既定の隔離を維持したコンテナ）で実行すると、カーネル、名前空間上限、LSM、seccomp、capabilityとuserns試験結果を表示する。管理設定変更は行わない。特定のsyscall許可だけで安全性を保証できるわけではない。実Codex起動前検査が成功しない場合はnative候補へ進む。既定DockerのFAILを隠さない。

## Hardware Agent接続（任意・管理者の明示許可）

native用の `deploy/native/agentkeeper-native-hardware.service.example` と `deploy/native/worker-hardware.conf.example` を追加した。prepare-nativeはこれらをインストールしない。実機を扱うためのサービスアカウント、専用agentkeeper-hilグループ、固定操作と対象機器を管理者が設定してから、前者を /etc/systemd/system/agentkeeper-native-hardware.service、後者を /etc/systemd/system/agentkeeper-native-worker.service.d/hardware.conf に配置する。設定は /etc/agentkeeper-native-hardware/config.json（root管理、専用hardwareグループのみ読取り可能）。既存アカウント・サービスを無断変更しない。Workerだけに接続グループを追加し、ControllerとSupervisorには公開しない。実機アダプター、udev、DeviceAllowは機器の識別と安全確認後に設定する。既定DevicePolicy=closedを変更しない限り実USB機器の操作は許可されない。実機の代わりに/usr/bin/trueを登録した試験は可能。詳細は [HARDWARE_AGENT.md](HARDWARE_AGENT.md)。実CLIの内側から限定ソケットへ接続できるかも運用時に確認する。


## 固定操作の利用

CIでは実Codexの内部sandboxから直接のGit commit・HIL socket接続が拒否された。これらの制限を解除するのではなく、Worker endpointの限定機能としてGit commit（標準unitの明示フラグ）と任意HIL（管理者がdrop-inを選択した場合のみ）を提供する。詳細は [AGENT_BACKENDS.md](AGENT_BACKENDS.md) のWorker固定操作。独立検証・実機側許可は維持し、実AIへの接続時に同じ構造化要求と次ターンへの結果引継ぎを確認する。

## 既存native導入のAgentKeeperバイナリ更新

管理者が対象コミットのCI結果を確認してから、管理者自身が信頼するAgentKeeperの作業コピーでビルドする。既存のprepare-native.shは再実行しない。今回の変更に設定形式の移行はない。Discordでpauseし、実行中・レビュー中の操作がなくなったことを確認する。Controllerを停止し、状態と設定をバックアップしてからendpointを停止する。新しいバイナリをroot所有0755で配置し、preflightを通して両endpoint、Controllerの順で起動する。認証HOME・Codexパッケージ・state・worktreeは保持する。失敗した場合は全サービス停止中に旧バイナリを復元する。操作結果の照合や明示的なresumeを省略しない。
