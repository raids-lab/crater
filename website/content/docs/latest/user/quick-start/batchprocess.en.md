---
title: Custom Job
description: Submit a PyTorch Handwritten Digit Recognition GPU Training Job
---
# Batch Job

## Submit a PyTorch Handwritten Digit Recognition GPU Training Job

Crater's **Single-Machine Batch Task** is used to execute instructions in a specific environment and obtain results.

## Upload Code

### Create Code Locally

Create the code file to be executed locally. Considering the inconvenience of the batch system in the code debugging phase, it is recommended to only use code that has been successfully debugged and can run normally locally, applied to the batch system, to ensure the smooth progress and stability of the overall business process.

```python
# This code is referenced from the PyTorch handwritten digit recognition GPU training task example on github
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

### Upload Local Code

Open the file system in data management within the system and enter the user space

![openuserspace](./assets/openuserspace.webp)

You can create a new folder specifically for the project and import the relevant files.

![createfile](./assets/createfile.webp)

In this example, the train.py file is imported into the mnist folder.

![uploadfile](./assets/uploadfile.webp)

## Submitting a Job

Select the custom single-machine batch job in the batch job.

![selectbatchprocess](./assets/selectbatchprocess.webp)

### Fill in Job Information

For shared rules covering resources, images, node control, environment variables, startup commands, and mounts, see the [Job Configuration Reference](./job-configuration.md). For multi-node distributed jobs, see [PyTorch DDP](./pytorch-ddp.md) or [TensorFlow PS](./tensorflow-ps.md).

This example targets GPU training (`torch.cuda.is_available()`), so allocate `1` available GPU from your cluster along with matching CPU and memory (for example, `4` CPUs and `8` GiB memory).

![filljobinfo](./assets/filljobinfo.webp)

### Container Image Selection

You can choose a public image or your own GPU image (with PyTorch, `torchvision`, and a CUDA runtime compatible with the cluster driver installed). See the image documentation for details on public and custom images.

### Data Mounting and Working Directory

By default, the Custom form sets **Working Directory** (`workingDir`) to `/home/<username>`, mounts your personal workspace `user` at `/home/<username>`, and sets **Shell** to `/crater-start.sh` (running as regular user `NB_USER`).

To use `/mnt/mnist` as a custom mount example:

1. Under **Data Mounting**, adjust or add a workspace mount mapping `user/mnist` to `/mnt/mnist`.
2. Set **Working Directory** (`workingDir`) to `/mnt/mnist` so it matches the mount path.

In `train.py`, `datasets.MNIST('./data', ...)` reads and writes under `/mnt/mnist/data` (mapped to `user/mnist/data`) when `workingDir` is `/mnt/mnist`, keeping both the dataset and the saved weights (`mnist_cnn.pt`) inside the same persistent mount. Running with `download=True` for the first time requires container access to the MNIST download source; in offline or restricted environments, prepare the complete MNIST directory under `user/mnist/data` (`/mnt/mnist/data` inside the container) in advance.

Personal storage quota is checked only when storage quota is enabled on the cluster and at least one mount is configured. If your job does not require shared storage, remove all file-directory and dataset mounts to skip the quota check and proceed with other creation checks. When mounts are present, exceeded quota or a quota/usage query failure blocks creation and prompts you to retry later or remove all mounts. Before removing mounts, confirm that your image, startup command, and working directory do not depend on those files, and arrange another output destination.

![mount](./assets/mount.webp)

After mounting `user/mnist` to `/mnt/mnist`, your job accesses the directory at `/mnt/mnist`:

![filemount](./assets/filemount.webp)

Dataset mounting similarly mounts a dataset directory under a container path (such as `/mnt/`):

![datasetmount](./assets/datasetmount.webp)

![opendataset](./assets/opendataset.webp)

### Startup Command

#### Example Command

```bash
cd /mnt/mnist && python train.py
```

1. Change into `/mnt/mnist` and proceed only if the directory exists
2. Run `train.py` with `python` (if `workingDir` is already set to `/mnt/mnist`, `python train.py` alone is sufficient)

#### Notes

- Use `&&` between steps so execution stops immediately if `cd /mnt/mnist` fails rather than running `python train.py` in the wrong directory; `;` continues even after a failed command.
- Enter raw shell commands in the Web **Startup Command** box and **do not wrap the entire input string in outer quotes** (the backend passes the string directly as `-c` in `[shell, -c, command]`). Quote only individual arguments containing spaces, such as `--data-dir "/mnt/my data"`.

This overrides the image's default startup command when launching the container and supports multi-line commands.

## Check Job Status

After successfully creating a job, you can see the newly created job in the batch job list. Click the job name to view details.

![openjob](./assets/openjob.webp)

![checkjob](./assets/checkjob.webp)

During the job execution, errors may occur, such as being unable to open the corresponding folder or issues during program execution. You can check the job status by viewing the logs.

![checklog](./assets/checklog.webp)

At this point, the program is downloading the dataset. Due to the system proxy, the download speed might be slow. You can download the dataset in advance and upload it.

![checkjobincmd](./assets/checkjobincmd.webp)

If the status changes to **Completed**, it indicates that the batch job has been executed successfully. If it fails, it means there is an issue, which you can check through the logs.

![jobstatus](./assets/jobstatus.webp)

#### Other Ways to Check Job Status

At the same time, when creating a new batch job, you may encounter some environmental issues. You can add the sleep command in the **Startup Command** for debugging. For example:

```bash
sleep 600 # Pause for 10 minutes
```

Then, you can check the information you want through the terminal and logs.

![openterminal](./assets/openterminal.webp)

## Job Result Saving

A relative path such as `torch.save(model.state_dict(), "mnist_cnn.pt")` writes to the process's current working directory (`cwd`). **Only files written inside a persistent mount path survive after the job ends or is deleted.**

```python
torch.save(model.state_dict(), "mnist_cnn.pt")
```

In this example, `/mnt/mnist` is mounted to the `user/mnist` source directory and both `workingDir` and the startup command target `/mnt/mnist`, so `mnist_cnn.pt` persists in that source directory. Writing to `/tmp` or the container root filesystem does not persist.

![jobsave](./assets/jobsave.webp)

> **Verification status**: Script syntax, `cd &&` startup behavior, and the form/backend mount contract are verified; full GPU training has not been executed.