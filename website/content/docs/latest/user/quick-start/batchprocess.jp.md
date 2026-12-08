---
title: カスタムジョブ
description: PyTorch 手書き文字認識 GPU 訓練ジョブを提出
---
# バッチジョブ

## PyTorch 手書き文字認識 GPU 訓練ジョブを提出

Crater の **シングルマシンバッチタスク** は、特定の環境下で指定された指示に従って実行し、結果を得るためのものです。

## コードのアップロード

### ローカルでコードを作成

実行するコードファイルをローカルで作成してください。バッチシステムはコードのデバッグにおいて多くの不便をもたらすため、ローカルで成功裏にデバッグされ、正常に実行できるコードのみをバッチシステムに適用することを推奨します。これにより、全体的な業務フローの円滑な進行と安定性が保証されます。

```python
# このコードは github の PyTorch 手書き文字認識 GPU 訓練タスクの例を参考にしています
import argparse
import torch
import torch.nn as nn
import torch.nn.functional as F
import torch.optim as optim
from torchvision import datasets, transforms
from torch.optim.lr_scheduler import StepLR


class Net(nn.Module):
    def __init__(self):
        super(Net, self).__init__()
        self.conv1 = nn.Conv2d(1, 32, 3, 1)
        self.conv2 = nn.Conv2d(32, 64, 3, 1)
        self.dropout1 = nn.Dropout(0.25)
        self.dropout2 = nn.Dropout(0.5)
        self.fc1 = nn.Linear(9216, 128)
        self.fc2 = nn.Linear(128, 10)

    def forward(self, x):
        x = self.conv1(x)
        x = F.relu(x)
        x = self.conv2(x)
        x = F.relu(x)
        x = F.max_pool2d(x, 2)
        x = self.dropout1(x)
        x = torch.flatten(x, 1)
        x = self.fc1(x)
        x = F.relu(x)
        x = self.dropout2(x)
        x = self.fc2(x)
        output = F.log_softmax(x, dim=1)
        return output


def train(args, model, device, train_loader, optimizer, epoch):
    model.train()
    for batch_idx, (data, target) in enumerate(train_loader):
        data, target = data.to(device), target.to(device)
        optimizer.zero_grad()
        output = model(data)
        loss = F.nll_loss(output, target)
        loss.backward()
        optimizer.step()
        if batch_idx % args.log_interval == 0:
            print('Train Epoch: {} [{}/{} ({:.0f}%)]\tLoss: {:.6f}'.format(
                epoch, batch_idx * len(data), len(train_loader.dataset),
                100. * batch_idx / len(train_loader), loss.item()))
            if args.dry_run:
                break


def test(model, device, test_loader):
    model.eval()
    test_loss = 0
    correct = 0
    with torch.no_grad():
        for data, target in test_loader:
            data, target = data.to(device), target.to(device)
            output = model(data)
            test_loss += F.nll_loss(output, target, reduction='sum').item()  # sum up batch loss
            pred = output.argmax(dim=1, keepdim=True)  # get the index of the max log-probability
            correct += pred.eq(target.view_as(pred)).sum().item()

    test_loss /= len(test_loader.dataset)

    print('\nTest set: Average loss: {:.4f}, Accuracy: {}/{} ({:.0f}%)\n'.format(
        test_loss, correct, len(test_loader.dataset),
        100. * correct / len(test_loader.dataset)))


def main():
    # Training settings
    parser = argparse.ArgumentParser(description='PyTorch MNIST Example')
    parser.add_argument('--batch-size', type=int, default=64, metavar='N',
                        help='input batch size for training (default: 64)')
    parser.add_argument('--test-batch-size', type=int, default=1000, metavar='N',
                        help='input batch size for testing (default: 1000)')
    parser.add_argument('--epochs', type=int, default=2, metavar='N',
                        help='number of epochs to train (default: 2)')
    parser.add_argument('--lr', type=float, default=1.0, metavar='LR',
                        help='learning rate (default: 1.0)')
    parser.add_argument('--gamma', type=float, default=0.7, metavar='M',
                        help='Learning rate step gamma (default: 0.7)')
    parser.add_argument('--no-cuda', action='store_true', default=False,
                        help='disables CUDA training')
    parser.add_argument('--no-mps', action='store_true', default=False,
                        help='disables macOS GPU training')
    parser.add_argument('--dry-run', action='store_true', default=False,
                        help='quickly check a single pass')
    parser.add_argument('--seed', type=int, default=1, metavar='S',
                        help='random seed (default: 1)')
    parser.add_argument('--log-interval', type=int, default=10, metavar='N',
                        help='how many batches to wait before logging training status')
    parser.add_argument('--save-model', action='store_true', default=True,
                        help='For Saving the current Model')
    args = parser.parse_args()
    use_cuda = not args.no_cuda and torch.cuda.is_available()
    use_mps = not args.no_mps and torch.backends.mps.is_available()

    torch.manual_seed(args.seed)

    if use_cuda:
        device = torch.device("cuda")
    elif use_mps:
        device = torch.device("mps")
    else:
        device = torch.device("cpu")

    train_kwargs = {'batch_size': args.batch_size}
    test_kwargs = {'batch_size': args.test_batch_size}
    if use_cuda:
        cuda_kwargs = {'num_workers': 1,
                       'pin_memory': True,
                       'shuffle': True}
        train_kwargs.update(cuda_kwargs)
        test_kwargs.update(cuda_kwargs)

    transform=transforms.Compose([
        transforms.ToTensor(),
        transforms.Normalize((0.1307,), (0.3081,))
        ])
    dataset1 = datasets.MNIST('./data', train=True, download=True,
                       transform=transform)
    dataset2 = datasets.MNIST('./data', train=False,
                       transform=transform)
    train_loader = torch.utils.data.DataLoader(dataset1,**train_kwargs)
    test_loader = torch.utils.data.DataLoader(dataset2, **test_kwargs)

    model = Net().to(device)
    optimizer = optim.Adadelta(model.parameters(), lr=args.lr)

    scheduler = StepLR(optimizer, step_size=1, gamma=args.gamma)
    for epoch in range(1, args.epochs + 1):
        train(args, model, device, train_loader, optimizer, epoch)
        test(model, device, test_loader)
        scheduler.step()

    if args.save_model:
        torch.save(model.state_dict(), "mnist_cnn.pt")


if __name__ == '__main__':
    main()
```

