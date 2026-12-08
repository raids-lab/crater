# 五层设备观测与身份关联

设备感知的第一层能力是**可见**：在同一物理设备身份下，统一关联底层硬件、裸机进程、主机容器、Kubernetes 资源与 Crater 作业。第二层能力是**可调度**，由[占位控制模块](RESERVATIONS.md)将外部占用与选定的严重故障转化为 Kubernetes 资源约束。部署、运维与两层能力的完整操作指南请参阅[管理员指南](../../../website/content/docs/latest/admin/deployment/device-observer.mdx)。

![五层设备可见性](../../../website/public/device-awareness/layers.zh.svg)

| 层级 | 观测内容 | 数据来源与采集方式 |
| --- | --- | --- |
| L5 · Crater 平台层 | 作业、用户与账户归属<br />平台作业与设备的关联关系 | Crater 后端数据库<br />Kubernetes ownerReferences 核验 |
| L4 · Kubernetes 层 | Pod 与容器的设备分配<br />实际设备标识与分配关系 | Kubernetes API<br />kubelet PodResources API |
| L3 · 主机容器层 | Docker / Podman 容器直接占用<br />容器与加速卡的绑定关系 | Docker / Podman API<br />容器枚举与配置检查（List / Inspect） |
| L2 · 裸机进程层 | 访问加速卡的进程<br />进程标识、用户身份与设备关联 | /proc/PID/fd 文件描述符<br />cgroup 与挂载命名空间 |
| L1 · 设备硬件层 | 设备标识与物理存在状态<br />健康状态与故障信息 | 厂商 Exporter<br />sysfs 与驱动信息 |

## 跨层数据关联

Observer 负责采集 L1–L4 层数据，L5 层的平台身份则由 Crater 后端核验。Kubernetes API 提供 Pod、owner 引用及标签信息，kubelet PodResources 提供容器实际分配到的设备 ID。平台核验直接比对 Pod 所属 Volcano Job owner 的 API 组、名称、UID 及 namespace 是否与数据库记录一致；对于非 Crater 管理的 Kubernetes 资源类别，不限定其创建工具。

向宿主机输出的下行分配信息直接复用 Pod 上已有的 Crater 元数据声明并写入 `allocations.txt`，终端命令查看时无需逐次向平台发起查询。平台后端的数据库身份核验与本机来源提示承担不同职责：前者负责认证平台作业归属，后者仅作节点侧声明提示。

设备与占用主体之间构成多对多关系。身份归一化仅在证据充分时执行合并，原始插件 ID 始终保留；既有资源分配与设备健康状态分开记录。容量统计按实际设备去重，不会将多个容器绑定同一张卡的记录累加为多张卡。

| 职责 | 实现入口 |
| --- | --- |
| 本机设备与 Exporter 发现、快照采集 | `internal/observer/` |
| 进程访问、容器配置与作用域识别 | `internal/observer/processes.go`、`container_engine.go` |
| Pod 来源元数据解析 | `internal/observer/workloads.go` |
| 插件 ID、设备路径与物理身份关联 | `internal/observer/resolve.go` |
| 管理进程访问分类 | `internal/observer/resolve.go` |
| 外部占用筛选 | `internal/reservation/view.go` |
| 占位批次控制、故障判定与恢复 | `internal/reservation/` |

## 采集来源

