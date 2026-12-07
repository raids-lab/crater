---
title: TensorFlow PS 分散学習
description: Volcano の env / svc プラグインを用いて Crater 上で TensorFlow Parameter Server（PS）ジョブを設定・実行します。
audience: user
keywords:
  - Crater
  - TensorFlow
  - Parameter Server
  - TF_CONFIG
  - 分散学習
related:
  - ./job-configuration.md
  - ./pytorch-ddp.md
  - ./batchprocess.md
  - ../toolbox/cli.md
---

Crater の TensorFlow PS ジョブはバックエンドで Volcano の `env` と `svc` プラグインを有効にします（`tensorflow` プラグインは使用しません）。ジョブはパラメータを保持する `ps` と学習を実行する `worker` の 2 ロールで構成されます。共通のリソース、イメージ、マウント規則は[ジョブ設定リファレンス](./job-configuration.md)を参照してください。

## ロール・ポート・リソース

- **ロールとレプリカ数**: タスク名は `ps` と `worker` で、初期値は各 `1` レプリカです。リソースは 1 Pod あたりで指定し、スケジューラの `minAvailable` は全レプリカの合計になります。例: `ps`（1 × 1 CPU / 2 GiB）+ `worker`（2 × 4 CPU / 8 GiB / 1 GPU）の合計は `9 CPU / 18 GiB / 2 GPU` です。
- **内部通信ポート**: この例では各ロールにポート名 `tfjob`、ポート `2222` を設定します。学習サービスも同じポートで待ち受けます。別のポートを使う場合は設定と起動スクリプトを両方変更してください。

## 環境情報と `TF_CONFIG` の生成

Crater は `TF_CONFIG` を自動生成しません。Volcano プラグインが提供する以下の情報から、起動スクリプト内でロールとインデックスごとに構築する必要があります。

| 情報源 | 内容 |
| --- | --- |
| `VC_TASK_INDEX` | Volcano `env` プラグインが設定するロール内インデックス（`0..replicas-1`、旧 `VK_TASK_INDEX` と同値） |
| `/etc/volcano/ps.host` | Volcano `svc` プラグインがマウントする `ps` ホスト一覧 |
| `/etc/volcano/worker.host` | Volcano `svc` プラグインがマウントする `worker` ホスト一覧 |

共有マウント上の `/workspace/bootstrap.py` に次のような起動ラッパーを配置し、両ロールで作業ディレクトリ `/workspace`、必要なコード・マウント・イメージアーキテクチャを揃えて実行します。

```python
import json
import os
import pathlib
import runpy
import sys

role = sys.argv[1]
ps_hosts = [f"{h}:2222" for h in pathlib.Path("/etc/volcano/ps.host").read_text().splitlines() if h]
worker_hosts = [f"{h}:2222" for h in pathlib.Path("/etc/volcano/worker.host").read_text().splitlines() if h]

tf_config = {
    "cluster": {"ps": ps_hosts, "worker": worker_hosts},
    "task": {"type": role, "index": int(os.environ["VC_TASK_INDEX"])},
}
os.environ["TF_CONFIG"] = json.dumps(tf_config)
print("TF_CONFIG=" + os.environ["TF_CONFIG"], flush=True)
runpy.run_path("/workspace/train.py", run_name="__main__")
```

起動コマンドは `ps` ロールで `python /workspace/bootstrap.py ps`、`worker` ロールで `python /workspace/bootstrap.py worker` とします。両ロールとも `workingDir` と `command` の初期値は未設定で、`command` 指定時はバックエンドが `root`（`RunAsUser: 0`）として `[sh, -c, command]` を実行します。

## 学習コード互換性と TensorBoard の規約

- 学習エントリーポイントは `ps` / `worker` 構成に対応した TensorFlow 分散学習を実装し、`TF_CONFIG` からクラスターのアドレスとロールを読み取る必要があります。
- TensorBoard でグローバル指標を出力する場合は、`worker-0`（`TF_CONFIG` で `task.type == "worker"` かつ `task.index == 0`）を chief として `TENSORBOARD_LOGDIR` へ書き込み、`ps` や他の worker との重複書き込みを避けてください。
- TensorFlow のバージョンや構成によっては、この 2 ロール形式（`ps` + `worker`）に含まれない `coordinator` タスクが必要な場合があります。このトポロジに適合する学習コードを選択するか、専用の coordinator が必要な場合は別途ジョブ定義を用意してください。
- **検証状態**: `bootstrap.py` の `TF_CONFIG` 生成処理、フォーム項目、およびバックエンドの `env`/`svc` プラグイン仕様は検証済みです（クラスタ上での TensorFlow 訓練は未実行）。

## ライフサイクルと確認

`worker` タスクが完了するとジョブ全体が完了します。終了前にチェックポイントを永続ストレージへ保存してください。起動スクリプトが出力した `TF_CONFIG` はログで確認します。`job exec -- env` が表示するのはコンテナの初期環境であり、別の Python プロセス内で後から設定した変数ではありません。

```bash
crater job pods JOB
crater job events JOB
crater job logs JOB --pod POD
crater job exec JOB --pod POD -- env
```
