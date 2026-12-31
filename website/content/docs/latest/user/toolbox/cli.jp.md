---
title: Crater CLI ガイド
description: Crater CLI でジョブ、リソース、ファイルを管理するための機能と、インストール済みのバージョンでヘルプを確認する方法を紹介します。
audience: user
keywords:
  - Crater CLI
  - crater job
  - crater file
  - crater auth
  - Crater CLI Skills
  - crater job create
  - job exec
  - job ssh
related:
  - ../quick-start/job-configuration.md
  - ../quick-start/user-account.mdx
  - ./ssh/ssh-func.md
---

Crater CLI を使うと、ターミナルから次の操作ができます。

- LDAP またはプラットフォームのパスワードでログインできます。ブラウザーでのシングルサインオン（SSO）にも対応しています。
- ユーザーや[スケジューリングアカウント](../quick-start/user-account.mdx)を切り替えて、ノード、利用可能なリソース、イメージを確認できます。
- 単一ノードジョブ、対話型ジョブ、分散ジョブを投入できます。テンプレートからジョブを作成したり、既存のジョブを複製したりして、[ジョブ設定](../quick-start/job-configuration.md)を変更し、投入前にプレビューできます。
- キューの状況、イベント、ログを確認し、`exec` または [SSH](./ssh/ssh-func.md) で実行中のジョブに接続できます。
- リモートファイルを管理し、プラットフォーム上でモデルやデータセットをダウンロードできます。
- スクリプトで JSON 出力を利用したり、[Crater CLI Skills](https://github.com/raids-lab/crater/tree/main/cli/skills) を使って AI アシスタントに Crater の操作を依頼したりできます。

## インストールとヘルプ

```bash
npm install -g @raids-lab/crater-cli
crater --help
```

`crater auth login --help` でログイン方法を確認できます。ログイン後に `crater compatibility` を実行すると、CLI と接続先のプラットフォームの互換性を確認できます。

利用できるコマンド、オプション、リソースの単位はバージョンによって異なる場合があります。手元の CLI の `--help` を確認してください。`crater job --help` でジョブ関連のコマンドを、`crater job create custom --help` でカスタムジョブのオプションを確認できます。
