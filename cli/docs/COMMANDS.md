# CLI COMMANDS REFERENCE (The Contract)

**职责划分**：本文档是 **Crater CLI 指令级契约** 的权威来源，包含全局通用规范，以及各命令章节对选项、处理逻辑、人类可读与 JSON 输出的行为与字段定义。开发时要完成哪些工作、这些工作如何在仓库与流程中落实，见 **[SPEC.md](./SPEC.md)**。现有代码如何组织、模块与调用链如何协作，见 **[ARCHITECTURE.md](./ARCHITECTURE.md)**。阶段性开发完成后的审查流程、检查重点与反馈方式见 **[REVIEW.md](./REVIEW.md)**。实现必须与本文档对各命令的约定一致，且不得违反 SPEC 中的跨命令公共约定。

## 全局通用规范 (Global Requirements)

为了确保对 AI Agent、CI/CD 环境以及普通开发者的友好性，**所有命令（无论是否具备交互逻辑）必须统一支持以下全局选项：**

- `--json`: 
  - **行为**: 强制开启 `--no-interactive`，输出纯净的 JSON 至 `stdout`。实现会在 Cobra 解析参数**之前**按 pflag bool flag 语义预扫描 `os.Args` 是否包含 `--json` 或 `--json=<bool>`，因此 **`--json` 可出现在参数序列任意位置**；即使因未知 flag 等导致解析阶段失败，**错误输出仍可按 JSON 模式**写到 stderr。空格分隔的 `--json false` 不属于支持形式，等价于 `--json` 后跟普通参数 `false`。
  - **Stdout**: 输出**格式化后的 JSON (Pretty-printed, 带缩进和换行)**，确保既对人类可读，又可被 `jq` 等工具解析。禁止包含任何非 JSON 的装饰性文字。
  - **成功体**：信封（顶层字段与 `data` 约束）见 **[SPEC.md](./SPEC.md)**「命令结果：错误与成功」；**`data` 不出现 `http_status`**。各命令章节**只**写本命令 `--json` 时 **`data` 含哪些键**；可选 **`message`**（**i18n**）；成功体**不得**使用与错误体相同的 **`category` / `code`**。
- `--no-interactive`:
  - **行为**: 彻底禁用所有交互式 Prompt（如密码输入、确认提示、上下键选择等）。
  - **约束**: 如果缺少必要信息，立即报错并返回非零退出码。
- `--help, -h`:
  - **行为**: 显示当前命令或子命令的帮助信息。

根命令另外提供以下仅限根级使用的版本选项，不会由子命令继承：

- `crater --version` / `crater -v`:
  - **行为**：不要求登录、不使用已保存 token、不访问 Crater 平台。为选择显示语言，仍可能读取本地 `state.json` 的 `language` 字段。以单行输出当前 CLI 产品版本与 7 位短 commit SHA，格式为 `Crater CLI version <product-version>, build <short-commit>`。无法确定 commit 时使用 `unknown`。
  - **约束**：不接受位置参数，也不能与 `--json` 同时使用；脚本或 Agent 需要结构化构建信息时应使用 `crater version --json`。

CLI 发出的平台请求带 `User-Agent: crater-cli/<product-version>` 与 `X-Crater-API-Version: <api-version>`，仅供平台诊断，不代表后端会据此改变或拒绝请求。后端可能从 CLI 的 UA 推导创建作业、镜像构建和下载任务的来源和版本，仅用于展示；浏览器 UA 只作为 Web 的启发式信号，且 UA 可伪造，不能作为审计身份。普通业务命令不自动执行 API 兼容性握手。

### 公共列表分页 (List Pagination)

采用公共列表分页契约的命令会显式提供以下选项；未提供这些选项的低基数列表不受本节影响：

- `--page` (int, default `1`): 当前页，从 `1` 开始。
- `--page-size` (int, default `15`): 每页数量。公共上限为 `200`；`crater download ls` 及兼容的 `model-download ls`/管理员列表上限为 `100`。
- `--all-pages` (bool): 从第一页开始返回全部筛选结果；此时 `--page` 不决定起始页。服务端分页命令在未显式提供 `--page-size` 时使用该端点允许的最大批量，显式提供的合法值仍优先。

共同语义：

- `--page` 必须大于等于 `1`；`--page-size` 必须在对应命令允许范围内。分页参数与状态、类型等领域筛选参数会在发请求前一起校验；存在多个问题时按「用法错误聚合」返回一次 `usage_error`。
- 服务端分页命令把分页和服务端支持的筛选参数传给 API；本地分页命令先完整读取端点列表（数据库分页端点由 CLI 自动聚合，节点和 Pod 等完整数组端点单次读取），再筛选、稳定排序（若命令另有排序约定）并分页。混合分页命令需要本地筛选时，会先顺序读取全部服务端候选页，再本地筛选并重新分页。
- 默认 JSON 成功体在 `data` 中同时包含资源数组与 `pagination: {"page": N, "page_size": N, "total": N}`；`total` 是筛选后的总数。`--all-pages` 返回完整数组并省略 `pagination`。
- 默认表格只展示当前页，并在末尾显示当前页码和筛选后的总数；`--all-pages` 不显示分页摘要。

### 错误处理规范 (Error Handling)

所有错误必须通过 `stderr` 输出，其格式受 `--json` 影响：

1. **默认模式**: 首行 `Error:`，正文为 `err.Error()`（`*clierror.Error` 即 `Message`）。正文**允许多行**；`internal/output` 对正文**按行**统一加两格基础缩进，行首若另有空格（如列表 `  -`）会与基础缩进**叠加**。不要求整段仅占一行。
2. **JSON 模式**: 输出格式化（缩进）的结构化 JSON 对象，便于人类阅读；`message` 内换行以 `\n` 转义保留在字符串中。
   - **Schema**:
     ```json
     {
       "category": "usage_error | api_error | system_error | cancelled",
       "code": "ERR_NOT_FOUND_404 | ERR_UNAUTHORIZED_401 | …（见 SPEC）",
       "message": "Human readable message",
       "context": { "key": "value" } 
     }
     ```
   - **错误码定义**: 以 `pkg/errorcodes/codes.go` 为准。**`api_error`** 的 **`code`** 通常须与 **HTTP** 显式对应，命名形如 **`ERR_NOT_FOUND_404`**、**`ERR_SERVER_INTERNAL_5XX`** 等；`crater compatibility` 对握手接口 404 的领域化映射见本命令章节。完整约定见 **[SPEC.md](./SPEC.md)**「命令结果：错误与成功」中 `api_error` 与 HTTP 小节。
   - **退出码**: 出错时非零退出；具体数值由 `Execute` 根据 `*clierror.Error` 的 `category` 映射（实现为 `pkg/errorcodes.ExitCodeForCategory`：`usage_error`→2，`cancelled`→3，`api_error`→4，`system_error`→5；非 `*clierror.Error` 的错误→1）。命令实现里不必自行 `os.Exit`。

---

## 本地 CLI 版本 (`version`)

### `crater version`

- **描述**：显示当前本地 CLI 二进制的产品版本、源码提交、构建信息、Go 运行时以及 API 兼容版本。不要求登录、不使用已保存 token，也不访问 Crater 平台；为选择显示语言，仍可能读取本地 `state.json` 的 `language` 字段。
- **位置参数**：无；出现任何位置参数均返回 `usage_error`。
- **选项**：仅使用全局选项。
- **默认输出**：在 `Crater CLI:` 标题下，按固定顺序显示产品版本、CLI API 版本、CLI 最低支持的后端 API 版本、Go 版本、完整 commit SHA、UTC 构建时间、`OS/ARCH` 和构建类型。未注入且无法可靠确定的值显示为 `unknown`；本地开发构建的产品版本默认为 `dev`、构建类型默认为 `development`。
- **`--json` 成功体的 `data`**：仅包含 `version`，其结构为：
  ```json
  {
    "version": {
      "product_version": "1.2.3",
      "commit_sha": "0123456789abcdef0123456789abcdef01234567",
      "build_type": "release",
      "build_time": "2026-09-07T08:30:00Z",
      "go_version": "go1.25.4",
      "os": "linux",
      "arch": "amd64",
      "api_version": 14,
      "min_supported_backend_api_version": 14
    }
  }
  ```
- **状态**：[x] Completed

---

## API 兼容性诊断 (compatibility)

### `crater compatibility`

- **描述**：显式检查当前 CLI 与指定 Crater 平台是否支持对方的 API 版本；请求无需登录凭据，也不会由其他命令自动执行，但仍必须能够确定目标平台地址。
- **位置参数**：无；出现任何位置参数均返回 `usage_error`。
- **选项**：
  - `--platform, -p <URL>`（条件必填）：待检查的平台地址；不提供时使用当前激活身份保存的平台地址。若没有当前激活身份，则必须显式提供该选项。
- **处理逻辑**：
  - 未提供 `--platform` 且没有当前激活身份时，不发起 HTTP 请求，返回 `usage_error` + `ERR_MISSING_REQUIRED_FLAG`，进程退出码为 `2`；提示用户通过 `--platform <URL>` 指定目标平台，并明确该操作无需登录。
  - 调用公开的 `GET /api/cli/compatibility` 一次，并比较 CLI / 后端各自的当前 API 版本与最低支持的对方版本。
  - 作业审批并锁定接口从 API v8 开始提供，CPU model 从 API v9 开始提供，管理员作业 exec 从 API v10 开始提供，统一列表分页从 API v11 开始提供。API v12 增加用户字段配置。API v13 的用户端和管理员端工单列表默认按创建时间倒序，同一时间按 ID 倒序。浏览器登录依赖 API v14 新增的设备授权接口。连接 v13 及更早后端时，兼容性诊断会报告后端版本过旧。LDAP 按学工号匹配已有账号时，Crater 用户名可能与登录输入不同。v13 CLI 保存输入名，v14 CLI 保存后端返回的实际用户名。因此 v13 CLI 连接 v14 后端时会报告 CLI 版本过旧，双方均为 v14 时兼容。默认模式输出平台、状态、双方 API 版本，以及后端产品版本、7 位短提交 SHA、构建类型和 UTC 构建时间。
  - 后端构建信息仅用于诊断和展示，不参与 API 兼容性判断。兼容性接口仅返回 API 版本字段的早期实现仍可使用；缺失的后端构建字段显示为“未知”，不会因此把响应判定为非法。
  - 明确不兼容时返回 `api_error` + `ERR_API_VERSION_MISMATCH`，进程退出码为 `4`。人类可读错误按“具体情况 / 版本信息 / 使用建议”分段展示：具体指出哪个最低版本条件不满足，列出 CLI 产品版本、CLI / 后端 API 版本和双方最低支持版本，并说明用户仍可继续使用 CLI，但部分操作可能因 API 契约不一致而失败。
  - 握手响应明确报告版本 `0` 时，将它视为早于首个正式契约的旧版本并参与比较。例如后端明确报告 `apiVersion: 0` 时，当前 CLI 会输出“后端版本过旧”的完整诊断。字段缺失或为负数时视为非法响应。
  - 兼容性检查用于定位命令失败的原因。检查通过后，常规排障可排除 API 版本不匹配，根据实际报错检查命令输入、本地配置、认证、网络连接、平台状态或 CLI 自身的缺陷。检查提示不兼容时，结合实际报错判断故障是否由版本差异引起，再决定是否调整版本。
  - 最后的 CLI 版本调整按检测方向决定：CLI API 版本低于后端最低要求时尝试升级 CLI；后端 API 版本低于 CLI 最低要求时尝试降级 CLI；两项限制同时不满足时分别解释升级和降级可解决的约束，并提示向平台管理员确认该部署对应的 CLI 版本。
  - 该接口返回 HTTP 404 时，视为目标后端早于当前 CLI 的兼容性检查命令：返回 `api_error` + `ERR_API_VERSION_MISMATCH`，后端版本显示为未知。排除更常见原因后，最后才建议尝试降级 CLI 或联系平台管理员。原始 `http_status: 404` 与响应 `msg` 保留在错误 context 中。此特殊映射只适用于本命令，不改变其他命令的 404 语义。
  - 其他 HTTP 错误、网络失败或响应非法时保留实际错误，不伪装成版本不兼容。
  - 该公开接口不读取或发送已保存 Token；当前未登录或没有激活身份时，可通过 `--platform` 指定目标平台后检查。
- **`--json` 成功体的 `data`**：仅包含 `compatibility`，其结构为：
  ```json
  {
    "platform_url": "https://crater.example.com",
    "status": "compatible",
    "cli": {
      "product_version": "1.0.0",
      "api_version": 14,
      "min_supported_backend_api_version": 14
    },
    "backend": {
      "product_version": "1.1.1",
      "short_commit_sha": "f42b0c2",
      "build_type": "release",
      "build_time": "2026-07-26T08:30:00Z",
      "api_version": 14,
      "min_supported_cli_api_version": 14
    }
  }
  ```
- **`--json` 不兼容错误的 `context`**：`platform_url`、`status`、`cli_product_version`、`cli_api_version`、`cli_min_supported_backend_api_version`、`backend_product_version`、`backend_short_commit_sha`、`backend_build_type`、`backend_build_time`、`backend_api_version`、`backend_min_supported_cli_api_version`。接口明确报告的 `0` 保留为数值 `0`，并按最低版本条件产生对应状态。缺失的构建信息使用空字符串表示未知，不参与兼容性判断。若握手接口返回 404，无法获知的后端 API 版本字段也以 `0` 占位、构建字段为空字符串，但 `status` 为 `unknown`，并额外包含 `reason: "compatibility_endpoint_not_found"`、`http_status: 404` 与原始 `msg`；因此调用方应结合 `status` / `reason` 区分“明确报告的旧版本 0”和“未知值占位 0”。
- **状态**：[x] Completed