- 从宿主机 sysfs 自动枚举 PCI display controller、processing accelerator 和 coprocessor 设备，记录厂商/设备 ID、PCI 地址、驱动及可核实的设备路径。未知厂商保留基础 PCI 记录；声卡、网卡、USB 控制器、PCI 桥及已核实的 Matrox、ASPEED、HiBMC 管理显示功能不纳入加速器采集范围。
- 读取 NVIDIA 驱动 `/proc/driver/nvidia/gpus/<BDF>/information` 中的 UUID、型号和设备节点；自动识别 Jetson 设备树与 GPU sysfs。缺少上述驱动信息时，保留 PCI 位置身份。
- 依据共享配置规则，通过 Kubernetes API 并发发现本节点的 NVIDIA、昇腾、天数智芯、沐曦和摩尔线程 exporter，以补充稳定设备身份及健康指标。单节点支持多厂商混布，每轮采集均会重新发现 exporter Pod 地址。
- 天数智芯通过比对 PCI 驱动的 `minor` 属性与 `/sys/class/iluvatar-sys/` 核对设备节点，以将 PCI 位置身份与 exporter UUID 合并。
- 通过 sysfs char-device/class 链接关联设备路径，并补充摩尔线程的 PCI/DRM 路径映射。设备路径严格按实际链接解析，不按 PCI 枚举顺序推断卡号。
- 通过 kubelet PodResources `v1` `List` 接口读取容器的实际设备分配结果。
- 通过 Kubernetes API 只读列出本节点 Pod，关联 namespace、Pod UID、controller owner、Crater 标签及任务名称；信息不完整的来源标记为 `unknown`。
- 通过 Docker Engine 及 Podman 的 Docker 兼容 API（`GET /version`、容器 List/Inspect）读取运行中容器的设备配置。
- 通过宿主机 `/proc` 读取打开设备文件的进程信息、UID/EUID、loginuid 与 cgroup，并结合 `/etc/passwd` 解析本地用户名。该来源包含管理服务进程，仅反映文件打开行为。

各采集来源独立记录自身状态与采集时间。Exporter 属于可选来源：未部署 exporter、对应命名空间不存在、未发现就绪 Pod 或未能提供设备身份时，快照通过 `unavailable` 与 `message` 说明状态，其余来源继续正常采集。连接或解析失败的错误详情保留在对应来源字段中。采集范围聚焦设备身份、健康状态与绑定关系，不包含性能监控指标与容器完整环境变量。

设备身份可取自 exporter 指标的身份标签，健康状态判断则仅采纳有效健康指标。未暴露、无有效值或已过期的可选健康指标会列于 `devices[].unavailableMetrics` 中供界面提示，已有设备身份与绑定关系仍正常展示；缺少健康证据时设备健康状态标记为 `unknown`，缺项本身不触发故障判定。DCGM 扩展指标与 NPU exporter 可按需配置以补充观测维度；节点脚本与集群监控配置由 `act-gpu-cluster` 仓库的 `device-observer/` 目录维护。

## 快照结构

快照结构版本为 `v1alpha2`，顶层字段包含 `schemaVersion`、`node`、`collectedAt`、`sources`、`devices`、`bindings`、`reservations` 与 `events`。

`sources.docker.containers` 与 `sources.podman.containers` 分别记录成功枚举并完成检查的运行中容器数量。来源状态分为 `ok`、`partial`、`error` 与 `unavailable`；当 socket 不存在或服务拒绝连接时记为 `unavailable`，容器数量记为未知。若某个用户的 Podman 服务访问失败，已从其他实例取得的绑定仍予以保留，并将 Podman 来源状态标记为 `partial`。此外，`sources.discovery` 记录本机设备发现结果，`sources.configuration` 记录共享规则读取结果，`sources["health/<vendor>"]` 记录各厂商健康来源状态，`sources.health` 提供健康汇总状态，`sources.presence` 表示宿主机设备枚举状态，`sources.persistence` 表示本地状态保存结果。`/readyz` 探针要求存在近期快照且持久化成功，各采集来源的详细执行情况应通过 `sources` 确认。

设备条目字段分别描述观测结果与支撑证据：

- `identitySource`：取值为 `pci-location`、`driver`、`device-tree` 或 `exporter`，标识设备身份的依据来源。PCI 位置 ID 格式为 `PCI-<node>-<BDF>`，不等同于硬件序列号。
- `driver`、`pciVendorId`、`pciDeviceId`：本机可核实的内核驱动与 PCI 厂商/设备标识。
- `aliases`：设备后续取得稳定身份时关联保留的旧位置 ID；存在多芯片共用 PCI 的歧义场景时，不附加单一位置别名。
- `firstSeen`、`lastSeen`：首次及最近一次从设备来源读取到该身份的时间戳。
- `healthEvidence`：最近取得的原始健康指标及其值，采集时效由 `healthObservedAt` 和指标时间标识。
- `healthObservedAt`：最近一次收到 exporter 健康数据的时间戳；当驱动 UUID 仍可读取时，健康数据仍可能已停止更新。
- `observation`：`reporting` 表示本次采集来源返回了该设备；`not_reporting` 表示对应身份来源可用但未返回该已知设备；`source_unavailable` 表示对应身份来源不可用，设备身份依据历史清单保留。
- `presence`：`present` 或 `missing` 表示宿主机 sysfs 中是否存在对应 PCI 设备（Orin 平台检查 GPU devfreq 目录）；缺少 PCI 映射或枚举失败时为 `unknown`。
- `conditions`：逐卡维度的证据列表，包含严重程度、原始指标名称与指标值。`evidenceKind` 区分 `current_status`、`last_error`、`application_error`、`cumulative_counter` 与 `observation`。

