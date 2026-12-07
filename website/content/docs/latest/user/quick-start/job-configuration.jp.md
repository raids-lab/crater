---
title: ジョブ設定リファレンス
description: Crater ジョブのリソース、イメージ、ノード制御、アカウント、環境変数、起動コマンド、ストレージマウント、ポート転送の設定を説明します。
audience: user
keywords:
  - Crater
  - ジョブ設定
  - リソース
  - ストレージマウント
  - 環境変数
  - ノード選択
  - ポート転送
related:
  - ./interactive.md
  - ./batchprocess.md
  - ./pytorch-ddp.md
  - ./tensorflow-ps.md
  - ./job-lifecycle.md
  - ../toolbox/tensorboard-panels.md
  - ../toolbox/external-access/ingress-rule.md
---

このページでは、Crater のジョブ作成フォームおよび CLI コマンドで共通して使用する設定項目を説明します。CLI の操作方法は [Crater CLI ガイド](../toolbox/cli.md) を参照してください。

## リソースとレプリカ数

各リソース設定は **1 Pod あたり**の要求量です。分散ジョブではロールごとの `replicas` に `1` 以上の整数を指定します（デフォルト `1`）。単一ノードやインタラクティブジョブでは実質的に `1` です。

| 項目 | Web の初期値と仕様 | CLI の仕様 | 補足 |
| --- | --- | --- | --- |
| CPU | 初期値 `1` コア、`0` 以上の整数 | 小数指定が可能（例: `0.5`、`2`） | `0` を指定しても無制限にはなりません |
| メモリ | 初期値 `2` GiB、`0` 以上の整数 | Kubernetes 形式（例: `4Gi`） | `0` を指定しても無制限にはなりません |
| GPU 数 | 初期値 `0`（無効） | `0` 以上の整数（初期値 `0`） | `0` より大きい場合は公開済みの GPU リソースを選択 |
| vGPU | 初期設定はオフ | 対応環境ではリクエストで指定 | 数量と単位は導入済みデバイスプラグインの拡張リソースに依存し、固定の共通比率やメモリ単位はありません |
| RDMA | 初期設定はオフ | `--file` のリソース要求で指定 | 有効時は 1 Pod あたり選択したネットワークリソースを `1` つ要求 |

- **GPU リソース名**: 利用可能なリソース名はクラスタにより異なります。Web の選択肢または `crater resource ls` で確認してください（すべての環境で `nvidia.com/a100` 等が提供されるわけではありません）。
- **Web フォームの RDMA / vGPU 条件**: GPU モデルを選択し `gpu.count > 0` の場合のみ、変換処理に RDMA や vGPU が含まれます。RDMA を選択しても学習用の NCCL 設定は自動構成されません。ノードのハードウェア、デバイスプラグイン、イメージ内ライブラリの整合が必要です。
- **合計リソース計算例**: `master`（1 レプリカ × 2 CPU / 4 GiB / 1 GPU）と `worker`（2 レプリカ × 4 CPU / 8 GiB / 1 GPU）の合計は `10 CPU / 20 GiB / 3 GPU` です。

## コンテナイメージ

イメージリンクは必須です。イメージに対応するアーキテクチャを選択するとスケジューリング対象が制約されます。再現性のため、固定タグまたは digest の指定を推奨します。

## ターゲットノード制御

ノード制御は初期状態でオフです。有効にすると、許可（include）または除外（exclude）リストが `kubernetes.io/hostname` の必須アフィニティ（`In` / `NotIn`）に変換されます。有効化時にリストを空にはできません。

リソース、GPU、イメージアーキテクチャ、アカウントクォータの制約は引き続き適用されます。アドミッション検査（配置可能性チェック）の失敗、単一ジョブ要求量がユーザーのキュー上限を超える場合、またはストレージクォータ検査に失敗した場合、システムは**ジョブの作成を即座に拒否**し、`Pending` ジョブは作成されません。提出前チェックを通過したジョブはキューに入り、クラスタ容量や一致するノードが一時的に不足している場合に `Pending` 状態となります。スケジューリングと状態遷移の詳細は[ジョブライフサイクル](./job-lifecycle.md)を参照してください。トラブルシュート時は `crater job ls`、`crater job queue --mine`、`crater job events JOB` を確認し、続いてイメージや Pod ログを確認してください。

