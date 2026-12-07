---
title: PyTorch DDP 分散学習
description: Volcano の pytorch プラグインを用いて Crater 上で PyTorch 分散データ並列（DDP）学習ジョブを設定・投入します。
audience: user
keywords:
  - Crater
  - PyTorch
  - DDP
  - torchrun
  - 分散学習
related:
  - ./job-configuration.md
  - ./batchprocess.md
  - ./tensorflow-ps.md
  - ../toolbox/cli.md
---

Crater の PyTorch ジョブは Volcano `pytorch` プラグイン（`--master=master --worker=worker --port=23456`）を使用し、`master` と `worker` の 2 つのタスクロールを持ちます。共通のリソース、イメージ、マウント、環境変数の仕様は[ジョブ設定リファレンス](./job-configuration.md)を参照してください。

## ロールとリソース設定

- **レプリカ数**: `master` の `replicas` は必ず `1` に維持してください（プラグインはすべての `master` Pod に `RANK=0` を割り当てるため、複数あると競合します）。`worker` のデフォルトは `1` です。
- **Pod 単位のリソースと同時起動**: リソースは 1 Pod あたりで指定し、すべての `master` と `worker` レプリカの合計が総要求量になります。バックエンドは全レプリカの合計を `minAvailable` に設定するため、全ロール分のリソースが確保されるまで起動しません。
- **環境の一貫性**: 両ロールとも同じコード、ストレージマウント、依存ライブラリ、ノードに適合するイメージアーキテクチャが必要です。

## 注入される環境変数

[Volcano v1.13.0 `pytorch.go`](https://github.com/volcano-sh/volcano/blob/v1.13.0/pkg/controllers/job/plugins/distributed-framework/pytorch/pytorch.go) で確認された標準動作では、各 Pod に次の環境変数が設定されます。

| 変数名 | 説明 |
| --- | --- |
| `MASTER_ADDR` | `master` Pod の DNS 名 |
| `MASTER_PORT` | `23456` |
| `WORLD_SIZE` | `master` と `worker` の総レプリカ数（**Pod 数**であり、常に総 GPU プロセス数ではありません） |
| `RANK` | `master` は `0`、`worker` は `worker インデックス + 1` |

Crater は `LOCAL_RANK` を自動付与しません。`torchrun`（`python -m torch.distributed.run`）等のランチャーが Pod 内のローカルランクやプロセス単位の `WORLD_SIZE` / `LOCAL_RANK` を生成します。1 Pod あたり 1 プロセスなら総プロセス数は Pod 数と一致し、1 Pod あたり `g` プロセス（`--nproc-per-node=g`）なら総プロセス数は `Pod 数 × g` です。クラスタの Volcano バージョンが異なる場合は実際のプラグイン動作を確認してください。

## 起動コマンド例

Python と PyTorch を含むイメージを使用し、永続マウント上の `/workspace/train.py` に `torch.distributed` 初期化や `DistributedDataParallel` / `DistributedSampler` 等を実装したスクリプトがある前提で、`master` と `worker` の双方に作業ディレクトリ `/workspace` と以下の同一コマンドを設定します。

```bash
python -m torch.distributed.run \
  --nnodes="$WORLD_SIZE" --nproc-per-node=1 \
  --node-rank="$RANK" --master-addr="$MASTER_ADDR" \
  --master-port="$MASTER_PORT" /workspace/train.py
```

- **1 Pod 複数 GPU**: 1 Pod あたり `g` プロセスを実行する場合は `--nproc-per-node=g` を指定し、各 Pod に `g` 枚以上の GPU を割り当てます。GPU 数を `worker` レプリカ数として重複計上しないでください。
- **例の前提**: これは起動コマンドの例であり、完全な学習プログラムではありません。チェックポイントは必ず永続マウント先へ保存してください。

## ライフサイクルと確認

`master` が正常終了するとジョブ全体が完了し、`master` が失敗するとジョブ全体が終了します。

CLI で状態、イベント、ログ、環境変数を確認できます。

```bash
crater job get JOB
crater job pods JOB
crater job events JOB
crater job logs JOB --pod POD
crater job exec JOB --pod POD -- env
```
