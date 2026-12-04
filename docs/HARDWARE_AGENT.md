# Hardware Agent

## 境界
ホスト上の専用非rootユーザーで起動する。AIの実行環境にホストshell、USB全体、Docker socketを公開しない。管理者が登録した機器IDとflash/reset/logs/test/probeだけを受付し、要求に実行ファイル・引数・環境・任意パスを含めることはできない。初期版では全機器で操作を直列化する。

管理者設定例（実機へは何も書き込まないダミー設定）:
```json
{"devices":{"test-board":{"test":{"executable":"/usr/bin/true","args":[],"timeout_seconds":10}}}}
```

実機の設定では管理者が所有・管理する固定アダプターを登録し、VID/PID・シリアル等による対象機器照合、書き込みファイル検証、操作後の状態確認を行う。アダプターと設定、状態ディレクトリをWorkerから書き換えられないようにする。固定アダプターの安全性やUSB認可は実機受入試験で確認する。動的な成果物受け渡しは明示設定したflash操作に限り可能（下記）。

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

## ファームウェア成果物の受け渡し (#15)

管理者が固定flashアダプターの引数のうち一つを `{artifact}` とし、max_artifact_bytesを1〜8388608に指定した場合だけ、Workerからのバイト列を受け付ける。未設定の従来操作は引き続き固定引数のみ。以下は構成例であり実機アダプター本体ではない。

~~~json
{"devices":{"test-board":{"flash":{"executable":"/opt/agentkeeper-hil/flash-registered-board","args":["{artifact}"],"timeout_seconds":60,"max_artifact_bytes":2097152}}}}
~~~

~~~sh
printf '%s\n' '{"method":"execute","id":"task-1-flash-1","device":"test-board","action":"flash"}' | hardware-agent -mode call -artifact ./build/firmware.uf2
~~~

クライアントがローカルの通常ファイルを上限付きで読み取り、SHA256とbase64化されたバイト列を送信する。ホスト側へクライアントのパスは送らない。要求の最大長は12MiB、成果物の全体上限は8MiB、機器固有の上限を設定でさらに絞る。ホスト側はハッシュと上限を再確認し、0700の私有状態ディレクトリ内の0600一時ファイルに書き、管理者が固定した引数位置だけを置換する。バイト列はジャーナルに記録せず、SHA256を操作IDに紐付ける。異なる内容の同一ID、設定していない操作、不正なハッシュ、過大入力を拒否する。通常終了時に一時ファイルを削除し、異常終了の残留ファイルは次回起動時に回収する。結果不明時はstatusで照合し、同じ操作を勝手に再実行しない。

ホストの固定アダプターが対象機器のシリアル、ファイル形式、許可されたアドレス範囲、書き込み結果を検証すること。SHA256は転送内容の同一性確認であり、ファームウェア自体の安全性や署名を保証しない。実際のUSB/SWD操作は#11で確認する。動的なファームウェアを許可しない機器ではmax_artifact_bytesを設定しない。
