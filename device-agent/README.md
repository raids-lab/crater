# device-agent

`device-agent` 是独立的 Go module，以 DaemonSet 运行在节点上，通过 `GET /v1/snapshot` 提供设备身份、健康状态、Kubernetes 分配绑定与 Docker 设备绑定。快照每 30 秒刷新一次，绑定信息依据设备配置与分配记录确定。

## 采集来源

- 通过 Kubernetes API 发现本节点 exporter，从 NVIDIA DCGM 与昇腾 `npu-exporter` 获取稳定设备 ID、PCI 地址和健康指标。
- 通过 kubelet PodResources `v1` `List` 读取容器的实际设备分配。
- 通过 Docker Engine `GET /version`、容器 List/Inspect 读取运行中容器的设备配置。

每个来源独立记录状态和采集时间；某个来源失败时，其错误会保留在快照中。采集范围包括设备身份、健康及绑定关系；性能指标和容器完整环境变量不进入快照。

## 快照结构

快照版本为 `v1alpha1`，顶层字段为 `schemaVersion`、`node`、`collectedAt`、`sources`、`devices`、`bindings`。

`sources.docker.containers` 记录成功枚举并检查的运行中容器数。来源状态包括 `ok`、`partial`、`error`、`unavailable`；Docker socket 不存在时为 `unavailable`。`/readyz` 表示代理已有近期快照，各来源是否成功应查看 `sources`。

`bindings` 保留原始 `selectors` 和归一后的 `deviceIds`。`kind` 分为：

- `device-binding`：指定设备绑定。
- `broad-device-access`：privileged 模式或整个 `/dev` 目录映射带来的设备访问权限。
- `auxiliary-device`：`davinci_manager`、`devmm_svm`、`hisi_hdc` 等共享控制设备。

`resolution` 为 `resolved`、`partial`、`unresolved` 或 `not-applicable`。共享控制设备不对应单张卡，使用 `not-applicable`。广泛访问权限单独保留，消费方应与指定卡绑定分别展示。

`devices[].health` 保留 `unknown`、`reported_healthy`、`no_fault_reported`、`fault_reported` 四种语义，原始指标存于 `healthEvidence`。昇腾健康指标为 1 时为 `reported_healthy`；NVIDIA Xid 为 0 且没有所采集的其他错误时为 `no_fault_reported`，其含义是所采集指标未报告故障。缺失、无效或超过两分钟的带时间戳健康样本不会被用于确认健康。直接抓取的无时间戳指标采用当前抓取时间。

## 适配范围

当前配置覆盖 NVIDIA 和昇腾整设备标识。昇腾多个芯片可能共享 PCI 地址，快照按 `vdie_id` 独立保留，设备条目数与物理板卡数量应分开理解。

尚未适配的标识（包括其他厂商、MIG/vGPU 和部分 CDI 标识）保留原始 selector；无法确定具体设备的 Docker Count 申请标为 `unresolved`。DRA 目前读取 PodResources 返回的 CDI 标识，尚未完成实机 DRA 验收。

设备身份也来自 exporter。exporter 不可用时，当前快照会显示该来源错误，无法提供该节点完整设备清单；消费方不能据此将设备判为空闲。

代理代码只调用读取接口。Unix socket 的只读挂载无法限制其 API 写权限，部署时需控制该镜像和 Pod 的变更权限。

## 构建

在本目录执行：

```bash
make test
make image VERSION=<version>
```

`make test` 执行带 race 检查的测试和 `go vet`。`make image` 本地交叉编译 amd64、arm64 的静态二进制，并构建两个架构镜像。默认仓库为 `crater-harbor.act.buaa.edu.cn/crater/device-agent`，架构 tag 为 `<version>-amd64` 与 `<version>-arm64`。分别推送后，使用 `docker manifest create`、`docker manifest push` 发布统一版本 tag。

节点配置通过 `--config` 指定 JSON 文件，`nodes` 以节点名为键，每项包含 `vendor`、`namespace`、`selector`、`port`。配置在进程启动时读取。集群部署清单位于 `act-gpu-cluster` 仓库的 `device-awareness/pilot.yaml`。
