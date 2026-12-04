# Hardware Agent

## 境界
ホスト上の専用非rootユーザーで起動する。AIの実行環境にホストshell、USB全体、Docker socketを公開しない。管理者が登録した機器IDとflash/reset/logs/test/probeだけを受付し、要求に実行ファイル・引数・環境・任意パスを含めることはできない。初期版では全機器で操作を直列化する。

管理者設定例（実機へは何も書き込まないダミー設定）:
```json
{"devices":{"test-board":{"test":{"executable":"/usr/bin/true","args":[],"timeout_seconds":10}}}}
```

実機の設定では管理者が所有・管理する固定アダプターを登録し、VID/PID・シリアル等による対象機器照合、書き込みファイル検証、操作後の状態確認を行う。アダプターと設定、状態ディレクトリをWorkerから書き換えられないようにする。固定アダプターの安全性やUSB認可は実機受入試験で確認する。現時点では動的なファームウェア成果物の選択・受け渡しを実装していない。

## 起動
- go build -o /opt/agentkeeper/bin/hardware-agent ./cmd/hardware-agent
- 専用ユーザー、許可済みクライアント専用グループ、設定ファイル、永続状態ディレクトリ（0700）、ソケット親ディレクトリを管理者が準備する。
- ソケット親はグループ・その他書き込み不可。ソケットは0660。接続できるグループの全員は設定済みの全操作を要求可能なので、信頼済みクライアントに限定する。
- hardware-agent -mode serve -config /etc/agentkeeper/hardware.json -state /var/lib/agentkeeper-hardware -socket /run/agentkeeper-hardware/control.sock

## クライアント
一行JSONをstdinに渡す。出力は一行JSON。エラーは終了コード1。操作IDはクライアント側でも永続化し、通信途絶時は新しいIDを生成せず、以前のIDの状態を照会する。

```sh
printf '%s\n' '{"method":"execute","id":"task-1-test","device":"test-board","action":"test"}' | hardware-agent -mode call
printf '%s\n' '{"method":"status","id":"task-1-test"}' | hardware-agent -mode call
```

## 復旧
操作開始前にジャーナルを永続化。成功した操作IDの再要求は保存結果を返す。結果不明の操作は同じ機器の操作を停止し、他機器は続行できる。ホスト再起動時のrunning記録はunknown扱い。タイムアウト時は子プロセスグループを終了する。
管理者が物理状態を確認した後、サービスを停止して専用ユーザーで hardware-agent -mode reconcile -id ID -confirm-reviewed を実行する。ソケット経由でreconcileはできない。reconciledは元の操作の成功証明ではない。実機状態を確認し、必要なら新規IDで操作する。確認していない状態でreconcileしない。

## 検証
#8: fakeでflash/reset/logs/test、対象不明拒否、ID重複・再起動、排他、キャンセル、Unix socketの要求制限を確認。ホストのsystemdユニット・Compose接続は#9、実機識別・書き込み・復旧・権限確認は#11。実機に対する操作は未実施。
