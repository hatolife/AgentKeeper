# 監視・Discord遠隔制御

## 準備
専用の非公開Discordサーバー/チャンネルとBotを作成し、VIEW_CHANNEL、READ_MESSAGE_HISTORY、SEND_MESSAGESの最小権限を設定する。管理者権限は不要。開発者モードでサーバー、チャンネル、Botユーザー、許可ユーザーのIDを確認し、configs/discord.example.jsonを設定へ取り込む。Botトークンを0600の専用ファイルに配置する。AIからファイルへアクセスできないようOS/コンテナ隔離も必要。実際のDiscord接続は#11で確認。

軽量な初期実装はHTTP APIの専用チャンネルポーリングを採用する。Bot宛メンションの内容だけを使用するため、原則としてMESSAGE_CONTENT特権インテントを不要とする（実サービスで確認）。Gatewayとスラッシュコマンドは将来の拡張。外部公開ポートなし。HTTP 429時はretry_afterを尊重する。API参照: https://docs.discord.com/developers/resources/message / https://docs.discord.com/developers/events/gateway / https://docs.discord.com/developers/topics/rate-limits 。

## 指示
Botにメンションしてから次の文字列を送る。例: @AgentKeeper status
- status / tasks / blocked: 状態概要
- detail ID: 指定タスクの状態、失敗回数、再評価予定、照合待ちの有無を表示。生の報告・エラー・パス・セッションは含めない。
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

## 実運用への接続手順（H04 / B04 / C05）

### Discord側の準備

