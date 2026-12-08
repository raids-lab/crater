# 设备感知 · Device Observer

`crater-device-observer` 是面向节点层的设备感知组件，提供两层核心能力：

- **可见**：基于真实设备 ID 关联硬件健康状态、裸机进程、Docker / Podman 容器、Kubernetes 工作负载及 Crater 作业的使用关系，并向宿主机输出可读的设备分配信息。
- **可调度**：通过可选的内置控制循环创建单卡 holder Pod，对外部占用或命中隔离策略的设备执行占位，同时保留原厂 Device Plugin 与 Volcano 的现有调度分工。

## 文档入口

| 文档 | 内容 |
| --- | --- |
| [完整管理员指南](../../../website/content/docs/latest/admin/deployment/device-observer.mdx) | 五层原理图、精确占位图、apply / Helm 安装、配置、验证、升级、故障恢复和卸载 |
| [观测与身份关联](OBSERVATION.md) | 数据来源、快照契约、持久化、厂商适配和实现入口 |
| [占位与故障隔离](RESERVATIONS.md) | 目标计算、批量占位、超时、状态机与故障恢复 |

宿主机分配信息写入 `/var/lib/crater-device-observer/allocations.txt`，默认每 30 秒原子更新一次，表格包含 `Job`（作业名）、`Source`（来源）和 `Devices`（设备）三列，表末提示联系作业负责人协调设备使用。没有分配记录时文件为空。节点终端使用配置与特定集群的环境覆盖值由 `act-gpu-cluster/device-observer/` 维护。

## 部署与接口

通用部署模板位于 `charts/crater/templates/device-observer/`。设置 `deviceObserver.enabled=true` 可启用设备观测采集，设置 `deviceObserver.reservations.enabled=true` 可启用设备占位控制，二者默认均为关闭状态。Observer 与占位 holder 均运行在 release 所在的 namespace 中，节点镜像支持 `linux/amd64` 与 `linux/arm64` 双架构。

Observer 在 `9408` 端口提供以下本节点 HTTP 接口：

| 接口 | 内容 |
| --- | --- |
| `/healthz`、`/readyz` | 进程存活探针与近期快照持久化就绪检查 |
| `/v1/snapshot` | `v1alpha2` 完整观测快照、各来源状态、设备清单与真实/派生分配 |
| `/v1/events` | 最近 256 条设备与状态变化事件 |
| `/v1/reservations` | 启用占位控制后的目标设备、持有设备、告警、故障记录与批次进展 |

## 构建与发布

组件版本号统一由 [`VERSION`](VERSION) 管理，并与 Helm Chart 中 Observer 的默认镜像 tag 保持同步，同时用作容器镜像标签与程序内嵌版本。在组件目录执行以下命令进行测试与构建：

```bash
make test
make image
```

`make test` 会执行启用竞态检测（`-race`）的 Go 单元测试与 `go vet` 检查。`make image` 通过多阶段 Dockerfile 从源码交叉编译并构建 `linux/amd64` 与 `linux/arm64` 镜像；默认目标仓库为 `IMAGE=ghcr.io/raids-lab/crater-device-observer`，生成的架构镜像标签为 `<version>-amd64` 与 `<version>-arm64`，可通过 `IMAGE=<registry>/<repository>` 覆盖默认仓库。

手动发布镜像时，需先分别推送两个架构的镜像 tag，再执行 `docker manifest create` 与 `docker manifest push` 合成并推送统一的多架构版本 tag。

[Dependency Build](../../../.github/workflows/depend-build.yml) 中的 `build-device-observer` 任务会在相关 PR 中执行格式检查、单元测试、`go vet` 及双架构镜像构建；相关改动合入 `main` 分支后，工作流通过 `GITHUB_TOKEN` 自动推送至 GHCR。工作流读取 `VERSION` 作为镜像标签和内嵌版本，因此发布新版本时须同步更新 `VERSION` 文件与 Chart 中的 Observer 默认 tag。组件版本独立于 Crater 主程序版本演进。