---

## 1. 配置模块 (config)

### `crater config language`
- **描述**: 切换 CLI 的显示语言。
- **位置参数**:
  - `[LANG]` (positional, optional): 目标语言代码，如 `en` 或 `zh-CN`。
- **处理逻辑**:
  - **交互式切换 (默认)**: 如果未提供位置参数 `[LANG]`，且处于交互模式，则弹出列表供用户选择。
  - **直接设置**: 如果提供了有效的位置参数 `[LANG]`，则直接更新配置。
  - **非交互式约束**: 在 `--no-interactive` 模式下，必须提供位置参数 `[LANG]`，否则报错。
  - **验证**: 仅支持受支持的语言代码（目前为 `en`, `zh-CN`）。
- **预期行为**:
  - 更新 `state.json` 中的 `language` 字段。
  - 立即应用新语言展示成功提示。
- **`--json` 的 `data`**：`language`（字符串，目标语言代码）。
- **状态**: [ ] Pending

---

## 2. 补全模块 (completion)

本模块负责为不同 shell 提供 Tab 补全能力。主命令为 `completion`，并提供等价别名 `comp`：两者参数与行为完全一致。

当前实现状态：`bash` 与 `zsh` 已落地（含 `install/uninstall`）。**PowerShell（`pwsh`）下的 Tab 补全当前不在产品范围内**：CLI 不提供 `completion powershell` 子命令，亦不约定 `__complete powershell`。在 Windows 上若需要 Tab 补全，请使用 **Git Bash** 并按 **bash** 路径安装（`completion install bash`）。实现与工程约定见 [SPEC.md](./SPEC.md) 与 [ARCHITECTURE.md](./ARCHITECTURE.md)；**指令契约以本节为准**。

### `crater completion <SHELL>` / `crater comp <SHELL>`
- **描述**: 输出指定 shell 的补全脚本到 stdout（无副作用）。
- **位置参数**:
  - `<SHELL>` (positional, required): `bash | zsh`。
- **处理逻辑**:
  - 生成并输出该 shell 的补全脚本内容。
  - 不执行安装/卸载；不修改任何本地文件或 shell 配置。
- **输出约束**:
  - 默认模式：stdout 为脚本内容本身（可能包含多行），不得夹杂其他装饰性文字。
  - `--json`：stdout 输出成功信封 JSON；脚本内容放入 `data.script`（字符串）。
- **`--json` 的 `data`**：`shell`（字符串）、`script`（字符串）。
- **状态**: bash/zsh [x] Completed

### `crater completion install <SHELL>` / `crater comp install <SHELL>`
- **描述**: 安装/更新指定 shell 的补全脚本（有副作用，幂等）。
- **位置参数**:
  - `<SHELL>` (positional, required): `bash | zsh`。
- **选项**:
  - `--yes, -y` (bool): 跳过确认并直接执行安装/更新。
- **处理逻辑**:
  - **zsh/bash（当前实现）**：在用户的 `~/.zshrc` / `~/.bashrc` 中写入/更新一段带固定起止标记（marker）的内联补全块；不额外落盘 `~/.zsh/completions/_crater` 或 `~/.bash/completions/crater.bash` 等独立脚本文件。
  - 若 marker 块已存在，则替换块内脚本为当前版本（重复执行应安全、可重复）。
  - 交互模式下可展示将要写入/修改的位置并请求确认；`--no-interactive` 下必须提供 `--yes`，否则报错。
- **`--json` 的 `data`**：
  - `shell`（字符串）
  - `installed_paths`（字符串数组：当前为被修改的 rc 文件路径，例如 `~/.zshrc`）
  - `updated`（布尔：**marker 块在本次调用前已存在**，或 **本次为替换已有块**（非“首次追加块”）时为 `true`；首次向 rc 追加 marker 块时为 `false`）
  - `inserted_zshrc` / `inserted_bashrc`（布尔：是否通过“追加新块”完成安装；若为 `false` 通常表示替换了既有 marker 块）
- **状态**: bash/zsh [x] Completed

### `crater completion uninstall <SHELL>` / `crater comp uninstall <SHELL>`
- **描述**: 卸载指定 shell 的补全脚本（有副作用，幂等）。
- **位置参数**:
  - `<SHELL>` (positional, required): `bash | zsh`。
- **选项**:
  - `--yes, -y` (bool): 跳过确认并直接执行卸载。
- **处理逻辑**:
  - **zsh/bash（当前实现）**：从 `~/.zshrc` / `~/.bashrc` 中移除由 `install` 写入的 marker 块（只移除 crater 写入片段；若未找到块则无副作用）。
  - 交互模式下可展示将要删除/回滚的对象并请求确认；`--no-interactive` 下必须提供 `--yes`，否则报错。
- **`--json` 的 `data`**：`shell`（字符串）、`removed_paths`（字符串数组：**实际发生写回修改**的 rc 文件路径；不是“删除整个文件”的语义）。
- **状态**: bash/zsh [x] Completed

---

## 3. 认证模块 (auth)

需要访问平台的命令会读取当前 `active_context` 对应 `auth_infos` 条目中的 `token`。`auth ls` / `switch` / `rm` / `logout` 不读取 token。已有激活身份但该条目没有 `token`（例如从旧 Keyring 升级后尚未重新登录）时，访问平台的命令失败并提示重新 `auth login`。

普通平台请求和 `job exec` 握手收到 HTTP 401 且业务码为 `40101` 时，CLI 使用同一身份的 refresh token 请求 `POST /api/auth/refresh`。续期成功后一起保存两个新令牌，原操作最多重试一次。已经开始的 exec 会话不会重启。文件命令在本地读到访问令牌已过期且有刷新令牌时，先续期再发送 storage 请求。正常的文件请求直接访问 storage，已发送的文件请求不会自动重传。

保存的非本机 HTTP 平台地址会在发送凭据前进行一次不带凭据的 `GET /api/auth/check` 探测。同一主机将同一 API 路径从 HTTP 80 端口升级到 HTTPS 443 端口时，本次命令在 HTTPS 上发起业务请求和续期，凭据仍按原身份记录读写。其他重定向需要显式配置最终平台地址。已保存的 HTTPS 地址和本机 HTTP 开发地址直接连接。

已有的单令牌记录在 access token 有效期内可继续使用。收到 HTTP 401 和令牌过期或无效的业务码（`40101` 或 `40102`），且无法续期时，提示重新执行 `crater auth login`。账号待激活（`40109`）时，保留后端联系管理员的提示。网络、权限或服务错误保留实际原因，续期接口返回 404 时保留该状态和原始错误。并发登出、切换身份或更新凭据后，旧请求的续期结果不得覆盖新的状态。

### `crater auth login`
- **描述**: 登录到一个 Crater platform 实例并获取 Token。
- **选项**:
  - `--platform, -p` (string, required): 平台基础 URL。
  - `--mode, -m` (string): 认证模式，可选 `ldap`、`normal` 或 `browser`，默认为 `ldap`。
  - `--username, -u` (string): 用户名（不填则进入交互模式）。
  - `--password` (string): 密码（仅限非交互模式或脚本使用，不推荐在普通 shell 中直接输入）。
- **处理逻辑**:
  - **联合键 (Composite Key)**: 使用 `(PlatformURL, Username, Mode)` 三元组作为唯一标识符。
  - **覆盖与追加 (Upsert)**: 
    - 如果三元组完全一致，则视为同一个认证环境，更新其 Token、UID、昵称等元数据。
    - 如果三元组中任一项不同，则视为新的认证环境并追加到配置中。
  - `--mode browser`：使用平台的 HTTPS 根地址，终端向 stderr 输出链接、短码和本地生成的二维码。扫码或打开链接均自动填入短码。登录后核对账号及短码并明确批准或拒绝。请求五分钟有效，成功后使用后端返回的 Crater 用户名保存会话。此模式不接受用户名和密码。`--json` 仍只向 stdout 输出最终结果，`--no-interactive` 须提供平台地址，网页仍需人工确认。
  - **密码登录的非交互式约束**: 在开启 `--no-interactive` 或 `--json` 时，如果未提供 `--password`，程序将直接报错而非使用空密码。
- **预期行为**:
  - 密码登录调用 `/api/auth/login`，浏览器登录通过 `/api/auth/device/start` 申请授权并轮询 `/api/auth/device/poll`。
  - 成功后将 access token 和后端提供的 refresh token 写入 `state.json` 中对应 `auth_infos` 条目的 `token` 和 `refresh_token` 字段（与身份摘要同一文件，权限 `0600`）。
  - 更新 `auth_infos` 列表，并自动将该环境设为 `active_context`。
- **`--json` 的 `data`**：`user`（身份摘要对象，字段与 `auth_infos` 条目一致，但**不含** `token` 或 `refresh_token`）。
- **状态**: [x] Completed

### `crater auth switch`
- **描述**: 切换当前激活的认证上下文（平台与身份）。
- **选项**:
  - `--platform, -p` (string): 目标平台 URL。
  - `--username, -u` (string): 目标用户名。
  - `--mode, -m` (string): 目标认证方式。
- **处理逻辑**:
  - **选项自由度**: 支持提供任意数量 (0-3) 个过滤用选项。
  - **自动推断与智能切换**:
    - 程序根据提供的选项在已保存的 `auth_infos` 中进行筛选。
    - **排除当前**: 筛选逻辑会优先排除当前已经处于激活状态 (`active`) 的上下文。
    - **快速切换**: 如果筛选并排除后，剩余候选项仅剩 **一个**，则无需确认直接切换。
  - **多项冲突处理 (Selection Logic)**:
    - 如果筛选后候选项仍有 **多个**:
      - **交互模式 (默认)**: 在终端展示候选列表，允许用户通过上下方向键（或输入序号）交互式选择目标。
      - **非交互模式 (`--no-interactive`)**: 抛出错误，并列出所有匹配的候选项，要求用户提供更精确的选项组合。
  - **独立性**: 该命令**仅**负责切换认证环境，不会改变全局的视图模式（View Mode）。
- **预期行为**:
  - 更新 `state.json` 中的 `active_context` 字段。
- **`--json` 的 `data`**：`active`（对象，与 `state.json` 中 `active_context` 同形：`platform_url`、`username`、`method`）。
- **状态**: [x] Completed

### `crater auth ls`
- **描述**: 列出所有已保存的认证上下文。
- **选项**:
  - `--platform, -p` (string): 按平台 URL 过滤。
  - `--username, -u` (string): 按用户名过滤。
  - `--mode, -m` (string): 按认证方式过滤。
- **预期行为**:
  - 读取 `state.json` 中的 `auth_infos`，并根据选项进行筛选。
  - 在控制台以表格形式展示匹配的登录信息。
  - 标记出当前激活的 (`active`) 上下文。
- **输出格式**:
  - 表格形式显示: `ACTIVE`, `PLATFORM`, `USERNAME`, `METHOD`, `PRIVILEGE` (该身份在平台的权限级别)。
- **`--json` 的 `data`**：`active_context`（对象）、`auth_infos`（数组，筛选后的条目；字段与磁盘 `auth_infos` 相同，但**不含** `token` 或 `refresh_token`）。
- **状态**: [x] Completed

### `crater auth rm`
- **描述**: 删除指定的认证上下文。
- **选项**:
  - `--platform, -p` (string): 过滤待删除的平台。
  - `--username, -u` (string): 过滤待删除的用户。
  - `--mode, -m` (string): 过滤待删除的认证方式。
  - `--yes, -y` (bool): 强制删除，跳过交互式确认。
- **处理逻辑**:
  - **筛选机制**: 筛选出所有匹配给定选项的上下文。
  - **安全确认**: 
    - **交互模式**: 在终端列出所有匹配项，并要求用户确认是否删除。
    - **非交互模式 (`--no-interactive`)**: 必须配合 `-y` 选项，否则报错并拒绝执行。
  - **清理逻辑**: 
    - 从 `state.json` 的 `auth_infos` 中移除对应条目（两个令牌一并删除）。
    - 如果删除的是当前 `active` 的上下文，则将 `active_context` 置为空。
- **`--json` 的 `data`**：`removed_count`（整数）。
- **状态**: [x] Completed

### `crater auth logout`
- **描述**: 登出并注销当前激活的认证上下文。
- **选项**:
  - `--yes, -y` (bool): 强制登出，跳过交互式确认。
- **处理逻辑**:
  - **对象锁定**: 仅针对当前 `active_context` 进行操作。
  - **安全确认**: 
    - **交互模式**: 确认是否登出当前用户。
    - **非交互模式 (`--no-interactive`)**: 必须配合 `-y` 选项，否则报错。
  - **清理逻辑**: 
    - 从 `state.json` 的 `auth_infos` 列表中移除当前激活项（两个令牌一并删除）。
  - **后续行为 (Auto-Switch)**:
    - 如果列表中仍有其他已保存的认证上下文，则**自动切换**到列表中的第一项作为新的 `active_context`。
    - 如果列表为空，则清空 `active_context`。
- **`--json` 的 `data`**：`next_active`（对象，与 `active_context` 同形；登出后若已无激活项则为各字段空字符串的同一结构）。
- **状态**: [x] Completed

---

## 4. 下载模块 (download)