### ローカルのコードをアップロード

システム内のデータ管理ファイルシステムを開き、ユーザー空間に進みます。

![openuserspace](./assets/openuserspace.webp)

プロジェクトのために個別のフォルダーを作成し、関連ファイルをインポートできます。

![createfile](./assets/createfile.webp)

この例では、train.py ファイルを mnist フォルダーにインポートします。

![uploadfile](./assets/uploadfile.webp)

## ジョブの提出

バッチジョブでカスタムシングルマシンバッチジョブを選択します。

![selectbatchprocess](./assets/selectbatchprocess.webp)

### ジョブ情報の入力

リソース、イメージ、ノード制御、環境変数、起動コマンド、マウントなどの共通仕様は[ジョブ設定リファレンス](./job-configuration.md)を、分散学習ジョブは [PyTorch DDP](./pytorch-ddp.md) または [TensorFlow PS](./tensorflow-ps.md) を参照してください。

この例は PyTorch GPU 学習ジョブであるため、リソース欄でクラスタから利用可能な GPU を `1` 枚選択し、十分な CPU とメモリ（例: `4` CPU / `8` GiB メモリ）を指定してください。

![filljobinfo](./assets/filljobinfo.webp)

### コンテナイメージの選択

パブリックイメージまたは自作の GPU イメージを選択できます（イメージには PyTorch、`torchvision`、およびクラスタのドライバと互換性のある CUDA ランタイムが必要です）。パブリックイメージや作成手順の詳細は関連ドキュメントをご参照ください。

### データのマウントと作業ディレクトリ

カスタムフォームの既定値では、**作業ディレクトリ（`workingDir`）**が `/home/<ユーザー名>`、個人領域 `user` のマウント先が `/home/<ユーザー名>`、**Shell** が `/crater-start.sh`（一般ユーザー `NB_USER` 実行）に設定されています。

カスタムマウント先として `/mnt/mnist` を使う場合の手順は以下のとおりです：

1. **データのマウント**で個人領域の `user/mnist` をコンテナ内の `/mnt/mnist` にマウントするよう変更・追加します。
2. **作業ディレクトリ**を `/mnt/mnist` に統一します。

サンプルコードの `datasets.MNIST('./data', ...)` は、`workingDir` が `/mnt/mnist` のとき `/mnt/mnist/data`（個人領域の `user/mnist/data`）を読み書きし、ダウンロードされたデータセットとモデル重み `mnist_cnn.pt` を同一の永続マウント内に保存します。`download=True` で初回実行するにはコンテナから MNIST のダウンロード元へアクセスできる必要があります。オフラインまたは通信制限環境では、事前に完全な MNIST データディレクトリを `user/mnist/data`（コンテナ内 `/mnt/mnist/data`）へ配置してください。

