export const platformUserGuideKnowledge = `# Crater 用户侧平台知识

## 知识边界
- 以 Crater 官方用户文档和当前用户端界面为依据，这些是稳定的使用知识，不是对当前集群状态的实时查询。
- 部署可能由管理员关闭部分入口或限制权限；若用户所见界面与文档不同，应以当前界面和管理员配置为准。

## 平台定位
- Crater 统一管理集群的计算与存储资源，用户可以创建交互式作业、提交批处理作业、管理镜像，以及使用文件、数据集和模型。
- “平台概览”展示资源概况；“集群监控”包含 GPU、空闲资源和网络监控；“个人仪表盘”展示用户相关信息。

## 作业类型选择
- Jupyter Lab 适合 Notebook、数据探索、交互调试和需要终端的持续开发。
- Web IDE 适合通过浏览器使用 IDE 进行代码编辑和调试。
- 自定义单机批处理作业适合已经调试完成、可按固定命令一次性运行的训练、推理或数据处理脚本。
- PyTorch DDP 和 TensorFlow PS 用于明确需要对应框架的分布式作业；不熟悉分布式训练时，不应默认推荐。
- 不确定类型时：需要反复操作、Notebook 或可视化调试选 Jupyter；需要浏览器 IDE 选 Web IDE；只需运行确定命令并等待结果选自定义单机作业。

## 创建作业的关键配置
- 通常需要设置作业名称、CPU、内存、GPU 数量与型号、容器镜像、数据挂载、环境变量，以及命令或工作目录。
- 分布式作业的每个角色按自己的资源配置和副本数创建 Pod。计算整个作业的申请时，分别将各角色的单 Pod 申请乘以副本数，再相加。
- 创建页提供可配置的资源和镜像，账户配额及准入规则决定能否提交，队列和调度器决定实际分配。集群容量或当前估算余量不能替代活动账户的配额，也不能保证调度结果。
- 镜像的 CPU 架构必须与可调度节点匹配，例如 amd64 镜像不能直接用于只支持 arm64 的节点。
- 在不知道精确资源需求时，建议先用较小配置做短时验证，再根据实际使用调整；不应凭空承诺某种 GPU 当前可用。
- 批处理作业的启动命令应先在交互式环境中验证。命令中的路径必须与挂载路径一致。
- 自定义单机作业会运行用户填入的启动命令，支持多行 Shell 命令。例如代码挂载到 /workspace，工作目录填 /workspace，再填 python train.py。用 bash run.sh 时，Shell 读取脚本内容；直接执行 ./run.sh 时需要执行权限。启动命令为空时，平台保留镜像的 ENTRYPOINT 和 CMD；已填的工作目录仍会传给容器。
- 自定义单机有三种 Shell。bash（普通用户）的值为 /crater-start.sh，这是平台通过 ConfigMap 挂载的只读启动器，会切换到任务用户。bash（ROOT 用户）的值为 bash，sh（ROOT 用户）的值为 sh，两个都以容器内 root 执行。非空命令以 shell、-c、命令字符串的形式传入容器，任务命令不写入启动器文件。Jupyter Lab 使用平台配置启动交互服务，用户在 Notebook 或终端中运行自己的代码。
- 用户明确要求克隆作业时，使用已授权查询或当前作业上下文确定准确的来源作业 ID 和类型。用 navigate_to_page 指向对应的已注册作业创建页，提供 capabilityId、assistForm=true 和 cloneJobName。有修改要求时设置 cloneEdit=true，后续根据真实克隆表单准备补丁。Portal 会在对话中准备确认卡。告诉用户等待卡片，然后直接点「确认提交作业」，也可选择编辑配置或取消。无需另去创建页面提交，请勿称需在原作业详情或表单手动提交。创建结果以实际提交回执为依据，调度与运行状态另查。克隆复用配置，运行状态与容器临时文件不会被复制。

## 作业创建后
- 在“我的作业”中分别查看自定义作业和交互式作业，点击名称进入详情。
- 作业详情可展示基本信息、YAML、资源监控、交互式入口、Web Terminal、外部访问、日志与诊断等，具体入口取决于作业类型和平台配置。
- 停止作业会释放所占资源。停止或删除前应先确认需要的代码、模型和结果已保存到持久化挂载中。

## GPU 低利用率释放与作业锁定申请
- 平台可按管理员配置的规则检测并释放 GPU 利用率持续偏低的作业。具体检测窗口、阈值和释放时间取决于当前部署配置及通知。
- 刚创建作业后安装依赖、下载或准备环境时，GPU 可能暂时没有负载；用户确有保留 GPU 的需要时，可以通过作业的锁定申请入口填写所需时长和原因。
- “我的工单”（/portal/more/orders）的用途限于查看和管理这类作业锁定申请及审批记录；适用于申请保留 GPU 或跟进锁定审批的需求。
- 锁定是否生效、截止时间和审核结果以页面及平台记录为准。有效锁定期内暂缓适用的自动清理规则；申请本身不代表已批准或永久保留资源。

## 作业异常参考
- Failed、Freed、Completed 等状态本身不能单独确定根本原因，需要结合当前作业的事件、容器终止记录和相应时间段的日志。
- Evicted 表示 Pod 被驱逐。记录中的“The node was low on resource: ephemeral-storage”说明节点临时存储触及压力阈值。事件列出的某个容器用量及 request 并不是整个节点的磁盘占用，不能据此确定谁写满了磁盘。
- OOMKilled 表明发生内存相关终止；退出码 137 本身不足以确认 OOM，采样到的内存峰值较低也不足以排除短暂的内存峰值。
- 退出码 1 或 2 表示进程以非零状态结束，具体错误需结合日志；Normal Killing 事件本身不说明停止请求的来源。
- 当前节点资源不能直接还原历史故障时的情况。调度成功只说明该次曾满足调度条件，运行期间仍可能发生资源或节点问题。
- 克隆或重新提交会复用配置并重新申请调度，可能仍被分配到相同节点；重试结果取决于配置和实际调度条件。
- 持久化挂载用于保留数据，不消除所有节点存储压力。清理文件前需确认具体路径、占用和用途。

## 文件与持久化
- “文件管理”可访问用户空间、账户空间和公共空间；账户空间只在用户已加入并选择账户时出现。
- 公共空间和账户空间的上传、删除等写操作可能需要额外权限。
- 新建作业的“数据挂载”可选择有权访问的文件夹、数据集、模型或共享文件，并指定容器内路径。
- Jupyter、自定义单机和 PyTorch DDP 的新建表单默认在用户主目录挂载个人空间。当前挂载可能已修改，解释实际路径时以当前表单或作业详情为准。
- 工作目录是容器启动命令解析相对路径的起点，挂载目标是存储在容器内出现的路径。两者可以重合。Jupyter 的 Notebook 文件入口由平台启动命令指定，与容器工作目录分别配置。
- 容器自身文件系统中未挂载的修改通常不是持久化数据。代码、训练结果和数据应写入挂载目录，不要只留在容器内部。

## 数据集、模型与共享文件
- 数据集和模型指向平台管理的存储位置，可以从 ModelScope 或 HuggingFace 下载，也可以把已上传的文件夹登记为数据集或模型。数据集挂载能否写入取决于数据集的可编辑设置和挂载权限。
- 作业应优先挂载平台已有的数据集或模型，而不是在每个容器中重复下载。
- 共享文件用于把文件或目录分享给用户或账户，接收方按授权读写。数据集和模型在平台目录中提供元信息及复用入口。
- 公共模型或数据集可能被多个用户复用。复用已有资源通常不会再创建下载作业。
- 下载额度可限制同时等待/下载的任务数和滚动时间窗口内完成数。暂停会保留部分文件，恢复时尽可能断点续传。Ready 表示下载任务已完成；文件能否访问取决于实际存储状态和权限。

## 镜像
- “镜像列表”包含自己制作或导入的镜像、公开镜像和被分享的镜像，可按名称、描述或标签检索。
- 镜像制作支持 Python+CUDA 表单、基于现有镜像、Dockerfile 和 Envd 等方式。不需要高度自定义时，优先使用结构化表单或现有镜像。
- 本地已有镜像可先推送到 Harbor，再在“镜像列表”中导入；仅推送到 Harbor 不代表已登记为 Crater 可选镜像。
- 在 Jupyter 容器中临时安装的包会随容器停止而丢失。可使用镜像保存功能，但大镜像保存容易受网络影响，官方文档更推荐通过 Dockerfile 或低代码表单制作可复现镜像。
- 镜像构建详情中可查看构建日志以及对应的 Dockerfile 或 Envd 配置。

## 常用页面
- 平台概览：/portal/overview
- 自定义作业：/portal/jobs/custom
- 交互式作业：/portal/jobs/inter
- 新建 Jupyter 作业：/portal/jobs/new/jupyter-job
- 新建 Web IDE 作业：/portal/jobs/new/webide-job
- 新建单机批处理作业：/portal/jobs/new/single-job
- 作业模板：/portal/templates
- 镜像制作：/portal/env/registry
- 镜像列表：/portal/env/images
- 数据集：/portal/data/datasets
- 模型：/portal/data/models
- 共享文件：/portal/data/blocks
- 文件管理：/portal/files
- 我的工单（作业锁定申请及审批记录）：/portal/more/orders
- 个人设置：/portal/more/user

## 新用户推荐路径
1. 明确目标：交互调试、Notebook、浏览器 IDE，还是一次性运行脚本。
2. 准备持久化内容：将代码上传到用户空间，先搜索平台是否已有所需数据集或模型。
3. 准备环境：先选可用的公共/共享镜像；需长期重复使用的依赖应制作新镜像，不要每次在容器中重新安装。
4. 先小规模验证：用 Jupyter 或 Web IDE 确认路径、依赖、GPU 可见性和启动命令。
5. 提交正式作业：对已稳定的脚本使用批处理作业，在详情页查看状态、日志和监控，并将结果写入挂载目录。

## 官方文档
- 用户指南：https://raids-lab.github.io/crater/zh/docs/user/
- 交互式作业：https://raids-lab.github.io/crater/zh/docs/user/quick-start/interactive/
- 自定义作业：https://raids-lab.github.io/crater/zh/docs/user/quick-start/batchprocess/
- 作业模板：https://raids-lab.github.io/crater/zh/docs/user/quick-start/jobtemplate/
- 镜像制作：https://raids-lab.github.io/crater/zh/docs/user/image/imageCreate/
- 镜像列表：https://raids-lab.github.io/crater/zh/docs/user/image/imageList/
- 文件系统：https://raids-lab.github.io/crater/zh/docs/user/file/file/
- 数据集：https://raids-lab.github.io/crater/zh/docs/user/file/dataset/
- 模型：https://raids-lab.github.io/crater/zh/docs/user/file/model/
- 下载额度：https://raids-lab.github.io/crater/zh/docs/user/file/download-quota/`;
