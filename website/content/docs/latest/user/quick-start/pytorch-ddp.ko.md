---
title: PyTorch DDP 분산 학습
description: Volcano pytorch 플러그인을 사용하여 Crater에서 PyTorch DDP 분산 학습 작업을 구성하고 제출하는 방법을 안내합니다.
audience: user
keywords:
  - Crater
  - PyTorch
  - DDP
  - torchrun
  - 분산 학습
related:
  - ./job-configuration.md
  - ./batchprocess.md
  - ./tensorflow-ps.md
  - ../toolbox/cli.md
---

Crater의 PyTorch 작업은 Volcano `pytorch` 플러그인(`--master=master --worker=worker --port=23456`)으로 스케줄링되며 `master`와 `worker` 역할을 사용합니다. 공통 자원, 이미지, 마운트, 환경 변수 규칙은 [작업 설정 참조](./job-configuration.md)를 확인하십시오.

## 역할 및 자원 구성

- **레플리카 수**: `master`의 `replicas`는 `1`로 유지해야 합니다(플러그인이 모든 `master` Pod에 `RANK=0`을 부여하므로 여러 개면 충돌합니다). `worker` 기본값은 `1`입니다.
- **Pod 단위 자원과 일괄 스케줄링**: 자원은 Pod당 할당되며 전체 요구량은 모든 `master` 및 `worker` 레플리카의 합입니다. 백엔드가 전체 레플리카 수로 `minAvailable`을 설정하므로 모든 역할의 자원이 확보될 때까지 시작되지 않습니다.
- **일관된 환경**: 두 역할 모두 동일한 코드, 스토리지 마운트, 의존성 패키지 및 노드에 맞는 이미지 아키텍처가 필요합니다.

## 주입되는 환경 변수

저장소 권장 배포 버전인 [Volcano v1.10.0 `pytorch.go`](https://github.com/volcano-sh/volcano/blob/v1.10.0/pkg/controllers/job/plugins/distributed-framework/pytorch/pytorch.go) 기준으로(핵심 환경 변수 동작은 v1.13.0과 동일) 다음 환경 변수가 각 Pod에 주입됩니다.

| 변수명 | 설명 |
| --- | --- |
| `MASTER_ADDR` | `master` Pod의 DNS 주소 |
| `MASTER_PORT` | `23456` |
| `WORLD_SIZE` | `master + worker` 레플리카 총합(**Pod 수**이며 전체 GPU 프로세스 수를 의미하지 않음) |
| `RANK` | `master`는 `0`, `worker`는 `worker 인덱스 + 1` |

Crater는 `LOCAL_RANK`를 자동 주입하지 않습니다. `torchrun`(`python -m torch.distributed.run`) 같은 런처가 Pod 내부 로컬 프로세스 랭크와 프로세스 기준 `WORLD_SIZE` / `LOCAL_RANK`를 생성합니다. Pod당 1개 프로세스를 실행하면 총 프로세스 수는 Pod 수와 같고, Pod당 `g`개(`--nproc-per-node=g`)를 실행하면 총 프로세스 수는 `Pod 수 × g`가 됩니다. 클러스터의 Volcano 버전이 다를 경우 실제 플러그인 동작을 확인하십시오.

## 시작 명령 예시

Web 폼에서 `master`와 `worker`의 `workingDir` 및 `command` 기본값은 비어 있습니다. `command`를 지정하면 백엔드는 `root`(`RunAsUser: 0`) 권한으로 `[sh, -c, command]` 형태로 실행하며(`shell` 생략 시 기본값 `sh`), 비워 두면 이미지 기본 엔트리포인트가 유지됩니다.

Python과 PyTorch가 포함된 이미지를 준비하고, 영구 마운트 경로 `/workspace/train.py`에 `torch.distributed` 초기화, `DistributedDataParallel`, `DistributedSampler`, 체크포인트 저장 로직을 구현한 뒤 `master`와 `worker` 모두 작업 디렉터리를 `/workspace`로 설정하고 동일한 시작 명령을 입력합니다.

```bash
python -m torch.distributed.run \
  --nnodes="$WORLD_SIZE" --nproc-per-node=1 \
  --node-rank="$RANK" --master-addr="$MASTER_ADDR" \
  --master-port="$MASTER_PORT" /workspace/train.py
```

- **Pod당 다중 GPU**: Pod당 `g`개 프로세스를 실행하려면 `--nproc-per-node=g`로 지정하고 Pod마다 최소 `g`개의 GPU를 할당하십시오. GPU 수를 `worker` 레플리카 수로 중복 계산하지 마십시오.
- **검증 상태**: 시작 인자 확장, 폼 필드 및 Volcano `pytorch` 플러그인 환경 변수 규격은 검증되었으며, 클러스터에서 전체 분산 학습은 실행하지 않았습니다.

## 수명 주기 및 상태 확인

`master`가 완료되면 전체 작업이 완료 처리되며, `master`가 실패하면 작업이 종료됩니다. 종료 전에 체크포인트와 출력을 영구 마운트 경로에 저장하십시오.

CLI로 작업 상태, 이벤트, 로그 및 주입된 환경 변수를 확인할 수 있습니다.

```bash
crater job get JOB
crater job pods JOB
crater job events JOB
crater job logs JOB --pod POD
crater job exec JOB --pod POD -- env
```