本模块负责通过 CLI 向 Crater 平台提交模型和数据集下载任务。下载行为在平台侧执行：CLI 只负责读取当前激活账号、提交请求、展示任务信息；不会把模型或数据集直接下载到本机。

### `crater download create`
- **描述**: 创建模型或数据集下载任务。
- **选项**:
  - `--name` (string, required): 资源名称，格式为 `owner/name`，例如 `qwen/Qwen2.5-Coder-7B-Instruct`。
  - `--category` (string, required): 下载类别，可选 `model` 或 `dataset`。
  - `--source` (string): 下载来源，可选 `modelscope` / `ms` 或 `huggingface` / `hf`，默认为 `modelscope`；`ms` 与 `hf` 仅为 CLI 简写，发送给平台前会规范化为全拼。
  - `--revision` (string): 请求的分支、tag 或 revision。不同 revision 不创建独立公共副本，已有有效记录时可能不采用该值。
  - `--token` (string): 可选的访问令牌，用于 gated/private 仓库。该值仅随本次请求发送给平台，不写入 CLI 本地配置，不在成功/错误输出中展示。
  - `--token-env` (string): 从指定环境变量读取可选访问令牌。与 `--token`、`--token-stdin` 互斥。
  - `--token-stdin` (bool): 从 stdin 读取可选访问令牌。与 `--token`、`--token-env` 互斥。
  - `--wait` (bool): 提交后轮询任务，直到状态进入 `Ready`、`Failed` 或 `Paused`。
  - `--poll-interval` (duration): `--wait` 的轮询间隔，默认 `5s`。
  - `--timeout` (duration): `--wait` 的最长等待时间，默认 `0` 表示不超时。
- **处理逻辑**:
  - 本地校验 `--name`、`--category`、`--source`；可在请求前发现的问题必须聚合为单个 `usage_error`。
  - 若提供 `--token-env` 或 `--token-stdin`，CLI 读取 token 后仅用于本次请求；不得在输出中展示 token。
  - 读取当前激活身份的 token；若未登录或该身份没有保存 token，返回错误（见认证模块）。
  - 调用平台接口创建下载任务。后端根据 `category` 自动选择平台侧目标目录（模型为 `public/Models`，数据集为 `public/Datasets`）。
  - `name + category` 标识平台中的唯一公共资源。若已有 Ready、等待中、下载中或暂停中的记录，后端会复用该记录，即使请求的来源或版本不同；CLI 使用后端返回的实际任务信息，默认输出实际来源、状态与路径，JSON 输出还包含实际版本。
  - 实际来源或 revision 与请求不一致时，人类输出明确展示请求来源/版本、实际来源/版本、状态和路径，并提示请求来源未采用或“未下载请求版本”；普通创建及 `--wait` 的最终输出均适用。空 revision 显示为未指定，不推断为某个固定版本。
  - `--json` 继续在 `data.download` 保留实际字段；不一致提示放入顶层 `message`，`--wait --json` 同样保留创建消息与最终不一致提示，不向 JSON 外混入文本。复用仍为成功处理，退出码不变，不自动删除或覆盖公共资源。
  - `--source` 和 `--revision` 只在创建新任务或重新发起失败下载时决定下载内容。仓库不存在、版本错误或无权访问等源站错误由下载 Job 异步发现，任务随后进入 Failed；可查看任务日志并在其他来源存在同名资源时重新提交。
- **输出格式**:
  - 默认模式：stdout 展示下载任务的 ID、名称、类别、来源、状态与目标路径。
  - `--json`：stdout 输出成功信封 JSON。
- **`--json` 的 `data`**：
  - `download`（对象，保留后端下载任务摘要，包括基础状态/进度、请求者与当前用户关系、操作权限，以及来源元数据字段）
- **状态**: [x] Completed

### `crater download model <NAME>` / `crater download dataset <NAME>`
- **描述**: 创建模型或数据集下载任务的快捷形式。
- **位置参数**:
  - `<NAME>` (positional, required): 资源名称，格式为 `owner/name`。
- **选项**:
  - 与 `download create` 相同，但不需要 `--name` 与 `--category`；类别由子命令固定为 `model` 或 `dataset`。
- **`--json` 的 `data`**：同 `download create`。
- **状态**: [x] Completed

### `crater download ls`
- **描述**: 列出当前用户的下载任务。
- **位置参数**: 无；如果提供任何位置参数，返回 `usage_error`。
- **选项**:
  - `--category` (string): 可选过滤类别，`model` 或 `dataset`。
  - `--status` (string): 服务端按任务状态过滤：`Pending | Downloading | Paused | Ready | Failed`。
  - `--search` (string): 服务端按下载任务名称搜索。
  - `--page` (int, default `1`): 服务端页码，必须大于等于 `1`。
  - `--page-size` (int, default `15`): 服务端每页数量，范围 `1..100`。
  - `--all-pages` (bool): 从第一页顺序获取全部服务端分页。
- **处理逻辑**:
  - 调用 `/api/v1/model-download/models/downloads`，分页和筛选均由服务端执行。
  - `--all-pages` 保留第一页响应中的状态汇总，并合并各页任务。
  - `crater model-download ls` 复用本命令的请求、响应和错误处理。分页响应缺少 `page` 或 `page_size` 时，CLI 返回 `api_error` + `ERR_API_OTHER`，退出码为 `4`，stdout 为空。版本诊断由用户显式执行 `crater compatibility`，根据兼容性接口的响应给出诊断。管理员下载列表通过管理员端点执行筛选和分页，省略状态汇总。搜索超过 128 个字符、包含非 ASCII 字符或包含 SQL 通配符及其转义字符时，CLI 通过管理员接口一次读取符合类别的完整数组，在本地按状态和完整名称筛选、按更新时间与 ID 倒序排列，再返回请求的页。
- **输出格式**:
  - 默认模式：表格展示 `ID`、`NAME`、`CATEGORY`、`SOURCE`、`STATUS`、`PATH`。
  - `--json`：stdout 输出成功信封 JSON。
- **`--json` 的 `data`**：`downloads`（当前页或完整下载任务数组）、`summary`（后端状态汇总）；非 `--all-pages` 时还包含 `pagination`。
- **状态**: [x] Completed

### `crater download get <ID>`
- **描述**: 查看单个下载任务详情。
- **位置参数**:
  - `<ID>` (positional, required): 下载任务 ID。
- **`--json` 的 `data`**：`download`（下载任务对象）。
- **状态**: [x] Completed

### `crater download logs <ID>`
- **描述**: 查看下载任务日志。
- **位置参数**:
  - `<ID>` (positional, required): 下载任务 ID。
- **选项**:
  - `--follow` (bool): 持续轮询日志，直到任务状态进入 `Ready`、`Failed` 或 `Paused`。`--follow` 不支持与 `--json` 同时使用。
  - `--poll-interval` (duration): `--follow` 的轮询间隔，默认 `5s`。
- **输出格式**:
  - 默认模式：stdout 输出日志文本本身。
  - `--json`：stdout 输出成功信封 JSON。
- **`--json` 的 `data`**：`logs`（字符串）。
- **状态**: [x] Completed

### `crater download pause <ID>` / `resume <ID>` / `retry <ID>`
- **描述**: 暂停、恢复或重试下载任务。
- **位置参数**:
  - `<ID>` (positional, required): 下载任务 ID。
- **`--json` 的 `data`**：`download`（操作后的下载任务对象）。
- **状态**: [x] Completed

### `crater download rm <ID>`
- **描述**: 移除下载任务。该操作会删除当前用户与下载记录的关联；后端会在无人引用时软删除下载记录并保留已下载文件。
- **位置参数**:
  - `<ID>` (positional, required): 下载任务 ID。
- **选项**:
  - `--yes, -y` (bool): 跳过确认。
- **处理逻辑**:
  - 交互模式下需要确认；`--no-interactive` 下必须提供 `--yes`。
- **`--json` 的 `data`**：`id`（下载任务 ID）、`message`（后端返回消息）。
- **状态**: [x] Completed

---

## 5. 节点模块 (node)

本模块提供集群节点信息的只读查询能力。所有命令均要求已有 active credentials。

### `crater node ls`
- **描述**: 列出当前平台可见的集群节点。
- **位置参数**: 无；如果提供任何位置参数，返回 `usage_error`。
- **选项**:
  - `--name` (string): 按节点名称子串本地过滤。
  - `--status` (string): 按节点状态本地过滤，例如 `Ready`、`NotReady`、`Unschedulable`、`Occupied`。
  - `--arch` (string): 按 CPU 架构本地过滤，例如 `amd64`、`arm64`。
  - `--gpu` (string): 按 GPU 资源名或型号关键词本地过滤，例如 `a100`、`v100`、`nvidia.com/a100`。
  - `--gpu-available` (bool): 仅显示存在匹配空闲 GPU 的节点；必须与 `--gpu` 一起使用。
- **处理逻辑**:
  - 调用 `/api/v1/nodes`。
  - 所有过滤均在 CLI 本地完成，不改变平台状态。
  - 默认模式以表格展示节点名称、状态、角色、架构、地址、CPU/内存使用和作业数。
- **`--json` 的 `data`**：`nodes`（数组，元素与平台节点摘要响应一致）。
- **状态**: [x] Completed

### `crater node get <name>`
- **描述**: 查看单个节点详情。
- **位置参数**:
  - `<name>` (positional, required): 节点名称。
- **处理逻辑**:
  - 调用 `/api/v1/nodes/{name}`。
  - 缺少 `<name>` 时返回 `usage_error`。
  - 默认输出包含 CPU 型号；后端未提供或型号为空时显示 `-`。
- **`--json` 的 `data`**：`node`（对象，平台节点详情响应）；可选字符串 `node.cpuModel` 为后端从节点标签读取的 CPU 产品型号，例如 `Intel Xeon Silver 4210`。未知或旧后端未提供时省略，不代表节点没有 CPU。
- **状态**: [x] Completed

### `crater node pods <name>`
- **描述**: 查看指定节点上的 Pod。
- **位置参数**:
  - `<name>` (positional, required): 节点名称。
- **选项**:
  - `--namespace` (string): 仅显示指定命名空间中的 Pod；未使用 `--all-namespaces` 时必填。
  - `--all-namespaces` (bool): 显示所有命名空间；与 `--namespace` 互斥。
  - `--status` (string): 按 Pod 阶段过滤：`Pending | Running | Succeeded | Failed | Unknown`。
  - `--type` (string): 按控制器类型过滤：`batch.volcano.sh/v1alpha1/Job | aisystem.github.com/v1alpha1/AIJob`。
  - `--search` (string): 按 Pod 名称子串过滤。
  - `--page` (int, default `1`) / `--page-size` (int, default `15`, max `200`): 对过滤后的列表分页。
  - `--all-pages` (bool): 不截断，返回全部过滤结果。
- **处理逻辑**:
  - 调用 `/api/v1/nodes/{name}/pods`，单次读取原有完整 Pod 数组，不发送服务端分页或游标参数；读取失败时返回错误。
  - 平台当前没有向普通用户暴露作业命名空间配置，因此 CLI 不猜测固定默认值；必须显式选择 `--namespace` 或 `--all-namespaces`。
  - CLI 在完整列表上执行命名空间、状态、类型和名称筛选，按名称与命名空间稳定排序，再应用原有本地 `--page` / `--page-size`。`--all-pages` 返回完整筛选结果，不需要用户逐页请求后端。
  - 默认模式以表格展示 Pod 名称、命名空间、IP、状态、类型和资源。
- **`--json` 的 `data`**：`pods`（当前页数组）和 `pagination`（`page`、`page_size`、过滤后的 `total`）；`--all-pages` 时省略 `pagination`。
- **状态**: [x] Completed

### `crater node gpu <name>`
- **描述**: 查看指定节点的 GPU 信息。
- **位置参数**:
  - `<name>` (positional, required): 节点名称。
- **处理逻辑**:
  - 调用 `/api/v1/nodes/{name}/gpu`。
  - 默认模式展示节点 GPU 总量和设备摘要。
- **`--json` 的 `data`**：`gpu`（对象，平台节点 GPU 响应）。
- **状态**: [x] Completed

---

## 6. 作业模块 (job)

本模块覆盖前端作业页面的通用 Volcano 作业能力：列表、排队快照、详情、Pods、日志、事件、YAML、模板、Jupyter/WebIDE 访问凭据、SSH、快照、告警、删除/停止、基础创建，以及管理员锁定/保留/清理操作。所有访问平台的命令都使用当前 `auth` active context 的 token。管理员能力统一放在 `crater admin job ...` 下，不使用普通命令加 `--admin`。

