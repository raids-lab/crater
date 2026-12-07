# 设备占位与故障隔离

`crater-device-observer` 内置 `reservation` 控制循环，在 Observer 所在命名空间创建单卡占位 Pod，以当前 Node 对象作为 owner，并通过 kubelet `PodResources` 确认实际分配到的设备 ID。该控制循环用于隔离两类设备：宿主机侧的外部占用设备，以及已发生严重故障但仍可被设备插件分配的设备。

本文说明控制模块的核心算法、状态机与接口契约。组件版本以 [`VERSION`](VERSION) 为准；安装、配置及停用操作步骤请参阅[管理员指南](../../../website/content/docs/latest/admin/deployment/device-observer.mdx)。

## 设计取舍与精确占位

该机制的设计目标是优先防止外部裸机/容器任务与 Kubernetes 作业意外共用同一设备，并允许新提交的 Kubernetes 作业为此短暂等待。由于标准的 Kubernetes extended-resource 资源请求仅能表达数量而无法通用地指定目标设备 ID，控制循环采取“先并发占住剩余候选设备，待取得真实分配后再按需筛选保留”的策略。例如，10 秒可作为可接受等待时长的参考示例，但这并非固定完成期限，实际耗时由采集周期、API 响应、设备插件分配及容器启动耗时共同决定。

![按真实 ID 保留占位](../../../website/public/device-awareness/reservations.zh.svg)

以 8 卡节点为例：当外部任务仅使用 4、5 号卡且当前无 Kubernetes 业务运行时，控制循环会并发创建 8 个单卡 holder Pod；待 kubelet 完成设备分配后，通过 PodResources 识别出对应 4、5 号卡的两个 holder 并予以保留，随后删除其余 6 个多余的 holder 并等待资源释放。采用单卡粒度 holder Pod 是为了实现逐卡精确释放——单个申请 8 卡的 Pod 无法仅退还其中的 6 张卡。

控制循环内置在 Observer 进程中，集中比对并维护“观测到的占位目标”与“实际存在的 holder”之间的差异；同时，原始观测数据与派生占位状态相互独立存储，防止控制动作引发回采放大。未来集群全面采用 DRA 时，可直接替换这条基于 extended-resource 的分配路径，并复用现有的设备身份、来源证据及故障生命周期管理。

## 控制参数

占位控制功能默认关闭。启用后，默认参数为 `interval=2s`、`settle=5s`、`timeout=2m`，占位镜像默认使用 `registry.aliyuncs.com/google_containers/pause:3.10`。

对应的 CLI 参数分别为 `--reservations`、`--reservation-image`、`--reservation-interval`、`--reservation-settle` 和 `--reservation-timeout`。启用该功能时，须通过 Downward API 向容器注入 `POD_NAMESPACE` 与 `NODE_NAME` 环境变量，且时间参数必须满足 `timeout > settle >= interval > 0`。

占位镜像使用公共仓库的 `pause` 容器。Chart 中的 init container 会执行 `/pause -v`，以预先将该镜像缓存至节点本地。每个 holder Pod 使用 `IfNotPresent` 拉取策略，申请 1 个对应的原有扩展设备资源、`1m` CPU 及 `2Mi` 内存（内存上限为 `8Mi`）。holder 容器不挂载 ServiceAccount token，也不执行任何加速器计算任务，但其声明的资源请求会正常触发设备插件分配与容器运行时创建流程。

## 设备池与控制流程

1. 默认每 `2s` 采集一次进程访问、Docker/Podman API、kubelet `List` 与 `GetAllocatableResources` 接口，以及本节点 Pod 与 Node 状态。设备物理身份与健康证据直接复用主采集循环的近期清单。
2. 建立插件设备 ID 与实际设备的一一映射关系：先从设备池中扣除真实 Kubernetes 业务占用的设备，再计算外部占用与严重故障对应的占位目标。多个外部使用者共用同一张卡时仅合并为一个占位目标。管理进程、已识别的 Kubernetes 容器以及单纯的广泛设备访问权限均不计入外部占用。
3. 当需要获取目标设备占位时，为本节点添加 `crater.raids.io/device-reservation=<Observer namespace>:NoSchedule` taint，并等待已观测到的在途分配完成及默认 `5s` 的稳定窗口期。
4. 并发创建单卡 holder Pod，覆盖受支持资源中尚未被真实业务分配的可用设备。holder 通过 `spec.nodeName` 直接绑定至本节点（不经调度器）；待实际设备分配完成后，仅保留匹配目标设备的 holder，删除其余多余 holder。
5. 待设备分配与释放状态收敛后，解除自有的 `NoSchedule` taint。当某设备上的最后一个外部使用者退出后，自动释放对应的外部占位 holder；因严重故障创建的占位则须按后文的人工恢复流程显式释放。

