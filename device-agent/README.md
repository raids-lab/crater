# device-agent

`device-agent` 是独立的 Go module，以 DaemonSet 运行在节点上，通过 `GET /v1/snapshot` 提供设备身份、健康状态、Kubernetes 分配绑定与 Docker 设备绑定。快照每 30 秒刷新一次，绑定信息依据设备配置与分配记录确定。

## 采集来源

- 通过 Kubernetes API 发现本节点 exporter，读取 NVIDIA、昇腾、天数智芯、沐曦和摩尔线程的设备标识及健康指标。
- 通过只读 sysfs 补充摩尔线程的 PCI/DRM 路径映射，以及 Jetson Orin 的设备身份与 GPU 温度。
- 通过 kubelet PodResources `v1` `List` 读取容器的实际设备分配。
- 通过 Docker Engine `GET /version`、容器 List/Inspect 读取运行中容器的设备配置。

每个来源独立记录状态和采集时间；某个来源失败时，其错误会保留在快照中。采集范围包括设备身份、健康及绑定关系；性能指标和容器完整环境变量不进入快照。

## 快照结构

快照版本为 `v1alpha1`，顶层字段为 `schemaVersion`、`node`、`collectedAt`、`sources`、`devices`、`bindings`。

`sources.docker.containers` 记录成功枚举并检查的运行中容器数。来源状态包括 `ok`、`partial`、`error`、`unavailable`；Docker socket 不存在或 daemon 拒绝连接时为 `unavailable`，容器数量未知。`/readyz` 表示代理已有近期快照，各来源是否成功应查看 `sources`。

`bindings` 保留原始 `selectors` 和归一后的 `deviceIds`。`kind` 分为：

- `device-binding`：指定设备绑定。
- `broad-device-access`：privileged 模式或整个 `/dev` 目录映射带来的设备访问权限。
- `auxiliary-device`：`davinci_manager`、`devmm_svm`、`hisi_hdc` 等共享控制设备。

`resolution` 为 `resolved`、`partial`、`unresolved` 或 `not-applicable`。共享控制设备不对应单张卡，使用 `not-applicable`。广泛访问权限单独保留，消费方应与指定卡绑定分别展示。

`devices[].health` 保留 `unknown`、`reported_healthy`、`no_fault_reported`、`fault_reported` 四种语义，原始指标存于 `healthEvidence`。昇腾健康指标为 1 时为 `reported_healthy`；NVIDIA Xid 为 0 且没有所采集的其他错误时为 `no_fault_reported`，其含义是所采集指标未报告故障。缺失、无效或超过两分钟的带时间戳健康样本不会被用于确认健康。直接抓取的无时间戳指标采用当前抓取时间。

## 适配范围

| 适配器 | 设备身份与绑定 | 健康信息 |
| --- | --- | --- |
| `nvidia` | DCGM UUID、PCI 地址、设备路径，PodResources 与 Docker 标识映射 | Xid、不可纠正 ECC、温度 |
| `ascend` | exporter `vdie_id`、逻辑 ID、PCI 地址与 `/dev/davinci*` | health status、错误码、温度 |
| `iluvatar` | exporter UUID、逻辑 ID与 `/dev/iluvatar*` | Xid、ECC 状态、温度 |
| `metax` | exporter UUID、逻辑 ID，PodResources UUID 映射 | GPU 状态、原始 RAS 寄存器、温度 |
| `mthreads` | exporter UUID，sysfs 关联 `/dev/mtgpu.<index>`、PCI 与 DRM 路径 | Xid、不可纠正错误计数、温度 |
| `nvidia-tegra` | Jetson 设备树序列号及 GPU sysfs，`/dev/nvhost-*` 路径 | GPU 温度；整体健康状态为 `unknown` |

昇腾 310P 多个芯片可能共享 PCI 地址，快照按 `vdie_id` 独立保留，设备条目数与物理板卡数量应分开理解。沐曦 `mx_gpu_state=1` 映射为 `no_fault_reported`；`mx_ras_status` 保留寄存器名称与原始数值，非零值本身不表示故障。

天数智芯和沐曦当前以 exporter UUID 标识设备，尚未补齐 PCI 地址；沐曦 Docker DRM 路径缺少对应关系时为 `unresolved`。寒武纪与昆仑芯尚未适配及实机验证。

尚未适配的标识（包括其他厂商、MIG/vGPU 和部分 CDI 标识）保留原始 selector；无法确定具体设备的 Docker Count 申请标为 `unresolved`。DRA 目前读取 PodResources 返回的 CDI 标识，尚未完成实机 DRA 验收。

设备身份也来自 exporter。exporter 不可用时，当前快照会显示该来源错误，无法提供该节点完整设备清单；消费方不能据此将设备判为空闲。

代理代码只调用读取接口。Unix socket 的只读挂载无法限制其 API 写权限，部署时需控制该镜像和 Pod 的变更权限。

## 构建

在本目录执行：

```bash
make test
make image VERSION=<version>
```

`make test` 执行带 race 检查的测试和 `go vet`。`make image` 使用多阶段 Dockerfile 直接从源码交叉编译并构建 `linux/amd64`、`linux/arm64` 镜像。默认 `IMAGE=ghcr.io/raids-lab/crater-device-agent`，架构 tag 为 `<version>-amd64` 与 `<version>-arm64`。本地测试可覆盖仓库地址：

```bash
make image VERSION=<version> IMAGE=crater-harbor.act.buaa.edu.cn/crater/device-agent
```

手动发布时，分别推送两个架构 tag，再使用 `docker manifest create`、`docker manifest push` 发布统一版本 tag。

[Device-Agent Build](../.github/workflows/device-agent-build.yml) 工作流在 PR 中检查格式、执行测试与 `go vet`，并构建双架构镜像；在 `main` 更新、版本 tag 或手动触发时，通过 `GITHUB_TOKEN` 发布至 GHCR。镜像标记包括提交 SHA、版本号和主分支 `latest`。

节点配置通过 `--config` 指定 JSON 文件，`nodes` 以节点名为键，exporter 适配器包含 `vendor`、`namespace`、`selector`、`port`。`nvidia-tegra` 只需 `vendor`，从 `--sysfs`（默认 `/host-sys`）读取宿主机信息。配置在进程启动时读取。集群部署清单位于 `act-gpu-cluster` 仓库的 `device-awareness/pilot.yaml`。