### `crater job ls`
- **描述**: 列出当前账号可见的作业。
- **位置参数**: 无；如果提供任何位置参数，返回 `usage_error`。
- **选项**:
  - `--all` (bool): 调用 `/api/v1/vcjobs/all`，列出当前身份可见且位于 `--days` 回看窗口内的作业。
  - `--user` (string): 调用 `/api/v1/vcjobs/user/{username}`，列出指定用户且位于 `--days` 回看窗口内的作业。
  - `--days` (int): 覆盖当前路由的回溯天数；`-1` 表示不按时间过滤。小于 `-1` 的值返回 `usage_error`。不指定时，默认自视图不限制时间，`--all`/管理员视图回看 7 天，`--user` 回看 30 天。
  - `--search` (string): 服务端按作业名称、所有者或账户搜索，最多 128 个 Unicode 字符。
  - `--status` (string slice): 服务端过滤作业状态，可重复或逗号分隔，最多 20 项。
  - `--type` (string slice): 服务端过滤作业类型，可重复或逗号分隔，最多 20 项；类型为 `jupyter | webide | custom | pytorch | tensorflow | kuberay | deepspeed | openmpi`。
  - `--node` (string): 服务端过滤运行在指定节点上的作业。
  - `--owner` (string): 本地按用户名或作业响应中的 owner 精确筛选。
  - `--from` / `--to` (string): 本地按 `createdAt` 时间范围筛选，支持 RFC3339 或 `YYYY-MM-DD`。
  - `--interactive` (bool): 服务端只返回交互式作业（`jupyter` / `webide`）。
  - `--batch` (bool): 服务端只返回非交互式作业。
  - `--page` (int, default `1`) / `--page-size` (int, default `15`, max `200`): 请求指定服务端分页。
  - `--sort` (string): 最多 3 个逗号分隔的服务端排序字段，字段前加 `-` 表示降序；支持 `name | jobName | owner | queue | jobType | status | billedPointsTotal | createdAt | startedAt | completedAt`，不允许重复字段。
  - `--all-pages` (bool): 顺序请求全部服务端分页。
- **处理逻辑**:
  - 默认调用 `/api/v1/vcjobs`，列出当前用户和当前账户下的作业。
  - `--user` 优先于 `--all`；`--days` 可覆盖任一列表路由的默认回看窗口。
  - `--interactive` 与 `--batch` 互斥。
  - 未使用 `--owner`、`--from`、`--to` 时保留服务端页和 `total`；使用任一本地筛选时，CLI 以每批最多 `200` 条读取全部服务端候选页，完成本地筛选后按用户请求的 `--page-size` 重新分页。
  - 默认模式以表格展示名称、平台作业名、类型、状态、队列、节点和资源。
- **`--json` 的 `data`**：`jobs`（当前页数组）和 `pagination`。需要本地过滤时，CLI 先以较大批次取回候选项、完成过滤，再对过滤结果分页；只有 `--all-pages` 会返回完整过滤结果并省略 `pagination`。
- **状态**: [x] Completed

### `crater job queue [--mine]`

- 查询当前账户的排队快照，按服务端顺序显示作业。`--mine` 将范围进一步限制为当前登录用户在本账户提交的作业。命令调用 `GET /api/v1/vcjobs/queue`，启用 `--mine` 时传递 `mine=true`。无位置参数。
- 表格显示平台作业名、账户、提交用户、调度阶段、等待时长、资源请求和已知原因。等待时长为服务端观测时间 `observedAt` 减去作业创建时间 `createdAt`，最小为零。缺少创建时间时显示 `-`。
- `phase` 是快照里的调度阶段。`Init` 表示作业状态尚未记录，`Pending` 表示等待准入并包含历史 Prequeue 作业，`Inqueue` 表示已准入并等待节点分配。作业详情的 `status`、`podGroupPhase` 和 Pod 阶段应分别读取。
- `--json` 的 `data.queue` 包含 `observedAt`、`reasonsAvailable` 和 `jobs` 数组。每个作业沿用快照字段 `name`、`jobName`、`jobType`、`accountId`、`account`、`userInfo`、`resources`、`createdAt`、`phase` 和可选的 `reason`。`reasonsAvailable=false` 表示原因查询不完整，表格会显示提示。没有原因时应视为原因未知，未识别的原因值原样输出。
- 无匹配作业时命令成功，`jobs` 为 `[]`。结果只反映本次查询范围内的排队情况。

### `crater job get|pods|events|yaml|template <name>`
- **描述**:
  - `get`: 查看单个作业详情。
  - `pods`: 查看指定作业的 Pod 列表。
  - `events`: 查看指定作业的 Kubernetes 事件。
  - `yaml`: 查看指定作业的 YAML。
  - `template`: 输出作业模板内容。
- **位置参数**:
  - `<name>` (positional, required): 平台作业名，对应前端详情页路径中的作业名。
- **`pods` 选项**:
  - `--status` (string): 本地按 Pod 阶段过滤：`Pending | Running | Succeeded | Failed | Unknown`。
  - `--search` (string): 本地按 Pod 名称子串过滤。
  - `--page` (int, default `1`) / `--page-size` (int, default `15`, max `200`): 对筛选后的 Pod 分页。
  - `--all-pages` (bool): 返回指定作业的全部筛选后 Pod。
- **处理逻辑**:
  - `get` 调用 `/api/v1/vcjobs/{name}/detail`。
  - `pods` 调用 `/api/v1/vcjobs/{name}/pods`，按名称稳定排序后本地分页。
  - `events` 调用 `/api/v1/vcjobs/{name}/event`。
  - `yaml` 调用 `/api/v1/vcjobs/{name}/yaml`，默认模式直接输出 YAML 字符串到 stdout。
  - `template` 调用 `/api/v1/vcjobs/{name}/template`。
  - 这些作业专用端点按平台作业名定位资源，不接受或伪造默认 namespace。`get` 的 `namespace`、`pods` 中每个 Pod 的 `namespace`，以及事件/YAML 中的 namespace 信息均保留后端真实值。
  - 缺少 `<name>` 时返回 `usage_error`。
  - `get` 的人类可读详情显式展示后端返回的 namespace；`pods` 默认模式以表格展示 Pod 名称、命名空间、节点、IP、阶段和资源。
- **`--json` 的 `data`**：
  - `get`: `job`
  - `pods`: `pods`；非 `--all-pages` 时还包含 `pagination`
  - `events`: `events`
  - `yaml`: `yaml`
  - `template`: `template`
- **状态**: [x] Completed

### `crater job logs <name>`
- **描述**: 根据平台作业名自动解析 Pod 和容器并输出日志，不需要手工执行 `job pods`、`pod containers`、`pod logs` 三条命令。
- **位置参数**:
  - `<name>` (positional, required): 平台作业名。
- **选项**:
  - `--pod` (string): 指定一个属于该作业的 Pod。
  - `--all-pods` (bool): 输出作业全部 Pod 的日志；与 `--pod` 互斥。
  - `--container` / `-c` (string): 指定容器。
  - `--all-containers` (bool): 输出所选 Pod 中全部容器的日志；与 `--container` 互斥。
  - `--tail` (int64, default `0`): 最近日志行数；`0` 表示全部，负数返回 `usage_error`。
  - `--timestamps` (bool): 包含 Kubernetes 日志时间戳。
  - `--previous` / `-p` (bool): 获取上一个已终止容器实例的日志。
  - `--follow` / `-f` (bool): 实时跟随日志，仅支持一个 Pod 和一个容器；不能与 `--previous` 或 `--json` 同时使用。
  - `--prefix` (bool): 仅为文本输出的每行添加 `[pod/container]` 前缀。选择多个日志来源时自动启用前缀；JSON 已提供独立的 `pod` 和 `container` 字段，不受该选项影响。
- **选择逻辑**:
  - 单 Pod、单普通容器会自动选择；默认忽略 init container。
  - Pod 仅包含 init container 时不会自动回退；必须使用 `--container` 或 `--all-containers` 显式选择。
  - 多 Pod 必须使用 `--pod` 或 `--all-pods`。
  - Pod 中存在多个普通容器时必须使用 `--container` 或 `--all-containers`。
  - 所有候选项和多来源输出均按 Pod、容器名称稳定排序。
- **`--json` 的 `data`**：`logs`（数组）；每项固定包含 `namespace`、`pod`、`container`、`content`。`--prefix` 仅影响文本输出，不修改 JSON 内容。
- **状态**: [x] Completed

### `crater job exec <name> [--pod POD] [-c CONTAINER] [-i] [-t] [--env-mode user|container] [-- COMMAND [ARG...]]`

- **描述**：在已有作业的运行中容器内执行命令，通过平台 WebSocket 转发到 Kubernetes exec，不依赖节点 CPU 架构、加速卡厂商、GPU 数量、SSH 服务或本地 kubectl。
- 省略命令时自动转发 stdin、分配 TTY，进入任务用户的交互式登录 shell；要求本地输入输出为终端，与 `--json`、`--no-interactive` 互斥。显式命令必须放在 `--` 后；保留 argv 边界，不解释管道、变量或重定向。需要 shell 表达式时显式使用 `-- sh -c '...'`。
- Exec 优先使用容器的 `NB_USER`，未配置时使用容器当前用户。HOME 与首选 shell 来自容器账户信息。用户不存在、切换身份失败或 HOME 不可用时返回错误。自定义镜像需要准备任务用户。
- `--env-mode user` 为默认：交互会话由用户登录 shell 加载配置；显式 TTY 命令由该 shell 加载配置后执行安全引用的 argv，不传输环境前缀；非 TTY 命令先通过用户的登录交互 shell 获取导出的环境（最多 10 秒、1 MiB），再执行原始 argv。探测启动输出不进入命令 stdout/stderr；超时或失败时明确报错，可用 `--env-mode container` 跳过用户配置探测，仍保留任务用户与 HOME。别名、shell 函数不是普通命令可继承的环境。
- Exec 从 Pod 初始环境开始，默认加载用户 shell 配置。仅由作业入口进程或其他终端导出的变量需要在新会话中重新设置。交互 shell 从 HOME 开始，普通命令使用容器工作目录，不可访问时回到 HOME。跨用户执行使用镜像中的 runuser、sudo 或 su。
- `--pod`、`--container` / `-c` 指定目标。只有一个 Pod、一个普通容器时自动选择；多候选必须显式选择。默认不选择 init container，显式指定时只允许运行中的容器。后端再次检查当前用户、项目、作业与 Pod 的归属。
- `--stdin` / `-i` 转发标准输入，显式命令时默认关闭；输入 EOF 只关闭远端 stdin，继续读取输出与退出状态。命令提前结束导致 stdin 或尺寸同步写入失败时，仍读完远端输出，并以最终退出帧为准；本地 stdin 读取失败仍及时终止会话。
- `--tty` / `-t` 分配终端，必须同时指定 `-i` 且本地输入输出为终端；与 `--json`、`--no-interactive` 互斥。TTY 模式合并远端 stderr 到 stdout，并同步终端尺寸。结束、出错或取消时恢复本地终端。
- 普通模式将远端 stdout、stderr 原样流式写入对应的本地流。Ctrl+C 取消返回 `cancelled`（退出码 3）；TTY 内 Ctrl+C 由远端终端处理。
- `--json` 仅支持不带 `-t` 的执行；完成后输出一次成功信封，`data.exec` 包含 `namespace`、`pod`、`container`、`stdout`、`stderr`、`exit_code`。捕获文本输出总计最多 16 MiB，超限关闭连接并返回 `system_error`。二进制结果使用普通模式重定向保存。
- 远端命令非零退出返回 `api_error` / `ERR_REMOTE_COMMAND_FAILED`（CLI 退出码 4），`context` 保留 `exit_code` 和目标；JSON 模式还保留已捕获的 `stdout`、`stderr`。连接中断或缺少最终退出帧均视为失败，不能推断执行成功。
- `job exec` 使用后端 API v7 引入的 `GET /api/v1/vcjobs/{name}/exec`，通过 Bearer Header 鉴权。WebSocket 升级前的 HTTP 失败按普通 API 错误返回。可运行 `crater compatibility` 检查平台版本。

### `crater job ssh <name> [--connect] [--user USER] [--identity-file FILE]`

- `job ssh` 调用现有 SSH 接口并输出 `host:port`。`--json` 的 `data.ssh` 包含 `ip`、`port`。
- `--connect` 在开启 SSH 后直接调用本机 OpenSSH 并进入交互会话，复用本机 SSH 配置、密钥及主机校验；与 `--json`、`--no-interactive` 互斥，要求本地输入输出为终端。
- `--user` 默认使用当前平台登录用户名。`--identity-file` / `-i` 指定私钥。两者只用于 `--connect`，单独使用返回用法错误。SSH 登录环境由容器的 sshd 和所选用户的 shell 配置决定。

- SSH 保留平台管理员访问作业的既有权限，普通用户仍限当前账户中自己的作业；exec 始终要求当前账户中本人拥有。SSH 使用首个作业 task 模板的主容器名，注入 sidecar 不改变目标；exec 多容器时仍需显式选择。
- 本地参数和 SSH 可执行文件在平台请求前检查；后端返回的主机、端口在启动 OpenSSH 前校验，以独立 argv 调用，不经本地 shell。
- SSH 适用于平台可连接的各种节点，容器需已安装平台 SSH 接口要求的 sshd。无 sshd 的镜像可使用 `job exec`。取消返回退出码 3，OpenSSH 非零退出返回 `system_error`，`context.exit_code` 保留其退出状态。

### `crater job token|secret|snapshot|alert|delete <name>`
- **描述**:
  - `token`: 获取运行中 Jupyter 作业的 URL 与 token。
  - `secret`: 获取运行中 WebIDE 作业的 URL 与密码。
  - `snapshot`: 为 Jupyter 或 Custom 作业创建镜像快照。
  - `alert`: 切换作业告警状态。
  - `delete`: 停止或删除自己的作业。
- **位置参数**:
  - `<name>` (positional, required): 平台作业名。
- **`delete` 选项与确认**:
  - `--yes` / `-y` (bool): 跳过删除确认。
  - 交互模式默认二次确认；`--json` 或 `--no-interactive` 下必须显式提供 `--yes`，否则返回 `usage_error`。
- **`--json` 的 `data`**：
  - `token` / `secret`: `token`
  - `snapshot` / `alert` / `delete`: `message`
- **状态**: [x] Completed