当来源失效或设备不再上报时，设备记录仍保留在清单中，健康状态转为 `unknown`。`healthEvidence` 保留最后一次收到的健康证据；新数据通过 `healthObservedAt` 标明健康采集时间，旧状态中的证据时间可参考原 `lastSeen`。PCI 地址持续存在仅能说明设备仍可被总线枚举，无法单独证明驱动可正常访问该设备。

`bindings` 保留原始 `selectors` 与归一化后的 `deviceIds`。`kind` 分为四类：

- `device-binding`：明确的指定设备绑定。
- `broad-device-access`：由 privileged 特权模式或映射整个 `/dev` 目录带来的广泛设备访问权限。
- `auxiliary-device`：`davinci_manager`、`devmm_svm`、`hisi_hdc` 等共享控制设备访问。
- `device-open`：进程直接打开设备文件的行为，附带进程身份及宿主机、Docker、Podman 或 Kubernetes 归属证据。

`resolution` 字段取值为 `resolved`、`partial`、`unresolved` 或 `not-applicable`。共享控制设备不对应单张物理卡，固定使用 `not-applicable`。广泛设备访问权限单独保留记录，消费方应将其与指定卡绑定区分展示。

经 owner、命名空间及节点管理标签核验的自有占位绑定记录于 `reservations` 数组中，真实业务绑定与外部占用保留在 `bindings` 数组中。

Kubelet 绑定包含 `kubernetes` 对象，字段包括 `source`（`crater` / `kubernetes` / `unknown`）、`kind`、`name`、`uid`、`displayName`、`user` 与 `evidence`。其中，`crater` 来源依据 Pod 上已有的任务标签、名称注解及直接所属 Volcano Job，属于声明证据，认证归属需由 Crater 后端结合数据库中的作业 UID 进一步核验。当 Pod 元数据读取失败、同名 Pod 已重建换代或 Crater 标记不完整时，保留设备分配记录并将来源标为 `unknown`。`sources["kubernetes-metadata"]` 单独记录元数据读取状态。

启用 `--host-summary` 后，Observer 会将排版后的 Kubernetes 分配信息原子写入宿主机文本文件（Chart 默认路径为 `/var/lib/crater-device-observer/allocations.txt`，复用状态目录），并由 `sources["host-summary"]` 记录导出状态。该文件权限为 `0644`，表格包含 `Job`（作业名）、`Source`（来源）和 `Devices`（设备）三列，表末提示联系作业负责人协调设备使用。作业优先显示平台展示名；设备显示实际路径，缺少路径时使用厂商与已知卡号，无法解析时标记为 `Unresolved`。所有厂商共享同一份文本，终端可直接通过 `cat` 查看。同一作业的多条设备分配合并展示，同一设备上的多个作业分别列出；没有分配记录时文件为空，派生占位不写入该文件。采集来源状态保留在快照中。

`devices[].health` 的状态枚举包括 `unknown`、`reported_healthy`、`no_fault_reported`、`warning_reported` 与 `fault_reported`。昇腾健康指标为 1 时映射为 `reported_healthy`；NVIDIA Xid 为 0 且未采集到其他错误或告警时映射为 `no_fault_reported`。NVIDIA Xid `13/31/43/45/68` 归类为应用类告警。`fault_reported` 表示存在错误证据（可能来自最近一次 Xid 或历史累计计数），不能直接等同于当前存在物理硬件损坏。缺失、无效或采样时间超过两分钟的带时间戳健康样本均不用于确认健康状态。

