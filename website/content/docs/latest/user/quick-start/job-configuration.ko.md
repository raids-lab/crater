---
title: 작업 설정 참조
description: Crater 작업의 자원, 이미지, 노드 제어, 계정, 환경 변수, 시작 명령, 스토리지 마운트 및 포트 포워딩 설정을 안내합니다.
audience: user
keywords:
  - Crater
  - 작업 설정
  - 자원 할당
  - 스토리지 마운트
  - 환경 변수
  - 노드 선택
  - 포트 포워딩
related:
  - ./interactive.md
  - ./batchprocess.md
  - ./pytorch-ddp.md
  - ./tensorflow-ps.md
  - ./job-lifecycle.md
  - ../toolbox/tensorboard-panels.md
  - ../toolbox/external-access/ingress-rule.md
---

이 문서는 Crater 작업 폼과 CLI 생성 명령에서 공통으로 사용하는 설정 항목을 정리합니다. CLI 사용법은 [Crater CLI 사용 가이드](../toolbox/cli.md)를 참고하십시오.

## 자원 및 레플리카 수

각 자원 설정 블록은 **Pod 1개당** 요청량입니다. 분산 작업에서 역할별 `replicas`는 `1` 이상의 정수(기본값 `1`)이며, 단일 노드 및 인터랙티브 작업의 레플리카 수는 사실상 `1`입니다.

| 항목 | Web 기본값 및 규칙 | CLI 규칙 | 비고 |
| --- | --- | --- | --- |
| CPU | 기본 `1`코어, `0` 이상 정수 | 소수 입력 가능(예: `0.5`, `2`) | `0`을 선택해도 무제한 할당량이 되지 않음 |
| 메모리 | 기본 `2` GiB, `0` 이상 정수 | Kubernetes 수량 형식(예: `4Gi`) | `0`을 선택해도 무제한 할당량이 되지 않음 |
| GPU 수 | 기본 `0`(비활성화) | `0` 이상 정수(기본 `0`) | `0` 초과 시 클러스터에 공개된 GPU 자원 선택 필수 |
| vGPU | 기본 꺼짐 | 지원 환경에서 요청 본문으로 설정 | 수량과 단위는 설치된 디바이스 플러그인의 확장 자원에 따르며 고정된 공통 비율이나 메모리 단위가 없음 |
| RDMA | 기본 꺼짐 | `--file`의 리소스 요청으로 지정 | 활성화 시 Pod당 선택한 네트워크 자원 `1`개 요청 |

- **GPU 자원 이름**: 제공되는 자원 이름은 클러스터마다 다릅니다. Web 드롭다운이나 `crater resource ls`로 확인하며, 모든 환경에 `nvidia.com/a100` 등이 있다고 가정하지 마십시오.
- **Web 양식의 RDMA 및 vGPU 조건**: GPU 모델을 선택하고 `gpu.count > 0`일 때만 RDMA 또는 vGPU가 요청에 포함됩니다. RDMA 선택이 학습용 NCCL 설정을 자동으로 구성하지는 않으며, 노드 하드웨어, 디바이스 플러그인, 이미지 내 라이브러리가 일치해야 합니다.
- **총 자원 계산 예시**: `master`(1 레플리카 × 2 CPU / 4 GiB / 1 GPU) + `worker`(2 레플리카 × 4 CPU / 8 GiB / 1 GPU)의 합계는 `10 CPU / 20 GiB / 3 GPU`입니다.

## 컨테이너 이미지

이미지 링크를 등록하면 Crater가 레지스트리에서 지원하는 Linux 아키텍처를 확인합니다. **아키텍처** 필터로 이미지를 찾을 수 있습니다. 작업 제출 시 레지스트리를 다시 확인하고 이미지와 노드 제약 조건을 모두 만족하는 노드를 선택하며, 해당 실행에는 이미지 digest를 고정합니다. 템플릿에는 원래 참조가 남으므로 태그로 복제하면 그 시점에 태그가 가리키는 이미지를 사용합니다. 같은 이미지를 재현하려면 템플릿에 digest를 지정하세요.

비공개 레지스트리가 읽기를 거부하면 아키텍처를 알 수 없는 상태로 등록할 수 있습니다. CLI로 이 링크를 제출할 때 조회할 수 있는 등록 정보에 알려진 아키텍처가 없으면 `--arch` 값을 사용합니다. 생략하면 검증되지 않은 AMD64를 사용합니다.

## 대상 노드 제어

노드 제어는 기본 꺼짐 상태입니다. 활성화하면 허용(include)/제외(exclude) 목록이 `kubernetes.io/hostname` `In`/`NotIn` 필수 어피니티로 변환되며, 활성화 시 노드 목록은 비어 있을 수 없습니다.