作业容器的 `SYS_ADMIN` 默认关闭。所有创建命令的 `--file` 请求可显式设置 `sysAdminEnabled: true`；后端在创建时核对管理员授予的当前资格，未授权时返回 403。省略或设为 `false` 不注入该权限；模板内容本身不构成授权。

### 自动保存模板与从模板或源作业创建（五种通用作业类型）

普通参数创建 custom / jupyter / webide 时，CLI 从同一份表单配置生成创建请求和当前版本的模板快照，供网页或 CLI 后续恢复；不再提供 `--template` 参数。普通参数与模板覆盖统一采用非负整数 CPU 核数和非负整数 GiB 内存：`--cpu 4 --memory 8` 表示 4 核、8 GiB，不接受小数或 `8Gi`、`8192Mi` 等带单位写法。名称长度、非空环境变量、节点限制及类型专属字段使用同一套表单校验。

Jupyter / WebIDE 沿用网页的提交校验：当 GPU 数量大于 0、CPU ≤ 2 核且内存 ≤ 4 GiB 三个条件同时满足时，拒绝创建并提示增加 CPU 或内存；CPU > 2 或内存 > 4 GiB 即可通过此项检查。此规则应用于普通参数、模板导入和作业克隆的最终配置，预览与提交一致；不适用于 custom、分布式作业或完整 `--file` 请求。CLI 不自动增加资源。

CPU / 内存格式不合法时，返回本地化提示，明确整数核数 / 整数 GiB、当前错误值及填写示例；模板和 `--set` 错误包含具体字段路径（如 `worker.resource.memory`）。仍使用 `usage_error` / `ERR_INVALID_FLAG_VALUE` 和退出码 2；其它参数错误及 `--file` 的解析规则保持不变。

`--file` 保持独立的完整 API 请求语义，资源量仍使用后端字符串格式；可以提供小数 CPU、带单位内存及自定义标签选择器。请求自带的 `template` 原样保留，未提供则不自动生成；没有有效模板的作业不能用 `--from-job` 恢复，可复用原请求文件创建。

`job create custom|jupyter|webide|pytorch|tensorflow` 支持以下互斥来源：

- `--file request.json`：原有的后端创建请求格式，直接校验请求并提交。
- `--from-template template.json`：网页导出配置或 `crater job template NAME` 导出的原始 `{version,type,data}` 模板文件（不是 `--json` 输出信封）。
- `--from-job NAME`：获取源作业保存的模板，再创建新作业；不会停止或修改源作业。

`--file` 不接受 `--name`、`--selector` 等创建字段覆盖参数；发现混用时返回用法错误，全局认证与输出选项不受影响。

预览和提交都会检查最终的容器挂载路径，包括 `--file` 中的挂载。工作区和数据集不能重复占用同一挂载点。`/data`、`/data/` 和 `/./data` 视为同一路径，检查时保留原始写法。

从模板或作业创建时，保留原有的邮件通知设置。模板缺少 `alertEnabled` 时默认关闭，可用 `--alert` 开启。

模板类型必须匹配子命令。先按前端相同的版本链迁移并重置 `sysAdminEnabled=false`，再应用显式覆盖，校验后提交。未知类型、未知版本、缺失或无效模板均返回 `usage_error`，不创建作业。模板导入不会继承 SYS_ADMIN；需要时显式 `--set sysAdminEnabled=true`，资格仍由后端检查。

模板导入按前端相同的精确字段名读取，非标准大小写键不能覆盖标准字段。未填写 `tensorboardLogDir` 时，WebIDE 默认使用 `/home/<username>/workspace/tensorboard-runs/__CRATER_JOB_NAME__`，其余四种类型使用 `/home/<username>/tensorboard-runs/__CRATER_JOB_NAME__`；显式目录优先。默认目录只用于创建请求中的 `TENSORBOARD_LOGDIR` 环境变量，不写回模板；模板保留覆盖后的原始字段值（包括空值或缺省），供下次恢复时重新计算默认目录。

模板来源支持 `--name`、`--alert`、`--env`、`--volume`、`--dataset`、`--forward` 覆盖。custom / jupyter 还支持 `--cpu-pinning`；单机类型还支持原有镜像、架构、CPU、内存和 GPU 参数，custom 另支持命令、shell 和工作目录。只有显式传入的参数生效；布尔值可用 `--alert=false` 关闭。列表参数替换对应列表；volume 和 dataset 各替换自身类型的挂载，保留另一类型。普通参数及模板模式下 `--selector` 仅接受一条 `kubernetes.io/hostname=In:...` 或 `NotIn:...`，以保证保存的模板能被网页准确恢复；其它选择器使用原有 `--file`。

`--set PATH=JSON` 可重复，路径相对于模板 `data`，用于覆盖复杂字段，例如 `--set worker.replicas=4`、`--set 'nodeSelector.nodes=["node-a"]'`、`--set 'envs=[]'`。支持公共表单字段和当前类型的 `task`（单机）或 `ps` / `worker`（分布式）字段；拒绝未知字段、错误类型、null、数组下标及无效路径。对象/数组整体替换，不做隐式合并；重复路径按最后一次取值。先应用普通 flags，再按顺序应用 `--set`。节点限制可用 `--set nodeSelector.enable=false` 关闭；启用时节点列表不得为空。模板资源使用前端的非负整数 CPU 核数和 GiB 内存；`--memory` 直接填写整数 GiB，不接受单位后缀。

显式更换导入模板的镜像地址时必须同时提供对应的架构列表（单机使用 `--arch` 或 `--set task.image.archs=...`）；不推断镜像架构，空列表表示未指定架构元数据，当前后端按 amd64 处理。普通参数创建未传 `--arch` 时也保持未指定。更换 GPU 型号后，若仍启用 RDMA/vGPU，必须显式指定 `network.model` / `vgpu.models`，否则提示重新配置或关闭对应的 `enabled`，不自动清除资源。按所有覆盖后的最终值检查，因此关联参数的先后顺序不影响结果；同一字段仍以后写值为准。

普通参数及模板模式拒绝通过 `--env` 或 `--set envs=...` 显式设置 `TENSORBOARD_LOGDIR`，自定义目录请使用模板来源的 `--set tensorboardLogDir=...`；历史模板环境变量的迁移与默认值处理不变。实际请求中的 GPU/RDMA/vGPU 资源名不能占用 `cpu`、`memory` 或彼此重复。分布式模板的角色名固定为 PyTorch `master` / `worker`、TensorFlow `ps` / `worker`，两个角色的 RDMA 开关必须一致，开启时型号必须相同。

跨用户或跨集群导入不会自动映射挂载位置、数据集 ID、镜像、架构、节点名或 GPU/RDMA/vGPU 资源名；创建前核对这些字段。默认 TensorBoard 路径使用当前用户名，可能与模板保留的挂载位置不一致。

CLI 指定节点限制时自动启用开关：`--selector`、非空的 `--set nodeSelector.nodes=...` 会设置 `enable=true`；整体覆盖 `nodeSelector` 时，省略 `enable` 也按 `true` 处理，同一对象中显式给出的 `false` 则保留。覆盖按顺序执行，可在最后追加 `--set nodeSelector.enable=false` 关闭。仅修改 `mode` 或清空 `nodes` 不自动改变开关；启用状态下空名单仍报错。此便利行为只用于显式参数覆盖，导入模板本身不会自动启用节点限制。生成请求时对节点名单去空白、去重并移除空项；保存的模板保留覆盖后的原始名单，与前端一致。

导入先执行对应前端页面已有的迁移与兼容处理，再拒绝表单字段及数组元素中的非法 `null`，错误说明字段路径；缺省的可选字段不等同于 `null`。镜像兼容也按类型处理：custom、jupyter、pytorch、tensorflow 的旧字符串镜像或缺省 `archs` 会补 `linux/amd64`；WebIDE 要求镜像对象，缺省 `archs` 补 `[]`。显式架构列表不改写，实际架构调度仍由后端决定。

表单校验区分缺失字段和显式零值：导入的 `nodeSelector.enable` 必须存在，vGPU 列表每项必须提供非负整数 `value`（允许 `0`）；`nodeSelector.mode` 仅在缺失时默认 `include`，显式空字符串报错。作业名称沿用前端最多 40 个 UTF-16 编码单元的长度限制。`tensorboardLogDir` 按原值校验，仅允许空字符串或以 `/` 开头的路径，然后为请求计算默认值或去除两端空白；原值仍保存在模板中。转发名称及挂载路径也校验实际提交的原值，不因临时去空白而接受非法输入；这项修正同样适用于 `--file` 的请求校验。CLI 保留端口范围等额外有效性检查，以及缺省列表、GPU 和单机任务元数据的兼容补全。

`--set` 只用于模板来源。分布式命令通过 `--set ps...` / `--set worker...` 指定任务覆盖，不提供有歧义的全任务镜像/资源覆盖。最终请求与重新保存的模板都由覆盖后的同一份配置生成，后续网页克隆和 CLI 导出可继续使用。输出、当前身份/队列及退出码沿用普通创建命令。

```bash
crater job template source-job > template.json
crater job create custom --from-template template.json --name retry --command 'bash retry.sh'
crater job create custom --from-job source-job --name retry --set nodeSelector.enable=false
crater job create pytorch --from-job source-ddp --set worker.replicas=4
```

### 创建预览（`--preview`）

上述五种创建命令支持 `--preview`，适用于各命令已有的普通参数、`--file`、`--from-template`、`--from-job` 来源；不增加新的输入方式。复用实际创建的解析、覆盖、迁移和校验，在发送创建请求之前输出预览并结束，不询问是否继续创建。`--preview=false` 保持实际创建行为。

- `--show-sensitive` 仅在 `--preview=true` 时可指定（包括显式 `false`）；默认隐藏用户环境变量值，并同步隐藏保存模板内的环境变量。普通参数或模板来源生成的 `TENSORBOARD_LOGDIR` 路径正常展示；请求文件中的同名环境变量仍按用户输入脱敏。无法解析的非空 `template` 字符串默认整体隐藏。命令、路径等其它内容原样展示，不保证预览可公开分享。
- `--file` 仍不接受创建字段覆盖，但可组合 `--preview`、`--show-sensitive` 和全局输出/认证选项。`--set` 仍要求模板来源；预览不绕过任何参数关系或本地校验。
- 预览要求已登录，通过只读认证检查获取当前队列；`--from-job` 还会读取源模板。会话刷新沿用现有认证机制，不切换队列，不创建作业，不探测所有镜像、挂载或节点。认证检查失败时返回原有错误。
- 普通输出完整列出目标平台、身份、队列、作业类型/来源、运行配置、每副本资源、节点限制、挂载、环境变量、转发、通知和绑核。长内容不截断。`SYS_ADMIN` 关闭时隐藏，开启时显示“申请开启”，不表示已获授权。模板仅显示类型、版本和原始 TensorBoard 字段，以区分原值与请求派生路径。
- `--json` 的成功信封 `data` 固定包含 `preview: true`、`job_type`、`context: {platform_url, username, method, queue}`、`source: {kind, value}`（kind 为 `flags|file|template|job`，普通参数来源 value 为空）、`request` 和 `redacted_fields`。`request` 是实际序列化请求的副本，`template` 保持 API 的字符串格式；脱敏使用 `[REDACTED]`，`redacted_fields` 是相对于 `data` 的 JSON Pointer 数组，模板字符串内部被脱敏时记录 `/request/template`。未脱敏时数组为空，不隐藏请求中的 `sysAdminEnabled`。
- 成功返回 0，失败沿用现有错误信封和退出码；JSON 成功只写 stdout，错误只写 stderr。预览信封不是可直接用于 `--file` 的请求或模板文件；默认脱敏结果不能拿来提交。预览只反映当前客户端准备提交的内容，不代表后端授权、配额、调度检查通过，也不锁定下一次创建时的源模板或队列状态。

```bash
crater job create custom --from-job source-job --cpu 4 --preview
crater job create custom --from-template template.json --preview --json
crater job create pytorch --file request.json --preview
```

### `crater job create jupyter|webide`
- **描述**: 创建交互式作业。支持 flags 构造常用请求并自动保存模板，也支持 `--file` 传入完整 JSON 请求体。
- **位置参数**: 无；如果提供任何位置参数，返回 `usage_error`。
- **选项**:
  - `--file` (string): 从文件读取完整 JSON 请求体；不能与其它创建字段参数混用；请修改请求文件，或使用模板来源进行覆盖。文件必须只包含一个 JSON 对象，未知字段会在发起请求前被拒绝。
  - `--name` (string, required without `--file` or a template source): 显示名称。
  - `--image` (string, required without `--file` or a template source): 镜像地址。
  - `--arch` (stringSlice): 镜像架构。
  - `--cpu` (int64, default `1`): CPU 核数，非负整数。
  - `--memory` (int64, required without `--file` or a template source): 内存大小，单位 GiB，非负整数。
  - `--gpu` (int, default `0`): GPU 数量，必须大于等于 0。
  - `--gpu-resource` (string, default `nvidia.com/gpu`): GPU 资源名。纯 CPU 作业不会自动保存默认型号。用 `--gpu` 或 `--set` 将单机作业的 GPU 数量设为正数时，只有覆盖后的配置中没有型号字段，才使用默认值。按型号注册 GPU 的集群请指定实际资源名。
  - `--env` (stringArray): `KEY=VALUE`，可重复，值不能为空。
  - `--volume` (stringArray): `subPath:mountPath`，可重复；转换为后端 `volumeMounts` 的工作区类型（`type=1`）。
  - `--dataset` (stringArray): `datasetID:mountPath`，可重复；转换为后端实际消费的 `volumeMounts` 数据集类型（`type=2`），`datasetID` 必须大于 0。
  - `--selector` (stringArray): 仅接受一条 `kubernetes.io/hostname=In:...` 或 `NotIn:...`；其它标签选择器使用 `--file`。
  - `--forward` (stringArray): `name:port`，可重复；名称使用 1–20 个小写字母，端口范围为 1–65535。
  - `--alert`；`--cpu-pinning` 仅适用于 custom / jupyter。
