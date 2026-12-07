---
title: Crater CLI ガイド
description: Crater CLI のインストール、ログイン、ジョブ投入と確認、リモートファイル操作、シェルおよび SSH 接続を説明します。
audience: user
keywords:
  - Crater CLI
  - crater job
  - crater file
  - crater auth
  - job exec
  - job ssh
related:
  - ../quick-start/job-configuration.md
  - ../quick-start/user-account.mdx
  - ./ssh/ssh-func.md
---

Crater CLI（`@raids-lab/crater-cli`）は、ターミナルからプラットフォームへのログイン、スケジュールアカウントの切り替え、ジョブ投入・調査、リモートファイル操作、実行中コンテナへの接続を行うためのコマンドラインツールです。完全なコマンド仕様とフラグ一覧は [`cli/docs/COMMANDS.md`](https://github.com/raids-lab/crater/blob/main/cli/docs/COMMANDS.md) を参照してください。

## インストール・ログイン・環境確認

```bash
npm install -g @raids-lab/crater-cli
crater version
crater auth login --platform https://crater.example.com --mode normal
crater compatibility
```

`--username` / `--password` を省略した場合、`crater auth login` は対話式プロンプトで認証情報を入力します（`normal` または `ldap` を指定可能）。現在のアカウント確認・切り替え、クラスタ状況の確認は以下を実行します。

```bash
crater account ls
crater account current
crater account use NAME
crater job ls
crater job queue --mine
crater node ls
crater resource ls
```

`crater account use NAME` にはニックネームや数値 ID ではなく、`crater account ls` が返す正確な `name` を指定してください。一般ユーザー向けコマンドは各リソース配下（`crater job ...`、`crater image ...` 等）にあり、管理者向けコマンドは `--admin` フラグではなく `crater admin ...` にまとめられています。

## 主なタスク別コマンド

| 用途 | 主なコマンド | 補足 |
| --- | --- | --- |
| ジョブ詳細・ログ確認 | `crater job get JOB`、`crater job pods JOB`、`crater job events JOB`、`crater job logs JOB` | `JOB` は `crater job ls` で確認するプラットフォーム上のジョブ名 |
| 単一ノード・対話ジョブ投入 | `crater job create custom`、`crater job create jupyter\|webide` | 主要フラグまたは `--file <json>` を指定可能 |
| 分散ジョブ投入 | `crater job create pytorch --file <json>`、`crater job create tensorflow --file <json>` | `--file` は Web UI テンプレートではなく**バックエンド要求 JSON** を受け付ける |
| リモートファイル操作 | `crater file ls [remote-path]`、`crater file upload <local-file> <remote-path>`、`crater file download <remote-file> [local-path]` | 論理ルートは `user`、`public`、`account` のみ |
| モデル・データセット取得 | `crater download create`、`crater download model <NAME>`、`crater download dataset <NAME>`、`crater download ls`、`crater download logs <ID>` | ダウンロードはローカルではなくプラットフォーム側で実行 |
| イメージ・ビルド確認 | `crater image ls`、`crater image build ls` | `crater image ls --available` でジョブに選択可能なイメージを表示 |
| 申請・テンプレート確認 | `crater order ls`、`crater order get <ID>`、`crater template ls`、`crater template get <ID>` | 承認申請と保存済みテンプレートを参照 |

### カスタム学習ジョブの投入と追跡

スクリプトをアップロードして単一ノード学習ジョブを投入する例です（利用可能なイメージと既存のリモートパスに置き換えてください。CLI と Web のデフォルト差は[ジョブ設定リファレンス](../quick-start/job-configuration.md)を参照）。

```bash
crater file ls user
crater file upload ./train.py user/project/train.py
crater job create custom \
  --name training \
  --image IMAGE \
  --cpu 2 \
  --memory 4Gi \
  --volume user/project:/workspace \
  --working-dir /workspace \
  --shell sh \
  --command 'python train.py --output-dir /workspace/output'
```

作成結果に返されたプラットフォーム上のジョブ名を使って状態とログを確認します。

```bash
crater job ls
crater job logs JOB
```

分散ジョブ（`crater job create pytorch --file <json>`、`crater job create tensorflow --file <json>`）では、Web UI からエクスポートした `{version, type, data}` テンプレートではなく、バックエンドの DTO 契約に準拠した JSON ファイルを渡してください。

---

Crater CLI にログイン後、`crater job ls` でプラットフォーム上のジョブ名を確認し、実行中の自分のジョブに接続します。以下のコマンド内の `JOB` はそのジョブ名に置き換えてください。CPU 専用ノード、国産アクセラレータ、その他サポート対象ノードで利用でき、`job exec` には対応するバックエンド（API v7）が必要です。ローカルの kubectl、kubeconfig、コンテナ内 SSH サービスは不要です。

## ユーザーシェルに入る

ローカル端末で実行します：

```bash
crater job exec JOB
```

CLI は入力の転送、端末の割り当て、端末サイズの同期を自動で行い、タスクユーザーの HOME で対話型ログインシェルを起動します。終了するとローカル端末が復元されます。複数 Pod または複数コンテナのジョブでは `--pod POD` や `--container CONTAINER` で対象を指定します。候補は `crater job pods JOB` で確認できます。

## コマンドとスクリプトを実行する

```bash
crater job exec JOB -- python -V
crater job exec JOB --pod POD -c CONTAINER -- uname -m
cat script.sh | crater job exec JOB -i -- sh
crater job exec JOB -it -- python
crater job exec JOB --json --no-interactive -- python -V
```

コマンドと引数は `--` の後ろに指定し、引数の境界はそのまま維持されます。パイプ、変数展開、リダイレクトを使う場合は `-- sh -c '...'` を明示してください。`-i` は標準入力を転送し、`-t` は端末を割り当てます（`-t` は `-i` とローカル側の TTY 入出力が必須で、`--json` および `--no-interactive` と併用できません）。

通常モードでは stdout と stderr を個別にストリーム出力し、TTY モードでは両方を統合します。`--json` 成功時の結果は `data.exec`（対象情報、`stdout`、`stderr`、`exit_code`）に格納され、出力合計の上限は 16 MiB です。大きな出力やバイナリは通常モードでリダイレクトしてください。リモートコマンドが 0 以外で終了すると CLI は終了コード 4 を返し、リモート側の終了コードはエラーの `context.exit_code` に記録されます。

## ユーザー環境

Exec はコンテナの `NB_USER` を優先し、未設定の場合は現在のコンテナユーザーを使用します。HOME とシェルはコンテナのユーザー情報から取得され、起動設定は選択されたシェルの規則に従って読み込まれます。

Exec はコンテナ環境とタスクユーザーのシェル設定を使用します。必要な環境変数はコンテナ環境またはシェル起動ファイルで設定してください。通常コマンドはアクセス可能であればコンテナの作業ディレクトリを維持し、不可の場合は HOME へ戻ります。対話型シェルは HOME から開始します。

非 TTY コマンドは既定でユーザーのログインシェルからエクスポートされた環境を事前取得し（最大 10 秒・1 MiB）、起動時の出力を破棄したうえで元の引数を実行します。シェル設定がブロックする場合やコンテナ環境のみが必要な場合は次を実行してください：

```bash
crater job exec JOB --env-mode container -- env
```

このモードでもタスクユーザーと HOME は維持されます。エイリアスやシェル関数を使う場合は明示的に該当シェルを呼び出してください。プラットフォーム起動スクリプトをバイパスするカスタムイメージでは、イメージまたは起動時にタスクユーザーを用意し、`/bin/sh`、`env -0`、dd/wc 等の基本ツールおよびユーザー切り替え用の runuser / sudo / su を備えておく必要があります。

## WebIDE と Jupyter ジョブ

`job exec` は同一コンテナ内で新しいプロセスを起動するため、WebIDE、Jupyter サービスおよび既存の Notebook は継続稼働します。タスクユーザー環境を使用し、WebIDE で選択中の Python インタープリタや Notebook カーネルには接続しません。特定の Conda 環境やインタープリタを使う場合は明示的に指定してください：

```bash
crater job exec JOB -- conda run -n myenv python script.py
crater job exec JOB -- /opt/conda/envs/myenv/bin/python script.py
```

## プラットフォーム管理者としてジョブに入る

プラットフォーム管理者は `crater admin job ls` でジョブ名を確認し、`crater admin job exec JOB` で対話型シェルを、または `crater admin job exec JOB -- COMMAND` でコマンドを実行できます。現在のログイン情報を使用し、`job exec` と同じ対象指定・出力オプションに対応します（バックエンド API v10 が必要です）。

## ローカル SSH を使用する

あらかじめ [SSH 接続ガイド](./ssh/ssh-func.md) に従ってコンテナ側の SSH サービスと公開鍵を設定したうえで実行します：

```bash
crater job ssh JOB
crater job ssh JOB --connect
crater job ssh JOB --connect --identity-file ~/.ssh/id_ed25519
crater job ssh JOB --connect --user USER
```

`job ssh` は接続アドレスを出力します。`--connect` を指定するとローカルの OpenSSH が既存の設定とホスト鍵検証に従って接続します。既定では現在のプラットフォームログインユーザー名が使われ、異なるコンテナアカウントを使う場合は `--user`、秘密鍵を指定する場合は `--identity-file` を指定します。対話接続にはローカル端末が必要です。

イメージが SSH パスワード認証を許可しており、利用可能な鍵もコンテナパスワードもない場合は、まず `crater job exec JOB` でコンテナに入り、`sudo passwd "$(id -un)"`（root の場合は `passwd`）でパスワードを設定してください。Exec 自体はコンテナパスワード不要ですが、パスワード設定には root または sudo が必要です。このパスワードはコンテナユーザー専用であり、プラットフォームの LDAP パスワードとは独立しています。その後、必要に応じて `--user` を指定して `crater job ssh JOB --connect` でログインします。

SSH はプラットフォーム管理者のアクセス権を保持しますが、一般ユーザーは現在のアカウントにおける自身のジョブに限定されます（`job exec` も同様に現在のアカウントでの所有が必要です）。SSH は Pod に sidecar が注入されていてもジョブのメインコンテナを自動選択します。
