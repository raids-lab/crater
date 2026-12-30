---
title: Crater CLI 사용 가이드
description: Crater CLI 설치 및 API 호환성, JSON·종료 코드 규약, 외부 에이전트 Skills, CPU/GPU 작업 제출 및 exec/SSH 연결 방법을 안내합니다.
audience: user
keywords:
  - Crater CLI
  - crater job
  - crater file
  - crater auth
  - crater skills
  - job exec
  - job ssh
related:
  - ../quick-start/job-configuration.md
  - ../quick-start/user-account.mdx
  - ./ssh/ssh-func.md
---

Crater CLI(`@raids-lab/crater-cli`)는 터미널에서 플랫폼 로그인, 스케줄링 계정 전환, 작업 제출 및 진단, 원격 파일 전송, 실행 중인 컨테이너 접속을 수행하는 CLI 도구입니다. 전체 명령어 규약은 [`cli/docs/COMMANDS.md`](https://github.com/raids-lab/crater/blob/main/cli/docs/COMMANDS.md)를 기준으로 합니다.

## 설치 및 플랫폼 패키지

`@raids-lab/crater-cli`는 `os` / `cpu` 조건이 지정된 선택적 의존 패키지(`@raids-lab/crater-cli-{linux,darwin,win32}-{x64,arm64}`)를 통해 현재 시스템용 네이티브 바이너리를 설치하고 `crater` 명령을 제공합니다. 설치 시 `--no-optional` 또는 `--omit=optional` 옵션을 주지 마십시오. Windows 지원은 현재 실험적입니다.

```bash
# npm latest 태그(현재 1.4.5 배포) 설치
npm install -g @raids-lab/crater-cli

# 특정 릴리스 클러스터에 맞춰 버전을 고정하는 예시:
npm install -g @raids-lab/crater-cli@1.4.5
```

미출시 `main` 백엔드 기능(`crater user fields`, `crater job queue` 등)을 대상으로 할 때는 `cli/` 디렉터리에서 소스 빌드로 개발용 바이너리를 생성해야 합니다.

## 제품 버전, API 버전 및 호환성 진단

`crater`는 **제품 버전**과 **API 계약 버전**을 구분합니다.

* **제품 버전**: `crater --version` 또는 `crater version --json`으로 확인합니다(릴리스는 `1.4.5` 등의 SemVer, 소스 개발 빌드는 `dev`).
* **API 버전**: CLI와 백엔드 간 인터페이스를 식별하는 정수 계약 번호이며 URL의 `/api/v1`과는 무관합니다. 현재 `main` 브랜치 기준은 다음과 같습니다.
  * **CLI**: API 버전 `14`, 최소 지원 백엔드 API `14`.
  * **백엔드**: API 버전 `14`, 최소 지원 CLI API `14`.

LDAP가 학번·사번으로 기존 계정을 찾으면 Crater 사용자 이름이 로그인 이름과 다를 수 있습니다. CLI v13은 로그인 이름을 저장하고 v14는 백엔드가 반환한 사용자 이름을 저장합니다. 따라서 CLI v13으로 v14 백엔드에 연결하면 `crater compatibility`가 CLI 버전이 너무 낮다고 알립니다.

일반 업무 명령은 진단용 `User-Agent`와 `X-Crater-API-Version` 헤더만 전송하며, 자동 핸드셰이크나 전역 차단을 **수행하지 않습니다**. 호환성 확인이 필요할 때 `crater compatibility`를 명시적으로 실행하십시오(로그인 불필요, 활성 자격 증명이 없을 때는 `--platform <URL>` 지정):

```bash
crater version --json
crater auth login --platform https://crater.example.com --mode ldap
crater compatibility
crater compatibility --platform https://crater.example.com --json
```

* 호환되면 종료 코드 `0`을 반환합니다. 양측 중 하나가 최소 요구치를 충족하지 못하거나 구버전 백엔드에서 `/api/cli/compatibility`가 404를 반환하면 `api_error`(`ERR_API_VERSION_MISMATCH`)와 함께 **종료 코드 `4`**로 종료합니다. 활성 자격 증명 없이 `--platform`을 생략하면 `usage_error`(종료 코드 `2`)를 반환합니다.
* 호환되지 않더라도 변경된 계약에 의존하지 않는 명령은 계속 실행할 수 있으며, 신규·변경 계약에 의존하는 명령(예: API 14의 `crater auth login --mode browser`, API 13의 신청서 정렬 등)만 실패하거나 제한될 수 있습니다.

## 인증 컨텍스트, 계정 전환 및 자동화 규약

### 브라우저가 없는 서버에서 CLI 로그인

통합 로그인 시 아래 주소를 클러스터의 HTTPS 주소로 바꾸세요. 서버에 브라우저가 없어도 다른 기기에서 승인할 수 있습니다.

```bash
crater auth login --platform https://crater.example.edu --mode browser
```

QR 코드를 스캔하거나 터미널에 표시된 링크를 여세요. 로그인 후 계정과 터미널 코드를 확인하고 5분 이내에 승인하세요. 스캔만으로는 승인되지 않습니다. 직접 시작한 요청만 승인하세요.

### 인증 및 계정 전환

* **로그인 ID(`auth`)**: `(platform_url, username, method)` 3요소를 키로 로컬 `state.json`(권한 `0600`)에 저장합니다(`method`는 `ldap`(기본값), `normal` 또는 `browser`). `crater auth ls --json`은 `token`과 `refresh_token`을 제외하고 출력하며, 액세스 토큰 만료 시 CLI가 `refresh_token`으로 자동 갱신합니다. 비밀번호, 토큰, `state.json`을 채팅이나 일반 셸 기록에 남기지 마십시오.
* **계정 컨텍스트(`account`)**: 스케줄링 큐와 과금 귀속을 결정합니다. `crater account use NAME`에는 닉네임이나 숫자 ID가 아닌 `crater account ls`가 반환한 정확한 `name`을 전달해야 합니다:

```bash
crater account ls
crater account current --json
crater account use NAME
```

### JSON 출력, 스트림 및 종료 코드

* **`--json`**: `--no-interactive`를 강제하며 `--` 앞의 어느 위치에나 둘 수 있습니다. 성공 시 정렬된 JSON(`{"status":"OK","data":{...}}`)을 `stdout`으로, 오류 시 구조화된 JSON(`{"category":"...","code":"...","message":"...","context":{...}}`)을 `stderr`로 출력합니다.
* **종료 코드**: `0` 성공, `1` 비구조화 오류, `2` `usage_error`(인자 오류 또는 로컬 `ERR_NOT_FOUND` 자격 증명 누락), `3` `cancelled`(구조화된 사용자 취소), `4` `api_error`(HTTP 4xx/5xx, 네트워크 오류, `compatibility` 불일치, `job exec` 원격 비정상 종료 `ERR_REMOTE_COMMAND_FAILED`), `5` `system_error`(로컬 설정/파일 I/O, JSON 인코딩, `job exec` 16 MiB 초과, OpenSSH 비정상 종료).

## 외부 에이전트 및 CLI Skills

Claude Code, Codex 등 외부 AI 에이전트에 Crater를 연동할 때는 저장소에 포함된 [Crater CLI Skills](https://github.com/raids-lab/crater/tree/main/cli/skills) 설치를 권장합니다:

```bash
npx skills add https://github.com/raids-lab/crater/tree/main/cli -l
npx skills add https://github.com/raids-lab/crater/tree/main/cli -g --all
```

`cli/skills/`에 정의된 주요 에이전트 규칙:

* 호출 전 `crater-cli-shared`를 먼저 읽고, 자동화 조회에는 `--json --no-interactive`를 붙여 `stdout`의 `data.*`와 `stderr`의 `category`, `code`, `context`를 파싱합니다.
* 페이지네이션 목록은 기본 `1`페이지, `15`건을 반환합니다. `data.pagination.total`로 추가 페이지 여부를 판단하고 전체 결과가 필요할 때만 `--all-pages`를 사용합니다.
* `crater-cli-auth`는 플랫폼/사용자 전환(`auth switch`)과 스케줄링 계정 전환(`account use`)을 구분합니다. 변경 명령 실행 전 사용자 의도를 확인하며 `--yes`를 임의로 추가하지 않습니다.
* `crater-cli-job`은 `crater job queue --mine --json`, `crater job get JOB --json`, `crater job events JOB --json`으로 대기·실행 상태를 진단합니다. 관리자 명령은 `--admin` 대신 `crater admin ...` 하위에 위치합니다.

## 주요 작업 및 작업 제출 예시

| 작업 유형 | 주요 명령 | 비고 |
| --- | --- | --- |
| 대기열 및 작업 상세 | `crater job queue --mine`, `crater job get JOB`, `crater job pods JOB`, `crater job events JOB`, `crater job logs JOB` | `JOB`은 `crater job ls`의 플랫폼 작업 이름 |
| 단일·대화형 작업 제출 | `crater job create custom`, `crater job create jupyter\|webide` | CLI 플래그 또는 `--file <json>` 지원 |
| 분산 작업 제출 | `crater job create pytorch --file <json>`, `crater job create tensorflow --file <json>` | `--file`은 백엔드 요청 JSON을 받음(Web 템플릿 형식 불가) |
| 원격 파일 관리 | `crater file ls [remote-path]`, `crater file mkdir <remote-path>`, `crater file upload <local-file> <remote-path>`, `crater file download <remote-file> [local-path]` | 논리 루트는 `user`, `public`, `account`만 허용; `upload`는 상위 디렉터리 자동 생성 안 함 |
| 모델·데이터셋 다운로드 | `crater download create`, `crater download model <NAME>`, `crater download dataset <NAME>`, `crater download ls`, `crater download logs <ID>` | 다운로드는 플랫폼 측에서 실행 |
| 이미지·자원·신청서 | `crater image ls --available`, `crater resource ls --with-vendor-domain`, `crater order ls`, `crater template ls` | `crater user fields`로 활성 사용자 필드 조회 |

### CPU 및 GPU 커스텀 작업 제출 예시

스크립트를 업로드하고 단일 노드 학습 작업을 제출하는 예시입니다(`IMAGE`는 접근 가능한 이미지로 바꾸고, CLI와 Web 기본값 차이는 [작업 설정 참고](../quick-start/job-configuration.md)를 확인하십시오). `crater file upload` 전에 상위 디렉터리가 있어야 합니다:

```bash
crater file ls user
crater file mkdir user/project
crater file upload ./train.py user/project/train.py

# CPU 작업 예시
crater job create custom \
  --name cpu-training \
  --image IMAGE \
  --cpu 2 \
  --memory 4Gi \
  --volume user/project:/workspace \
  --working-dir /workspace \
  --shell sh \
  --command 'python train.py --output-dir /workspace/output'
```

GPU 또는 가속기 작업은 먼저 클러스터의 자원 이름과 노드 가용량을 조회한 뒤, 예시의 `GPU_RESOURCE_NAME`을 `crater resource ls`가 반환한 `name` 열 값으로 바꾸어 지정하십시오(`--gpu-resource` 기본값은 `nvidia.com/gpu`):

```bash
crater resource ls --with-vendor-domain
crater node ls --gpu nvidia --gpu-available

crater job create custom \
  --name gpu-training \
  --image IMAGE \
  --cpu 4 \
  --memory 16Gi \
  --gpu 1 \
  --gpu-resource GPU_RESOURCE_NAME \
  --volume user/project:/workspace \
  --working-dir /workspace \
  --shell sh \
  --command 'python train.py --output-dir /workspace/output'
```

제출 후 반환된 플랫폼 작업 이름으로 상태와 로그를 확인합니다:

```bash
crater job ls
crater job logs JOB
```

## 실행 중인 작업 연결 (`exec` 및 `ssh`)

`job exec`는 플랫폼 WebSocket으로 컨테이너에 연결하므로 CPU 아키텍처, 가속기 벤더, 로컬 `kubectl`, 컨테이너 내 `sshd`에 의존하지 않습니다(일반 사용자는 API v7, 관리자 `crater admin job exec JOB`은 API v10 필요):

```bash
# 대화형 로그인 셸 진입(자동 TTY 할당)
crater job exec JOB

# 비대화형 명령 및 파이프 스크립트 실행(명령어는 -- 뒤에 배치)
crater job exec JOB -- python -V
crater job exec JOB --pod POD -c CONTAINER -- uname -m
cat script.sh | crater job exec JOB -i -- sh
crater job exec JOB --json --no-interactive -- python -V
crater job exec JOB --env-mode container -- env
```

* `--env-mode` 기본값은 `user`(로그인 셸 환경 최대 10초 / 1 MiB 탐색)이며, 셸 시작 스크립트가 멈추면 `--env-mode container`를 사용하십시오.
* `job exec`는 `NB_USER` 또는 컨테이너 현재 사용자로 실행되며 WebIDE/Jupyter와 별도 프로세스를 시작합니다. Conda 환경은 `conda run -n myenv python ...`처럼 명시적으로 실행하십시오.
* 로컬 SSH는 [SSH 연결 가이드](./ssh/ssh-func.md)에 따라 컨테이너 `sshd`와 공개 키를 설정한 뒤 `crater job ssh JOB` 또는 `crater job ssh JOB --connect [--identity-file FILE] [--user USER]`를 실행합니다. SSH는 관리자 접근을 지원하며 `job exec`는 활성 계정에서 본인 소유 작업에만 사용할 수 있습니다(관리자는 `crater admin job exec JOB` 사용).