자원, GPU, 이미지 아키텍처, 계정 할당량 제약은 그대로 적용됩니다. 현재 클러스터 노드 상태와 제약 조건을 기준으로 한 배치 가능성 검사 실패, 단일 작업 요청량의 큐 상한 초과(관리자가 큐 할당량을 활성화하고 현재 대기열에 유효한 한도를 설정한 경우에만 검사), 또는 스토리지 할당량 검사 실패 시 시스템은 **작업 생성을 즉시 거부**하며 `Pending` 작업이 생성되지 않습니다. 제출 검사를 통과해 대기열에 들어간 작업만 클러스터 자원이나 조건에 맞는 노드가 일시적으로 부족할 때 `Pending` 상태로 대기합니다. 스케줄링 및 상태 전환 세부 사항은 [작업 수명 주기](./job-lifecycle.md)를 참고하고, `crater job ls`, `crater job queue --mine`, `crater job events JOB`과 이미지·Pod 로그를 함께 점검하십시오.

## 계정

Crater에서 **계정(Account)**은 로그인 사용자가 아니라 스케줄링 큐 및 과금 컨텍스트를 의미합니다([사용자 및 계정](./user-account.mdx) 참조). 제출 전 현재 계정, 한도 및 사용 가능한 자원을 확인하십시오.

## 환경 변수 및 TensorBoard 로그 디렉터리

- **환경 변수(`envs`)**: Web 폼에서는 이름과 값 모두 비어 있을 수 없으며(기본값 `[]`), 분산 작업에서는 모든 역할에 공유됩니다.
- **변수 참조 및 순서**: `envs`는 Pod 컨테이너의 `env` 목록에 기록됩니다. Kubernetes `env[].value`에서는 같은 `env` 목록에서 **앞에 먼저 정의된 변수**를 `$(VAR_NAME)` 형식으로 참조할 수 있으며(정의 순서가 영향), `$VAR_NAME`은 컨테이너 내부 셸 실행 시 확장됩니다. 예를 들어 `TRAIN_ROOT=/workspace`를 먼저 정의하고 그 뒤에 `OUTPUT_DIR=$(TRAIN_ROOT)/output`을 정의하면 `OUTPUT_DIR`은 `/workspace/output`으로 확장됩니다. 공유 템플릿에 자격 증명을 넣지 마십시오.
- **시스템 예약 필드**: 백엔드 `GenerateEnvs`는 사용자 지정 `envs` 목록 **뒤에** `NB_USER`, `NB_GID`, `NB_UID`를 추가하므로 앞쪽 사용자 변수에서 `$(NB_USER)`를 참조할 수 없습니다. PyTorch 플러그인은 `MASTER_ADDR`, `MASTER_PORT`, `RANK`, `WORLD_SIZE`를 설정합니다. 이러한 예약 변수를 덮어쓰지 마십시오.
- **TensorBoardLogDir**: Web 폼의 `tensorboardLogDir` 필드는 절대 경로 또는 빈 문자열을 입력합니다. 비워 두면 프론트엔드가 기본 경로를 생성해 `envs`의 `TENSORBOARD_LOGDIR`로 기록합니다(WebIDE는 `/home/<사용자명>/workspace/tensorboard-runs/__CRATER_JOB_NAME__`, Jupyter / 사용자 정의 / PyTorch DDP / TensorFlow PS는 `/home/<사용자명>/tensorboard-runs/__CRATER_JOB_NAME__`). 백엔드는 `__CRATER_JOB_NAME__` 플레이스홀더만 실제 고유 작업 이름으로 치환하며 **상대 경로를 해석하지 않습니다**. CLI와 API에는 별도 `tensorboardLogDir` 필드가 없으므로 `envs`에 `TENSORBOARD_LOGDIR`을 직접 전달해야 합니다. 학습 코드는 해당 경로에 실제 event 파일을 기록해야 하며, 마운트를 수정한 경우 영구 마운트 경로 안에 있는지 확인하십시오. 자세한 내용은 [TensorBoard 패널](../toolbox/tensorboard-panels.md)을 참조하십시오.

## 셸, 시작 명령 및 작업 디렉터리

| 제출 경로 | 기본 `shell` | 기본 `workingDir` | 기본 `command` |
| --- | --- | --- | --- |
| Web 사용자 정의(단일 노드) | `/crater-start.sh` | `/home/<사용자명>` | 비어 있음(이미지 기본 명령 유지) |
| CLI `crater job create custom` | `sh` | `/workspace` | 비어 있음(이미지 기본 명령 유지) |
| Web 분산(PyTorch / TensorFlow) | 미설정(명령 지정 시 `sh`) | 미설정 | 미설정 |

Web 사용자 정의 폼의 **Shell** 드롭다운 선택지, 제출 값 및 실행 주체는 다음과 같습니다.

