# 監視・Discord遠隔制御

## 準備
専用の非公開Discordサーバー/チャンネルとBotを作成し、VIEW_CHANNEL、READ_MESSAGE_HISTORY、SEND_MESSAGESの最小権限を設定する。管理者権限は不要。開発者モードでサーバー、チャンネル、Botユーザー、許可ユーザーのIDを確認し、configs/discord.example.jsonを設定へ取り込む。Botトークンを0600の専用ファイルに配置する。AIからファイルへアクセスできないようOS/コンテナ隔離も必要。実際のDiscord接続は#11で確認。

軽量な初期実装はHTTP APIの専用チャンネルポーリングを採用する。Bot宛メンションの内容だけを使用するため、原則としてMESSAGE_CONTENT特権インテントを不要とする（実サービスで確認）。Gatewayとスラッシュコマンドは将来の拡張。外部公開ポートなし。HTTP 429時はretry_afterを尊重する。API参照: https://docs.discord.com/developers/resources/message / https://docs.discord.com/developers/events/gateway / https://docs.discord.com/developers/topics/rate-limits 。

## 指示
Botにメンションしてから次の文字列を送る。例: @AgentKeeper status
- status / tasks / blocked: 状態概要
- pause: 現在の操作の完了後、新規操作を停止
- stop: 停止状態を永続化して実行中の操作をキャンセル。副作用不明の場合は次回照合
- resume: 明示的に停止解除
- retry ID [指示]: 人間待ち/保留中のタスクを再評価
- instruct ID 指示: 非実行中タスクへ追加指示。実行中はstop/pauseしてから指示する。権限変更や承認の代用にはしない

指定チャンネルとBot ID、許可ユーザーIDを確認する。Bot/他Webhook/編集済みメッセージは受理しない。初回や認可設定変更時に既存メッセージを読み飛ばす。以後はカーソルと操作を同じ永続トランザクションで記録し、再起動時の重複処理を防ぐ。通信切断時も実行を継続する。認可できない場合は指示を実行しない。1000件を超えるバックログは保留（専用チャンネルの通常運用を想定）。

## 通知
stall_seconds（既定300秒）の間エージェントイベントがない場合に警告し、イベントが再開したら復旧を通知する。無出力は推論/長時間試験中の可能性があり強制停止しない。正常時も定期状態を報告する。完了、保留、人間待ちを通知し、同じ状態を短時間に繰り返し通知しない。通知は初期版ではローカルログとメモリキュー、再起動後は状態概要を送る。通知本文の任意メンションは無効化。alert_user_idを設定した場合、人間待ちと全登録タスクの完了時に指定ユーザーをメンションする。
include_reasons=trueの場合に限り、人間待ちのSupervisor報告をDiscordへ送信する。秘密・機密が含まれる可能性があるため管理者が送信を許可した専用チャンネルでのみ利用する。既定ではタスクIDと状態のみ。

## 外部死活監視
heartbeat_url_fileに管理者が指定したHTTPSの監視用URLを0600で保存する。1分間隔でGETし、作業内容は送らない。外部サービス側で途絶時のDiscord Webhook等を設定する。URLや秘密をログに残さない。ホスト停止時にローカルBot自身からは通知できない。

`status`は依存待ち件数を表示し、`blocked`/`tasks`では依存待ち、未登録依存、依存循環を識別する。循環の自動解消や依存の自動削除は行わず、独立した実行可能タスクを継続する。
