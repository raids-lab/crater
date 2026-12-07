---
title: インタラクティブなジョブ
description: オールインワンの Jupyter Lab、インタラクティブなジョブの作成および管理について
---

**インタラクティブなジョブ**機能は、ユーザーに**オールインワンの Jupyter Lab と Web IDE** を提供します。本ドキュメントでは、インタラクティブなジョブの作成と管理などについて説明します。

## インタラクティブなジョブの作成

**「プラットフォーム概観」**ページまたは **「私のジョブ」-> 「インタラクティブなジョブ」**ページで **「新しい Jupyter Lab を作成」**ボタンをクリックし、Jupyter Lab の作成ページに移動できます。

![](./images/inter/start.webp)

**「新しい Jupyter Lab」**ページでは、**インタラクティブなジョブのさまざまな設定**を行うことができます：

- ジョブ名
- ジョブリソース（CPU コア数、メモリ使用量、GPU 使用の有無、使用する GPU のモデルの選択）
- コンテナイメージ
- データマウントディレクトリの設定
- 環境変数の追加
- その他のオプション
  - ステータス通知の受信
  - CPU ピン留めの有効化
  - ターゲットノード制御（ホワイトリスト / ブラックリストモード）

リソース、イメージアーキテクチャ、ノード制御、環境変数、起動コマンド、ストレージマウント、ポート転送などの共通設定項目の詳細は、[ジョブ設定リファレンス](./job-configuration.md)を参照してください。

- **既定のマウントと永続性**: Jupyter Lab は初期状態で個人領域 `user` を `/home/<ユーザー名>` にマウントします（既定の作業ディレクトリと一致）。Web IDE は `user` を `/home/<ユーザー名>/workspace` に、`user/.ssh` を `/home/<ユーザー名>/.ssh` にマウントします（`HOME` ルート `/home/<ユーザー名>` 全体はマウントされません）。永続化は実際に有効なマウントパスに従い、コンテナの一時ファイルは共有ストレージに自動保存されません。
- **ストレージクォータ検査の条件**: クラスタでストレージクォータ機能が有効かつマウントが 1 件以上ある場合のみ検査が行われます。すべてのディレクトリおよびデータセットマウントを削除すればクォータ検査を省略して他の提出チェックへ進みます。マウントがある状態で上限超過や取得失敗が発生すると作成はブロックされ、再試行または全マウント削除が案内されます。マウントを外す前に、イメージ、起動コマンド、作業ディレクトリが該当ファイルに依存していないことと、別の出力先を用意していることを確認してください。

![](./images/inter/settings.webp)

インタラクティブなジョブの設定は**設定ファイルのインポート**で行うこともできます。また、すでに設定されたジョブは**設定ファイルのエクスポート**も可能です。以下は現行フォーム形式（`20261103`）の Jupyter インポート例です：

```json
{
  "version": "20261103",
  "type": "jupyter",
  "data": {
    "jobName": "jupyter-demo",
    "sysAdminEnabled": false,
    "task": {
      "taskName": "training",
      "replicas": 1,
      "resource": {
        "cpu": 4,
        "memory": 8,
        "gpu": {
          "count": 1,
          "model": "<gpu-resource-name>"
        },
        "network": {
          "enabled": false
        },
        "vgpu": {
          "enabled": false
        }
      },
      "image": {
        "imageLink": "registry.example.com/your-org/jupyter-pytorch:24.08-py3",
        "archs": ["linux/amd64"]
      },
      "shell": "",
      "command": "",
      "workingDir": "/home/<username>",
      "ports": []
    },
    "volumeMounts": [
      {
        "type": 1,
        "subPath": "user",
        "mountPath": "/home/<username>"
      }
    ],
    "tensorboardLogDir": "",
    "envs": [],
    "nodeSelector": {
      "enable": false,
      "mode": "include",
      "nodes": []
    },
    "alertEnabled": false,
    "cpuPinningEnabled": false,
    "forwards": []
  }
}
```

インポート後、投入前にアカウントおよびクラスタ環境に合わせて次のプレースホルダーを置き換えてください：

- `data.task.image.imageLink` と `archs`: クラスタから取得可能で Jupyter Lab を含むイメージ URL と対応アーキテクチャに変更します。
- `data.task.resource.gpu.model`: クラスタで公開されている GPU リソース名に変更します（GPU を使わない場合は `gpu.count` を `0` にして `model` を削除します）。
- `data.task.workingDir` と `data.volumeMounts[0].mountPath`: `<username>` をご自身の Crater ユーザー名（例: `/home/alice`）に変更し、`subPath` は論理ルート `"user"` のまま維持します。
- `data.tensorboardLogDir`: 空欄のままにすると `/home/<username>/tensorboard-runs/<unique-job-name>` が使われ、カスタム指定する場合は絶対パスを入力します。

提出されたジョブが正常に実行されていることが確認できます。

![](./images/inter/success.webp)

## 作成済みジョブの管理

- ジョブ名をクリックすると、ジョブの詳細ページに移動できます
- 詳細：ジョブの詳細ページに移動
- クローン：現在のジョブ設定を使用してジョブをクローン（ユーザーが類似の設定でジョブを再提出するのを容易にします）
- 停止：現在のジョブを停止し、使用しているリソースを解放

![](./images/inter/options.webp)

「クローン」をクリックすると、以下のページが表示されます：

![](./images/inter/clone.webp)

クローンされたジョブと同じ設定で自動的にジョブが作成されていることが確認できます（自動で入力されます）。ユーザーは必要に応じて少し調整した後、提出できます。

## ジョブの詳細ページ

ジョブの詳細ページには、所属アカウント、ジョブ作成者、ジョブ状態、作成時間、開始時間、完了時間などの基本情報が含まれています。

また、ジョブの監視および管理を行うさまざまな方法も提供されています。

![](./images/inter/detail.webp)

### ジョブ YAML

- ジョブ YAML：クリックするとジョブ YAML ファイルを確認できます

![](./images/inter/yaml.webp)

### リソース監視

- リソース監視：クリックするとジョブの Grafana モニタリングページに移動できます

![](./images/inter/monitor.webp)

### インタラクティブページ

- インタラクティブページ：クリックすると Jupyter Notebook に移動できます

![](./images/inter/jupyter.webp)

### Terminal

- Terminal：クリックしてジョブの Web Terminal にアクセスできます

![](./images/inter/terminal.webp)

### 外部アクセス

- 外部アクセス：ジョブへの外部アクセスを制御します。詳細については、[外部アクセスルールの設定](../toolbox/external-access/ingress-rule.md)を参照してください。

![](./images/inter/ingress.webp)

### ログと診断

- ログと診断：ジョブのログを確認して、障害の特定と分析に役立てます

![](./images/inter/log.webp)