## 持久化与事件

`--state` 参数指定本地状态文件路径，默认为 `/var/lib/crater-device-observer/inventory.json`。首次启动时从空清单初始化，通过实际采集逐步构建设备清单。清单与事件采用临时文件写入、同步落盘再原子重命名的方式持久化，Pod 重建后可继续使用。若状态文件损坏或记录的节点名与当前节点不匹配，进程启动时直接报错并中止，以避免覆盖既有清单。部署清单将该状态目录持久化挂载至宿主机的 `/var/lib/crater-device-observer`。

`GET /v1/events` 接口返回最近 256 条观测事件，快照中的 `events` 字段亦包含相同内容。事件具备单调递增的 `sequence` 编号与 `observedAt` 时间戳，设备相关事件会附带该轮采集到的相关绑定信息。设备停止上报、PCI 消失、重新上线、健康证据变化以及错误计数增长均会触发事件记录；状态与计数未发生变化的轮次不会重复写入。当错误计数出现回落时记录为 `counter_reset` 事件，该事件仅反映计数降低，不代表硬件故障已完成修复。

事件时间戳记录的是 Observer 检测到变化的时间。当前事件机制基于轮询快照比对，未直接订阅厂商驱动事件或内核日志；因此，两次采样间隔内发生又恢复的瞬态变化，以及同一 Xid 错误码的连续重复发生，无法通过快照比对完整还原。节点目录长期保留已知设备，物理更换后的旧设备仍作为历史身份留存；依据卡号或设备路径解析绑定时，优先匹配当前正在上报的设备。

## 适配范围

| 适配器 | 设备身份与绑定 | 健康信息 |
| --- | --- | --- |
| `nvidia` | DCGM UUID、PCI 地址、设备路径，PodResources 与 Docker 标识映射 | Xid、ECC、坏页、行重映射、PCIe/NVLink 错误、热限制计数和温度；具体字段取决于 exporter 配置与硬件支持 |
| `ascend` | exporter `vdie_id`、逻辑 ID、PCI 地址与 `/dev/davinci*` | health status、错误码、温度 |
| `iluvatar` | exporter UUID、逻辑 ID 与 `/dev/iluvatar*` | Xid、ECC 状态、温度 |
| `metax` | exporter UUID、逻辑 ID，PodResources UUID 映射 | GPU 状态、原始 RAS 寄存器、温度 |
| `mthreads` | exporter UUID，sysfs 关联 `/dev/mtgpu.<index>`、PCI 与 DRM 路径 | Xid、不可纠正错误计数、温度 |
| `nvidia-tegra` | Jetson 设备树序列号及 GPU sysfs，`/dev/nvhost-*` 路径 | GPU 温度；整体健康状态固定为 `unknown` |

昇腾 310P 的多个芯片可能共享同一个 PCI 地址，快照按 `vdie_id` 独立保留设备记录，因此设备条目数量与物理板卡数量应区分理解。沐曦 `mx_gpu_state=1` 映射为 `no_fault_reported`；`mx_ras_status` 直接保留寄存器名称与原始数值（而非计数），非零值本身不表示设备故障。

天数智芯和沐曦 exporter 目前未提供通用的 PCI 字段映射，Observer 尝试通过本机路径链接进行关联；无法关联时绑定记录标记为 `unresolved`。寒武纪与昆仑芯尚无厂商健康适配及实机验证，符合 PCI 设备类别的硬件仍可记录为基础 PCI 位置条目。

尚未完成适配的设备标识（包括其他厂商、MIG/vGPU 实例及部分 CDI 标识）将保留原始 selector；无法定位具体设备的 Docker Count 数量申请标记为 `unresolved`。DRA 场景目前已支持读取 PodResources 返回的 CDI 标识，但尚未完成实机环境下的 DRA 验收。

初始设备清单由本机设备发现建立，exporter 负责补充稳定身份与健康信息。同一 PCI 位置取得稳定身份后，Observer 会移除重复的临时位置条目，保留原始位置历史事件并记录 `device_identity_resolved` 事件；稳定身份的 `firstSeen` 自实际取得稳定身份时起算。多芯片共享 PCI 地址时分别保留各芯片 ID，避免将整块板卡的全部设备路径复制到每个芯片下。当 exporter 中断时，已知稳定身份保留为未确认状态，PCI 物理存在性单独展示。

