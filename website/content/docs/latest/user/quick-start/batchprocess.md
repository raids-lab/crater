---
title: 自定义作业
description: 提交一个 PyTorch 手写识别 GPU 训练作业
---
# 批处理作业

## 提交一个 PyTorch 手写识别 GPU 训练作业

Crater 的 **单机批处理任务** 用于在一个特定环境下按既定的指令执行并获得结果。

## 上传代码

### 在本地创建代码

在本地创建好要执行的代码文件。鉴于批处理系统在代码调试环节存在诸多不便之处，建议仅将在本地已成功调试且可正常执行的代码，应用于批处理系统之中，以保障整体业务流程的顺畅推进与稳定性。

```python
#本代码参考 github PyToch 手写识别 GPU 训练任务实例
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

### 将本地代码上传

在系统中打开数据管理的文件系统并进入用户空间

![openuserspace](./assets/openuserspace.webp)

可以通过为项目单独新建一个文件夹，然后将相关文件导入。

![createfile](./assets/createfile.webp)

本示例中将 train.py 文件导入到 mnist 文件夹中

![uploadfile](./assets/uploadfile.webp)

## 作业提交

在批处理作业中选择自定义单机批处理作业

![selectbatchprocess](./assets/selectbatchprocess.webp)

### 填写作业信息

关于资源、镜像、节点控制、环境变量、启动命令与挂载路径等通用配置规则，可参考[作业配置参考](./job-configuration.md)；若需运行多机分布式训练，请参见 [PyTorch DDP](./pytorch-ddp.md) 或 [TensorFlow PS](./tensorflow-ps.md)。

本示例为 PyTorch GPU 训练作业，提交前请在资源配置中申请 `1` 张集群可用 GPU（以及匹配的 CPU 与内存，如 `4` 核 CPU / `8` GiB 内存）。

![filljobinfo](./assets/filljobinfo.webp)

### 容器镜像选择

可以选择公共镜像，也可选择自己的镜像（镜像需已安装 PyTorch、`torchvision` 及与集群驱动兼容的 CUDA 运行环境），关于公共镜像以及如何创建自定义镜像可参考对应镜像文档。

### 数据挂载与工作目录

Custom 表单默认**工作目录（`workingDir`）**为 `/home/<用户名>`，默认将个人空间逻辑根目录 `user` 挂载到 `/home/<用户名>`，默认 **Shell** 为 `/crater-start.sh`（以普通用户 `NB_USER` 执行）。

以下以自定义挂载路径 `/mnt/mnist` 为例：

1. 在**数据挂载**中修改或添加目录挂载，将个人空间中的 `user/mnist` 挂载到容器路径 `/mnt/mnist`。
2. 将**工作目录**统一设为 `/mnt/mnist`（与挂载路径保持一致）。

示例 `train.py` 使用 `datasets.MNIST('./data', ...)`：当工作目录为 `/mnt/mnist` 时，数据读写路径为 `/mnt/mnist/data`（对应个人空间 `user/mnist/data`），下载的数据集与模型权重 `mnist_cnn.pt` 均保存在同一持久化挂载目录中。使用 `download=True` 首次运行需要容器可访问 MNIST 下载源；离线或网络受限环境请提前在 `user/mnist/data`（容器内 `/mnt/mnist/data`）准备好完整的 MNIST 数据目录。

仅当集群启用存储配额检查且作业配置了至少一条存储挂载时，系统才会在创建时校验个人空间配额。如果作业不依赖共享存储，可以删除全部文件目录和数据集挂载后提交，跳过存储配额检查并继续其他创建校验。有挂载时，配额超限或用量查询失败会阻止创建，并提示稍后重试或移除全部挂载。取消挂载前，请确认镜像、启动命令和工作目录不依赖这些文件，并为输出安排其他保存方式，容器临时文件不会自动保存到共享存储。

![mount](./assets/mount.webp)

如将个人空间下的 `user/mnist` 文件夹挂载到 `/mnt/mnist`，后续命令即可直接访问该目录：

![filemount](./assets/filemount.webp)

与文件夹情况类似，数据集挂载会将包含数据集的文件夹整体挂载到指定容器路径（例如 `/mnt/` 下）：

![datasetmount](./assets/datasetmount.webp)

![opendataset](./assets/opendataset.webp)

### 启动命令

#### 示例命令

```bash
cd /mnt/mnist && python train.py
```

1. 切换到 `/mnt/mnist` 目录，仅在切换成功时继续执行下一步
2. 使用 `python` 运行 `train.py`（若**工作目录**已设置为 `/mnt/mnist`，也可直接填写 `python train.py`）

#### 注意事项

- 在多个步骤之间使用 `&&` 连接，确保前一步（如 `cd /mnt/mnist`）失败时立即停止，避免在错误目录中执行训练命令；使用 `;` 则会在前一步失败后继续执行后续命令。
- 在 Web **启动命令**输入框中直接填写命令文本，**不要将整段输入套上外层引号**（后端会按 `[shell, -c, command]` 原样传入 `-c` 参数）；仅当单个参数或路径包含空格时，为该参数加引号（如 `--data-dir "/mnt/my data"`）。

通过这种方式，可以在启动容器时覆盖镜像的默认启动命令，并执行多行命令。

## 作业运行状况查看

在成功创建作业后，会在批处理作业列表中看到刚刚创建的作业，点击作业名称可查看详情

![openjob](./assets/openjob.webp)

![checkjob](./assets/checkjob.webp)

作业运行过程中，可能会报错，比如因为无法打开相对应的文件夹，或者程序执行过程中出现问题，可通过查看日志查看作业运行情况

![checklog](./assets/checklog.webp)

此时表示程序正在下载数据集，因系统代理问题可能下载速度较慢，可提前下载数据集上传

![checkjobincmd](./assets/checkjobincmd.webp)

状态变**已完成**表示批处理作业已顺利执行成功，失败则表示存在问题，可通过日志查看

![jobstatus](./assets/jobstatus.webp)

#### 其他查看作业运行情况的方法

同时，在新建批处理作业的时候可能遇到一些环境问题，可通过在**启动命令**中添加 sleep 指令，来进行调试。如：

```bash
sleep 600 # 让程序暂停 10 分钟
```

然后通过终端和日志查看你想查看的信息

![openterminal](./assets/openterminal.webp)

## 作业结果保存

代码中如 `torch.save(model.state_dict(), "mnist_cnn.pt")` 使用相对路径时，文件会写入进程当前的工作目录（`cwd`）；**只有位于持久化挂载路径下的输出才会在作业结束后保留**。

```python
torch.save(model.state_dict(), "mnist_cnn.pt")
```

在本示例中，`/mnt/mnist` 已挂载到用户空间下的源目录 `user/mnist`，工作目录与启动命令均指向 `/mnt/mnist`，因此 `mnist_cnn.pt` 会持久化保存到源目录中；若输出写到 `/tmp` 或容器根文件系统等非挂载目录，则不会自动保留。

![jobsave](./assets/jobsave.webp)

> **验证状态**：脚本语法、`cd &&` 启动逻辑及表单与后端挂载契约已验证通过，未执行 GPU 完整训练。