例如，若某 8 卡节点的外部任务占用了全部 8 张卡，而 Kubernetes 业务已分配了其中 4、5 号卡，则控制循环仅为其余 6 张卡创建占位；4、5 号卡会记入重叠冲突告警，其余 6 张卡继续执行正常隔离保护。

健康设备池与既有业务分配分开记录。当已分配给业务的设备退出健康池时，系统保留该业务分配记录，并对其余健康设备继续执行控制循环；若退出的设备当前被自有 holder 持有，则清理这个已不可分配的 holder。当 Node 仍报告正数 `Allocatable`，但健康设备池为空或设备 ID 无法解析时，控制状态返回 `degraded`。仅当节点不存在对应的扩展设备资源时，才返回 `not-applicable`；若资源存在且 `Allocatable=0`，则无需为其创建 holder。

当 Docker、Podman 或进程采集出现部分失败或不完整时，控制循环继续采纳已确认的占用证据并输出 `warnings`，详细来源状态保留在快照 `sources` 中。若原占用来源失联且其他证据亦未再确认该外部占用，对应的占位 holder 可以释放。若 Kubernetes API、kubelet 接口或主设备清单不可用，控制循环会暂停发起新的占位操作、保留既有 holder、解除自有 taint，并返回 `degraded` 状态。

## 故障判定与持久化

自动故障隔离仅采纳最近两分钟内成功采集到的严重故障证据，并同步校验指标自带的采样时间戳：

| 厂商 | 自动隔离证据 |
| --- | --- |
| NVIDIA | Xid `48/79/94/95`，或 `DCGM_FI_DEV_ROW_REMAP_FAILURE=1` |
| Ascend | `npu_chip_info_health_status=0` |
| Metax | `mx_gpu_state=0` |
| Iluvatar | `ix_ecc_dbe_vol_status>0` |

摩尔线程当前提供健康证据展示，尚未纳入自动故障隔离策略。

NVIDIA Xid `13/31/43/45/68` 归类为应用类告警，历史 ECC 累计计数仅保留展示，上述两类信息均不单独触发自动故障隔离。Xid 指标反映的是最近一次上报的错误码，其采集时间不等同于底层错误实际发生的时间。

每条故障记录包含 `deviceId`、`token`、`since` 与原始 `evidence`，持久化保存在节点本地的 `/var/lib/crater-device-observer/reservations.json` 中，确保在健康指标暂时缺失或 Observer 进程重启期间不丢失隔离状态。该文件同时记录当前占位批次的开始时间与失败状态，写入时采用原子替换，文件内容未发生变化时不重复写盘。读取文件时会校验 Node 名称与 UID，防止复用节点重建前的过期状态。此外，节点上的控制进程通过 `reservation.lock` 进行互斥保护。

故障证据与实际隔离结果在状态中分别表达如下：

| 设备情况 | `faults[].state` | 处理动作 |
| --- | --- | --- |
| 仍在健康池且已被 holder 占住 | `reserved` | 保持占位 |
| 已被真实业务分配 | `allocated` | 保留业务运行，不额外占位 |
| 业务仍有分配记录，设备已退出健康池 | `allocated-unavailable` | 保留分配记录 |
| 已退出健康池且无业务分配 | `not-allocatable` | 不创建新的故障 holder |
| 仍可分配但尚无有效占位 | `unprotected` | 尝试占位；失败后显式报告 |
| 缺少本轮分配数据 | `unknown` | 保留故障记录，等待数据恢复 |

若严重故障导致设备插件 `Allocate` 调用失败或运行时设备注入失败，holder Pod 同样可能无法取得设备。此类设备需依赖原厂设备插件按设备 ID 主动上报 `Unhealthy`，或交由后续设备插件代理执行禁调；当前的占位控制路径无法完成该类硬件层面的禁调隔离。

## 人工确认恢复

