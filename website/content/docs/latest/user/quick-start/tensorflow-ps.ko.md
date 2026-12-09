---
title: TensorFlow PS 분산 학습
description: Volcano env 및 svc 플러그인을 기반으로 Crater에서 TensorFlow Parameter Server(PS) 작업을 구성하고 실행합니다.
audience: user
keywords:
  - Crater
  - TensorFlow
  - Parameter Server
  - TF_CONFIG
  - 분산 학습
related:
  - ./job-configuration.md
  - ./pytorch-ddp.md
  - ./batchprocess.md
  - ../toolbox/cli.md
---

Crater의 TensorFlow PS 작업은 백엔드에서 Volcano `tensorflow` 플러그인이 아니라 `env` 및 `svc` 플러그인을 활성화합니다. 작업은 파라미터를 저장하는 `ps`와 학습을 수행하는 `worker` 두 역할로 구성됩니다. 공통 자원, 이미지, 마운트 규칙은 [작업 설정 참조](./job-configuration.md)를 확인하십시오.

## 역할, 포트 및 자원

- **역할 및 레플리카 수**: 작업 이름은 `ps`와 `worker`이며 기본 레플리카 수는 각각 `1`입니다. 자원은 Pod 단위로 적용되며 스케줄러의 `minAvailable`은 두 역할의 레플리카 수 합계입니다. 예: `ps`(1 × 1 CPU / 2 GiB) + `worker`(2 × 4 CPU / 8 GiB / 1 GPU) = `9 CPU / 18 GiB / 2 GPU`.
- **내부 통신 포트**: 이 예시는 각 역할에 포트 이름 `tfjob`, 포트 `2222`를 사용합니다. 학습 서비스도 같은 포트에서 수신해야 합니다. 다른 포트를 사용하려면 포트 설정과 시작 스크립트를 함께 변경하십시오.

## 환경 검색 및 `TF_CONFIG` 구성

Crater는 `TF_CONFIG`를 자동 생성하지 않으므로 시작 스크립트에서 Volcano가 제공하는 정보를 바탕으로 역할과 인덱스별로 직접 구성해야 합니다.

| 출처 | 내용 |
| --- | --- |
| `VC_TASK_INDEX` | Volcano `env` 플러그인이 주입하는 역할 내 Pod 인덱스(`0..replicas-1`, 구형 `VK_TASK_INDEX`와 동일 값) |
| `/etc/volcano/ps.host` | Volcano `svc` 플러그인이 마운트하는 `ps` 호스트 목록 |
| `/etc/volcano/worker.host` | Volcano `svc` 플러그인이 마운트하는 `worker` 호스트 목록 |

공유 마운트 `/workspace/bootstrap.py`에 아래와 같은 부트스트랩 스크립트를 두고, 두 역할 모두 작업 디렉터리를 `/workspace`로 맞춘 뒤 코드, 마운트 및 이미지 아키텍처를 일치시켜 실행합니다.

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

실행 명령은 `ps` 역할에 `python /workspace/bootstrap.py ps`, `worker` 역할에 `python /workspace/bootstrap.py worker`를 지정합니다. 두 역할 모두 `workingDir`과 `command` 기본값은 미설정이며, `command` 지정 시 백엔드가 `root`(`RunAsUser: 0`) 권한으로 `[sh, -c, command]`를 실행합니다.

## 학습 코드 호환성 및 TensorBoard 규칙

- 학습 진입점은 `ps` / `worker` 토폴로지에 맞는 TensorFlow 분산 학습을 구현하고 `TF_CONFIG`에서 클러스터 주소와 역할을 읽어야 합니다.
- TensorBoard 요약을 기록할 때는 `worker-0`(`TF_CONFIG`의 `task.type == "worker"` 및 `task.index == 0`)이 chief 역할로 `TENSORBOARD_LOGDIR`에 전역 이벤트를 기록하여 `ps`나 다른 worker의 중복 기록을 방지합니다.
- 일부 TensorFlow 버전은 이 두 역할(`ps` + `worker`) 폼에 포함되지 않는 `coordinator` 태스크를 요구할 수 있으므로 현재 토폴로지에 맞는 학습 진입점을 선택하거나 전용 coordinator용 작업 명세를 별도로 구성하십시오.
- **검증 상태**: `bootstrap.py`의 `TF_CONFIG` 생성 로직, 폼 필드 및 백엔드 `env`/`svc` 플러그인 규격은 검증되었으며, 클러스터에서 전체 TensorFlow 학습은 실행하지 않았습니다.

## 수명 주기 및 문제 해결

`worker` 태스크가 완료되면 전체 작업이 완료됩니다. 종료 전에 체크포인트와 결과를 영구 스토리지에 저장하십시오. 시작 스크립트가 출력한 `TF_CONFIG`는 작업 로그에서 확인합니다. `job exec -- env`는 컨테이너의 초기 환경을 보여 주며 다른 Python 프로세스에서 나중에 설정한 변수는 표시하지 않습니다.

```bash
crater job pods JOB
crater job events JOB
crater job logs JOB --pod POD
crater job exec JOB --pod POD -- env
```
