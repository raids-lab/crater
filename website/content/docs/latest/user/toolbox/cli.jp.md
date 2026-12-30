---
title: Crater CLI ガイド
description: Crater CLI のインストール、API 互換性、JSON・終了コード仕様、外部エージェント向け Skills、CPU/GPU ジョブ投入と exec/SSH 接続を説明します。
audience: user
keywords:
  - Crater CLI
  - crater job
  - crater file
  - crater auth
  - crater skills
  - job exec
  - job ssh
related:
  - ../quick-start/job-configuration.md
  - ../quick-start/user-account.mdx
  - ./ssh/ssh-func.md
---

Crater CLI（`@raids-lab/crater-cli`）は、ターミナルからプラットフォームへのログイン、スケジュールアカウント切り替え、ジョブ投入と調査、リモートファイル操作、実行中コンテナへの接続を行う CLI ツールです。完全なコマンド仕様は [`cli/docs/COMMANDS.md`](https://github.com/raids-lab/crater/blob/main/cli/docs/COMMANDS.md) を参照してください。

## インストールとプラットフォームパッケージ

`@raids-lab/crater-cli` は `os` / `cpu` 制約付きのオプショナル依存パッケージ（`@raids-lab/crater-cli-{linux,darwin,win32}-{x64,arm64}`）を通じてネイティブバイナリを導入し、`crater` コマンドを提供します。インストール時に `--no-optional` や `--omit=optional` を指定しないでください。Windows サポートは現在実験的です。

```bash
# npm の latest タグ（現在は 1.4.5）をインストール
npm install -g @raids-lab/crater-cli

# リリース済みクラスタに合わせてバージョンを固定する例：
npm install -g @raids-lab/crater-cli@1.4.5
```

`main` ブランチの未リリース機能（`crater user fields` や `crater job queue` 等）を使う場合は、`cli/` ディレクトリから開発版バイナリをビルドしてください。

## 製品バージョン・API バージョン・互換性診断

`crater` は**製品バージョン**と **API 契約バージョン**を区別します。

* **製品バージョン**：`crater --version` または `crater version --json` で表示されます（リリース版は `1.4.5` 等の SemVer、ソース開発ビルドは `dev`）。
* **API バージョン**：CLI とバックエンド間の契約を表す整数値であり、URL の `/api/v1` とは独立しています。`main` ブランチのバージョンは次のとおりです。
  * **CLI**：API バージョン `14`、最小対応バックエンド API `14`。
  * **バックエンド**：API バージョン `14`、最小対応 CLI API `14`。

LDAP が学籍番号・職員番号で既存のアカウントを照合すると、Crater のユーザー名がログイン名と異なる場合があります。CLI v13 はログイン名を、v14 はバックエンドが返したユーザー名を保存します。そのため、CLI v13 で v14 バックエンドに接続すると、`crater compatibility` は CLI が古いと報告します。

通常コマンドは診断用に `User-Agent` と `X-Crater-API-Version` ヘッダーを送るのみで、自動ハンドシェイクや全体ブロックは**行いません**。互換性を確認する場合は明示的に `crater compatibility` を実行してください（ログイン不要、未ログイン時は `--platform <URL>` を指定）。

```bash
crater version --json
crater auth login --platform https://crater.example.com --mode ldap
crater compatibility
crater compatibility --platform https://crater.example.com --json
```

* 互換性がある場合は終了コード `0` を返します。どちらかが最小要件を下回る場合、または古いバックエンドで `/api/cli/compatibility` が 404 を返す場合は `api_error`（`ERR_API_VERSION_MISMATCH`）となり、**終了コード `4`** で終了します。アクティブ認証がなく `--platform` も未指定の場合は `usage_error`（終了コード `2`）です。
* 非互換と判定されても、契約変更に依存しないコマンドは引き続き実行可能で、新しい契約に依存するコマンド（例：API 14 の `crater auth login --mode browser` や API 13 の承認申請一覧ソートなど）のみ失敗または制約を受けます。

## ログイン状態・アカウントコンテキスト・自動化仕様

### ブラウザーのないサーバーでの CLI ログイン

シングルサインオンでは、例の URL をクラスターの HTTPS アドレスに置き換えてください。サーバーにブラウザーがなくても別の端末で承認できます。

```bash
crater auth login --platform https://crater.example.edu --mode browser
```

QR コードを読み取るか、端末に表示されたリンクを開きます。ログイン後、アカウントと端末のコードを照合し、5 分以内に承認してください。読み取るだけでは承認されません。自分が開始した要求だけを承認してください。

### 認証とアカウント切り替え

* **ログイン情報（`auth`）**：`(platform_url, username, method)` の組でローカルの `state.json`（権限 `0600`）に保存されます（`method` は`ldap`（既定）、`normal` または `browser`）。`crater auth ls --json` は `token` と `refresh_token` を出力に含めません。アクセストークン期限切れ時は `refresh_token` で自動更新します。パスワード、トークン、`state.json` をチャットや平文のシェル履歴に残さないでください。
* **アカウントコンテキスト（`account`）**：スケジューリングキューと課金帰属を決定します。`crater account use NAME` には `crater account ls` が返す正確な `name` を指定してください（ニックネームや数値 ID は不可）。

```bash
crater account ls
crater account current --json
crater account use NAME
```

### JSON 出力・ストリーム・終了コード

* **`--json`**：`--no-interactive` を強制し、`--` より前の任意の位置に指定できます。成功時は整形済み JSON（`{"status":"OK","data":{...}}`）を `stdout` に、エラー時は構造化 JSON（`{"category":"...","code":"...","message":"...","context":{...}}`）を `stderr` に出力します。
* **終了コード**：`0` 成功、`1` 非構造化エラー、`2` `usage_error`（引数不正やローカル `ERR_NOT_FOUND`）、`3` `cancelled`（構造化されたユーザーキャンセル）、`4` `api_error`（HTTP 4xx/5xx、通信エラー、`compatibility` 不一致、`job exec` のリモート非ゼロ終了 `ERR_REMOTE_COMMAND_FAILED`）、`5` `system_error`（ローカル設定・I/O、JSON エンコード、`job exec` 16 MiB 超、OpenSSH 非ゼロ終了）。

## 外部エージェントと CLI Skills

Claude Code や Codex などの外部 AI エージェントと連携する場合は、同梱の [Crater CLI Skills](https://github.com/raids-lab/crater/tree/main/cli/skills) の導入を推奨します。

```bash
npx skills add https://github.com/raids-lab/crater/tree/main/cli -l
npx skills add https://github.com/raids-lab/crater/tree/main/cli -g --all
```

`cli/skills/` に定義された主な運用ルール：

* 実行前に `crater-cli-shared` を参照し、スクリプト・エージェント連携では `--json --no-interactive` を付与して `stdout` の `data.*` と `stderr` の `category` / `code` / `context` を解析します。
* ページネーション付き一覧はデフォルト `1` ページ目・`15` 件を返します。`data.pagination.total` で次ページ有無を確認し、全件が必要な場合のみ `--all-pages` を使用します。
* `crater-cli-auth` ではプラットフォーム/ユーザー切替（`auth switch`）とアカウント切替（`account use`）を区別します。変更操作前はユーザー確認を行い、`--yes` を無断付与しません。
* `crater-cli-job` は `crater job queue --mine --json`、`crater job get JOB --json`、`crater job events JOB --json` で待機・実行状態を診断します。管理者コマンドは `crater admin ...` 配下に置かれます。

## 主なコマンドとジョブ投入例

| 用途 | 主なコマンド | 備考 |
| --- | --- | --- |
| キュー・ジョブ確認 | `crater job queue --mine`、`crater job get JOB`、`crater job pods JOB`、`crater job events JOB`、`crater job logs JOB` | `JOB` は `crater job ls` のプラットフォームジョブ名 |
| 単体・対話ジョブ投入 | `crater job create custom`、`crater job create jupyter\|webide` | フラグ指定または `--file <json>` に対応 |
| 分散ジョブ投入 | `crater job create pytorch --file <json>`、`crater job create tensorflow --file <json>` | `--file` はバックエンド要求 JSON を指定（Web テンプレート形式は不可） |
| リモートファイル操作 | `crater file ls [remote-path]`、`crater file mkdir <remote-path>`、`crater file upload <local-file> <remote-path>`、`crater file download <remote-file> [local-path]` | 論理ルートは `user`、`public`、`account`。`upload` は親ディレクトリを自動作成しません |
| モデル・データセット取得 | `crater download create`、`crater download model <NAME>`、`crater download dataset <NAME>`、`crater download ls`、`crater download logs <ID>` | ダウンロードはプラットフォーム側で実行 |
| イメージ・資源・申請 | `crater image ls --available`、`crater resource ls --with-vendor-domain`、`crater order ls`、`crater template ls` | `crater user fields` で有効なユーザー項目を取得 |

### CPU / GPU カスタムジョブの例

スクリプトをアップロードして単体学習ジョブを投入する例です（`IMAGE` は利用可能なイメージへ置き換え、CLI と Web の既定値差は[ジョブ設定リファレンス](../quick-start/job-configuration.md)を参照してください）。`crater file upload` 前に親ディレクトリを作成します。

```bash
crater file ls user
crater file mkdir user/project
crater file upload ./train.py user/project/train.py

# CPU ジョブの例
crater job create custom \
  --name cpu-training \
  --image IMAGE \
  --cpu 2 \
  --memory 4Gi \
  --volume user/project:/workspace \
  --working-dir /workspace \
  --shell sh \
  --command 'python train.py --output-dir /workspace/output'
```

GPU やアクセラレータを使う場合は、まずクラスタの資源名とノード空き状況を確認し、例中の `GPU_RESOURCE_NAME` を `crater resource ls` が返す `name` 列の値に置き換えて指定します（`--gpu-resource` の既定値は `nvidia.com/gpu`）：

```bash
crater resource ls --with-vendor-domain
crater node ls --gpu nvidia --gpu-available

crater job create custom \
  --name gpu-training \
  --image IMAGE \
  --cpu 4 \
  --memory 16Gi \
  --gpu 1 \
  --gpu-resource GPU_RESOURCE_NAME \
  --volume user/project:/workspace \
  --working-dir /workspace \
  --shell sh \
  --command 'python train.py --output-dir /workspace/output'
```

投入後はプラットフォームジョブ名で状態とログを確認します。

```bash
crater job ls
crater job logs JOB
```

## 実行中ジョブへの接続（`exec` と `ssh`）

`job exec` は WebSocket 経由でコンテナへ接続し、CPU アーキテクチャ、アクセラレータ種別、ローカル `kubectl` やコンテナ内 `sshd` に依存しません（一般ユーザーは API v7、管理者 `crater admin job exec JOB` は API v10 が必要）。

```bash
# 対話型ログインシェルを開く（TTY 自動割り当て）
crater job exec JOB

# 非対話コマンドやパイプ実行（コマンドは -- の後ろに配置）
crater job exec JOB -- python -V
crater job exec JOB --pod POD -c CONTAINER -- uname -m
cat script.sh | crater job exec JOB -i -- sh
crater job exec JOB --json --no-interactive -- python -V
crater job exec JOB --env-mode container -- env
```

* `--env-mode` の既定は `user`（ログインシェル環境を最大 10 秒 / 1 MiB まで取得）で、起動処理が詰まる場合は `--env-mode container` を指定できます。
* `job exec` は `NB_USER` またはコンテナの現在ユーザーを使用し、WebIDE/Jupyter とは別プロセスを起動します。Conda 環境は `conda run -n myenv python ...` のように明示指定してください。
* ローカル SSH を使う場合は [SSH 接続ガイド](./ssh/ssh-func.md) に沿って設定したうえで `crater job ssh JOB` または `crater job ssh JOB --connect [--identity-file FILE] [--user USER]` を実行します。SSH は管理者アクセスにも対応し、`job exec` はアクティブアカウント内の自身のジョブのみ対象です（管理者は `crater admin job exec JOB` を使用）。
