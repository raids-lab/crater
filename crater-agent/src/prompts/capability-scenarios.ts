type Localized = readonly [string, string, string, string];

interface Scenario {
  id: string;
  requires: readonly string[];
  routes?: readonly string[];
  title: Localized;
  description: Localized;
  example: Localized;
}

export const capabilityScenarios = [
  {
    id: "jobs",
    routes: ["/portal/jobs", "/admin/jobs"],
    requires: ["list_jobs", "get_job_diagnostic_snapshot"],
    title: [
      "作业与故障诊断",
      "Jobs and troubleshooting",
      "ジョブと障害診断",
      "작업 및 장애 진단",
    ],
    description: [
      "查询有权访问的作业、运行进度和失败原因。",
      "Find authorized jobs and investigate their status and failures.",
      "権限のあるジョブの状態や障害を調査します。",
      "권한이 있는 작업의 상태와 실패 원인을 확인합니다.",
    ],
    example: [
      "最近有哪些失败作业？帮我诊断最新一条。",
      "Which jobs failed recently? Diagnose the most recent failure.",
      "最近失敗したジョブのうち、最新の障害を診断してください。",
      "최근에 실패한 작업 중 가장 최근 작업을 진단해 주세요.",
    ],
  },
  {
    id: "scheduling",
    routes: ["/portal/overview", "/admin/cluster", "/portal/account"],
    requires: [
      "get_account_queue",
      "get_resource_quota",
      "check_job_admission",
      "get_cluster_capacity",
    ],
    title: [
      "排队、配额与准入",
      "Queues, quotas, and admission",
      "キュー、クォータ、事前チェック",
      "대기열, 할당량 및 승인",
    ],
    description: [
      "解读队列、配额和集群容量，检查拟提交作业的部分准入条件。",
      "Interpret queues, quotas and capacity, and precheck supported admission rules for a proposed job.",
      "キュー、クォータ、容量を確認し、ジョブの事前条件を調べます。",
      "대기열, 할당량, 용량을 확인하고 작업의 승인 조건을 사전 점검합니다.",
    ],
    example: [
      "我的作业在排队，帮我区分配额限制和集群容量不足。",
      "Help distinguish quota limits from capacity constraints for my queued jobs.",
      "待機中のジョブがクォータと容量のどちらに制約されているか調べてください。",
      "대기 중인 작업이 할당량 또는 클러스터 용량 때문에 지연되는지 확인해 주세요.",
    ],
  },
  {
    id: "downloads",
    routes: [
      "/portal/data/models/downloads",
      "/portal/data/datasets/downloads",
    ],
    requires: ["list_download_tasks"],
    title: ["下载任务", "Downloads", "ダウンロード", "다운로드"],
    description: [
      "查看权限范围内的模型和数据集下载状态与进度。",
      "Check the status and progress of authorized model or dataset downloads.",
      "権限のあるモデルとデータセットのダウンロード状況を確認します。",
      "권한이 있는 모델과 데이터셋의 다운로드 진행 상태를 확인합니다.",
    ],
    example: [
      "我请求的模型或数据集还有哪些没有下载完？",
      "Which model or dataset downloads I requested are still incomplete?",
      "リクエストしたモデルやデータセットのうち、ダウンロードが完了していないものはどれですか。",
      "제가 요청한 모델이나 데이터셋 중 다운로드가 완료되지 않은 것은 무엇인가요?",
    ],
  },
  {
    id: "platform",
    routes: ["/portal/more/version", "/admin/more/version"],
    requires: ["get_platform_info"],
    title: [
      "平台版本与功能",
      "Platform version and features",
      "プラットフォームのバージョンと機能",
      "플랫폼 버전 및 기능",
    ],
    description: [
      "核对运行版本和可查询的功能开关，并结合平台文档解释使用方法。",
      "Check the running version and exposed feature flags, and explain workflows using the platform guide.",
      "稼働中のバージョンと機能の状態を確認し、ガイドに沿って操作を説明します。",
      "실행 버전과 기능 상태를 확인하고 플랫폼 가이드에 따라 사용법을 설명합니다.",
    ],
    example: [
      "当前 Crater 是什么版本，开了哪些功能？",
      "What Crater version is running, and which known features are enabled?",
      "稼働中の Crater のバージョンと有効な機能を教えてください。",
      "현재 Crater 버전과 활성화된 기능을 알려 주세요.",
    ],
  },
  {
    id: "workloads",
    routes: ["/portal/jobs/detail", "/admin/jobs"],
    requires: [
      "get_job_detail",
      "find_job_by_pod",
      "list_job_pods",
      "get_job_logs",
      "get_job_resource_metrics",
    ],
    title: [
      "作业运行证据",
      "Workload evidence",
      "ジョブの稼働情報",
      "작업 실행 근거",
    ],
    description: [
      "用 Pod 名定位作业，并结合配置、事件、脱敏日志片段和监控指标排查。",
      "Identify a job by Pod name and correlate configuration, events, redacted logs, and metrics.",
      "Pod 名でジョブを特定し、設定、イベント、マスク済みログとメトリクスを照合します。",
      "Pod 이름으로 작업을 찾고 설정, 이벤트, 마스킹된 로그, 지표를 함께 확인합니다.",
    ],
    example: [
      "结合最近失败作业的配置、事件和容器状态分析原因。",
      "Correlate configuration, events, and container state for the latest failed job.",
      "最新の失敗ジョブの設定、イベント、コンテナの状態を確認してください。",
      "가장 최근 실패한 작업의 설정, 이벤트, 컨테이너 상태를 분석해 주세요.",
    ],
  },
  {
    id: "cluster",
    routes: ["/admin/cluster", "/portal/overview"],
    requires: ["get_cluster_capacity", "get_node_capacity"],
    title: [
      "集群资源",
      "Cluster resources",
      "クラスタリソース",
      "클러스터 리소스",
    ],
    description: [
      "查询集群和节点的容量、可分配量与资源申请。",
      "Check cluster and node capacity, allocatable resources, and requests.",
      "クラスタとノードの容量、割り当て可能量、要求量を確認します。",
      "클러스터와 노드의 용량, 할당 가능량, 요청량을 확인합니다.",
    ],
    example: [
      "集群目前共有多少 CPU 和 GPU？",
      "How much CPU and GPU capacity does the cluster report?",
      "クラスタの CPU と GPU の容量を教えてください。",
      "클러스터에 보고된 CPU와 GPU 용량을 알려 주세요.",
    ],
  },
  {
    id: "accelerators",
    routes: ["/portal/monitor", "/admin/monitor", "/admin/gpu-analysis"],
    requires: ["get_gpu_utilization", "get_node_health"],
    title: [
      "GPU 与节点健康",
      "GPU and node health",
      "GPU とノードの状態",
      "GPU 및 노드 상태",
    ],
    description: [
      "查询真实 GPU 采样值与节点状态，定位可能的低利用率。",
      "Use sampled GPU metrics and node conditions to investigate low utilization.",
      "GPU の測定値とノードの状態で利用率低下を調べます。",
      "GPU 샘플과 노드 상태로 낮은 사용률을 조사합니다.",
    ],
    example: [
      "找几台 GPU 节点，检查利用率低的原因。",
      "Check a few GPU nodes for evidence of low utilization.",
      "GPU ノードを数台選び、利用率が低い理由を調べてください。",
      "GPU 노드 몇 개에서 사용률이 낮은 원인을 확인해 주세요.",
    ],
  },
  {
    id: "tensorboard",
    routes: ["/portal/jobs/tensorboard", "/portal/jobs/new/tensorboard"],
    requires: [
      "list_tensorboards",
      "get_tensorboard_source_config",
      "navigate_to_page",
    ],
    title: [
      "训练曲线与 TensorBoard",
      "Training curves and TensorBoard",
      "学習曲線と TensorBoard",
      "학습 곡선과 TensorBoard",
    ],
    description: [
      "查询来源作业的日志目录和面板状态，协助填写 TensorBoard 创建表单。",
      "Check source job log directories and panel readiness, and prepare the TensorBoard form.",
      "ジョブのログディレクトリとパネル状態を確認し、TensorBoard の作成を支援します。",
      "작업 로그 경로와 패널 상태를 확인하고 TensorBoard 생성을 준비합니다.",
    ],
    example: [
      "我想用一个 TensorBoard 面板比较两个训练作业。",
      "Help me compare two training jobs in one TensorBoard panel.",
      "2 つの学習ジョブを 1 つの TensorBoard で比較したいです。",
      "TensorBoard 패널 하나에서 두 학습 작업을 비교하고 싶어요.",
    ],
  },
  {
    id: "platformPolicies",
    requires: ["get_platform_policies"],
    title: [
      "平台清理与使用规则",
      "Cleanup and usage policies",
      "クリーンアップと利用ルール",
      "정리 및 사용 규칙",
    ],
    description: [
      "查询当前部署中的作业回收规则、锁定状态及服务时限。",
      "Inspect effective job cleanup rules, job locks, and service time limits.",
      "現在のジョブのクリーンアップ条件、ロック、サービス期限を確認します。",
      "적용 중인 작업 정리 규칙, 잠금, 서비스 시간 제한을 확인합니다.",
    ],
    example: [
      "我的作业为什么被释放？清理后日志还在吗？",
      "Why was my job released, and which logs might still be available?",
      "ジョブが解放された理由と、残っているログを確認したいです。",
      "작업이 해제된 이유와 기존 로그를 확인해 주세요.",
    ],
  },
  {
    id: "training",
    routes: ["/portal/data", "/portal/env", "/admin/env", "/portal/templates"],
    requires: [
      "list_job_templates",
      "list_models",
      "list_datasets",
      "list_images",
    ],
    title: [
      "训练资源与模板",
      "Training assets and templates",
      "学習リソースとテンプレート",
      "학습 리소스 및 템플릿",
    ],
    description: [
      "查询有权访问的模型、数据集、镜像和模板，并建议训练环境。",
      "Find authorized models, datasets, images, and templates for a training setup.",
      "利用可能なモデル、データセット、イメージ、テンプレートを探します。",
      "학습에 사용할 수 있는 모델, 데이터셋, 이미지, 템플릿을 찾습니다.",
    ],
    example: [
      "找一个适合 PyTorch 训练的模板和镜像，推荐起步配置。",
      "Find a PyTorch training template and image, and suggest a starting configuration.",
      "PyTorch 学習用のテンプレートとイメージを探し、初期設定を提案してください。",
      "PyTorch 학습용 템플릿과 이미지를 찾아 시작 설정을 추천해 주세요.",
    ],
  },
  {
    id: "storage",
    routes: ["/portal/files", "/admin/files", "/admin/storage"],
    requires: ["get_storage_quota"],
    title: [
      "存储用量和配额",
      "Storage usage and quota",
      "ストレージ使用量とクォータ",
      "스토리지 사용량 및 할당량",
    ],
    description: [
      "查看授权存储范围的使用量与配额。",
      "Check the usage and quota of authorized storage scopes.",
      "許可されたストレージの使用量とクォータを確認します。",
      "권한이 있는 스토리지의 사용량과 할당량을 확인합니다.",
    ],
    example: [
      "我的个人存储用了多少？还有多少配额？",
      "How much personal storage have I used, and what quota remains?",
      "個人ストレージの使用量と残りのクォータを教えてください。",
      "개인 스토리지의 사용량과 남은 할당량을 알려 주세요.",
    ],
  },
  {
    id: "files",
    routes: ["/portal/files", "/admin/files", "/admin/storage"],
    requires: ["list_storage_files", "get_file_metadata"],
    title: [
      "文件元数据",
      "File metadata",
      "ファイルのメタデータ",
      "파일 메타데이터",
    ],
    description: [
      "在有权访问的目录内查看名称、文件大小和修改时间。",
      "Browse names, sizes, and modification times in authorized directories.",
      "権限のあるディレクトリ内の名前、サイズ、更新日時を確認します。",
      "권한이 있는 디렉터리의 이름, 크기, 수정 시간을 확인합니다.",
    ],
    example: [
      "列出我个人存储根目录的文件和目录。",
      "List the files and directories at the root of my personal storage.",
      "個人ストレージのルートにあるファイルとディレクトリを一覧にしてください。",
      "개인 스토리지 최상위 경로의 파일과 디렉터리를 나열해 주세요.",
    ],
  },
  {
    id: "accounts",
    routes: ["/portal/account", "/portal/users"],
    requires: ["list_my_accounts"],
    title: ["我的账户", "My accounts", "自分のアカウント", "내 계정"],
    description: [
      "查看自己有权使用的 Crater 账户与当前活动账户。",
      "Find the Crater accounts you can use and identify the active account.",
      "利用できるアカウントと現在のアカウントを確認します。",
      "사용할 수 있는 Crater 계정과 현재 활성 계정을 확인합니다.",
    ],
    example: [
      "我可以使用哪些账户，当前在哪个账户？",
      "Which accounts can I use, and which one is active?",
      "利用できるアカウントと現在選択中のアカウントを教えてください。",
      "사용 가능한 계정과 현재 활성 계정을 알려 주세요.",
    ],
  },
  {
    id: "billing",
    routes: ["/portal/overview"],
    requires: [
      "get_billing_summary",
      "get_resource_prices",
      "get_billing_history",
      "estimate_job_cost",
    ],
    title: [
      "积分和作业费用",
      "Points and job costs",
      "ポイントとジョブ費用",
      "포인트 및 작업 비용",
    ],
    description: [
      "查询自己的余额、已结算作业和平台单价，并按平台规则估算费用。",
      "Check your balances, settled job costs, and prices, and estimate a job cost.",
      "残高、精算されたジョブ費用、単価を確認し、費用を見積もります。",
      "잔액, 정산된 작업 비용, 단가를 확인하고 비용을 추정합니다.",
    ],
    example: [
      "查询我的余额，估算用 4 核 CPU 和 16 GiB 内存运行两小时的费用。",
      "Check my balance and estimate two hours using 4 CPU cores and 16 GiB of memory.",
      "残高と、CPU 4 コア、メモリ 16 GiB で 2 時間実行する費用を教えてください。",
      "잔액과 CPU 4코어, 메모리 16 GiB로 2시간 실행하는 비용을 알려 주세요.",
    ],
  },
  {
    id: "accountStats",
    routes: ["/portal/account/statistics", "/admin/statistics"],
    requires: ["get_account_resource_usage"],
    title: [
      "账户资源统计",
      "Account resource statistics",
      "アカウントのリソース統計",
      "계정 리소스 통계",
    ],
    description: [
      "在有管理权限的当前账户查询历史资源用量与采集覆盖范围。",
      "Read historical usage and coverage for the active account you administer.",
      "管理権限のある現在のアカウントで過去の使用量と集計範囲を確認します。",
      "관리 권한이 있는 현재 계정의 과거 사용량과 집계 범위를 확인합니다.",
    ],
    example: [
      "当前账户最近七个完整 UTC 日用了多少资源？",
      "How much did this account use over the last seven complete UTC days?",
      "現在のアカウントの直近 7 完全 UTC 日のリソース使用量を教えてください。",
      "현재 계정의 최근 7개 전체 UTC 날짜 리소스 사용량을 알려 주세요.",
    ],
  },
  {
    id: "approvals",
    routes: ["/portal/more/orders", "/admin/more/orders"],
    requires: ["list_approval_orders", "get_approval_order"],
    title: ["审批工单", "Approval orders", "承認申請", "승인 요청"],
    description: [
      "查询当前身份可访问的工单、审批状态及关联资源。",
      "Check approval orders, review status, and related resources within your current permissions.",
      "権限のある承認申請、審査状況、関連リソースを確認します。",
      "현재 권한으로 조회 가능한 승인 요청, 심사 상태, 연결 리소스를 확인합니다.",
    ],
    example: [
      "有哪些工单正在等待审批？",
      "Which approval orders are pending review?",
      "審査待ちの申請はどれですか。",
      "심사를 기다리는 승인 요청을 알려 주세요.",
    ],
  },
  {
    id: "admin",
    routes: ["/admin/users", "/admin/accounts"],
    requires: ["list_admin_users", "list_admin_accounts"],
    title: [
      "平台管理查询",
      "Platform administration",
      "プラットフォーム管理",
      "플랫폼 관리",
    ],
    description: [
      "按平台管理员权限查询用户、账户及其基本信息。",
      "Find platform users and accounts with administrator access.",
      "プラットフォーム管理権限でユーザーとアカウントを検索します。",
      "플랫폼 관리자 권한으로 사용자와 계정을 조회합니다.",
    ],
    example: [
      "列出最近添加的平台账户。",
      "List the platform accounts added most recently.",
      "最近追加されたプラットフォームアカウントを一覧にしてください。",
      "최근에 추가된 플랫폼 계정을 나열해 주세요.",
    ],
  },
  {
    id: "forms",
    requires: ["propose_form_patch"],
    title: [
      "当前表单配置",
      "Current form assistance",
      "現在のフォームの入力補助",
      "현재 양식 설정 지원",
    ],
    description: [
      "为当前支持的表单提出待确认的字段建议。",
      "Suggest changes to the supported open form for your confirmation.",
      "対応中のフォームに確認して適用できる入力値を提案します。",
      "현재 지원되는 양식의 필드 변경을 제안하고 확인을 요청합니다.",
    ],
    example: [
      "看看当前表单，给我一份可以审阅的起步配置。",
      "Suggest a starting configuration for this form that I can review.",
      "このフォームで確認できる初期設定を提案してください。",
      "검토할 수 있는 이 양식의 시작 설정을 제안해 주세요.",
    ],
  },
  {
    id: "guide",
    requires: [],
    title: ["操作指引", "Platform guidance", "操作ガイド", "플랫폼 사용 안내"],
    description: [
      "根据平台文档解释作业类型、镜像和数据挂载流程。",
      "Explain job types, images, and data mounts using existing platform documentation.",
      "プラットフォームの文書に沿ってジョブ、イメージ、データのマウントを説明します。",
      "플랫폼 문서를 바탕으로 작업 유형, 이미지, 데이터 마운트 절차를 설명합니다.",
    ],
    example: [
      "交互式作业和批处理作业适合哪些场景？",
      "When should I use an interactive job versus a batch job?",
      "対話型ジョブとバッチジョブはどのように使い分けますか。",
      "대화형 작업과 배치 작업은 각각 언제 쓰면 되나요?",
    ],
  },
] as const satisfies readonly Scenario[];

export function listCapabilityScenarios(
  activeTools: Iterable<string>,
  locale: string,
  pageRoute?: string,
) {
  const enabled = new Set(activeTools);
  const language = locale.toLowerCase().split(/[-_]/)[0];
  const index =
    language === "en" ? 1 : language === "ja" ? 2 : language === "ko" ? 3 : 0;
  const available = capabilityScenarios.filter((scenario) =>
    scenario.requires.every((name) => enabled.has(name)),
  );
  if (pageRoute) {
    const path = pageRoute.replace(/\/+$/, "");
    const relevance = ({ id, routes = [] }: Scenario) =>
      // A form scenario is available only when the runtime registered its form tool.
      id === "forms"
        ? pageRoute.length + 1
        : Math.max(
            0,
            ...routes.map((route) =>
              path === route || path.startsWith(`${route}/`) ? route.length : 0,
            ),
          );
    available.sort((left, right) => relevance(right) - relevance(left));
  }
  return available.map(({ id, title, description, example }) => ({
    id,
    title: title[index],
    description: description[index],
    example: example[index],
  }));
}