クラスタでストレージクォータ機能が有効かつマウントが 1 件以上ある場合のみ、作成時に個人ストレージクォータ検査が実行されます。共有ストレージを必要としないジョブは、すべてのディレクトリ・データセットマウントを削除すればクォータ検査を省略して他の作成チェックへ進みます。マウントがある状態で上限超過や取得失敗が発生すると作成はブロックされ、再試行または全マウント削除が案内されます。マウントを削除する前に、イメージ、起動コマンド、作業ディレクトリがそのファイルに依存していないことを確認し、別の出力先を用意してください。コンテナの一時ファイルは共有ストレージに自動保存されません。

![mount](./assets/mount.webp)

ユーザー空間の `user/mnist` を `/mnt/mnist` にマウントすると、ジョブ内から `/mnt/mnist` として参照できます：

![filemount](./assets/filemount.webp)

データセットマウントも同様に、データセットを含むディレクトリ全体を指定パス（例: `/mnt/` 配下）へマウントします：

![datasetmount](./assets/datasetmount.webp)

![opendataset](./assets/opendataset.webp)

### 起動コマンド

#### 例のコマンド

```bash
cd /mnt/mnist && python train.py
```

1. `/mnt/mnist` ディレクトリへ移動し、成功した場合のみ次を実行します
2. `python` で `train.py` を実行します（**作業ディレクトリ**を `/mnt/mnist` に設定済みなら `python train.py` のみでも動作します）

#### 注意事項

- ステップ間は `&&` で連結し、`cd /mnt/mnist` が失敗したときに誤ったディレクトリで後続を実行せず直ちに停止するようにしてください。`;` は前のコマンドが失敗しても後続を実行します。
- Web の**起動コマンド**入力欄にはコマンド文字列をそのまま入力し、**入力文字列全体に外側のクォートを付けないでください**（バックエンドが `[shell, -c, command]` の `-c` 引数としてそのまま渡します）。空白を含む個別引数（例: `--data-dir "/mnt/my data"`）のみクォートで囲みます。

この方法で、コンテナ起動時にイメージの既定コマンドを上書きして複数行のコマンドを実行できます。

## ジョブの実行状況の確認

ジョブを成功裏に作成した後、バッチジョブ一覧で作成したばかりのジョブを見つけることができます。ジョブ名をクリックして詳細を確認できます。

![openjob](./assets/openjob.webp)

![checkjob](./assets/checkjob.webp)

ジョブが実行されている間、エラーが発生する可能性があります。例えば、対応するフォルダーを開けない、またはプログラムの実行中に問題が発生する場合などです。ジョブの実行状況を確認するには、ログを確認してください。

![checklog](./assets/checklog.webp)

この時点では、プログラムがデータセットをダウンロードしています。システムのプロキシ問題により、ダウンロード速度が遅い場合があります。事前にデータセットをダウンロードしてアップロードすることをお勧めします。

![checkjobincmd](./assets/checkjobincmd.webp)

ステータスが **完了済み** に変更されると、バッチジョブが正常に実行されたことを示します。失敗した場合は、問題が存在することを示しています。ログを確認して原因を特定してください。

![jobstatus](./assets/jobstatus.webp)

#### ジョブの実行状況を確認する他の方法

また、新しいバッチジョブを作成する際に、環境の問題に遭遇する可能性があります。これは、**起動コマンド** に sleep コマンドを追加してデバッグを行うことで対処できます。例：

```bash
sleep 600 # プログラムを 10 分間停止
```

その後、ターミナルとログを使用して確認したい情報を確認できます。

![openterminal](./assets/openterminal.webp)

## ジョブの結果の保存

`torch.save(model.state_dict(), "mnist_cnn.pt")` のような相対パスは、プロセス現在の作業ディレクトリ（`cwd`）に書き込まれます。**ジョブ終了や削除後も残るのは、永続マウント先のパスに保存された出力だけです。**

```python
torch.save(model.state_dict(), "mnist_cnn.pt")
```

この例では `/mnt/mnist` がユーザー空間の元ディレクトリ `user/mnist` にマウントされ、作業ディレクトリと起動コマンドも `/mnt/mnist` を指すため `mnist_cnn.pt` が永続化されます。`/tmp` やコンテナのルートファイルシステムに保存したファイルは保持されません。

![jobsave](./assets/jobsave.webp)

> **検証状態**: スクリプト構文、`cd &&` 起動動作、およびフォーム／バックエンドのマウント仕様は検証済みです（GPU での本訓練は未実行）。