## アカウント

Crater の**アカウント（Account）**はログインユーザー名ではなく、スケジューリングキューおよび課金管理の単位です（[ユーザーとアカウント](./user-account.mdx)参照）。投入前に現在のアカウント、上限、利用可能リソースを確認してください。

## 環境変数と TensorBoard ログディレクトリ

- **環境変数（`envs`）**: Web フォームでは名前と値の両方が空でない必要があります（初期値 `[]`）。分散ジョブでは全ロールに共有されます。
- **変数展開と定義順**: `envs` は Pod コンテナの `env` リストに書き込まれます。Kubernetes の `env[].value` では、同じ `env` リストで**先に定義された変数**を `$(VAR_NAME)` で参照できます（順序が影響します）。一方、`$VAR_NAME` はコンテナ内シェル実行時に展開されます。例えば、先に `TRAIN_ROOT=/workspace` を定義し、その後ろに `OUTPUT_DIR=$(TRAIN_ROOT)/output` を定義すると `OUTPUT_DIR` は `/workspace/output` に展開されます。共有テンプレートに認証情報を含めないでください。
- **システム予約変数**: バックエンドの `GenerateEnvs` はユーザー指定の `envs` の**後ろに** `NB_USER`、`NB_GID`、`NB_UID` を追加するため、前方に書いた環境変数で `$(NB_USER)` を参照することはできません。PyTorch プラグインは `MASTER_ADDR`、`MASTER_PORT`、`RANK`、`WORLD_SIZE` を設定します。これらの予約変数を上書きしないでください。
- **TensorBoardLogDir**: Web フォームの `tensorboardLogDir` 欄には絶対パスまたは空文字を指定します。空のまま提出すると、フロントエンドが既定パスを生成して `envs` の `TENSORBOARD_LOGDIR` に設定します（WebIDE は `/home/<ユーザー名>/workspace/tensorboard-runs/__CRATER_JOB_NAME__`、Jupyter / カスタム / PyTorch DDP / TensorFlow PS は `/home/<ユーザー名>/tensorboard-runs/__CRATER_JOB_NAME__`）。バックエンドは `__CRATER_JOB_NAME__` を一意なジョブ名に置換するだけで、**相対パスは解決しません**。CLI や API には独立した `tensorboardLogDir` フィールドがなく、`envs` で `TENSORBOARD_LOGDIR` を指定します。学習プログラムは実際に event ファイルを出力する必要があり、マウントを変更した場合は永続マウント先にあるか確認してください。詳細は [TensorBoard パネル](../toolbox/tensorboard-panels.md) を参照してください。

## Shell・起動コマンド・作業ディレクトリ

| 作成方法 | 初期 `shell` | 初期 `workingDir` | 初期 `command` |
| --- | --- | --- | --- |
| Web カスタム（単一ノード） | `/crater-start.sh` | `/home/<ユーザー名>` | 空（イメージの起動コマンドを維持） |
| CLI `crater job create custom` | `sh` | `/workspace` | 空（イメージの既定コマンドを維持） |
| Web 分散（PyTorch / TensorFlow） | 未設定（コマンド指定時は `sh`） | 未設定 | 未設定 |

Web カスタムフォームの **Shell** 選択項目と送信値・実行ユーザーの対応は以下のとおりです。

| UI 表示名 | 送信値（`shell`） | 実行ユーザー | 動作 |
| --- | --- | --- | --- |
| `bash`（`普通用户` バッジ、既定） | `/crater-start.sh` | `NB_USER` | ラッパースクリプトが `NB_USER` を準備し、`/bin/zsh`、`/bin/bash`、`/bin/sh` の順で使えるシェルにより `sudo` 実行 |
| `bash`（`ROOT 用户` バッジ） | `bash` | `root`（`RunAsUser: 0`） | `["bash", "-c", command]` を直接実行 |
| `sh`（`ROOT 用户` バッジ） | `sh` | `root`（`RunAsUser: 0`） | `["sh", "-c", command]` を直接実行 |

