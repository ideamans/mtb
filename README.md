<p align="center"><img src=".github/logo.svg" alt="mtb" width="280"></p>

# mtb（Movable Type Builder）

Movable Type のサイトを、コマンドラインから組み立てる Go 製 CLI です。
接続先はプロファイルで切り替え、認証は一度サインインすれば以後は自動で
トークンを取り直します。

**コマンドは [Data API v7](https://movabletype.github.io/mt-docs-data-api-reference/v7.html)
の公式定義から作られています。** 226 のエンドポイントが最初から全部使え、
`--help` にはパラメータと、公式リファレンスの該当箇所へのリンクが出ます。
**v1〜v6 の古い MT（MT 6 系など）にもつなげます**（版はプロファイルに紐づけます。下の「Data API の版」）。

**その上に、API に無いものを足してあります。** ディレクトリごとのアップロード、
JSON を書かずにリソースを組み立てる `--set`、1項目だけ取り出す `--extract`、
テンプレートをディレクトリと往復させる `pull` / `push`。**サイトを1つ作り切る
のに要る操作が、API の形のままでは足りないからです。**

```bash
mtb profile add prod --base-url https://example.com/cgi-bin/mt/mt-data-api.cgi
mtb auth login
mtb sites entries list --site-id 1 --status Publish --limit 20
```

## インストール

```bash
curl -fsSL https://bin.ideamans.com/install/mtb.sh | bash
```

既定の置き場所は `/usr/local/bin`（`sudo` を求められます）。ホームに置くなら
`| bash -s -- --install-dir ~/.local/bin`。Windows は PowerShell で
`irm https://bin.ideamans.com/install/mtb.ps1 | iex`。apt・yum・Scoop・Chocolatey は
<https://bin.ideamans.com/mtb/mtb> にあります。

[GitHub のリリース](https://github.com/ideamans/mtb/releases)から
取ることもできます。アーカイブは `mtb_<版>_<OS>_<CPU>.tar.gz`（Windows は `.zip`）で、中のバイナリは `mtb` です。

ソースから入れる場合（main パッケージはモジュール直下ではありません）:

```bash
go install github.com/ideamans/mtb/cmd/mtb@latest
```

### 更新する（mtb upgrade）

```bash
mtb upgrade --check   # 最新版を調べるだけ
mtb upgrade           # GitHub のリリースから入れ替える
```

- 最新版は GitHub のリリース（`ideamans/mtb`）で調べ、配布物の SHA-256 を `checksums.txt` と照らしてから、
  実行ファイルの隣に書いて rename で置き換えます（Windows は元を `mtb.exe.old` へ退かします）。
- **apt・yum・Homebrew・Scoop・Chocolatey で入れたものは書き換えません。** 打つべきコマンドを案内します。
- ソースからのビルド（`go install` など）は入れ替えません。
- **更新元に届かない・見つからない・照合できないときは何も変えずに終わります。** 配布の仕組みが
  変わって `mtb upgrade` が働かなくなったら、<https://www.mtbcli.com/guide/install> の手順で入れ直してください。
- 自動で確認したり通知したりはしません。

## 接続先（プロファイル）

MT は複数台あるのが普通なので、接続先に名前を付けて切り替えます。

```bash
mtb profile add prod --base-url https://example.com/cgi-bin/mt/mt-data-api.cgi
mtb profile add stg  --base-url https://stg.example.com/cgi-bin/mt/mt-data-api.cgi
mtb profile use stg                    # 既定を切り替える
mtb profile set --site-id 3            # 既定サイトID（--site-id を省ける）
mtb profile set --admin-url https://example.com/cgi-bin/mt/mt.cgi   # 管理画面の URL（mtb admin-url が使う）
mtb profile list
mtb profile show                       # いま実際に使う接続先
mtb sites entries list --profile prod  # その場だけ切り替える
```

`mtb profile add` を `--base-url` なしで実行すると、**管理画面の URL から順に案内します**
（名前も省くと、先にいまあるプロファイルを一覧します。同じサーバを二重に登録したり、
本番に向いたまま作業を続けたりしにくくするためです）。

1. 管理画面の URL を聞きます。ブラウザのアドレスバーからそのまま貼り付けられます（`?__mode=…` は除きます）
2. MT に **mtb Connect**（無料のプラグイン・MT 9 以上）が導入されていれば、管理画面で許可してサインインするか確認します。
   許可すると、Webサービスパスワードなしでサインインが完了し、**Data API の URL もプラグインから取得します**
   （プラグインの設定に無ければ、管理画面の URL から推測します）
3. mtb Connect が無い場合（または使わない場合）は、管理画面の URL から推測した Data API の URL
   （同じディレクトリの `mt-data-api.cgi`）を既定値にして聞きます
4. **Data API のバージョンを確認し、このサーバの最新のバージョンを使用します。接続できなければ、正しい Data API の URL の入力を求めます**
   （変更せずに Enter を押せば、確認しないまま v7 で登録します。まだ届かないサーバを先に登録するとき用）
5. mtb Connect を使わなかった場合は、続けてユーザー名と Webサービスパスワードでサインインします

入力欄は行の編集ができ（矢印キー・Backspace）、はい／いいえは
矢印キーで選びます。確定した答えは `✔` の行で残ります。Ctrl+C で中止します。

```
$ mtb profile add
✔ プロファイル名（例: prod）: prod
✔ 管理画面の URL（例: https://example.com/cgi-bin/mt/mt.cgi。不明な場合は空欄のまま Enter）: https://example.com/mt/admin
✔ この MT には mtb Connect が導入されています。管理画面で許可してサインインしますか？（Webサービスパスワードは不要です）: はい
ブラウザで MT の管理画面を開きます。サインインして、確認コードが一致していれば [許可する] をクリックしてください。…
確認コード: KLMT-RPXZ（管理画面に同じコードが表示されていることを確認してください）
Data API の URL: https://example.com/mt/mt-data-api.cgi（mtb Connect から取得）
Data API のバージョンを確認しています…
このサーバは Data API v7（MT 8.8+ / MT 9）まで対応しています。このバージョンを使用します
プロファイル prod を追加しました（https://example.com/mt/mt-data-api.cgi/v7）
https://example.com/mt/mt-data-api.cgi にサインインしました（プロファイル prod / ユーザー alice。管理画面で許可）
```

mtb Connect の無い MT では、2 の代わりに次のようになります。

```
✔ Data API の URL（管理画面の URL から推測。異なる場合は修正してください）: https://old.example.com/mt/mt-data-api.cgi
Data API のバージョンを確認しています…
このサーバは Data API v3（MT 6.2–6.8）まで対応しています。このバージョンを使用します
プロファイル mt6 を追加しました（https://old.example.com/mt/mt-data-api.cgi/v3）
✔ ユーザー名: alice
✔ Webサービスパスワード: ********
```

対話できない場面（エージェント・CI）では聞かず、次にやることだけ伝えます。
`--base-url` を渡したときは今までどおりで、登録したあと、そのままサインインするか聞きます。

`--base-url` は `mt-data-api.cgi` までの URL です。リファレンスからコピーして
末尾に `/v7` が付いていても、取り除いてバージョンとして解釈します。

### 管理画面の URL（mtb admin-url）

`mtb admin-url <種類> [ID]`（別名 `management-url`）は、オブジェクトを MT の管理画面で開く URL を出します。
ID を付ければ編集画面、省けば一覧です。通信はしません。AI に作業させたあと、触ったオブジェクトの
画面をすぐ開いて確かめるためのものです。

```bash
mtb admin-url entries 123 --site-id 1
# https://example.com/cgi-bin/mt/mt.cgi?__mode=view&_type=entry&blog_id=1&id=123
mtb admin-url templates --site-id 1
mtb admin-url content-data 45 --site-id 1 --content-type-id 3
```

種類は `entries` `pages` `categories` `folders` `assets` `templates` `content-types` `content-data`
`users` `roles` `sites` `dashboard` `logs` `settings`。管理画面の URL はプロファイルの `--admin-url`
（か `MTB_ADMIN_URL`）で、無ければ Data API の URL から推測します（`mt-data-api.cgi` → `mt.cgi`）。
MT 8 以降を PSGI で動かしていると管理画面が `…/admin` のことがあり、その場合は登録してください。

### Data API の版

**版はプロファイルに紐づきます。** `profile add` は `--api-version` を省くと、
サーバに v7 から v1 へ順に問い合わせ、通ったいちばん新しい版で登録します
（選ぶ画面は出しません。古い版をあえて使う理由はまず無いためです）。あとから変えるのは
`profile set --api-version` です（MT 6.2 は v3）。
コマンドごとに版を変える手段はありません。版はサーバで決まるもので、1回だけ
違う版で送れると取り違えの元になるためです。`MTB_API_VERSION` は、プロファイルを
使わず `MTB_BASE_URL` だけでつなぐときにだけ効きます。

```bash
mtb profile add mt6 --base-url https://example.com/cgi-bin/mt/mt-data-api.cgi --api-version v3
```

各コマンドは「使える最初の版」を知っています（公式の v1〜v7 の定義を突き合わせて
spec.json に持たせています）。**接続先の版に無い操作は、送らずに終了コード 5 で
止めます。** MT に送ると 404 になり、「対象が無い」と区別が付かないためです。
v4 以降（MT 7 のコンテンツタイプなど）のコマンドには、一覧で `[v4+]` の印が付きます。

| 版 | その版が最新の MT | 使える操作の数 |
| --- | --- | --- |
| v1 | MT 6.0 | 29（記事・コメント・アセットのアップロード・統計など） |
| v2 | MT 6.1 | 182（ウェブページ・カテゴリ・フォルダ・テンプレート・テーマ・ユーザーなど） |
| v3 | MT 6.2〜6.8 | 182（v2 と同じ。サインインが Webサービスパスワードになる） |
| v4 | MT 7.0〜7 r.5304 | 215（コンテンツタイプ・カテゴリセット） |
| v5・v6 | MT 7 r.5401〜・MT 8.0〜8.4 | 216（テキストフィルタ） |
| v7 | MT 8.8〜・MT 9 | 226（GA4 の統計） |

`profile add` の選択肢と `profile show` には `v3（MT 6.2–6.8）` のように MT の版を添えて出します。
MT 6.2.2・7.0・8.0.2・9.3.1 で試してあります。

**v1・v2 のサインインは、Webサービスパスワードではなくサインイン用のパスワード**です。
Webサービスパスワードを使うのは v3（MT 6.2）からです。

優先順位は **フラグ → 環境変数 → プロファイル → 既定値**。

| 環境変数 | 用途 |
| --- | --- |
| `MTB_PROFILE` | 使うプロファイル名 |
| `MTB_BASE_URL` | 接続先（プロファイル無しでも動かせる） |
| `MTB_SITE_ID` | 既定サイトID |
| `MTB_ADMIN_URL` | 管理画面の URL（`mtb admin-url` が使う。プロファイルの `--admin-url` より強い） |
| `MTB_USERNAME` / `MTB_PASSWORD` | 非対話サインイン |
| `MTB_ACCESS_TOKEN` | 取得済みトークンだけで叩く |
| `MTB_CONFIG_DIR` | 設定ディレクトリ（既定 `~/.config/mtb`）。拡張は `extensions/` に入る |
| `MTB_EXTENSIONS_PATH` | 入れずに読み込む拡張のディレクトリ（`:` 区切り。開発用） |
| `MTB_LICENSE` | 有料の拡張のライセンスのトークン（id.mtbcli.com で発行する CI 用。`mtb license activate` で置いたものより強い。延長しない） |
| `MTB_ID_URL` | ライセンスを発行する場所（既定 `https://id.mtbcli.com`。**開発版 `make build-dev` でだけ効く**） |
| `MTB_AUDIT_NOTE` | 何の作業かの説明。全リクエストに `X-MTB-Audit-Note` ヘッダで付ける（`--audit-note` と同じ） |
| `MTB_LOG_DIR` | 手元のログの置き場（既定は `<設定ディレクトリ>/logs`） |
| `MTB_AUDIT_LOG` | `off` で監査ログ（`mtb history`）を残さない |
| `MTB_AUDIT_READS` | `1` なら読み取り（GET）も監査ログに残す（既定は書き込みだけ） |
| `MTB_LOG` | `off` で動作ログ（`mtb logs`）を残さない |
| `MTB_LOG_LEVEL` | 動作ログに残す下限 `debug`/`info`/`warn`/`error`（既定 `info`。`debug` なら伏せたヘッダと切り詰めた本文も） |
| `MTB_LANG` | 表示言語 `ja` / `en`（既定は `LC_ALL` → `LC_MESSAGES` → `LANG` から判定。いずれも無ければ英語） |

**カレントディレクトリに `.env` があれば読み込みます。** 上の環境変数を
プロジェクトごとに置いておけます。

```bash
# work/.env
MTB_PROFILE=stg
MTB_SITE_ID=3
```

`export` 付きの行・`#` で始まる行・値を囲む引用符に対応します。**行末コメントは
扱いません**（`MTB_PASSWORD=pa#ss` の `#` から先を落とすと、パスワードが変わった
まま 401 を踏むため）。**プロセスの環境変数が勝ちます**——打ったものをファイルが
黙って覆すことはありません。読み込んだ場所は `mtb profile show` に出ます。

**`.env` から読むのは、接続先の選び方・サインイン・表示に関わる変数だけです**
（`MTB_PROFILE` `MTB_BASE_URL` `MTB_API_VERSION` `MTB_ADMIN_URL` `MTB_CLIENT_ID` `MTB_SITE_ID`
`MTB_USERNAME` `MTB_PASSWORD` `MTB_ACCESS_TOKEN` `MTB_AUDIT_NOTE` `MTB_AUDIT_READS` `MTB_LOG_LEVEL` `MTB_LANG`）。
`MTB_CONFIG_DIR`・`MTB_EXTENSIONS_PATH`・`MTB_ID_URL`・`MTB_LICENSE`・`MTB_LOG_DIR`・`MTB_LOG`・`MTB_AUDIT_LOG`
などはプロセスの環境変数からしか読まず、`.env` に書いてあれば警告を出します。取ってきたリポジトリに
置いてあるだけのファイルで、認証情報や拡張の置き場・監査ログを変えられないようにするためです。

**`.env` の `MTB_BASE_URL` は、設定ファイルのプロファイルの接続先を上書きしません。** プロファイルを
使っているときに食い違えば、送らずに終了コード 5 で止まります。別の接続先なら `mtb profile add` で
登録して `MTB_PROFILE` で選ぶか、`--base-url` で明示してください。

`MTB_PASSWORD` を書くなら `.gitignore` に `.env` を入れてください。

表示言語は `--lang ja` / `--lang en` でその場だけ切り替えられます。切り替わるのは
人に向けた文言（メッセージ・ヘルプ・エラー）で、公式の OpenAPI 定義から来る
エンドポイントの説明は英語のままです。`mtb llm` の埋め込みリファレンスも
日本語で固定です（AIエージェント向けなので言語を揃える意味が薄いため）。

## 認証

```bash
mtb auth login       # mtb Connect があれば管理画面で許可。無ければユーザー名とパスワードを聞かれる
mtb auth status
mtb auth logout
```

**MT に無料のプラグイン mtb Connect（MT 9 以上）が入っていれば、Webサービスパスワードは要りません。**
`mtb auth login` を（ユーザー名もパスワードも付けずに）実行すると、ブラウザで MT の管理画面が開きます。
いつものようにサインインして [許可する] をクリックすれば、サインインが完了します。
プラグインの有無は管理画面の URL（プロファイルの `--admin-url`。無ければ Data API の URL から推測）で確認します。
プラグインの入手・導入・設定と、SSH の先やエージェントからの使い方は <https://www.mtbcli.com/connect/> を見てください（無料で利用できます）。

- SSH の先・画面の無いサーバでは、URL を表示します。スマホや別の PC のブラウザで開いて許可し、
  画面に出た接続コード（`mtbc-…`）を貼ってください（`--no-browser` で明示できます）
- 端末の無い場面（エージェント・スクリプト）では、URL を出して**終了コード 2** で終わります。
  接続コードを受け取ってから `mtb auth login --code mtbc-…` で済ませます（30分以内。同じ PC・同じプロファイルで）
- `--browser` で、必ずブラウザで受け取る方式にできます
- mtb の端末と許可画面に**同じ確認コード（`XXXX-XXXX`）**が出ます。一致していることを確かめてから許可してください
  （他人から送られてきたリンクは、手元に確認コードが出ていないので見分けられます）
- 作られるセッションはパスワードでのサインインと同じものなので、`mtb auth logout` で消えます

mtb Connect が無い MT では、MT の**Webサービスパスワード**を使います（サインイン用とは別物で、
MT のユーザー設定画面にあります）。ここを取り違えると 401 になります。
ただし Data API v1・v2 の接続先では、サインイン用のパスワードを使います。

保存されるのは**セッションIDとアクセストークンだけ**で、パスワードは保存しません。
アクセストークンは1時間ほどで切れますが、セッションIDから自動で取り直すので
`mtb auth refresh` を明示的に叩く必要はありません。

設定は `~/.config/mtb/config.json`、認証情報は同じディレクトリの
`credentials.json`（0600）に分けて保存されます。

**保存した認証情報は、サインインした接続先にしか送りません。** 認証情報には発行元の URL が
記録され、`--base-url` や `MTB_BASE_URL` でいまの接続先が違えば、トークンもセッションIDも送らずに
終了コード 2 で止まります（その接続先を使うなら `mtb auth login` し直してください）。
発行元を記録する前の認証情報は、プロファイルに登録した URL のものとして扱います。
`mtb profile set --base-url` で接続先を変えたときもサインインし直しになります。

**MT への送信は、別のオリジン（スキーム・ホスト・ポートのどれかが違う先）へのリダイレクトを追いません。**
追うとアクセストークンやパスワードを転送先へ渡してしまうためです。「… が別の接続先 … へリダイレクトしました」と
出たら、プロファイルの URL をリダイレクト先に合わせて直してください（`http://` → `https://` など）。同じオリジンの中は追います。

CI やエージェントからは対話なしで:

```bash
# パスワードをパイプで渡す（どこにも残りません）
pass show mt/prod | mtb auth login --username alice --password-stdin

# あるいは環境変数で
MTB_PASSWORD=... mtb auth login --username alice

# あるいは設定ファイルを一切使わずに
MTB_BASE_URL=... MTB_ACCESS_TOKEN=... mtb sites entries list --site-id 1
```

パスワードの渡し方は3つあり、残るものが違います。

| | 残るところ |
| --- | --- |
| `--password-stdin` | どこにも残りません |
| `MTB_PASSWORD` | 同じホストの他のプロセスから見えます |
| `--password` | プロセス一覧に残ります。他に手が無いときだけ |

## リソースの組み立てと取り出し

記事やテンプレートの本体は JSON ですが、**JSON を手で書かなくても組み立てられます。**

```bash
# 項目ごとに指定する。値の @ファイル名 はファイルから読みます
mtb sites templates create --site-id 1 \
  --set template.name=メインページ \
  --set template.type=index \
  --set template.outputFile=index.html \
  --set template.text=@index.html

# 逆に、1つの項目だけを生の値で取り出す
mtb sites templates get 1 42 --extract text --out index.html
```

`--set` の値は文字列です。数値・真偽値・入れ子は `--set-json` を使います
（`--set-json template.contentType='{"id":5}'`）。`--template @base.json` と
併用すると、ファイルを土台にして一部だけ差し替えられます。

`--set` で何を指定できるかは `--help` に出ます。

```
--template string  (object: buildType, contentType, customFields, linkToFile,
                    name, outputFile, templateType, text, type)
```

`--extract` は文字列ならそのまま、それ以外は JSON で書きます（`jq -r` と同じ）。
`items.0.name` のように配列の添字も辿れます。**`--out` と組み合わせるとバイト
そのままファイルになります**（端末に出すときだけ末尾に改行が付きます）。

## 環境どうしの差分を取る

ステージングで組んだデザインを本番へ反映するとき、一番時間を食うのは
反映そのものではなく **どこが違うのかを突き止めること**です。`mtb dump` は
接続先の中身を種類ごとの YAML にして書き出すので、あとは普通の diff で読めます。

```bash
mtb dump --profile stg  --dir ./dump/stg
mtb dump --profile prod --dir ./dump/prod
diff -ru ./dump/prod ./dump/stg
```

```diff
--- ./dump/prod/sites/SaasHub/templates.yaml
+++ ./dump/stg/sites/SaasHub/templates.yaml
@@ -60,6 +60,8 @@
        </mt:If>
+
+    <!-- ステージングで足した行 -->
   type: custom
```

**ID・時刻・作成者は書き出しません。** 環境ごとに違うので、残すと中身が
同じでも全行が差分になります。並べ替えと突き合わせは `basename` や `name`
などの**自然キー**で行い、他のオブジェクトへの参照（記事のカテゴリなど）も
自然キーに畳みます。階層のあるカテゴリ・フォルダは親を根からの道で持ちます。

**複数行はリテラルブロック（`|`）で書きます。** テンプレート本文は千行を
超えることがあり、1行の文字列にすると差分が「1行変わった」としか出ません。
行末の空白やタブを含む文字列は引用に落とすので、**書き出しても中身は変わりません**。

アセットはサイトルートからの相対パスで持ちます。中身まで突き合わせるなら
`--asset-hash` を付けてください（MD5 を記録します。1ファイル1リクエスト増えます）。

**受け側の MT が生成する値は書き出しません。** `uniqueID`（環境ごとに生成される）
と `fileSize`（MT は JPEG を取り込むときに再エンコードする）は、残すと永久に
消えない差分になります。参照している側は意味が残る形に畳みます
（`dataLabel` → `dataLabelField: 氏名`）。

**サイト設定は2つに分かれます。** `site.yaml` は運ぶべき設定、
`site-environment.yaml` は `host` `sitePath` など**運んではいけないもの**です。
混ぜると「差分だが運んではいけない」行が紛れて判断できなくなります。

**サーバの素性も `system/` に記録します。** 運べないものですが、**違っていると
分かるだけで価値があります**。

| | なぜ要るか |
| --- | --- |
| `plugins.yaml` | 無いプラグインに依存したテンプレートは公開で落ちます（ブロックエディタもプラグイン） |
| `text-filters.yaml` | `format: markdown` の記事は、その書式が無い MT では読めません |
| `endpoints.yaml` | その MT に無い機能は、叩いた時点で 404 になります |
| `server.yaml` | API のバージョン |

**`mt-config.cgi` は API から読めません。** `EmailAddressMain`（未設定だとメール
送信が 500）、`DeniedAssetFileExtensions`（`.js` `.html` が上げられない理由）、
`DefaultLanguage` などは、移行の前に人が揃える必要があります。

統計・ログ・コメントは対象外です（環境で違って当たり前のもの）。

## テンプレートを Git で持つ

サイトのテンプレートをディレクトリに書き出し、編集して戻せます。

```bash
mtb sites templates pull 4 --dir ./templates   # 1テンプレート1ファイル＋マニフェスト
$EDITOR ./templates/スタイルシート.mtml
mtb sites templates push 4 --dir ./templates   # 変わったものだけ戻す
```

置き場所は MT 自身のテーマ構成に寄せてあります。本文は `.mtml` ファイル、
種別や出力ファイル名は `mtb-templates.json` が持ちます。

- **対応は ID で取ります。** MT 側で名前を変えても、手元でファイル名を変えても
  切れません
- **変わっていないものは送りません。** 1つ直しただけで全件にリビジョンが
  積まれると、MT の更新履歴が役に立たなくなります
- **MT にあって手元に無いテンプレートには触れません。** 件数と名前を報告するので、
  消すなら `sites templates delete` を明示的に使ってください
- マニフェストに `id` の無い項目を書くと新規に作り、採番された ID を書き戻します
- アーカイブマッピングも一緒に往復します（マニフェストの `archiveMaps`）。
  **マッピングは URL の設計そのもの**なので、これが無いと pull したディレクトリから
  出力先を戻せません。本文が同じでもマッピングだけ変わっていれば送ります

**`pull` は手元のファイルを上書きします。** 先に commit するか `--dry-run` で
確かめてください。`push` は書き換える件数を示して確認を求めます（`--yes` で省けます）。

サーバのファイルシステムに触れるなら、テンプレートを外部ファイルとリンクする
（`--set template.linkToFile=...`）方が MT 公式の仕組みで、pull/push は要りません。

## ファイルのアップロード

```bash
mtb assets upload --site-id 1 --file ./logo.png --path /theme-images

# ディレクトリを丸ごと（下の階層は送り先にも写します）
mtb assets upload --site-id 1 --dir ./dist/theme-images --path /theme-images
```

Data API に一括アップロードは無いので、`--dir` は mtb が1ファイルずつ送ります。
ページを繰る `--all` と同じ立場のものです。隠しファイル（`.DS_Store` など）は
送りません。途中で失敗したらそこで止まり、何件目で止まったかを標準エラーに
出します。何が送られるかは `--dry-run` で先に確認できます。

**同名のファイルは上書きできません。** MT は 409 を返します
（`A file named '...' already exists.`）。Data API に上書きの手段が無いためです。
入れ替えるときは `--replace` を使ってください。送り先にある同名のアセットを
消してから送ります。

```bash
mtb assets upload --site-id 1 --dir ./dist/theme-images --path /theme-images --replace --yes
```

消すのは破壊的な操作なので、確認が入ります（`--yes` で省けます）。**消す対象は
送り先まで一致したものだけ**で、別フォルダの同名ファイルは巻き込みません。

**JS と HTML はアセットにできません。** MT の `DeniedAssetFileExtensions` が
既定で拒否します（`js` `html` `htm` `shtml` ほか）。MT の作法では
**スタイルシートと JavaScript はインデックステンプレート**なので、
`--set template.type=index --set template.outputFile=theme.js` で置いてください。
画像・CSS・SVG・フォント・webp はアセットで上げられます。

## 定義に無いエンドポイントを叩く

**MT はプラグインで Data API を増やせます。** 増えたぶんは公式定義に載らないので
コマンドは生えませんが、`mtb api` から叩けます。何があるかは `mtb endpoints list`
がそのサーバに聞いてくれます。

```bash
# そのMTが実際に持っているもの（提供元つき）
mtb endpoints list --all --fields component,verb,route

# 叩く。--all・--fields・--set は生成コマンドと同じように使えます
mtb api GET /sites/1/things --all --fields id,label
mtb api POST /sites/1/things --set thing.label=ラベル --set thing.note=@note.txt
```

**パスを組み立てずに、エンドポイント ID で呼ぶこともできます**（`mtb call`）。経路とメソッドは
サーバの `/endpoints` から、パラメータはサーバ自身の OpenAPI 定義から引くので、拡張の無い
プラグインのエンドポイントでも `--describe` で何を渡せばよいかが分かります。

```bash
mtb endpoints list --fields id,verb,route,component     # ID を調べる
mtb call update_thing --describe                         # パラメータをサーバに聞く
mtb call update_thing 1 42 --form label=新しい名前        # :site_id :thing_id を順に埋める
mtb call update_thing 42 --path site_id=1 --dry-run      # 名前で渡す・送らずに確かめる
```

検証に使った MT では、246 が Core、20 がプラグイン由来でした
（Professional Pack 5 / Comments 10 / FormattedText 5）。**カスタムフィールドや
コメントも、実はプラグインが足したエンドポイント**です。

## 拡張（MT プラグインのエンドポイントにコマンドを生やす）

`mtb api` で叩けるとはいえ、プラグインのエンドポイントにも `--help` と
フラグが欲しくなります。**拡張**は、その定義を mtb に持ち込むものです。
入れると生成コマンドと同じ形のコマンドが生え、`--set` `--fields` `--dry-run`
もそのまま効きます。

```bash
mtb extensions search                          # カタログから入れられる拡張を探す
mtb extensions install mtb-pro                 # 入れる（設定ディレクトリの extensions/ に置く）
mtb extensions list                            # 一覧
mtb extensions show mtb-pro                    # 足したコマンド・要る MT プラグイン
mtb extensions check mtb-pro                   # MT 側にエンドポイントがあるか（無ければ終了コード 1）
mtb extensions update --all                    # 新しくする
mtb extensions uninstall mtb-pro
mtb version                                    # mtb と拡張の版（有料の拡張はライセンスの状態も）

mtb sites entries author update 1 42 --author-name editor   # 拡張が足したコマンド
```

### カタログと入れ方

拡張は Git のリポジトリから取ってきます。**カタログ**は、入れられる拡張を並べた `mtb-catalog.json` を根に置いた
Git のリポジトリです。公式のカタログ `ideamans`（<https://github.com/ideamans/mtb-extensions>）は最初から登録してあり、
社内用などのカタログを足せます（Claude Code のマーケットプレイスと同じ考え方）。

```bash
mtb extensions catalog add acme/mtb-catalog            # GitHub の短い形。ほかの Git も可（git@host:path.git）
mtb extensions catalog list
mtb extensions catalog update                          # 取り直す（search は取り直すまでネットに出ない）
mtb extensions catalog remove acme                     # 公式は外せない
```

`mtb extensions install` に渡せるもの:

| 形 | 例 |
| --- | --- |
| カタログの名前 | `mtb-pro`・`mtb-pro@acme`（同じ名前が複数のカタログにあるとき） |
| GitHub | `owner/repo`・`owner/repo@v1.2.0`・`https://github.com/owner/repo#ext/a`（`#` はリポジトリの中のディレクトリ） |
| ほかの Git | `git@git.example.com:team/ext.git@main`・`https://git.example.com/team/ext.git` |
| 手元のディレクトリ | `./mtb-ext-xxx`（作っている拡張） |

- **private のリポジトリも、手元の認証で取ってきます。** GitHub は tar.gz を直接取り（git が無くてもよい）、
  private なら `GITHUB_TOKEN`・`GH_TOKEN` か gh CLI のサインインを使います。ほかの Git は手元の `git clone --depth 1`
  （SSH 鍵や認証ヘルパー）です
- **公式のカタログ以外から入れるときは一度確かめます**（拡張は MT にコマンドを送るため）。`--yes` で省けます。
  `mtb extensions update` でも、公式以外のものは中身のコミットが変わるなら前後のコミットを見せて確かめます
- カタログに `commit`（40桁の16進。短い形は不可）が書いてあれば、**そのコミットの中身だと確かめられたものだけ**を入れます。
  GitHub はそのコミットの tar.gz を取り、ほかの Git は `git rev-parse HEAD` で突き合わせます。確かめられなければ入れません
- Git の URL は `https://`・`ssh://`・`git@host:path` だけを受け付けます（`http://`・`file://`・`ext::` は断ります）
- 入れた元は `extensions/<名前>/.mtb-install.json` に残り、`mtb extensions update` が使います
  （カタログから入れたものは版が上がっていれば入れ直し、URL から入れたものは同じ ref を取り直す）
- 拡張が `requires.mtb`（最低の版）を書いていて mtb が古ければ、入れず・読み込みません（`mtb upgrade`）

```json
{
  "name": "acme",
  "description": "Acme の社内用の拡張",
  "extensions": [
    { "name": "acme-tools", "version": "1.2.0", "description": "...", "descriptionJa": "...",
      "source": { "git": "git@github.com:acme/mtb-acme-tools.git", "ref": "v1.2.0", "commit": "3f2a..." } },
    { "name": "small-one", "version": "0.1.0", "description": "...", "source": { "path": "extensions/small-one" } }
  ]
}
```

`source` は `git`（別のリポジトリ。`ref` はタグかブランチ）か `path`（カタログと同じリポジトリの中）のどちらかです。
有料の拡張は `license` に製品 ID を書きます（価格や試用は id.mtbcli.com の登録が正）。

**拡張は MT 側のプラグインと組で使います。** MT 側が無いと拡張のコマンドは 404 に
なり、その旨の助言が出ます。MT のプラグインそのものを操作する `mtb plugins` とは
別物です（名前がぶつかるので、mtb 側は「拡張」と呼んでいます）。

### 有料の拡張のライセンス（mtb-pro など）

mtb-pro は拡張も MT プラグインも無料で配布していますが、**コマンドを使うにはライセンスが要ります**
（月額 $10 税込み・日割り。初めてなら7日の試用ができます）。ライセンスはメールアドレスごとで、端末と MT の数は問いません。
組織が社員のアドレスの分をまとめて払うこともできます（<https://id.mtbcli.com/>）。

```bash
mtb license activate              # ブラウザで id.mtbcli.com にサインインし、この端末を有効にする（試用・購入もその画面で）
mtb license activate --no-browser # SSH の先など。URL を手元のブラウザで開き、画面のトークンを貼り付ける（SSH_CONNECTION があれば自動）
mtb license status                # アドレス・製品・期限（--json）
mtb license deactivate            # この端末のトークンを消す
mtb pro activate                  # 拡張 mtb-pro が足す別名（mtb license activate と同じ）
```

- **トークンは手元で確かめます**（Ed25519 の署名）。コマンドのたびにネットにはつながりません
- トークンは**この端末に縛られます**（端末の鍵 `device.key` と、OS のマシンの識別子のハッシュ）。ほかのマシンに写しても使えません
- **期限は7日で、自動で延長します。** 残りが4日を切るか切れていれば、有料の拡張のコマンドを使ったときに延長します。
  しばらく使わなくてもサインインし直す必要はありません。止めた（組織が止めた・支払いが滞った）ライセンスは延長を断られ、
  遅くとも7日で使えなくなります
- ライセンスが無い・切れた・延長できない（オフラインで期限切れ）ときは、拡張のコマンドを**送らずに**終了コード 9 で止まります。
  mtb 本体の機能と、ライセンスの要らない拡張には関係しません。`--dry-run`（何も送らない）はライセンスが無くても使えます
- **エラーの文は、することを1つだけ示します。** `mtb upgrade`（id.mtbcli.com の署名の鍵が新しくなり、この mtb では確かめられない。
  有効にし直しても直りません）か、`mtb license activate`（無い・切れた・端末を外された・署名が合わない）か、ネットにつなぐか、です。
  mtb は有効化と延長のたびに信用している鍵を id.mtbcli.com に伝え、id はそのどれかで署名します（鍵を入れ替えても、古い mtb には
  「mtb upgrade」とはっきり出ます）
- CI では id.mtbcli.com で CI 用のトークン（30日・端末に縛らない・延長しない）を発行し、`MTB_LICENSE` に入れます。
  設定ファイルに置くなら `mtb license set - < token.txt`（標準入力から。引数に書くとシェルの履歴に残ります）
- 拡張がこれを求めるのは、マニフェストの `requires.license`（製品 ID。例 `"mtb-pro"`）です
- 開発版のビルド（`make build-dev`）だけが、id のサンドボックス（Stripe のテストのカード）で発行したトークンも受け付けます。
  リリース版は受け付けません

### 拡張の作り方

拡張は**宣言だけ**でできたディレクトリで、コードは走りません。

```
mtb-plugin-pro/
├── mtb-extension.json        マニフェスト（名前・版・要る MT プラグインとエンドポイント）
├── spec.json                 追加するコマンドの定義（internal/spec/spec.json と同じ形）
├── llm.md                    mtb llm に足す章（任意）
└── plugins/mtb-pro/         Claude Code のプラグイン（任意）
```

```json
{
  "name": "mtb-pro",
  "version": "0.1.0",
  "description": "What only the admin screen can do",
  "descriptionJa": "管理画面でしかできない操作",
  "requires": {
    "mtb": "0.4.0",
    "mtPlugin": { "name": "MtbPro", "version": "0.1.0", "url": "https://..." },
    "endpoints": ["update_entry_author", "upload_theme_file", "..."],
    "license": "mtb-pro"
  },
  "contributes": {
    "commands": [{ "command": ["pro", "activate"], "run": ["license", "activate"], "short": "Activate mtb Pro", "shortJa": "mtb Pro を有効にする" }],
    "about": "mtb Pro {extension.version} — {license.status}"
  },
  "claudePlugin": "plugins/mtb-pro"
}
```

- `requires.mtb` はこの拡張が動く mtb の最低の版、`requires.license` は要るライセンスの製品 ID です
- `contributes.commands` は本体のコマンドへの別名です。行き先は `license activate`・`license status`・`license deactivate` に限ります
- `contributes.about` は `mtb version` に出す1行で、`{extension.name}`・`{extension.version}`・`{license.status}`・
  `{license.email}`・`{license.expires}` を埋めます

- `spec.json` は `groups`（新しい中間ノード）と `commands` を持ちます。パラメータの
  `flag` を省けば `name` のケバブケース、`type` を省けば `string` になります
- **コマンド名は生成コマンドと同じ規則で付けてください**（`internal/llmdocs/10-endpoints.md`）
- 既存のコマンドとぶつかる拡張は丸ごと読み込まれません
- `requires.endpoints` は MT の `/endpoints` に出る ID です。`mtb extensions check` が使います
- 作っている間は `MTB_EXTENSIONS_PATH=./mtb-ext-xxx mtb ...` で入れずに試せます。
  `mtb extensions validate ./mtb-ext-xxx` で検査できます。`--strict` を付けると、同梱の
  Claude Code のプラグインの問題（版の不一致・スキルの書式）も失敗にします（拡張の CI 向け）
- 送るものの確かめ方は `--dry-run` の出力を期待値と突き合わせるのが手堅い（実例は
  mtb-plugin-pro の `tests/dry_run.py`）
- `llm.md` は `mtb llm` の「拡張: <名前>」の章になります（見出しは1段下げて差し込みます）

実例は [`mtb-plugin-pro`](https://github.com/ideamans/mtb-plugin-pro)（MT 側は
[`mt-plugin-mtb-pro`](https://github.com/ideamans/mt-plugin-mtb-pro)）。
管理画面でしかできなかった操作（作成者・テーマの取り込み・書き出し設定・カスタムブロック・
Webサービスパスワード・サイトの Data API 許可・アセットの差し替え・.js の配置）を16のコマンドにしています。

- `file` と `path` を取るエンドポイントには `--dir` が付きます（1ファイルずつ階層を写して送る）
- `path` に `?`・`#`・`%`・`\`・`..`・`//`・空白は書けません。パラメータ `__method` も使えません
  （確認の要る DELETE を別のメソッドに見せかけられるため）
- `version` は `0.4.0`・`v1.2.0-beta.1` の形で書きます。説明などに入れた制御文字（ESC など）は読み込むときに落とします

## コマンドの探し方

コマンド名はリファレンスのパスと1対1で対応します。

```
GET    /v7/sites/{site_id}/entries              mtb sites entries list
POST   /v7/sites/{site_id}/entries              mtb sites entries create
GET    /v7/sites/{site_id}/entries/{entry_id}   mtb sites entries get
PUT    /v7/sites/{site_id}/entries/{entry_id}   mtb sites entries update
DELETE /v7/sites/{site_id}/entries/{entry_id}   mtb sites entries delete
POST   /v7/assets/upload                       mtb assets upload
```

規則はこれだけです。

1. パスのリテラルなセグメントがグループ（キャメルケースはケバブケースに）
2. パスパラメータはコマンド名に現れない（フラグか位置引数で渡す）
3. 末尾が動詞（`upload` `export` `preview` `grant` など）ならそれが動詞
4. そうでなければ HTTP メソッドから `list` / `get` / `create` / `update` / `delete`

例外は7つだけで、`mtb llm` の「コマンド名とエンドポイントの対応」に全部載っています。

```bash
mtb sites entries --help          # ぶら下がっている操作
mtb sites entries list --help     # パラメータと公式リファレンスへのリンク
```

複数形のグループには単数形の別名があります（`mtb site entry list` も同じ）。

## 使い方

```bash
# 一覧（既定は10件。--limit と totalResults を見る）
mtb sites entries list --site-id 1 --search "キーワード" --limit 50

# 作成（status を省くと下書き）
mtb sites entries create --site-id 1 --entry '{"title":"タイトル","body":"本文","status":"Publish"}'

# 更新（渡したフィールドだけ書き換わる）
mtb sites entries update 1 42 --entry '{"title":"直したタイトル"}'

# 画像をアップロードして記事に添付
mtb assets upload --site-id 1 --file ./photo.jpg --path /2026
mtb sites entries update 1 42 --entry '{"assets":[{"id":"7"}]}'

# 再構築（静的公開のサイトはこれをしないと反映されない）
mtb publish entries --ids 42,43
```

パスパラメータはフラグでも位置引数でも渡せます（位置引数はパスの並び順）。

```bash
mtb sites entries get --site-id 1 --entry-id 42
mtb sites entries get 1 42          # 同じ
```

JSON はファイルや標準入力からも渡せます。送る前に構文検査します。

```bash
mtb sites entries create --site-id 1 --entry @entry.json
cat entry.json | mtb sites entries create --site-id 1 --entry -
```

### 共通フラグ

| フラグ | 用途 |
| --- | --- |
| `--dry-run` | 送らずに、送るはずだった内容を表示する |
| `-y, --yes` | 破壊的な操作（DELETE）の確認を省く |
| `--compact` | JSON を1行で出す |
| `--extract 項目` | 応答から1つの項目を生の値で取り出す（`jq -r` と同じ。`items.0.name` も辿れます） |
| `--set フラグ.項目=値` | リソース本体を項目ごとに組み立てる（値の `@ファイル名` でファイルから） |
| `--set-json` | `--set` と同じだが値を JSON として解釈する |
| `--lang ja\|en` | 表示言語（既定は環境変数から判定） |
| `--format raw` | 応答を無加工で出す |
| `--out FILE` | 応答をファイルに書き出す |
| `--all` | 全ページを取得して1つにまとめる（一覧コマンドのみ） |
| `--wait` | `restIds` が空になるまで呼び直す（`publish entries` などの再構築のみ） |
| `--verify-publish` | 保存できたかだけでなく、**静的ファイルを書き出せたか**まで MT のログで確かめる |
| `--dir DIR` | ディレクトリを丸ごと送る（アップロードのみ） |
| `--replace` | 送り先の同名アセットを消してから送る（アップロードのみ） |
| `--fields a,b` | 返す属性を絞る（**応答は既定で全属性。一覧では必ず使う**）。MT が未対応のエンドポイントでは手元で絞ります。1つも一致しなければ知らせます |
| `-v, --verbose` | 送受信の要約を標準エラーに出す |
| `--method-override` | PUT/DELETE を POST + `__method` で送る（前段が塞いでいるとき） |
| `--insecure` | TLS 証明書を検証しない（検証中サーバ向け） |
| `--audit-note 説明` | 何の作業かを `X-MTB-Audit-Note` ヘッダで送る（既定は `MTB_AUDIT_NOTE`） |

**DELETE は確認を挟みます。** 端末でない環境（CI・エージェント）では確認できないので、
`--yes` が無ければ実行せずにエラーになります。

**保存できたことと、サイトに出たことは別です。** MT は記事を保存すると同期で
再構築しますが、そこで失敗しても API は 200 を返します。しかも原因は、その記事とは
関係のないテンプレートのことがあります（アーカイブテンプレートが1つ壊れていると、
記事の個別アーカイブごと書き出されません）。手がかりは MT のログにしか残らないので、
**サイトに反映されたことまで確かめたいなら `--verify-publish` を付けてください**。
送信の前後でエラーログを見比べ、増えていればその内容を出して終了コード 8 で終わります。

```bash
mtb sites entries update 6 309 --entry '{"title":"…"}' --verify-publish
# => 保存はできましたが、静的ファイルの書き出しに失敗しています（MT のログに 1 件のエラー）。
#      Error during publishing: ... Cannot find template 'main_index'
```

**誰が何をしたかを、あとで見直せるようにしておけます。** mtb は `User-Agent: mtb/<版>` を
名乗り、`--audit-note`（または `MTB_AUDIT_NOTE`）の説明を `X-MTB-Audit-Note` ヘッダで
送ります（日本語は UTF-8 をパーセントエンコード）。サーバが監査ログを取っていれば
一緒に残ります（商用プラグイン MtbPro は Data API の全呼び出しを記録し、
`mtb audit-logs list --note …` で引けます）。取っていないサーバでは、ヘッダは無視されるだけです。

```bash
export MTB_AUDIT_NOTE="記事の移行（stg→本番）"
mtb sites entries create ...      # 以降の全リクエストに説明が付く
```

**サーバに監査ログが無くても、手元には残ります（`mtb history`）。** mtb は送った Data API の
呼び出しを1回1行の JSON Lines で手元に書きます。既定は書き込み（GET 以外）だけで、
`MTB_AUDIT_READS=1` なら読み取りも（`MTB_AUDIT_LOG=off` で残さない）。パスワード・トークン・セッションの
値は伏せ、2000 文字を超える値は切り詰めて元の長さと SHA-256 を添え、アップロードは
ファイル名・大きさ・SHA-256 だけを残します（MtbPro と同じ扱い）。書けなくてもコマンドは
止めません（警告を1回出すだけ）。`--dry-run` は送らないので残りません。

```bash
mtb history                                   # 新しい 50 件（新しいものが下）
mtb history --since 7d --writes --status error
mtb history --note "記事の移行" --format json  # 1行の項目: ts profile host apiVersion method path query params status ms note user error write run
mtb history path                              # 置き場
```

手元のログは**その端末の mtb が送ったもの**だけです。チーム全員の操作をサーバ側でまとめて
見るのは MtbPro（`mtb audit-logs`）の役目です。

#### 手元のログ（監査ログと動作ログ）

mtb は2種類のログを、設定と同じ場所（設定ディレクトリの `logs/`）に残します。
**ふだん見るものではなく**、「何を変えたか」「なぜ失敗したか」をあとで調べるためのものです。

| | 監査ログ `mtb history` | 動作ログ `mtb logs` |
| --- | --- | --- |
| 1行の単位 | Data API の呼び出し1回 | 出来事1つ（起動・接続先・送信の試み・送り直し・終了コード） |
| 既定 | 書き込みだけ | `info` 以上 |
| 止める | `MTB_AUDIT_LOG=off` | `MTB_LOG=off` |

```
~/.config/mtb/logs/            ← MTB_LOG_DIR で移せる
├── .gitignore                 中身は "*"（~/.config を git で管理していても混ざらない）
├── audit/2026-11-23.jsonl     UTC の日付ごと
├── audit/2026-11-21.jsonl.gz  2日以上前は gzip
└── run/2026-11-23.jsonl
```

- **両方の行に実行 ID（`run`）が入ります。** 監査ログの1行から、その実行で接続がどうだったか
  （送り直し・タイムアウト）を `mtb logs --run <ID>` で辿れます
- 送信の失敗は種類（`class`）を付けて残します: `dns` `tcp` `tls` `timeout` `http`
- **2日以上前のファイルは gzip で圧縮し、30日より前のものは消します。** 片付けは常駐せず、
  mtb を起動したときに1日1回だけ行います（日数はいまは変えられません）
- **mtb を同時に何本動かしても行は混ざりません。** 1行は1回の書き込みで足し、圧縮とは
  ファイルロック（flock）で分けます。ロックが取れなくても待ちすぎず、書くことを優先します
- 書けなくてもコマンドは止めません（警告を1回出すだけ）。シェル補完の呼び出しは残しません
- 動作ログのコマンドラインでは、秘密らしい名前のフラグの値、`--set`・`--form`・`--query`・`--path` の `key=value` で
  key が秘密らしいもの（`password`・`token`・`secret`・`api_key` など）の値、`mtb license set` の引数を伏せます。
  シェルの履歴には残るので、パスワードは `--password-stdin`、トークンは `mtb license set -` で渡してください

```bash
mtb logs                     # 直近24時間の警告とエラー
mtb logs --run 01JD...       # 1回の実行をすべて
mtb logs --level info --since 7d --format json
mtb logs path
```

**探す・絞る**は両方のコマンドで同じです。

| フラグ | 効き方 |
| --- | --- |
| `--grep <語>` | 1行の中身すべて（パス・パラメータの値・作業の説明・エラーの文）から、大文字小文字を区別せずに部分一致で探す。空白区切りや繰り返しはすべてを含むもの（AND） |
| `--profile <名前>` | history はそのプロファイルへの呼び出し、logs はそのプロファイルを使った実行を丸ごと |
| `--count` | 該当する件数だけを出す（`--limit` は効かない） |
| `--level all` | logs で全部の重さを出す（既定は warn 以上。`--run` を付けたら all） |

```bash
mtb history --grep "春のキャンペーン" --profile prod
mtb logs --profile prod --grep timeout --since 7d --count
```

`--format json` はファイルの1行と同じキーのオブジェクトの配列です。読むほうは
`MTB_LOG=off` / `MTB_AUDIT_LOG=off` でも止まりません（止まるのは書くほうだけ）。

日本語はそのまま読める形で出ます。MT は `\uXXXX` にエスケープした JSON を
返しますが、mtb が戻しています（バイト列そのものが要るときは `--format raw`）。

### 終了コード

| コード | 意味 |
| --- | --- |
| 0 | 成功 |
| 1 | 分類できないエラー |
| 2 | 未認証・認証切れ（401）、または保存した認証情報の発行元がいまの接続先と違う — **送信していない** |
| 3 | 権限不足（403）— リトライしても直らない |
| 4 | 対象が無い（404） |
| 5 | 呼び出し方の誤り（接続先の版に無い操作・ファイルの `MTB_BASE_URL` とプロファイルの食い違いを含む） — **送信していない** |
| 6 | 接続できない・時間切れ — リトライの余地あり |
| 7 | サーバ側のエラー（5xx） |
| 8 | 保存はできたが書き出せなかった（`--verify-publish` / `--wait` のときだけ） |
| 9 | 有料の拡張（mtb-pro など）のライセンスが無い・切れた・延長できない・mtb が古い — **送信していない**（文が示す `mtb license activate` か `mtb upgrade`） |

### 定義に無いエンドポイント

埋め込んでいる定義は取り込み時点の v7 です。プラグインが足したものや MT 側の
新しい追加は生のリクエストで叩けます。

```bash
mtb endpoints list                       # そのサーバが実際に持つ一覧
mtb api GET /sites/1/entries --query limit=5
mtb api POST /sites/1/entries --form 'entry={"title":"x"}'
```

## AIエージェントから使う

`mtb llm` でAIエージェント向けの詳細リファレンスを出力します。認証・接続先の
切り替え・コマンド名の決まり方・代表的なワークフロー・失敗モードまでを網羅し、
コマンドカタログはコマンド定義から生成されるので実装と乖離しません。
バイナリに埋め込まれているのでオフラインでも動きます。

```bash
mtb llm                         # Markdown
mtb llm --toc                   # 章の目次（見出し・行・行数）
mtb llm --section 失敗モード     # 見出しにこの語を含む章だけ（繰り返せる）
mtb llm --format json           # 章ごとのJSON配列
mtb --llm                       # 非推奨エイリアス。どの位置でも動作
```

リファレンスは千行を超えるので、エージェントは頭だけ読んで終えがちです。後ろにある
「失敗モード」が読まれず、書いてある罠を踏み直すことがありました。`--toc` と `--section` で
要る章を丸ごと読ませてください。

**送る前の取り違えの警告。** リソース本体（`--page` `--entry` `--content-data` `--content-field`
`--template` `--templatemap` `--role`）に、MT が黙って受け付けてしまう取り違えがあると、
送る前に標準エラーへ「警告:」を出します（送信は止めません）。ページの本文を `text` で送る、
ページの更新で `folder` を送らない、コンテンツデータに `identifier`、フィールドの `options` に真偽値、
テンプレートの `contentType` を文字列で、マッピングの出力パスを `filePath` で、ロールの権限名を
`content_type:<UUID>-…` の形で、の7つです。

Claude Code ではプラグインを導入すると6つのスキルが使えます。

| スキル | 役割 |
| --- | --- |
| `/mtb-install` | `mtb` を PATH に用意する |
| `/mtb-usage` | CLI で MT を読み書きする手順 |
| `/mtb-theme` | テーマを Git のファイルとして開発し、適用してサイトを起こす |
| `/mtb-migrate` | ある MT から別の MT へ、器を同期する。差分の検出から適用・確認まで |
| `/mt-cms-design` | 要件からサイトを設計して組み立てる。オブジェクトの選び分け・権限・アーカイブ |
| `/mt-template-tags` | テンプレートを書く。**全614タグと48グローバルモディファイア**の参照を同梱 |

後ろ2つが「MT で CMS を作る専門家」の中身です。タグの仕様は SKILL.md に
書かず `references/` に置いてあり、必要なものだけを開く形にしています。

```
/plugin marketplace add ideamans/mtb-extensions
/plugin install mtb@mtbcli
/plugin install mtb-pro@mtbcli   # mtb Pro を使うとき
```

マーケットプレイス `mtbcli` は mtb の公式の入手先（拡張のカタログと同じ `ideamans/mtb-extensions`）です。
これまでの `mtb@ideamans-plugins`（`ideamans/claude-public-plugins`）にも当面は載せたままにしています。

同じスキルは Codex・OpenCode・Antigravity・Gemini CLI・GitHub Copilot・Cursor など、Agent Skills に対応した AI ツールでも使えます。
作業フォルダ（Git のリポジトリ）の中で実行します。`--agent` は `codex`・`opencode`・`antigravity-cli`・`gemini-cli`・`github-copilot`・`cursor` など。

```bash
gh skill install ideamans/mtb --all --agent codex
```

## 開発

```bash
make check      # go generate → gofmt → vet → build → test → git diff
```

構成は外部依存をすべてインタフェース越しにしてあります。

| パッケージ | 役割 | 差し替えるもの |
| --- | --- | --- |
| `internal/spec` | 絞り込み済みの API 定義（埋め込み） | — |
| `internal/gen-spec` | 公式 OpenAPI → `spec.json`。**コマンド名の決定はここだけ** | — |
| `internal/config` | プロファイルと認証情報 | `Storage` / `Environ` |
| `internal/api` | HTTP クライアントと認証 | `Doer` / `TokenStore` / `Now` |
| `internal/prompt` | 対話入力 | `Prompter` |
| `internal/cmd` | コマンドツリー | `Env`（上記すべて＋入出力＋ファイル） |

テストは実ファイル・実ネットワーク・実端末に一切触れません。

### Six Apart の資料の扱い

**このリポジトリは Six Apart の文章を持ちません。** Data API の公式定義
（movabletype/mt-docs-data-api-reference）にも movabletype.jp のマニュアルにも
再配布の許諾が無いためです。持つのは事実（パス・パラメータ・型・タグ名・属性の書き方）
と自前で書いた要約だけで、説明は公式のページへのリンクにしています。

| | 持つもの | 説明の置き場 |
| --- | --- | --- |
| Data API の定義（`internal/spec/spec.json`） | パス・メソッド・パラメータ・型・選択肢・題名 | `--help` から公式リファレンスへ |
| テンプレートタグ（`internal/mtdocs/`） | タグ名・種類・属性の書き方＋自前の要約（`summaries.json`） | 参照ファイルからマニュアルの各ページへ |

### 資料の更新（新しい MT に追随する）

配布スキルのテンプレートタグ資料も生成物です。

```bash
go run ./internal/gen-skilldocs -fetch    # movabletype.jp から事実だけを取り直す（数分）
go generate ./...
go test ./...                             # 新しいタグの要約が無ければ落ちる → summaries.json に書く
```

### API定義の更新

```bash
# internal/gen-spec/main.go の sourceCommit を新しいコミットに書き換えてから
make spec                                   # 公式定義を取って spec.json とカタログを作り直す
go test ./...
git diff --stat internal/spec/spec.json     # コマンドが増減していないか見る
```

v7 の定義からコマンドを作り、v1〜v6 の定義（同じコミット）で各操作の
`since`（使える最初の版）を付けます。手元のファイルで流すなら
`-in v7.json -older <v1.json〜v6.json のあるディレクトリ>`。

公式定義はリポジトリに置かず、固定したコミットから取ってきます（キャッシュは
利用者のキャッシュディレクトリ）。`make check` はネットワークを使わないので、
spec.json の作り直しは `make spec` を別に流します。

`internal/gen-spec` は名前が衝突したら黙って畳まずに失敗します。落ちたら
overrides の表に理由つきで名前を足してください。

## 変更履歴

版ごとの変更は [CHANGELOG.md](CHANGELOG.md)。GitHub Releases のリリースノートも同じ内容です。

## ライセンス

MIT