- **本地校验**: CPU、Memory、GPU 不允许负数；缺少 `name`、`image`、`memory` 会在发起请求前聚合报错。
- **`--json` 的 `data`**：`job`（后端返回的 Volcano Job 对象）。
- **状态**: [x] Completed

### `crater job create custom`
- **描述**: 创建单机自定义训练作业。支持 flags 构造常用请求并自动保存模板，也支持 `--file` 传入完整 JSON 请求体。
- **位置参数**: 无；如果提供任何位置参数，返回 `usage_error`。
- **额外选项**:
  - `--working-dir` (string, default `/workspace`): 工作目录。
  - `--command` (string): 容器中执行的命令。
  - `--shell` (string, default `sh`): `--command` 使用的 shell。普通参数或模板中的空字符串和纯空白值会从请求和保存的模板中省略，由后端使用 `sh`。
- **其余选项与校验**: 同 `jupyter|webide`。
- **`--json` 的 `data`**：`job`。
- **状态**: [x] Completed

### `crater job create tensorflow|pytorch`
- **描述**: 创建 TensorFlow 或 PyTorch 分布式作业。使用 `--file` 提供完整 JSON 创建请求，或使用上文的 `--from-template` / `--from-job` 并覆盖配置。
- **位置参数**: 无；如果提供任何位置参数，返回 `usage_error`。
- **本地校验**:
  - `name` 必填。
  - `tasks` 至少一个。
  - 每个 task 的 `name`、`image.imageLink` 必填。
  - 每个 task 的 `replicas` 必须大于 0。
  - 每个 task 的资源值不能为负数。
  - 请求文件只允许后端 DTO 中存在的字段。
- **`--json` 的 `data`**：`job`。
- **状态**: [x] Completed

### `crater admin job ls`
- **描述**: 使用 `/api/v1/admin/vcjobs` 或 `/api/v1/admin/vcjobs/user/{username}` 列出管理员可见作业。
- **位置参数**: 无；如果提供任何位置参数，返回 `usage_error`。
- **选项**:
  - `--user` (string): 列出指定用户作业。
  - `--days` (int): 回看天数；`-1` 表示全部，默认 `0`。
  - `--search`、`--status`、`--type`、`--node`、`--owner`、`--from`、`--to`、`--interactive`、`--batch`、`--sort`: 与 `crater job ls` 相同；其中 `owner/from/to` 为本地筛选，其余支持的筛选和排序传给管理员列表 API。
  - `--page` (int, default `1`) / `--page-size` (int, default `15`, max `200`) / `--all-pages`: 与 `crater job ls` 使用相同的服务端/本地混合分页语义。
- **`--json` 的 `data`**：`jobs`（当前页数组）和 `pagination`；`--all-pages` 时省略 `pagination`。
- **状态**: [x] Completed

### `crater admin job queue [--account <id>]`

- 使用 `GET /api/v1/admin/vcjobs/queue` 查询跨账户排队快照。`--account` 以账户数字 ID 在 CLI 侧筛选结果。无位置参数，平台管理员权限由后端校验。
- 表格账户列显示名称和数字 ID，例如 `Public (1)`，可用该 ID 作为 `--account` 的参数。`--json` 输出和字段语义与 `crater job queue` 一致。筛选保留原快照的观测时间、原因查询状态和匹配作业的顺序，也保留当前 CLI 账户上下文。

### `crater admin job exec <name> [--pod POD] [-c CONTAINER] [-i] [-t] [--env-mode user|container] [-- COMMAND [ARG...]]`

- 平台管理员可用当前登录身份进入其他用户或项目的运行中作业。用 `crater admin job ls` 查找平台作业名。选项、容器内账号、输出和退出状态与 `crater job exec` 一致。
- 管理员命令使用后端 API v10 的 `GET /api/v1/admin/vcjobs/{name}/exec`，沿用 `crater.exec.v1`。凭证通过 `Authorization: Bearer` 请求头传递。管理员路由校验平台管理员角色，后端解析作业和容器后在 WebSocket 升级响应中返回 `X-Crater-Exec-Scope: admin`。
- CLI 收到管理员模式确认后才发送执行请求。握手成功但缺少正确确认时，命令关闭连接并提示运行 `crater compatibility`。握手前的 `403` 等失败按普通 API 错误返回。
- 普通 `crater job exec` 走 `GET /api/v1/vcjobs/{name}/exec`，检查作业所有者和当前项目。仅有项目管理员权限的账号调用管理员接口会收到 `403`。
- 平台接受有效的管理员执行请求后，会在启动容器命令前记录 `AdminJobExec` 操作。可用 `crater admin operation-logs --operation-type AdminJobExec` 查询操作者、作业、项目、Pod 和容器。

### `crater admin job delete <name>`
- **描述**: 使用 `/api/v1/admin/vcjobs/{name}` 管理员删除作业。
- **位置参数**:
  - `<name>` (positional, required): 平台作业名。
- **选项与确认**:
  - `--yes` / `-y` (bool): 跳过删除确认。
  - 交互模式默认二次确认；`--json` 或 `--no-interactive` 下必须显式提供 `--yes`。
- **`--json` 的 `data`**：`message`。
- **状态**: [x] Completed

### `crater admin job lock|unlock|keep <name>`
- **描述**:
  - `lock`: 设置清理锁定时长或永久锁定。
  - `unlock`: 清除清理锁定。
  - `keep`: 切换低 GPU 利用率清理时的保留状态。
- **位置参数**:
  - `<name>` (positional, required): 平台作业名。
- **`lock` 选项**:
  - `--permanent` (bool): 永久锁定。
  - `--days` / `--hours` / `--minutes` (int): 锁定时长；非永久锁定时至少一个大于 0。
- **`--json` 的 `data`**：`message`。
- **状态**: [x] Completed

### `crater admin job clean ...`
- **描述**: 管理员作业清理操作，对应前端 admin jobs 的清理接口。
- **位置参数**: 无；如果提供任何位置参数，返回 `usage_error`。
- **子命令**:
  - `waiting-jupyter --wait-minutes N`: 取消等待超过阈值的 Jupyter 作业；`N` 必须大于 0。
  - `waiting-custom --wait-minutes N`: 取消等待超过阈值的 Custom 作业；`N` 必须大于 0。
  - `long-running --batch-days N --interactive-days N`: 清理长时间运行作业；两个天数阈值都必须大于 0，避免后端把缺失阈值按 0 天处理。
  - `low-gpu --time-range N --wait-time N [--util N]`: 清理低 GPU 利用率作业；时间单位均为分钟，`time-range` 与 `wait-time` 必须大于 0，`util` 必须在 0–100 之间。
- **确认**:
  - 每个清理子命令都支持 `--yes` / `-y` 跳过确认。
  - 交互模式默认二次确认；`--json` 或 `--no-interactive` 下必须显式提供 `--yes`。
- **`--json` 的 `data`**：`cleanup`（含 `reminded` 与 `deleted`）。
- **状态**: [x] Completed

---

## 7. 镜像模块 (image)

本模块提供容器镜像、镜像构建、分享、CUDA base image 和 Harbor 项目管理能力。所有命令均要求已有 active credentials。用户可操作资源使用 `crater image ...`；管理员/平台级资源统一使用 `crater admin image ...`，不得使用 `--admin` 切换。

### `crater image ls` / `crater admin image ls`
- **描述**:
  - `crater image ls`: 列出当前账号可见的镜像。
  - `crater admin image ls`: 列出管理员可见的全部镜像。
- **位置参数**: 无；如果提供任何位置参数，返回 `usage_error`。
- **选项**:
  - `--available` (bool, user only): 调用 `/api/v1/images/available`，列出创建作业时可选择的镜像。
  - `--type` (string, user only): 本地过滤镜像适用的作业类型。
  - `--arch` (string): 本地过滤镜像架构，例如 `linux/amd64`。
  - `--visibility` (string): 按可见性筛选：`Public | Private | UserShare | AccountShare`。
  - `--owner` (string): 按所有者用户名或昵称子串本地过滤。
  - `--search` (string): 按镜像地址或描述子串本地过滤。
  - `--page` (int, default `1`) / `--page-size` (int, default `15`, max `200`) / `--all-pages`: 使用公共分页输出格式。
- **处理逻辑**:
  - 用户命令默认调用 `/api/v1/images/image`，`--available` 改用 `/api/v1/images/available`；管理员命令调用管理员镜像列表接口。
  - 常规镜像列表由后端按可见性筛选。只指定可见性或省略筛选时直接请求目标页。使用类型、架构、所有者或搜索筛选时，一次读取完整候选集。后端先按可见性缩小范围，CLI 再匹配指定字段，保持创建时间和 ID 倒序，对匹配结果分页。`--available` 使用其独立的完整数组并在本地筛选。
  - 默认模式以表格展示 ID、镜像地址、类型、可见性、架构和所有者。
- **`--json` 的 `data`**：`images`（当前页或完整数组）；非 `--all-pages` 时还包含 `pagination`。
- **状态**: [x] Completed

### Image Build Commands
- `crater image build ls [--page N] [--page-size N] [--all-pages]`: `/api/v1/images/kaniko`
- `crater image build get <name>`: `/api/v1/images/getbyname?name=...`
- `crater image build template <name>`: `/api/v1/images/template?name=...`
- `crater image build pod <id>`: `/api/v1/images/podname?id=...`
- `crater image build pip-apt --name NAME --tag TAG --image BASE [--packages TEXT] [--requirements TEXT]`
- `crater image build dockerfile --name NAME --tag TAG (--dockerfile TEXT | --file PATH)`
- `crater image build envd --name NAME --tag TAG (--envd TEXT | --file PATH) [--build-source EnvdAdvanced|EnvdRaw]`
- `crater image build remove --ids 1,2`
- Admin variants:
  - `crater admin image build-ls [--page N] [--page-size N] [--all-pages]`
  - `crater admin image build-remove --ids 1,2`
- 两个构建列表默认只请求指定的服务端页，`--all-pages` 才逐页读取完整结果。`page-size` 默认 `15`、最大 `200`。
- JSON payload keys: `builds`（列表非 `--all-pages` 时同时有 `pagination`）、`build`、`template`、`pod`、`message`.

### Image Record Commands
- `crater image upload --image IMAGE [--type jupyter|webide|custom|pytorch|tensorflow]`
- `crater image delete <id>`
- `crater image delete-many --ids 1,2`
- `crater image description <id> --description TEXT`
- `crater image type <id> --type jupyter|webide|custom|pytorch|tensorflow`
- `crater image tags <id> --tags a,b`
- `crater image arch <id> --archs linux/amd64,linux/arm64`
- `crater image valid --links image-a,image-b`
- Admin variants:
  - `crater admin image ls`（分页和筛选契约见上文）
  - `crater admin image delete-many --ids 1,2`
  - `crater admin image description <id> --description TEXT`
  - `crater admin image type <id> --type jupyter|webide|custom|pytorch|tensorflow`
  - `crater admin image tags <id> --tags a,b`
  - `crater admin image arch <id> --archs linux/amd64`
  - `crater admin image public <id>`
- `type=all` is accepted only as a local list filter, not as a writable image task type.
- JSON payload keys: `images`, `message`, `invalid_pairs`.

### Image Share, CUDA, Harbor, And Quota Commands
- `crater image share ls <image-id>`: `/api/v1/images/share?imageID=...`
- `crater image share users <image-id> [--name NAME]`: `/api/v1/images/user`
- `crater image share accounts <image-id>`: `/api/v1/images/account`
- `crater image share add <image-id> --share-type user|account --ids 1,2`
- `crater image share remove <image-id> --share-type user|account --target-id ID`
- `crater image cuda ls`
- `crater admin image cuda add --image-label LABEL --label TEXT --value IMAGE`
- `crater admin image cuda delete <id>`
- `crater image harbor info`
- `crater image harbor credential --yes`
- `crater image quota get|set --size BYTES`
- Harbor credential output contains sensitive data and requires explicit `--yes` in every mode.
- JSON payload keys: `grants`, `users`, `accounts`, `cuda_base_images`, `harbor`, `credential`, `quota`, `message`.

---

## 7. Additional Account And Resource Modules

This section covers account context and additional resource commands. All commands require active credentials. User-visible commands stay under their resource domain. Administrator-only reads are explicitly under `crater admin ...` and require platform administrator permissions.

### Account And Queue Context

`Account`（账户）用于确定调度队列和计费归属；登录身份由 `auth` 管理。

#### `crater account current`

- **描述**：查询当前登录身份正在使用的账户／队列。
- **位置参数**：无；拒绝多余位置参数。
- **处理逻辑**：使用当前身份的 access token 请求 `GET /api/auth/check`，读取响应中的 `context`，不解码 JWT 或根据本地缓存猜测当前账户。
- **默认输出**：平台、用户名、当前账户／队列名称和账户角色数值。
- **`--json` 的 `data`**：`platform_url`、`username`、`context`。`context` 保留后端的 `queue`、`roleQueue`、`rolePlatform`、`accessQueue`、`accessPublic`、`space`；角色和访问模式数值保持原样，包括未知值。不输出凭据或其它认证响应字段。
- **错误**：未登录或未保存 token 时遵循认证错误约定；后端返回空 `data`、缺少 `context` 或队列名称为空时返回 `api_error`，不报告成功。已收到 HTTP 响应时，即使 JSON 无法解码，也按实际 HTTP 状态映射错误并保留 `http_status`；无 HTTP 响应的传输失败才归为 `ERR_NETWORK_FAILURE`。