1. 自分だけ、または信頼できる管理者だけが参加する専用サーバーに、非公開テキストチャンネルを作成する。
2. [Discord Developer Portal](https://discord.com/developers/applications) の New Application で AgentKeeper 用アプリを作成する。Bot ページで Bot トークンを取得し、ローカルの秘密ファイルだけに保存する。Client Secret、Public Key、Webhook URLでは代用しない。
3. Installation で Guild Install を選択し、bot scopeを使用する。Botの対象チャンネルに View Channel、Read Message History、Send Messages を許可する。Administrator、Manage Messages、Mention Everyone は不要。対象外チャンネルへのアクセスを与えない。Install Linkから自分のサーバーに追加する。可能なら他サーバーへの一般公開を無効にする。
4. Discordのユーザー設定→詳細設定→開発者モードを有効にし、サーバーID、チャンネルID、サーバーに参加したBotのユーザーID、自分のユーザーIDをコピーする。表示名ではなく数値IDを使う。
5. 現在のREST実装ではBotへの明示的メンションを受け付ける。特権Message Content Intentは既定で有効化しない。実接続でメンション本文を取得できない場合は公式仕様と権限を確認し、必要性を評価する。Interactions Endpoint URL、Gateway接続、公開HTTPサーバーは初期版では不要。Botのオンライン表示を死活判定に使わない。

公式手順: [Building your first Discord Bot](https://docs.discord.com/developers/quick-start/getting-started)。

### Controllerの設定（既存JSONに追加）

下記は `discord` セクションのみの例。既存のcontroller.jsonにマージする。state_dirやWorker/Supervisorの設定を置換しない。IDはすべて例示値なので実際のIDへ変更する。

~~~json
{
	"discord": {
		"guild_id": "111111111111111111",
		"channel_id": "222222222222222222",
		"bot_id": "333333333333333333",
		"allowed_users": ["444444444444444444"],
		"alert_user_id": "444444444444444444",
		"token_file": "/ak/secrets/discord-token",
		"poll_seconds": 10,
		"report_seconds": 1800,
		"include_reasons": false
	}
}
~~~

| 配置 | controller.json | ホスト上の秘密ファイル | token_fileの値 |
|---|---|---|---|
| Compose | $AK_DATA_DIR/config/controller.json | $AK_DATA_DIR/secrets/discord-token | /ak/secrets/discord-token |
| native systemd | /etc/agentkeeper-native/controller.json | /var/lib/agentkeeper-native/controller/secrets/discord-token | /var/lib/agentkeeper-native/controller/secrets/discord-token |

configs/discord.example.jsonは汎用の設定例であり、そこに記載された /run/secrets のパスを既定Compose/nativeにそのまま使わない。外部heartbeatは任意であり、用意していない場合は heartbeat_url_file を追加しない。

秘密ファイルはホストの管理者が、対象配置の準備スクリプト実行後に作成する。既存ファイルを無断で上書きしない。所有者はComposeなら数値UID/GID 10000:10000、nativeなら ak-native-controller:ak-native-controller、モードは0600。トークン1行だけを保存する。チャット、Git、Issue、コマンドライン引数、シェル履歴に記録しない。エディターを使う場合は一時・バックアップファイルにも注意する。設定変更前には既存Controllerを安全に停止し、実行中の操作を照合する。秘密はWorker/Supervisorから読み取れないことを確認する。

Composeの例（AK_DATA_DIRを設定済みとし、新規ファイルの場合のみ）:

~~~sh
test -n "$AK_DATA_DIR" && test -d "$AK_DATA_DIR/secrets" &&
sudo test ! -e "$AK_DATA_DIR/secrets/discord-token" &&
sudo install -o 10000 -g 10000 -m 0600 /dev/null "$AK_DATA_DIR/secrets/discord-token"
~~~

nativeの例（新規ファイルの場合のみ）:

~~~sh
sudo test -d /var/lib/agentkeeper-native/controller/secrets &&
sudo test ! -e /var/lib/agentkeeper-native/controller/secrets/discord-token &&
sudo install -o ak-native-controller -g ak-native-controller -m 0600 /dev/null /var/lib/agentkeeper-native/controller/secrets/discord-token
~~~

作成後、管理者がローカルでファイルにトークンを保存し、所有者・0600・親ディレクトリの隔離を再確認する。トークンを画面出力する必要はない。漏えいした場合はDeveloper Portalでトークンを再発行し、ローカルファイルを置換する。

### 起動・受入確認

他の本番準備が完了するまでは無害な試験タスクのみを使用する。[DEPLOYMENT.md](DEPLOYMENT.md) または [NATIVE_DEPLOYMENT.md](NATIVE_DEPLOYMENT.md) に従い、隔離の事前確認後にControllerを起動する。

- [ ] 初回起動後、専用チャンネルに AgentKeeper の状態概要が届く。過去のコマンドは適用されないため、最初の状態通知を確認してから新しいメンションを送る。
- [ ] `@AgentKeeper status`、`tasks`、`blocked` で応答を得る（既定ポーリング10秒。通信障害やレート制限時は遅延する）。
- [ ] 無害な試験タスクで `pause`、`stop`、`resume` と停止状態の永続化を確認する。stopは副作用を取り消す操作ではない。
- [ ] 許可ユーザーからの `instruct ID 指示`、`retry ID` が対象タスクに反映される。AIの権限拡大や任意shellの実行は許可しない。
- [ ] 許可リスト外ユーザー、Bot/Webhook、別チャンネル、編集済みメッセージは適用されない。
- [ ] タスク完了、人間待ち、無活動・復旧通知が届く。意図しないメンションと機密出力がない。
- [ ] 一時的な通信障害・Controller再起動後に再接続し、既処理コマンドを重複適用しない。

障害時はComposeの `docker compose logs controller` またはnativeの `sudo journalctl -u agentkeeper-native-controller` で確認する。identity/scope mismatchはID、HTTP 401はトークン、403はBot権限、429はバックオフを確認する。秘密そのものをログやIssueに貼らない。コマンドが通らなくても認可を緩めず、管理者によるローカル停止経路を確保する。

結果を #11 のC05と #12 のB04へ記録する。実Discordの認証・通知・操作試験が済むまで実環境受入は未完了。

保留・人間待ち通知には固定の状態情報と対応案を追加する。詳細なモデル報告は管理者がローカルで確認する。`detail ID` も既存のユーザー認可を経由し、状態を変更しない。`include_reasons=true` は従来どおり明示的な情報送信許可であり、既定はfalse。

## スラッシュコマンド

`discord.slash_application_id` に Discord アプリケーション ID を指定すると、設定したサーバーに `/agentkeeper command:<指示>` を登録する。指示の形式と許可ユーザー・サーバー・チャンネルはメンション方式と共通。応答は操作した利用者にだけ表示する。登録には既存の Bot 認証と対象サーバーへの application commands の許可が必要。設定追加後に専用サーバーで `status` から確認する。

Gateway は特権インテントを要求しない。Heartbeat ACK が途絶すると再接続し、可能なら同じセッションを再開する。再配送された interaction ID は永続状態で照合する。メンション方式は別のループとカーソルで動作する。WebSocket のフレーミングと接続管理に固定版の gorilla/websocket を使用する。