| UI 표시 이름 | 제출 값(`shell`) | 실행 주체 | 동작 |
| --- | --- | --- | --- |
| `bash`(`일반 사용자` 배지, 기본값) | `/crater-start.sh` | `NB_USER` | 시작 래퍼가 `NB_USER` 환경을 준비한 뒤 `/bin/zsh`, `/bin/bash`, `/bin/sh` 순으로 사용 가능한 셸을 선택해 `sudo` 실행 |
| `bash`(`ROOT 사용자` 배지) | `bash` | `root`(`RunAsUser: 0`) | `["bash", "-c", command]` 직접 실행 |
| `sh`(`ROOT 사용자` 배지) | `sh` | `root`(`RunAsUser: 0`) | `["sh", "-c", command]` 직접 실행 |

- **실행 동작**: 컨테이너는 `RunAsUser: 0` / `RunAsGroup: 0`으로 생성됩니다. `command`가 비어 있지 않으면 `[shell, -c, command]`로 실행되며(`shell` 생략 시 백엔드 기본값은 `sh`), `command`가 비어 있으면 이미지의 기본 `ENTRYPOINT` / `CMD`가 유지됩니다.
- **시작 래퍼**: Web 사용자 정의에서 일반 사용자를 선택하면 `/crater-start.sh`를 통해 실행되므로 이미지에 `/bin/bash`, `groupadd`/`useradd`, `sudo` 및 대상 셸이 있어야 합니다. ROOT 옵션, 분산 작업 및 CLI 기본값은 `/crater-start.sh`를 거치지 않고 대상 셸을 직접 실행합니다.
- **명령 예시**: Web **시작 명령** 입력란에는 명령 문자열을 그대로 입력하고 전체 입력을 바깥쪽 따옴표로 감싸지 마십시오. `user/project`를 `/workspace`에 마운트하고 `workingDir`을 `/workspace`로 지정한 경우 다음과 같이 실행할 수 있습니다.

```bash
python train.py --output-dir /workspace/output
```

명령 내에서 디렉터리를 이동하려면 `cd /workspace && python train.py`를 사용하십시오. 여러 줄 스크립트와 `#` 주석을 지원하며, `&&`는 실패 시 중단되고 `;`는 실패해도 다음 명령을 계속 실행합니다.

## 스토리지 마운트

기본 마운트와 작업 디렉터리는 작업 유형에 따라 다르며, 최종 데이터 영속성은 **실제로 설정된 마운트 경로**를 따릅니다.

| 작업 유형 | 기본 마운트(`subPath` -> 컨테이너 경로) | 기본 `workingDir` | 비고 |
| --- | --- | --- | --- |
| WebIDE | `user` -> `/home/<사용자명>/workspace`<br/>`user/.ssh` -> `/home/<사용자명>/.ssh` | `/home/<사용자명>` | `HOME` 루트 `/home/<사용자명>` 전체는 마운트되지 않으므로 영구 파일은 `workspace` 등 마운트 경로에 저장 |
| Jupyter / 단일 노드 사용자 정의 | `user` -> `/home/<사용자명>` | `/home/<사용자명>` | 개인 공간을 홈 디렉터리에 직접 마운트 |
| PyTorch DDP / TensorFlow PS | `user` -> `/home/<사용자명>` | 미설정 | 모든 역할이 공유하며 필요 시 마운트와 `workingDir`을 조정 |

마운트 경로는 절대 경로여야 하며 `..` 또는 `//`를 포함하거나 `/`에 마운트할 수 없고, 정규화된 마운트 지점이 중복될 수 없습니다.

- **마운트 유형**: 작업 공간 마운트(`type: 1`, `subPath`)와 데이터셋 마운트(`type: 2`, 데이터셋 ID)로 구분됩니다. 권한과 공유 범위는 플랫폼이 검증합니다.
- **데이터 영속성**: 영구 마운트 경로에 기록한 데이터만 작업 종료 또는 삭제 후에도 보존됩니다. 컨테이너 루트 파일시스템이나 마운트되지 않은 경로(WebIDE 기본 설정 시 `/home/<사용자명>` 최상위 파일 또는 `/tmp` 등)는 자동 보존되지 않습니다.
- **할당량 검사**: 클러스터에 스토리지 할당량 검사가 활성화되어 있고 작업에 마운트가 1개 이상 설정된 경우에만 개인 할당량을 검사하며, 비활성화되었거나 마운트가 없으면 검사를 건너뜁니다. 검사 실패 또는 할당량 초과 시 제출이 거부됩니다.

## 포트 포워딩 및 외부 접근

포트 포워딩 규칙(`forwards`)의 기본값은 `[]`입니다. 규칙 이름(`name`)은 영문 소문자 1–20자, 포트(`port`)는 `1–65535` 범위여야 하며(예: `web:8080`), 컨테이너 프로세스는 `0.0.0.0`과 대상 포트에서 수신 대기해야 합니다.

컨테이너 포트를 여는 것만으로 외부 Ingress가 게시되지는 않습니다. 자세한 설정은 [Ingress 접근 규칙](../toolbox/external-access/ingress-rule.md)을 참고하고, 노출 서비스에는 적절한 인증을 적용하십시오.