#### `crater account use <name>`

- **描述**：将当前登录身份切换到其所属的指定账户／队列，供后续平台命令使用。
- **位置参数**：`<name>` 为 `account ls` 返回的精确 `name`，不是昵称或 ID；首尾空白会去掉，空值、缺参及多余参数返回 `usage_error`。非交互模式同样必须提供名称。
- **处理逻辑**：使用当前身份的 access token 请求 `POST /api/v1/auth/switch`，请求体为 `{"queue":"<name>"}`。账户存在性和成员权限由后端校验；显式指定名称后直接切换，无额外确认。
- **持久化**：仅在成功响应包含非空 access token，且 `context.queue` 与目标名称一致时，成对更新发起请求的 `(platform_url, username, method)` 对应身份的 access token 和 refresh token。写回前核对原凭据仍一致，保留其它身份、激活身份与语言。兼容只返回 access token 的后端，切换时清除旧项目的 refresh token。
- **默认输出与 JSON**：与 `account current` 相同，展示切换后的上下文，不输出 access token 或 refresh token。
- **错误**：只有成功的切换才写入目标项目的凭据。若切换前已成功续期，新续期的凭据会保留。HTTP 与解码错误遵循 `account current` 的分类规则，保留后端错误事实。凭据先在同目录的私有临时文件中完整写入、同步并关闭，再替换原状态文件；写入或替换失败时保留原文件，清理临时文件，返回 `system_error`，不输出成功结果。

### Account And Queue Reads
- `crater account ls`: `/api/v1/accounts`.
- `crater account get <name>`: `/api/v1/accounts/by-name/{name}`.
- `crater account members <id>`: `/api/v1/accounts/{id}/users`.
- `crater account users-out <id>`: `/api/v1/accounts/{id}/users/out`.
- `crater account billing config <id>`: `/api/v1/accounts/{id}/billing/config`.
- `crater account billing members <id>`: `/api/v1/accounts/{id}/billing/members`.
- `crater admin account ls|get|members|users-out|quota`: `/api/v1/admin/accounts...`.
- `crater account members <id>` and `crater admin account members <id>` read every server page and preserve complete member-list output; if any page fails, the command returns an error without partial results.
- `crater admin account ls` 自动读取原列表路径的全部分页，保留 `data.accounts` 完整数组输出（空结果为 `[]`）；任意页失败时返回错误，不输出部分成功结果。
- `crater admin account billing config|members <id>`: `/api/v1/admin/accounts/{id}/billing/...`.
- JSON payload keys: `accounts`, `account`, `members`, `users`, `quota`, `billing_config`.

### Resource Reads
- `crater resource ls [--with-vendor-domain]`: `/api/v1/resources`.
- `crater resource networks <id>`: `/api/v1/resources/{id}/networks`.
- `crater resource vgpu <id>`: `/api/v1/resources/{id}/vgpu`.
- `crater resource prices`: `/api/v1/resources/billing/prices`.
- `crater admin resource networks|vgpu <id>`: `/api/v1/admin/resources/{id}/...`.
- `resource ls` 单次读取原有完整资源数组，不发送分页参数。JSON payload keys: `resources`, `networks`, `vgpu`, `prices`.

### Dataset And Template Reads
- `crater dataset ls`: `/api/v1/dataset/mydataset`，逐页聚合所有可见资源类型，保留完整 `datasets` 数组。
- `crater dataset get <id>`: `/api/v1/dataset/detail/{id}`.
- `crater dataset users <id>`: `/api/v1/dataset/{id}/usersIn`，读取完整的已共享用户数组，保留 `data.users` 数组；此接口不使用服务端分页。`crater dataset queues <id>`: `/api/v1/dataset/{id}/queuesIn`.
- `crater dataset users-out <id>`: `/api/v1/dataset/{id}/usersNotIn`; `crater dataset queues-out <id>`: `/api/v1/dataset/{id}/queuesNotIn`.
- `crater admin dataset ls`: `/api/v1/admin/dataset/alldataset`，按服务端顺序逐页读取完整数组。普通及管理员的数据集和账户成员列表遇到重复资源 ID 或跨页总数变化时返回错误，请重试整条命令。
- `crater template ls`: `/api/v1/jobtemplate/list`，按创建时间、ID 升序自动读取全部分页，保持完整列表输出。`--json` 的 `data.templates` 为数组，空结果为 `[]`；任何一页读取失败时返回 API 错误，不输出不完整的成功列表。
- `crater template get <id>`: `/api/v1/jobtemplate/{id}`.
- API V11 为 CLI 提供统一数据库分页契约，覆盖模板、管理员用户和账户、账户成员、数据集、镜像、镜像构建、审批工单及模型下载，并统一操作日志的分页参数。完整列表根据具体命令使用逐页聚合或一次完整读取。依赖分页响应的命令需要后端 API V11 或更新版本。GPU 分析、节点、节点 Pod 和资源规格仍通过各自的完整列表接口读取。API V9 的可选 CPU model 契约继续保留。
- 后端在原路径和权限范围内兼容旧请求。未请求数据库分页的调用继续获得原有的数组或 `imageList`、`kanikoList` 包装，空模板列表保留 `data: null`。模型下载和操作日志保留原有分页参数别名及响应。API 版本头仅用于诊断。
- 下载历史参数路径中，缺省或非正数 `page` 保留完整数组，正数 `page` 保留 `pageSize` 和原分页包装；显式 `page_size` 使用规范分页，要求页码和大小为正数。操作日志的 `limit` 正整数历史请求保持有效，非正数页码或大小返回 HTTP 400。
- JSON payload keys: `datasets`, `dataset`, `users`, `queues`, `templates`, `template`.

### Model Download Reads
- `crater model-download ls [--category model|dataset] [--status STATUS] [--search TEXT] [--page N] [--page-size N] [--all-pages]`: `/api/v1/model-download/models/downloads`；这是 `download ls` 的兼容入口，复用相同的服务端分页、筛选和 JSON 契约，`page-size` 默认 `15`、最大 `100`。
- `crater model-download get <id>`: `/api/v1/model-download/models/downloads/{id}`.
- `crater model-download logs <id>`: `/api/v1/model-download/models/downloads/{id}/logs`.
- `crater admin model-download ls [--category model|dataset] [--status STATUS] [--search TEXT] [--page N] [--page-size N] [--all-pages]`: `/api/v1/admin/model-download/models/downloads`。服务端按类别、状态和任务名称筛选后直接返回指定页，名称搜索最多 128 个字符。`--page-size` 默认 `15`，显式值范围为 `1..100`。`--all-pages` 从第 1 页读取全部匹配任务，使用显式页大小，未指定时每批读取 200 条。
- 服务端精确匹配 `category` 和 `status`，按不区分大小写的名称子串匹配 `search`。`total` 表示匹配的任务数。任意聚合页失败时，命令返回错误，stdout 为空。
- 普通列表 JSON payload 包含 `downloads` 与当前页 `pagination`，并保留后端 `summary`。管理员列表使用相同的 `downloads` 与 `pagination` 外壳，`--all-pages` 省略 `pagination`，但不包含 `summary`。其他 payload keys: `download`, `logs`.

### Context, Billing, User, And Approval Reads
- `crater context quota|resources|billing`: `/api/v1/context/...` summary reads used by the portal.
- `crater billing status`, `summary`, `prices`, `job <name>`.
- `crater billing jobs [--all | --user USER] [--days N] [--search TEXT] [--page N] [--page-size N] [--all-pages]` 与 `crater admin billing jobs [--user USER] ...`：
  - `--days` 默认 `30` 且必须大于等于 `-1`；普通命令仅在 `--all` / `--user` 路由中传递 days，并保留 `--user` 优先于 `--all` 的语义；管理员命令始终传递 days。
  - `--search` 大小写不敏感地匹配展示名或平台作业名；CLI 按平台作业名、展示名、计费点数稳定排序后本地分页。
  - `page-size` 默认 `15`、最大 `200`；JSON 使用 `data.billing`，非 `--all-pages` 时同时有 `data.pagination`。
- `crater user get <username>`, `email-verified`.
- `crater user fields`：使用当前登录身份请求 `GET /api/v1/system-config/user-fields`，无位置参数或专用选项，不需要管理员权限。默认输出字段配置 JSON 对象；`--json` 成功信封的 `data.fields` 为该对象。仅返回已启用字段及其可选 `labels`、`showToAll`、`editable`、`ldapManaged`、`ssoManaged`，空对象表示全部可配置字段关闭；用户数据为空不表示字段关闭。该命令不读取用户列表，也不写入数据。
  - 未登录或缺少当前身份时按公共认证约定返回 `usage_error`，不发出请求；请求失败遵循公共错误与退出码约定，保留 HTTP 状态及后端业务码、消息；旧后端返回 404 时报告 `ERR_NOT_FOUND_404`，不能伪造默认配置或成功结果。普通命令不自动执行兼容性握手。
- `crater order ls [--status STATUS] [--type TYPE] [--search TEXT] [--page N] [--page-size N] [--all-pages]`, `get <id>`, `by-name <name>`。
- `order ls` 和 `order get` 只查询当前用户创建的工单。`order by-name` 只返回与当前用户可访问的作业或数据集关联的工单。管理员跨用户按 ID 查询请使用 `crater admin order get <id>`。
- `crater order get <id>` 默认显示工单名称、状态、申请原因和审核信息。作业工单还显示申请时长、实际批准时长、当前用户为该作业提交的工单历史，以及当前用户有权查询的作业所有者、队列和资源。有限的批准时长按整小时和剩余分钟显示。使用 `--json` 时，接口返回的工单字段位于 `data.order`。
- `crater admin order ls` 支持相同的筛选和分页，并额外支持 `--creator TEXT`。普通用户 `order ls` 不提供 creator filter；两者的 `--search` 均匹配工单名称或创建者信息。
- 两个工单列表都将状态和类型筛选提交给后端，直接读取目标页。`--status` 忽略大小写，例如 `pending` 和 `Pending` 都匹配 `Pending`。使用 `--search` 或管理员 `--creator` 时，一次读取符合状态、类型的完整候选集，在本地按工单名称和创建者相关字段匹配后分页。
- 工单列表默认按创建时间倒序排列，创建时间相同的工单按 ID 倒序排列。
- `crater admin user ls [--base] [--search TEXT] [--role Guest|User|Admin] [--status Pending|Active|Inactive] [--page N] [--page-size N] [--all-pages]`；搜索覆盖用户名与显示名，默认按 ID 倒序。`--base` 与 `--role` / `--status` 互斥。
- `crater admin user ls` 普通表格按 `user fields` 配置展示已启用字段，包括可选学工号 `employeeNumber`。字段名称依次回退到当前语言、基础语言、按归一化语言键字典序排列的其他非空名称、内置名称。只有配置接口返回 404 时回退原表格，其他失败照常报错。
- `crater admin user ls --json` 和 `--base` 不额外请求字段配置；JSON 保留后端用户对象的新增字段及嵌套属性，不随表格列裁剪。需要解释部署自定义字段时单独运行 `crater user fields --json`。
- 角色和状态在服务端筛选。省略搜索时直接读取目标页。带 `--search` 时一次读取符合角色和状态的完整候选集，按实际显示的用户名、昵称做大小写不敏感的子串匹配，再分页。`--base` 使用 `/baseinfo` 简要数组并在本地搜索。
- 上述工单和用户列表的 `page-size` 默认 `15`、最大 `200`；JSON 当前页输出同时包含 `data.pagination`。
- `crater admin billing status|jobs`, `crater admin order get <id>`, `crater admin user billing summary|accounts <username>`.
- `crater admin order get <id>` 对作业工单显示作业所有者、资源申请、申请序号和历次工单的状态、申请时长、实际批准时长及审核耗时。实际批准的有限时长按整小时和剩余分钟显示，例如 `3 小时` 或 `3 小时 30 分钟`。`--json` 返回 `data.order`、作业摘要 `data.job` 和历史 `data.history`，实际批准的有限时长使用 `durationMinutes`。作业摘要或历史查询失败时，分别通过 `data.job_error` 或 `data.history_error` 报告原因。

### Approval Order Writes
- User-visible commands stay under `crater order ...`:
  - `crater order submit --name NAME --type job|dataset --reason TEXT [--type-id ID] [--hours N]`.
  - `crater order edit <id> [--name NAME] [--type job|dataset] [--type-id ID] [--reason TEXT] [--hours N]`.
  - `crater order cancel <id> --yes`.
- Administrator review commands stay under `crater admin order ...`:
  - `crater admin order approve <id> [--review-notes TEXT]`.
  - `crater admin order approve <id> --lock [--permanent | --days N --hours N --minutes N] [--review-notes TEXT]`.
  - `crater admin order reject <id> --review-notes TEXT`.
  - `crater admin order check --yes`.
