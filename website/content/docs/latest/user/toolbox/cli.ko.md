---
title: Crater CLI 사용 가이드
description: Crater CLI의 작업, 리소스, 파일 관리 기능과 설치된 버전의 도움말을 확인하는 방법을 소개합니다.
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

Crater CLI를 사용하면 터미널에서 다음 작업을 수행할 수 있습니다.

- LDAP 또는 플랫폼 비밀번호로 로그인하거나 브라우저에서 싱글 사인온(SSO)을 사용할 수 있습니다.
- 사용자와 [스케줄링 계정](../quick-start/user-account.mdx)을 전환하며 노드, 사용 가능한 리소스와 이미지를 확인할 수 있습니다.
- 단일 노드 작업, 대화형 작업, 분산 작업을 제출할 수 있습니다. 템플릿에서 작업을 만들거나 기존 작업을 복제한 뒤 [작업 설정](../quick-start/job-configuration.md)을 변경하고 제출 전에 미리 볼 수 있습니다.
- 대기열 상태, 이벤트와 로그를 확인하고 `exec` 또는 [SSH](./ssh/ssh-func.md)로 실행 중인 작업에 접속할 수 있습니다.
- 원격 파일을 관리하고 플랫폼에서 모델과 데이터셋을 다운로드할 수 있습니다.
- 스크립트에서 JSON 출력을 활용하거나 [Crater CLI Skills](https://github.com/raids-lab/crater/tree/main/cli/skills)를 통해 AI 도우미에게 Crater 작업을 요청할 수 있습니다.

## 설치 및 도움말

```bash
npm install -g @raids-lab/crater-cli
crater --help
```

`crater auth login --help`로 로그인 방법을 확인할 수 있습니다. 로그인한 후 `crater compatibility`를 실행하면 CLI와 현재 플랫폼이 호환되는지 확인할 수 있습니다.

사용 가능한 명령어, 옵션과 리소스 단위는 버전에 따라 달라질 수 있으므로 설치된 CLI의 `--help` 출력을 확인하세요. `crater job --help`로 작업 관련 명령어를, `crater job create custom --help`로 사용자 정의 작업의 옵션을 확인할 수 있습니다.
