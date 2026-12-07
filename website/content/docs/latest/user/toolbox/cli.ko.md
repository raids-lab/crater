---
title: Crater CLI 사용 가이드
description: Crater CLI 설치 및 로그인, 작업 제출과 조회, 원격 파일 관리, 작업 셸 및 SSH 연결 방법을 안내합니다.
audience: user
keywords:
  - Crater CLI
  - crater job
  - crater file
  - crater auth
  - job exec
  - job ssh
related:
  - ../quick-start/job-configuration.md
  - ../quick-start/user-account.mdx
  - ./ssh/ssh-func.md
---

Crater CLI(`@raids-lab/crater-cli`)는 터미널에서 플랫폼 로그인, 스케줄링 계정 전환, 작업 제출 및 진단, 원격 파일 전송, 실행 중인 컨테이너 접속을 수행하는 도구입니다. 전체 명령어 규약과 플래그 목록은 [`cli/docs/COMMANDS.md`](https://github.com/raids-lab/crater/blob/main/cli/docs/COMMANDS.md)를 기준으로 합니다.

## 설치, 로그인 및 환경 확인

```bash
npm install -g @raids-lab/crater-cli
crater version
crater auth login --platform https://crater.example.com --mode normal
crater compatibility
```

`--username`과 `--password`를 생략하면 `crater auth login`이 대화형 프롬프트로 입력을 받습니다(`normal` 또는 `ldap` 모드 지원). 계정 전환 및 클러스터 상태 확인에는 다음 명령을 사용합니다.

```bash
crater account ls
crater account current
crater account use NAME
crater job ls
crater job queue --mine
crater node ls
crater resource ls
```

`crater account use NAME`에는 닉네임이나 숫자 ID가 아니라 `crater account ls`가 반환한 정확한 `name`을 입력하십시오. 일반 사용자 명령은 각 리소스 도메인(`crater job ...`, `crater image ...`) 아래에 있으며, 관리자 명령은 `--admin` 옵션 대신 `crater admin ...` 하위로 분리되어 있습니다.

## 주요 작업별 명령 요약

| 작업 유형 | 주요 명령 | 비고 |
| --- | --- | --- |
| 작업 조회 및 로그 확인 | `crater job get JOB`, `crater job pods JOB`, `crater job events JOB`, `crater job logs JOB` | `JOB`은 `crater job ls`의 플랫폼 작업 이름 |
| 단일/인터랙티브 작업 제출 | `crater job create custom`, `crater job create jupyter\|webide` | CLI 플래그 또는 `--file <json>` 지원 |
| 분산 작업 제출 | `crater job create pytorch --file <json>`, `crater job create tensorflow --file <json>` | `--file`은 Web UI 템플릿이 아닌 **백엔드 요청 JSON**을 사용 |
| 원격 파일 관리 | `crater file ls [remote-path]`, `crater file upload <local-file> <remote-path>`, `crater file download <remote-file> [local-path]` | 논리 루트는 `user`, `public`, `account`만 허용 |
| 모델 및 데이터셋 다운로드 | `crater download create`, `crater download model <NAME>`, `crater download dataset <NAME>`, `crater download ls`, `crater download logs <ID>` | 로컬이 아닌 플랫폼 측에서 다운로드 수행 |
| 이미지 및 빌드 조회 | `crater image ls`, `crater image build ls` | `crater image ls --available`로 작업 제출 시 선택 가능한 이미지 조회 |
| 승인 요청 및 템플릿 조회 | `crater order ls`, `crater order get <ID>`, `crater template ls`, `crater template get <ID>` | 신청 내역 및 저장된 템플릿 확인 |

### 사용자 정의 학습 작업 제출 및 추적

스크립트를 업로드하고 단일 노드 학습 작업을 제출하는 예시입니다(접근 가능한 이미지와 실제 존재하는 원격 경로로 대체하십시오. CLI와 Web 기본값 차이는 [작업 설정 참조](../quick-start/job-configuration.md)를 확인하세요).

```bash
crater file ls user
crater file upload ./train.py user/project/train.py
crater job create custom \
  --name training \
  --image IMAGE \
  --cpu 2 \
  --memory 4Gi \
  --volume user/project:/workspace \
  --working-dir /workspace \
  --shell sh \
  --command 'python train.py --output-dir /workspace/output'
```

제출 후 반환된 플랫폼 작업 이름으로 상태와 로그를 확인합니다.

```bash
crater job ls
crater job logs JOB
```

분산 작업(`crater job create pytorch --file <json>`, `crater job create tensorflow --file <json>`)은 Web UI에서 내보낸 `{version, type, data}` 템플릿 봉투가 아니라 백엔드 요청 DTO 계약에 맞춘 JSON 파일을 전달해야 합니다.

---

Crater CLI 로그인 후 `crater job ls`로 플랫폼 작업 이름을 확인하고 실행 중인 작업에 연결하십시오. 아래 명령의 `JOB`은 해당 작업 이름입니다. CPU 전용 노드, 국산 가속기 및 플랫폼 지원 노드에서 사용할 수 있으며, `job exec`는 해당 기능을 제공하는 백엔드(API v7)가 필요하고 로컬 kubectl, kubeconfig 또는 컨테이너 SSH 서비스가 필요하지 않습니다.

## 사용자 셸 접속

로컬 터미널에서 실행합니다:

```bash
crater job exec JOB
```

CLI는 입력 전달, 터미널 할당 및 터미널 크기 동기화를 자동으로 처리하며 작업 사용자의 HOME에서 대화형 로그인 셸을 엽니다. 종료 시 로컬 터미널이 복구됩니다. 다중 Pod 또는 다중 컨테이너 작업은 `crater job pods JOB`으로 대상을 확인한 뒤 `--pod POD`, `--container CONTAINER`로 지정하십시오.

## 명령 및 스크립트 실행

```bash
crater job exec JOB -- python -V
crater job exec JOB --pod POD -c CONTAINER -- uname -m
cat script.sh | crater job exec JOB -i -- sh
crater job exec JOB -it -- python
crater job exec JOB --json --no-interactive -- python -V
```

명령과 인자는 `--` 뒤에 배치하며 인자 경계는 그대로 유지됩니다. 파이프라인, 변수 확장 또는 리디렉션이 필요하면 `-- sh -c '...'`를 명시하십시오. `-i`는 표준 입력을 전달하며 `-t`는 터미널을 할당합니다(`-t`는 `-i`와 로컬 TTY 입출력이 모두 필요하며 `--json`, `--no-interactive`와 함께 사용할 수 없습니다).

일반 모드는 stdout과 stderr를 분리해 스트리밍하고 TTY 모드는 둘을 병합합니다. `--json` 성공 결과는 `data.exec`(대상, `stdout`, `stderr`, `exit_code`)에 담기며 총 출력 제한은 16 MiB입니다. 대용량이나 바이너리 출력은 일반 모드에서 리디렉션하십시오. 원격 명령이 0이 아닌 코드로 종료하면 CLI는 종료 코드 4를 반환하며 원격 상태는 오류의 `context.exit_code`에 보존됩니다.

## 사용자 환경

Exec는 컨테이너의 `NB_USER`를 우선 사용하며 미설정 시 현재 컨테이너 사용자를 사용합니다. HOME과 셸은 컨테이너 사용자 정보에서 가져오며 시작 설정은 선택된 셸 규칙에 따라 로드됩니다.

Exec는 컨테이너 환경과 작업 사용자의 셸 구성을 사용합니다. 필요한 환경 변수는 컨테이너 환경이나 셸 시작 파일에 설정하십시오. 일반 명령은 접근 가능하면 컨테이너 작업 디렉터리를 유지하고 불가하면 HOME으로 이동합니다. 대화형 셸은 HOME에서 시작합니다.

비 TTY 명령은 기본적으로 사용자 셸이 내보낸 환경을 먼저 탐지한 뒤(최대 10초, 1 MiB) 시작 출력을 버리고 원래 인자를 실행합니다. 사용자 설정이 막히거나 컨테이너 환경만 필요하면 다음을 실행하십시오:

```bash
crater job exec JOB --env-mode container -- env
```

이 모드에서도 작업 사용자와 HOME은 유지됩니다. 별칭(alias)과 셸 함수는 해당 셸을 명시적으로 호출해야 합니다. 플랫폼 시작 스크립트를 우회하는 커스텀 이미지는 이미지 또는 시작 단계에서 작업 사용자를 준비해야 하며, `/bin/sh`, `env -0`, dd/wc 등 기본 도구와 사용자 전환을 위한 runuser, sudo 또는 su를 포함해야 합니다.

## WebIDE 및 Jupyter 작업

`job exec`는 같은 작업 컨테이너 내에서 새 프로세스를 시작하므로 WebIDE, Jupyter 서비스 및 기존 Notebook은 계속 실행됩니다. 작업 사용자 환경을 사용하며 WebIDE에서 선택한 Python 인터프리터나 Notebook 커널에 연결하지 않습니다. 특정 Conda 환경이나 인터프리터는 직접 지정하십시오:

```bash
crater job exec JOB -- conda run -n myenv python script.py
crater job exec JOB -- /opt/conda/envs/myenv/bin/python script.py
```

## 플랫폼 관리자 작업 접속

플랫폼 관리자는 `crater admin job ls`로 작업 이름을 찾고 `crater admin job exec JOB`으로 대화형 셸을 열거나 `crater admin job exec JOB -- COMMAND`로 명령을 실행할 수 있습니다. 현재 로그인 계정을 사용하며 `job exec`와 동일한 대상 지정 및 출력 옵션을 지원합니다(백엔드 API v10 필요).

## 로컬 SSH 사용

먼저 [SSH 연결 가이드](./ssh/ssh-func.md)에 따라 컨테이너 SSH 서비스와 공개 키를 설정한 뒤 실행하십시오:

```bash
crater job ssh JOB
crater job ssh JOB --connect
crater job ssh JOB --connect --identity-file ~/.ssh/id_ed25519
crater job ssh JOB --connect --user USER
```

`job ssh`는 연결 주소를 출력합니다. `--connect`를 사용하면 로컬 OpenSSH가 로컬 설정 및 호스트 키 검증 규칙에 따라 접속합니다. 기본 사용자는 현재 플랫폼 로그인 사용자 이름이며, 컨테이너 계정이 다르면 `--user`를, 개인 키를 선택하려면 `--identity-file`을 지정하십시오. 대화형 연결에는 로컬 터미널이 필요합니다.

이미지가 SSH 비밀번호 인증을 허용하지만 사용 가능한 키나 컨테이너 비밀번호가 없다면 먼저 `crater job exec JOB`으로 컨테이너에 접속해 `sudo passwd "$(id -un)"`(root는 `passwd`)로 비밀번호를 설정하십시오. Exec에는 컨테이너 비밀번호가 필요하지 않지만 비밀번호 설정에는 root 또는 sudo 권한이 필요합니다. 이 비밀번호는 컨테이너 사용자 전용이며 플랫폼 LDAP 비밀번호와 별개입니다. 이후 필요 시 `--user`를 지정하여 `crater job ssh JOB --connect`로 접속하십시오.

SSH는 플랫폼 관리자의 접근 권한을 유지하지만 일반 사용자는 현재 계정의 본인 작업으로 제한됩니다(`job exec` 역시 현재 계정의 본인 소유 필요). SSH는 Pod에 sidecar가 주입되어도 작업의 메인 컨테이너를 자동으로 선택합니다.
