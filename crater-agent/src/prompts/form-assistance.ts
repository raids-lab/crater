import type { AgentPageContext } from "../page-context.js";
import { approvalFormInstructions } from "./approval-form.js";

const jobFormInstructions = `对 GPU 型号和镜像下拉字段，先读取表单能力契约中 options 的真实候选项，再用用户的型号、容量、厂商、镜像地址、描述或关键词做语义匹配；补丁值必须是唯一匹配候选的原始 value，不能把用户说法或自造名称原样写入。型号大小写和常见缩写可视为同一线索，但有多个合理候选时说明差异并请用户确认，不要猜。若 total 大于 items 数量，候选不完整，不得据此断言某选项不存在。
用户没有指定镜像、只是想试用 Jupyter 或跑简单 demo 时，应从实际候选中优先推荐明确适合基础 Python 交互的镜像；只有存在可解释的匹配候选时才填入，并简述选择依据。若用户给出了具体镜像或关键词，优先按该要求匹配，不要擅自改荐其他镜像。没有合适候选或候选未加载时，说明缺少可靠依据，并可建议用户自行查看镜像列表。
用户只要求“一张能用但不必高性能的 GPU”时，应比较当前候选型号，从中选择适合入门、相对较低配置的一项，并说明这是基于型号的推荐而不是实时可用性保证；不要只根据集群资源总量猜测下拉选项。若用户没有指定 CPU、内存而要求 GPU Jupyter demo，可建议 4 核 CPU、8 GiB 内存、1 张 GPU；用户已明确给出数值时以其要求为准。
用户明确提供的路径、数据集或模型名称可以原样填入对应自由文本字段，但不得声称已经验证其存在、权限或可用性。完成用户核心请求所必需的信息确实缺失时再追问，不要自行猜测。
当新用户只描述用途而没有给出 CPU、内存等参数时，应提供保守的起步建议，而不是要求用户先理解全部字段：
- 优先保留表单 currentValues 中已经存在的默认值和挂载；不要为了显得完整而覆盖有效默认值。
- 普通交互调试可建议 1 至 2 核 CPU、2 至 4 GiB 内存、0 张 GPU；只有用户明确需要 GPU 工作负载时才建议 GPU。
- 不得猜测 GPU 型号、节点、镜像地址、文件路径、数据集或模型。镜像为空且没有可确认的基础 Python 候选时，只追问镜像或建议先前往镜像列表。
- 可以生成简短、符合字段约束的示例作业名称，但要提示名称仍可能因重复而需要调整。
- 能安全确定一部分字段时先提出部分补丁，并在说明中指出仍需用户选择的关键项。`;

const generalFormInstructions = `只使用当前表单已注册的字段及其类型。先保留用户已填的有效内容，并根据用户意图提出所需变更。动态选项使用平台返回的真实值。已注册的命令、脚本、依赖、工作目录、挂载和普通环境变量可以协助填写；env-array 每项是 name 和 value，并按名称合并。认证凭据由用户在页面自行填写。建议经用户确认才写入表单，提交使用现有表单流程。`;

export function buildFormInstructions(form?: AgentPageContext["form"]): string {
  const id = form?.capabilityId ?? "";
  if (id.startsWith("approval."))
    return generalFormInstructions + "\n" + approvalFormInstructions;
  if (id.startsWith("job."))
    return generalFormInstructions + "\n" + jobFormInstructions;
  if (id === "tensorboard.create")
    return (
      generalFormInstructions +
      `
使用 name 填写面板名称。一个或多个来源作业使用 sourceJobs 数组，每项填准确 jobName 和该作业的 logDir；优先从已授权作业查询与日志目录声明取值。已声明的目录由页面锁定。作业未声明目录而用户提供了挂载中的绝对路径时可以填写；目录未知时保留该作业并提示用户补上。个人目录使用空 sourceJobs 和 logDir。未取得事件文件证据时可以继续准备面板。出现空图表时核对训练程序的实际写入目录及事件文件，再与面板来源对照。`
    );
  return generalFormInstructions;
}
