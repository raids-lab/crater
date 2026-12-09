---
title: 사용자 정의 작업
description: PyTorch 손글씨 인식 GPU 훈련 작업 제출
---
# 배치 작업

## PyTorch 손글씨 인식 GPU 훈련 작업 제출

Crater의 **단일 머신 배치 작업**은 특정 환경에서 주어진 명령어에 따라 실행되고 결과를 얻는 데 사용됩니다.

## 코드 업로드

### 로컬에서 코드 생성

실행할 코드 파일을 로컬에서 생성합니다. 배치 시스템은 코드 디버깅 과정에서 많은 불편함을 줄 수 있으므로, 로컬에서 성공적으로 디버깅되고 정상적으로 실행되는 코드만 배치 시스템에 적용하는 것이 좋습니다. 이는 전체 업무 흐름의 원활한 진행과 안정성을 보장하기 위해서입니다.

```python
# 이 코드는 github PyToch 손글씨 인식 GPU 훈련 작업 예제를 참고하였습니다.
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
            test_loss += F.nll_loss(output, target, reduction='sum').item()  # 배치 손실 누적
            pred = output.argmax(dim=1, keepdim=True)  # 최대 로그 확률의 인덱스
            correct += pred.eq(target.view_as(pred)).sum().item()

    test_loss /= len(test_loader.dataset)

    print('\nTest set: Average loss: {:.4f}, Accuracy: {}/{} ({:.0f}%)\n'.format(
        test_loss, correct, len(test_loader.dataset),
        100. * correct / len(test_loader.dataset)))


def main():
    # 훈련 설정
    parser = argparse.ArgumentParser(description='PyTorch MNIST Example')
    parser.add_argument('--batch-size', type=int, default=64, metavar='N',
                        help='훈련용 입력 배치 크기 (기본값: 64)')
    parser.add_argument('--test-batch-size', type=int, default=1000, metavar='N',
                        help='테스트용 입력 배치 크기 (기본값: 1000)')
    parser.add_argument('--epochs', type=int, default=2, metavar='N',
                        help='훈련할 에포크 수 (기본값: 2)')
    parser.add_argument('--lr', type=float, default=1.0, metavar='LR',
                        help='학습률 (기본값: 1.0)')
    parser.add_argument('--gamma', type=float, default=0.7, metavar='M',
                        help='학습률 스탭 감마 (기본값: 0.7)')
    parser.add_argument('--no-cuda', action='store_true', default=False,
                        help='CUDA 훈련 비활성화')
    parser.add_argument('--no-mps', action='store_true', default=False,
                        help='macOS GPU 훈련 비활성화')
    parser.add_argument('--dry-run', action='store_true', default=False,
                        help='단일 실행 빠르게 확인')
    parser.add_argument('--seed', type=int, default=1, metavar='S',
                        help='난수 시드 (기본값: 1)')
    parser.add_argument('--log-interval', type=int, default=10, metavar='N',
                        help='훈련 상태 로깅 전 대기 배치 수')
    parser.add_argument('--save-model', action='store_true', default=True,
                        help='현재 모델 저장')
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

    transform = transforms.Compose([
        transforms.ToTensor(),
        transforms.Normalize((0.1307,), (0.3081,))
    ])
    dataset1 = datasets.MNIST('./data', train=True, download=True,
                              transform=transform)
    dataset2 = datasets.MNIST('./data', train=False,
                              transform=transform)
    train_loader = torch.utils.data.DataLoader(dataset1, **train_kwargs)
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

### 로컬 코드 업로드

시스템에서 데이터 관리 파일 시스템을 열고 사용자 공간으로 이동합니다.

![openuserspace](./assets/openuserspace.webp)

프로젝트에 대해 별도로 폴더를 생성하여 관련 파일을 가져올 수 있습니다.

![createfile](./assets/createfile.webp)

이 예제에서는 train.py 파일을 mnist 폴더에 업로드합니다.

![uploadfile](./assets/uploadfile.webp)

## 작업 제출

배치 작업에서 사용자 정의 단일 머신 배치 작업을 선택합니다.

![selectbatchprocess](./assets/selectbatchprocess.webp)

### 작업 정보 입력

자원, 이미지, 노드 제어, 환경 변수, 시작 명령 및 마운트에 대한 공통 규칙은 [작업 설정 참조](./job-configuration.md)를 확인하십시오. 다중 노드 분산 학습에는 [PyTorch DDP](./pytorch-ddp.md) 또는 [TensorFlow PS](./tensorflow-ps.md) 문서를 참고하십시오.

이 예시는 PyTorch GPU 학습 작업이므로 자원 설정에서 클러스터에 제공되는 GPU `1`장과 적절한 CPU/메모리(예: `4` CPU / `8` GiB 메모리)를 선택하십시오.

![filljobinfo](./assets/filljobinfo.webp)

### 컨테이너 이미지 선택

공용 이미지나 사용자 정의 GPU 이미지를 선택할 수 있습니다(이미지에 PyTorch, `torchvision` 및 클러스터 드라이버와 호환되는 CUDA 런타임이 설치되어 있어야 함). 공용 이미지 설명과 이미지 생성 방법은 관련 문서를 참조하십시오.

### 데이터 마운트 및 작업 디렉터리

사용자 정의(Custom) 폼의 기본값은 **작업 디렉터리(`workingDir`)**가 `/home/<사용자명>`, 개인 공간 `user` 마운트 대상이 `/home/<사용자명>`, **Shell**이 `/crater-start.sh`(일반 사용자 `NB_USER`로 실행)입니다.

사용자 지정 마운트 경로 `/mnt/mnist`를 사용하는 예시는 다음과 같습니다:

1. **데이터 마운트**에서 개인 공간의 `user/mnist`를 컨테이너 경로 `/mnt/mnist`에 마운트하도록 수정하거나 추가합니다.
2. **작업 디렉터리**를 마운트 경로와 일치하도록 `/mnt/mnist`로 통일합니다.

예제 `train.py`의 `datasets.MNIST('./data', ...)`는 `workingDir`이 `/mnt/mnist`일 때 `/mnt/mnist/data`(개인 공간의 `user/mnist/data`)를 읽고 쓰므로, 다운로드된 데이터셋과 모델 가중치 `mnist_cnn.pt`가 모두 동일한 영구 마운트 디렉터리에 저장됩니다. `download=True`로 처음 실행할 때는 컨테이너에서 MNIST 다운로드 소스에 접근할 수 있어야 하며, 오프라인이나 네트워크가 제한된 환경에서는 사전에 완전한 MNIST 디렉터리를 `user/mnist/data`(컨테이너 내부 `/mnt/mnist/data`)에 준비하십시오.

클러스터에 스토리지 할당량 검사가 활성화되어 있고 작업에 마운트가 1개 이상 설정된 경우에만 생성 시 개인 할당량을 검사합니다. 공유 스토리지가 필요하지 않은 작업은 모든 파일 디렉터리 및 데이터셋 마운트를 삭제한 후 제출하여 할당량 검사를 건너뛰고 다른 생성 검사를 진행할 수 있습니다. 마운트가 있는 상태에서 할당량 초과 또는 조회 실패 시 생성이 차단되며 나중에 다시 시도하거나 모든 마운트를 제거하라는 안내가 표시됩니다. 마운트를 제거하기 전에 이미지, 시작 명령, 작업 디렉터리가 해당 파일에 의존하지 않는지 확인하고 별도의 결과 저장 경로를 준비하십시오. 컨테이너의 임시 파일은 공유 스토리지에 자동 저장되지 않습니다.

![mount](./assets/mount.webp)

개인 공간의 `user/mnist` 폴더를 `/mnt/mnist`에 마운트하면 컨테이너 안에서 `/mnt/mnist`로 접근할 수 있습니다:

![filemount](./assets/filemount.webp)

데이터셋 마운트도 마찬가지로 데이터셋 폴더 전체를 지정된 컨테이너 경로(예: `/mnt/` 아래)에 마운트합니다:

![datasetmount](./assets/datasetmount.webp)

![opendataset](./assets/opendataset.webp)

### 시작 명령

#### 예시 명령

```bash
cd /mnt/mnist && python train.py
```

1. `/mnt/mnist` 디렉터리로 이동하며 이동에 성공한 경우에만 다음 명령을 실행
2. `python`으로 `train.py` 실행(**작업 디렉터리**를 이미 `/mnt/mnist`로 지정했다면 `python train.py`만 입력해도 됨)

#### 주의사항

- 명령 단계 사이는 `&&`로 연결해 앞 단계(`cd /mnt/mnist`)가 실패하면 즉시 중단되도록 하십시오. `;`는 앞 명령이 실패해도 뒤 명령을 계속 실행합니다.
- Web **시작 명령** 입력란에는 셸 명령을 그대로 입력하고 **전체 입력 문자열을 바깥쪽 따옴표로 감싸지 마십시오**(백엔드가 `[shell, -c, command]`의 `-c` 인자로 그대로 전달합니다). 공백이 포함된 개별 인자(예: `--data-dir "/mnt/my data"`)에만 따옴표를 사용하십시오.

이 방법을 통해 컨테이너 시작 시 이미지 기본 시작 명령을 덮어쓰고 여러 줄의 명령을 실행할 수 있습니다.

## 작업 실행 상태 확인

작업을 성공적으로 생성한 후, 배치 작업 목록에서 방금 생성한 작업을 볼 수 있습니다. 작업 이름을 클릭하여 세부 정보를 확인할 수 있습니다.

![openjob](./assets/openjob.webp)

![checkjob](./assets/checkjob.webp)

작업 실행 중에는 파일을 열 수 없는 경우나 프로그램 실행 중 문제가 발생할 수 있습니다. 작업 실행 상태를 확인하려면 로그를 확인할 수 있습니다.

![checklog](./assets/checklog.webp)

이 시점에서는 프로그램이 데이터셋을 다운로드하고 있으며, 시스템 대리 문제로 인해 다운로드 속도가 느릴 수 있습니다. 데이터셋을 미리 다운로드하여 업로드하는 것이 좋습니다.

![checkjobincmd](./assets/checkjobincmd.webp)

상태가 **완료됨**이 되면 배치 작업이 성공적으로 실행되었음을 나타내며, 실패하면 문제가 발생했음을 의미합니다. 로그를 통해 확인할 수 있습니다.

![jobstatus](./assets/jobstatus.webp)

#### 작업 실행 상태 확인 방법

새로운 배치 작업을 생성할 때 환경 문제를 마주치는 경우, **시작 명령**에 sleep 명령을 추가하여 디버깅할 수 있습니다. 예를 들어:

```bash
sleep 600 # 프로그램을 10분간 일시 중지
```

그런 다음 터미널 및 로그를 통해 원하는 정보를 확인할 수 있습니다.

![openterminal](./assets/openterminal.webp)

## 작업 결과 저장

`torch.save(model.state_dict(), "mnist_cnn.pt")`처럼 상대 경로를 사용하면 프로세스의 현재 작업 디렉터리(`cwd`)에 저장됩니다. **작업 종료 또는 삭제 후에도 보존되는 것은 영구 마운트 경로에 저장한 결과물뿐입니다.**

```python
torch.save(model.state_dict(), "mnist_cnn.pt")
```

이 예제에서는 `/mnt/mnist`가 사용자 원본 디렉터리 `user/mnist`에 마운트되어 있고 작업 디렉터리와 시작 명령 모두 `/mnt/mnist`를 가리키므로 `mnist_cnn.pt`가 보존됩니다. `/tmp`나 컨테이너 루트 파일시스템에 저장한 파일은 유지되지 않습니다.

![jobsave](./assets/jobsave.webp)

> **검증 상태**: 스크립트 구문, `cd &&` 시작 동작 및 폼/백엔드 마운트 규격은 검증되었으며, GPU 전체 학습은 실행하지 않았습니다.