- `order edit` first reads the current order and preserves fields that were not explicitly provided, so absent flags do not clear existing content.
- For running job orders, `admin order approve` approves and locks the job in one operation. It uses the requested hours by default. Use `--lock` with a positive duration or `--permanent` to override the request. Finite locks extend from the later of the current time and the existing expiration.
- A job approval records the actual lock in `content.approvedLock` while preserving the request. The approval confirmation shows the applied duration in hours and remaining minutes or as a permanent lock. Older orders without a lock record show the approved duration as unknown. Dataset approvals and rejections use the review API.
- Lock duration flags must be non-negative. Use either `--permanent` or a finite duration.
- `--json` success payloads use `data.message`. Successful job approvals also include `data.lock_message` and `data.approved_lock`.

### Pod And Non-Volcano Job Diagnostics
- 普通用户直接诊断 Job Pod 时必须显式指定真实命名空间：
  - `crater pod containers|events|ingresses|nodeports <pod> --namespace NAMESPACE`
  - `crater pod logs <pod> <container> --namespace NAMESPACE [--tail N] [--timestamps] [--previous]`
- 为兼容旧脚本，仍接受显式 namespace 的旧位置参数形式：`... <namespace> <pod>` 与 `logs <namespace> <pod> <container>`。同一次调用不能同时提供旧位置参数 namespace 和 `--namespace`，否则返回 `usage_error`。
- 上述命令覆盖 `/api/v1/namespaces/...` diagnostic GET APIs；`pod logs` 会先解码后端 Base64 载荷再输出原始日志文本。平台未向普通用户暴露全局作业命名空间配置，CLI 不硬编码或猜测默认值；`crater job get|pods|logs|events|yaml` 始终使用作业 API 返回的真实 namespace。
- Job-level log streaming is available through `crater job logs --follow`. Container execution uses the dedicated, ownership-checked `job exec` protocol described above; the browser terminal endpoint is not reused.
- AIJob/SPJob reads are intentionally not exposed in this PR because their backend identifier contracts differ from Volcano job names and need a dedicated CLI design.

### Interfaces Not Exposed As General Read CLI
- Sensitive credential reads (`/token`, `/secret`, Harbor credential APIs) are not exposed in the broad read surface.
- WebSocket and terminal endpoints are not exposed because they are interactive rather than stable one-shot reads.
- The untracked local `inference-services` API is not documented here until that backend/frontend feature lands in the branch base.
- Public health, Swagger, Prometheus metrics, and generic WebDAV operations are left to their domain-specific tools rather than this read CLI surface.

### Admin-Only Read Coverage
- `crater admin system-config llm|gpu-analysis|scheduler-extender`: `/api/v1/admin/system-config/{llm,gpu-analysis,scheduler-extender}`.
- `crater admin queue-quotas`: `/api/v1/admin/queue-quotas`.
- `crater admin gpu-analyses`: `/api/v1/admin/gpu-analysis`.
- `crater admin operation-logs [--page N] [--limit N] [--operator USER] [--operation-type TYPE] [--target TARGET] [--start-time TIME] [--end-time TIME]`: `/api/v1/admin/operation-logs`.
- 操作日志是独立的逻辑分页命令，不提供 `--page-size` 或 `--all-pages`。`--limit` 默认 20，必须为正整数且没有固定 CLI 上限，`--page` 从 1 开始。CLI 在一次请求中读取逻辑页。最多 200 条时使用 `page_size`，超过 200 条时使用同一路由的历史 `limit` 参数，以免并发写入日志改变页偏移。请求失败或响应不完整时返回 API 错误，不输出部分 items。成功 JSON 的 `data.operation_logs` 只有 `items` 和 `total`，没有独立 `pagination`。 `admin gpu-analyses` 保持完整数组读取。
- `crater admin cronjobs`: `/api/v1/admin/operations/cronjob`.
- `crater admin whitelist`: `/api/v1/admin/operations/whitelist`.
- These commands surface existing admin GET APIs only. They do not perform update/delete/reconcile actions.

---

## 8. 远端文件模块 (file)

本模块面向普通用户访问 storage service 暴露的逻辑文件空间。远端路径不是本机路径，只允许以 `user`、`public` 或 `account` 为首段；CLI 会规范化安全的 `.`、重复分隔符和首尾分隔符，逐段进行 URL 编码，保留合法的空格与非 ASCII 文件名，并在请求前拒绝任何 `..` 段、反斜杠和控制字符。

### `crater file ls [remote-path]`

- **描述**：列出当前用户可见的远端文件或目录。
- **位置参数**：
  - `[remote-path]`（可选）：逻辑远端目录。省略时列出可见根目录；可用根为 `user`、`public`、`account`。
- **处理逻辑**：
  - 调用 `GET /api/ss/files` 或 `GET /api/ss/files/*path`。
  - 目录排在普通文件之前，同类型条目按名称稳定排序。
  - 空目录返回稳定的空列表。
  - 本命令只读取普通用户文件视图，不会切换到管理员接口。
- **输出格式**：
  - 默认模式：表格展示 `NAME`、`TYPE`、`SIZE`、`MODIFIED`；目录的大小显示为 `-`。
  - `--json`：stdout 输出成功信封 JSON。
- **`--json` 的 `data`**：
  - `files`（数组）：文件条目，每项包含 `name`、`size`、`isdir`、`modifytime`。
- **状态**：[x] Completed

下载、上传、创建目录、移动和删除不属于本命令范围，由各自独立的文件命令契约定义。

### `crater file download <remote-file> [local-path]`

- **描述**：把一个远端普通文件流式下载到本机。
- **位置参数**：
  - `<remote-file>`（必填）：逻辑远端文件路径，必须指向 `user`、`public` 或 `account` 下的具体条目，不能只给逻辑根。
  - `[local-path]`（可选）：目标本地文件路径；不是目录。省略时使用远端路径的最后一段作为当前目录下的文件名。
- **选项**：
  - `--overwrite`（bool）：允许替换已存在的本地文件；默认拒绝覆盖。
- **处理逻辑**：
  - 调用 `GET /api/ss/download/*path`，仅接受不带 `Content-Range` 的 `200 OK` 响应；合法的空文件仍可下载。响应内容直接流式写入目标同目录的临时文件，不把完整文件读入内存。
  - 完整传输后依次同步、关闭临时文件。启用 `--overwrite` 时通过同目录重命名替换：Unix 平台提供原子替换，Windows 等非 Unix 平台为 best-effort，不承诺原子性；默认模式通过硬链接 no-clobber 发布，文件系统不支持时返回错误，不降级为可能覆盖目标的复制。
  - 下载失败或 Ctrl-C 取消时清理临时文件，不输出成功元数据；即使使用 `--overwrite`，也不会在下载完成前删除或截断原文件。强制终止进程（如 SIGKILL）无法保证清理。
  - 未使用 `--overwrite` 时，请求前会检查目标是否已存在，最终发布本身也采用原子 no-clobber 语义，避免检查与发布之间的竞态覆盖。
  - 不支持目录递归下载、断点续传、并行分片或进度条。
- **输出格式**：
  - 默认模式：成功后展示远端路径、本地路径和写入字节数。
  - `--json`：仅在下载成功后向 stdout 输出结果元数据；文件内容永远不会写入 stdout。
- **`--json` 的 `data`**：
  - `remote_path`（字符串）：规范化后的逻辑远端路径。
  - `local_path`（字符串）：实际目标本地路径。
  - `bytes`（整数）：写入字节数。
  - `overwrite`（布尔）：本次是否启用了显式覆盖选项。
- **状态**：[x] Completed

### `crater file upload <local-file> <remote-path>`

- **描述**：把一个本地普通文件流式上传到远端逻辑路径。
- **位置参数**：
  - `<local-file>`（必填）：本地普通文件。目录、管道、设备和 socket 会在请求前被拒绝。
  - `<remote-path>`（必填）：`user`、`public` 或 `account` 下的完整目标文件路径，不能只给逻辑根。
- **选项**：
  - `--overwrite`（bool）：允许替换已存在的远端普通文件；默认拒绝覆盖。
- **处理逻辑**：
  - 调用 `POST /api/ss/upload/*path?overwrite=<bool>`，请求体直接流式读取本地文件，不把完整内容载入内存。
  - storage service 在目标同目录写入临时文件，完成 `chmod`、`sync` 和 `close` 后才发布。新文件通过原子 no-clobber 链接发布；显式覆盖通过同目录原子重命名替换。服务端仅在支持安全 FD 相对发布的平台执行上传，其他平台明确失败。
  - 服务端是覆盖策略的最终裁决者：即使预检后并发出现同名文件，未指定 `--overwrite` 也不会覆盖；上传失败不会暴露部分新文件或截断旧文件。
  - 父目录必须预先存在，本命令不会自动创建目录。
  - 不支持递归目录、glob、多文件、断点续传、分片或进度条。
- **输出格式**：
  - 默认模式：成功后展示本地路径、远端路径和已上传字节数。
  - `--json`：stdout 仅输出结果元数据，不包含文件内容。
- **`--json` 的 `data`**：
  - `local_path`（字符串）：本地输入路径。
  - `remote_path`（字符串）：规范化后的远端逻辑路径。
  - `bytes`（整数）：服务端完整接收并发布的字节数。
  - `overwrite`（布尔）：本次是否显式启用了覆盖选项。
  - `overwritten`（布尔）：本次是否实际替换了已有普通文件。
- **兼容性**：安全上传端点由 API 契约 2 引入。缺少该端点的 storage service 返回 404，CLI 直接返回该错误。
- **状态**：[x] Completed

### `crater file mkdir <remote-path>`

- **描述**：在远端逻辑文件空间创建一个目录。
- **位置参数**：
  - `<remote-path>`（必填）：`user`、`public` 或 `account` 下的完整目标目录路径，不能只给逻辑根。
- **处理逻辑**：
  - 调用 `MKCOL /api/ss/*path`。
  - 只创建目标目录；父目录必须预先存在，不会递归补齐。
  - 已存在的文件或目录按冲突处理，不会被修改。
  - 权限和目标路径由 storage service 再次校验；CLI 只有在收到精确的 HTTP 201 后才报告成功。
- **输出格式**：
  - 默认模式：展示规范化后的已创建目录路径。
  - `--json`：stdout 仅输出成功信封。
- **`--json` 的 `data`**：`remote_path`（字符串）。
- **兼容性**：要求后端 API 契约 2；CLI 不回退到旧语义。
- **状态**：[x] Completed

### `crater file mv <source-path> <destination-path>`

- **描述**：把一个远端文件或目录移动到另一个精确目标路径。
- **位置参数**：
  - `<source-path>`（必填）：现有文件或目录的完整逻辑路径。
  - `<destination-path>`（必填）：移动后的完整目标路径，不是仅包含目标父目录的路径。
- **处理逻辑**：
  - 调用 `POST /api/ss/move/*source-path`，请求体中的 `dst` 为完整目标路径。
  - 源和目标都必须位于 `user`、`public` 或 `account` 下，且必须具备写权限。
  - 拒绝同路径移动，也拒绝把目录移动到自身的后代路径。
  - 目标父目录必须预先存在，不会自动创建。
  - 不提供覆盖选项；检查到目标已存在时返回冲突。文件系统支持原生原子 no-clobber rename 时，移动不会覆盖并发创建的目标。
  - NFS、部分内核 CephFS 等文件系统不支持该能力时，服务端串行处理同一进程内的兼容移动请求，重新检查目标后执行普通重命名，以保持 CLI 和 Web 的移动功能可用。该路径提供 best-effort 禁止覆盖：其他服务副本、WebDAV 写入或任务直接写入 PVC 仍可能在检查后创建目标并被覆盖；调用方应避免这些写入者并发操作同一目标。
- **输出格式**：
  - 默认模式：展示源路径和目标路径。
  - `--json`：stdout 仅输出成功信封。
- **`--json` 的 `data`**：`source_path`（字符串）、`destination_path`（字符串）。
- **兼容性**：要求后端 API 契约 2；CLI 不回退到旧语义。
- **状态**：[x] Completed

### `crater file rm <remote-path>`

- **描述**：删除普通用户逻辑空间中的一个精确远端路径。
- **位置参数**：
  - `<remote-path>`（必填）：`user`、`public` 或 `account` 下的完整目标路径；不能是逻辑根，也不能包含原始 `.`、`..`、反斜杠、控制字符或平台保留根。
- **选项**：
  - `--recursive`（bool）：允许删除目录及其内容；删除目录时必须显式提供。
  - `--yes, -y`（bool）：跳过交互确认。`--json` 或 `--no-interactive` 模式下必须显式提供。
- **处理逻辑**：
  - 调用专用安全接口 `DELETE /api/ss/files/*path?recursive=<bool>`，不会回退到旧的无条件递归删除接口。
  - 交互模式在发送请求前展示规范化后的精确目标，默认选择 No；取消时不创建 API client，也不发送请求。
  - 普通文件和最终 symlink 只删除该条目且不跟随链接；目录（包括空目录）必须显式提供 `--recursive`，并通过交互确认或显式 `--yes` 确认删除。
  - 权限、授权根和条目类型由 storage service 再次校验；删除过程中类型发生变化时安全失败，不会自动升级为递归删除。
  - 递归删除遇到条目变化、跨文件系统边界或底层错误时安全失败，可能已删除部分内容，无法回滚。
  - 仅支持单目标，不支持 glob、批量删除、Trash、恢复或管理员跨用户删除。
- **输出格式**：
  - 默认模式：展示已删除的规范化远端路径。
  - `--json`：stdout 仅输出成功信封；失败时 stdout 为空。
- **`--json` 的 `data`**：`remote_path`（字符串）、`recursive`（布尔）。
- **兼容性**：CLI 调用 API 契约 2 引入的安全删除端点，并直接返回该端点的错误。
- **状态**：[x] Completed