- **実行仕様**: コンテナは `RunAsUser: 0` / `RunAsGroup: 0` で起動します。`command` が空でない場合は `[shell, -c, command]` として実行され（API 等で `shell` 省略時はバックエンドで `sh`）、`command` が空の場合はイメージ本来の `ENTRYPOINT` / `CMD` が使われます。
- **起動ラッパー**: Web カスタムで通常ユーザーを選択すると `/crater-start.sh` 経由で実行されるため、イメージに `/bin/bash`、`groupadd`/`useradd`、`sudo` および対象シェルが必要です。ROOT 選択、分散ジョブ、CLI 既定では `/crater-start.sh` を経由せず対象シェルを直接実行します。
- **コマンド例**: Web の**起動コマンド**欄にはコマンド本文をそのまま入力し、入力文字列全体に外側のクォートを付けないでください。`user/project` を `/workspace` にマウントし `workingDir` を `/workspace` に設定した場合の実行例：

```bash
python train.py --output-dir /workspace/output
```

コマンド内でディレクトリを移動する場合は `cd /workspace && python train.py` と記述します。複数行コードや `#` コメントが利用でき、`&&` は失敗時に停止し、`;` は失敗しても後続を実行します。

## ストレージマウント

初期マウントと作業ディレクトリはジョブ種別により異なります。データの永続性は**実際に設定されたマウントパス**に従います。

| ジョブ種別 | 初期マウント（`subPath` -> コンテナパス） | 初期 `workingDir` | 補足 |
| --- | --- | --- | --- |
| WebIDE | `user` -> `/home/<ユーザー名>/workspace`<br/>`user/.ssh` -> `/home/<ユーザー名>/.ssh` | `/home/<ユーザー名>` | `HOME` ルート `/home/<ユーザー名>` 全体はマウントされないため、永続データは `workspace` 等のマウント先へ保存してください |
| Jupyter / 単一ノードカスタム | `user` -> `/home/<ユーザー名>` | `/home/<ユーザー名>` | 個人領域をホームディレクトリに直接マウント |
| PyTorch DDP / TensorFlow PS | `user` -> `/home/<ユーザー名>` | 未設定 | 全ロールで共有。必要に応じてマウントと `workingDir` を調整 |

マウントパスは絶対パスであり、`..` や `//` を含められず、`/` へのマウントおよび重複するマウント先は指定できません。

- **マウント種別**: ワークスペース（`type: 1`、`subPath` 指定）とデータセット（`type: 2`、データセット ID 指定）があります。権限や共有可否はプラットフォーム側で検証されます。
- **永続性**: 永続マウント先に書き込んだデータのみ、ジョブ終了・削除後も保持されます。コンテナのルートファイルシステムや未マウントパス（WebIDE 初期設定時の `/home/<ユーザー名>` 直下や `/tmp` 等）は保持されません。
- **クォータ検査**: クラスタでストレージクォータ機能が有効かつマウントが 1 件以上ある場合のみクォータ検査を実施し、無効またはマウント 0 件の場合は省略します。検査失敗または上限超過時は提出が拒否されます。

## ポート転送と外部アクセス

転送ルール（`forwards`）の初期値は `[]` です。名前は 1–20 文字の小文字 ASCII アルファベット、ポートは `1–65535` を指定し、コンテナ内プロセスは `0.0.0.0` と対象ポートで待ち受ける必要があります（例: `web:8080`）。

コンテナポートを開くだけでは外部 Ingress は公開されません。手順は [Ingress アクセスルール](../toolbox/external-access/ingress-rule.md) を参照し、必要に応じてサービス側の認証も検討してください。