若 exporter 未提供 PCI 地址或可匹配的设备路径，PCI 位置条目与 exporter 身份将保持独立记录，不做无依据的猜测合并。天数智芯、沐曦等厂商的具体关联效果取决于实际暴露的标签与 sysfs 链接。此外，在 Observer 首次启动前已从节点移除的设备无法从空清单中追溯恢复。

Observer 运行时需读取设备节点、Docker、Podman 及 kubelet 接口，并向本地状态目录写入数据。若启用可选的占位控制功能，还需管理占位 Pod 及节点自有的 `NoSchedule` taint。需要注意的是，Unix socket 的只读文件挂载无法限制对其 API 的写请求权限，因此在部署时须严格控制该组件镜像与 Pod 的变更权限。

## Podman

Podman 支持基于其 [Docker 兼容 API](https://github.com/containers/podman/blob/v5.7.1/docs/source/markdown/podman-system-service.1.md)。默认参数 `--podman=/host-run/podman/podman.sock,/host-run/user/*/podman/podman.sock` 分别覆盖 rootful 与标准 rootless 模式的 socket 路径；若使用了自定义的 `XDG_RUNTIME_DIR` 或服务地址，可通过该参数显式配置，但路径须在 Observer 容器内可见。已有宿主机 `/run` 挂载可覆盖上述标准路径。

仅当 Podman API 服务处于可访问状态时才能采集容器设备配置。若节点未启用 Podman API 服务，来源状态会标记为 `unavailable`，但已采集到的进程访问信息仍予以保留。Observer 支持识别 `libpod-<id>.scope` 与 `libpod/<id>` 模式的进程归属（包含 `user.slice` 下的 rootless 容器），并将其作用域标记为 `scope=podman`。

Podman 容器的绑定来源标记为 `source=podman`，并与 Docker 容器分开统计。Observer 通过 `/version` 接口返回的 `Podman Engine` 标识区分兼容 socket，并按实际 socket 去重，避免通过 Docker 兼容别名造成重复采集。设备节点、设备挂载、privileged 广泛访问及容器配置用户沿用统一解析规则；其中 `Config.User` 仅表示容器内部用户，不能直接推断为宿主机 UID。Podman 通过 CDI 注入的设备依据 Inspect 接口实际返回的设备路径进行解析。

协议适配基于 Podman v5.7.1 的[兼容 Inspect 实现](https://github.com/containers/podman/blob/v5.7.1/pkg/api/handlers/compat/containers.go)。Unix socket 测试已覆盖 rootful/rootless 模式、重复路径入口、设备路径解析及部分失败场景，实际设备路径映射结果仍取决于运行时 Inspect 返回的配置。

进程采集使用 `--proc`（默认 `/host-proc`）与 `--passwd`（默认 `/host-etc/passwd`）。`runAs` 按有效 UID 解析，同时保留真实 `uid` 与 `effectiveUID`，`loginUser` 单独反映可核实的登录身份；存在无法读取的进程时，来源状态会降级为 `partial` 或 `error`。Docker 的 `Config.User` 仅表示容器配置的运行用户，`crater.raids.io/owner` 标签以 `declared_label` 形式保存，均不能作为已认证的创建人。

## 自动发现与共享配置

默认部署无需提供额外配置文件，也无需提前登记节点信息，但环境变量中仍须传入 `NODE_NAME`，用于标识当前节点并作为查询本节点 exporter Pod 的 `spec.nodeName` 过滤条件。

内置共享发现规则如下：

| 厂商 | 命名空间 | Pod 标签 | 端口 |
| --- | --- | --- | --- |
| NVIDIA | `nvidia-gpu-operator` | `app=nvidia-dcgm-exporter` | 9400 |
| 昇腾 | `npu-exporter` | `app=npu-exporter` | 8082 |
| 摩尔线程 | `mt-gpu-operator` | `app=mt-dcgm-exporter` | 9400 |
| 天数智芯 | `kube-system` | `app.kubernetes.io/name=ix-exporter` | 32021 |
| 沐曦 | `metax-monitor` | `app.kubernetes.io/name=mx-exporter` | 8000 |

自定义集群部署仅需覆盖存在差异的字段，其余厂商与未指定字段均沿用默认值：

```json
{"exporters":[{"vendor":"nvidia","namespace":"monitoring"},{"vendor":"ascend","disabled":true}]}
```

配置文件通过 `--config=/path/config.json` 传入并在每轮采集中重新加载。若运行期间配置更新为无效内容，`sources.configuration` 会记录错误信息，但本机设备发现、进程、容器与 kubelet 采集仍继续执行；若启动时显式指定的配置文件无效，则进程直接报错退出。

在 Helm values 中对应的配置形式如下：

```yaml
deviceObserver:
  enabled: true
  exporters:
    nvidia:
      namespace: monitoring
    ascend:
      disabled: true
```

Helm Chart 会生成并挂载对应 ConfigMap；卷内容更新后，下一轮采集即自动应用新规则。默认 RBAC 为仅授予 `list pods` 权限的 ClusterRole，允许跨命名空间查询 exporter Pod，以免未安装特定 exporter 的命名空间阻塞 Chart 安装；程序运行仍严格按配置的命名空间、标签及节点名进行过滤。启用占位控制后，将额外增加当前命名空间内的占位 Pod 管理权限以及集群级节点 `get/patch` 权限，详见[占位控制说明](RESERVATIONS.md)。RBAC 权限不包含任何 Secret 读取权限。

`deviceObserver.nodeSelector`、`affinity` 与 `tolerations` 用于独立控制 DaemonSet 的部署节点范围；具体的节点范围清单、仓库地址及节点操作脚本保存在环境配置仓库中。将既有的独立部署整合入平台主应用 release 时，须提前核对命名空间、资源所有权及宿主机状态卷的衔接关系。

## 已处理的厂商差异

- **NVIDIA Fabric Manager**：`/proc/comm` 中的截断进程名为 `nv-fabricmanage`。该管理服务会打开 GPU 设备文件，早期版本曾将其误判为外部占用；Observer 将此类访问标记为 `management-access`，保留原始记录；平台与占位控制都依据该标记排除管理访问。启用独立部署时，应先升级到 Observer `v1.3.5`，使快照包含此分类。
- **NVIDIA caps 节点**：`/dev/nvidia-caps/nvidia-cap1` 与 `nvidia-cap2` 属于共享管理设备，不能强制要求映射到单张物理卡；其他 caps 设备节点可能归属具体 MIG 实例，不能一概排除。
- **天数智芯副本 ID**：设备插件可能上报形如 `GPU-<uuid>::0` 的 ID。自 v1.3.2 起，Observer 在 Iluvatar 资源族内对后缀执行归一化以完成身份匹配，同时 `Binding.Selectors` 与 `Card.PluginID` 始终保留原始插件 ID。当多个副本 ID 映射到同一实际设备时，控制模块拒绝套用一对一占位模型。相关回归测试位于 `internal/observer/vendors_test.go` 与 `internal/reservation/view_test.go`。
- **自定义 NVIDIA 资源名**：按 `nvidia.com/` 资源族前缀识别，支持 `nvidia.com/a100` 等自定义资源名，实际设备关联仍以插件 ID 为准。
- **无插件资源的集成 GPU**：Orin 等平台能够发现集成 GPU 硬件，但不代表 Kubernetes 中存在可申请的加速卡扩展资源；此类设备仅执行观测采集，占位控制对其返回 `not-applicable`。

厂商协议参考：[Kubernetes Device Plugin](https://kubernetes.io/docs/concepts/extend-kubernetes/compute-storage-net/device-plugins/)、[PodResources API](https://kubernetes.io/docs/concepts/extend-kubernetes/compute-storage-net/device-plugins/#monitoring-device-plugin-resources)、[Iluvatar v4.3.0 设备 ID 实现](https://gitee.com/deep-spark/ix-device-plugin/blob/v4.3.0/pkg/gpuallocator/deviceset.go)。