运维人员确认故障设备已修复并恢复正常后，可在目标 Node 的注解 `crater.raids.io/device-recoveries` 中写入 JSON 映射 `{deviceID: faultToken}`，其中 `deviceID` 与 `faultToken` 均可从 `/v1/reservations` 接口的 `faults` 列表中获取。系统仅在同时满足以下三个条件时清除对应故障记录：

- 提交的 `token` 与当前故障记录中的值精确匹配；
- 存在一次成功的健康采集，且其发生时间晚于故障记录的 `since` 并仍在两分钟有效时效内；
- 原先触发该故障记录的每一项指标均已明确恢复正常；若指标自带采样时间，该样本的采样时间也须晚于 `since`。

指标缺失、样本过期或设备在清单中缺失均不视为恢复。若设备后续再次发生故障，系统会生成新的 `token`，旧的确认记录不会清除新生成的故障记录。

## 超时与重试

单次占位批次默认配置 `2m` 超时上限，涵盖设备获取、多余释放及稳定窗口等待全过程。超时发生后，控制循环保留已确认且仍需要的 holder，清理多余或未确认的 holder，解除自有 taint，并返回 `phase=reservation-failed` 与 `retryRequired=true`。

若失败批次的目标设备集合与健康设备池均未发生变化，控制循环不会在后续周期中反复为节点添加 taint 并重复发起占位。仅当目标集合变化、健康设备池变化，或 Node 注解 `crater.raids.io/reservation-retry` 的值发生改变时，控制循环才会重新评估并允许开启新一轮重试。批次计时信息写入本地状态文件持久化，进程重启不会重置已累计的超时计时。

## 接口与权限

`GET /v1/reservations` 接口返回 `phase`、`message`、`observedAt`、`barrier`、`targetDeviceIds`、`heldDeviceIds`、`conflictingDeviceIds`、`warnings`、`pods`、`faults`、`unavailableDeviceIds` 与 `retryRequired` 字段。`pods` 是当前自有 holder Pod 的数量。`unavailableDeviceIds` 仅列出已有分配记录但已退出健康池的设备 ID，并非完整的硬件故障设备清单。`/readyz` 用于检查基础观测服务就绪状态，占位控制的实时进展应通过 `/v1/reservations` 查询。

快照接口 `/v1/snapshot` 中的 `bindings` 数组仅保留真实业务绑定与外部占用，自有 holder 产生的派生绑定单独置于 `reservations` 数组中。宿主机分配摘要文件同样仅包含真实业务绑定；Kubernetes Pod 列表则仍正常展示这些 holder Pod。

启用占位控制后，RBAC 须在 Observer 所在命名空间内增加 `pods create/delete` Role 权限，并在集群级增加 `nodes get/patch` 权限，同时保留原有的 `pods list` 权限。控制程序严格校验命名空间、节点 UID、owner 引用及管理标签以识别自有 Pod；删除操作携带 UID precondition 校验，更新 Node taint 时则比对节点 UID 与 `resourceVersion`。

## 停用与调度边界

停用占位控制前，应先结束外部占用任务、完成故障设备恢复处理，并确认节点 `/v1/reservations` 接口已处于 `phase=ready`、`pods=0`、`barrier=false` 状态；无对应资源的节点可为 `not-applicable`。直接关闭功能开关或卸载 Observer 并不会自动删除已存在的 holder Pod 或自有的 `NoSchedule` taint。若处于异常状态，须先依据状态接口返回的问题完成排查处置；执行手工释放时，需确认对应的外部占用已结束，且故障设备已具备其他禁调措施或已修复。

当前仅支持设备插件 ID 与实际设备一一对应的资源类型。对于 MIG、时间片共享（time-slicing）、虚拟设备以及无法解析映射关系的设备，控制循环会报告原因并暂停对其执行占位。由于 `NoSchedule` taint 与周期采样存在固有时间窗口，该机制无法拦截已在途的设备绑定、配置了容忍该 taint 的 Pod，以及通过 `spec.nodeName` 直接绑定节点（不经调度器）的任务；节点上已运行的业务作业亦不受影响。

在资源计数表现上：以真实硬件 8 张卡损坏 1 张为例，若原厂设备插件保留 8 个设备 ID 并将坏卡标记为 `Unhealthy`，Kubernetes 节点状态应显示 `Capacity=8`、`Allocatable=7`；而当 8 张健康卡中存在外部占用时，节点容量仍显示为 `8/8`，实际占用资源通过 holder Pod 的资源请求（requests）在调度层面体现。
