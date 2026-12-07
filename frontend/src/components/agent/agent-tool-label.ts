import type { TFunction } from 'i18next'

import type { AgentToolStatus } from '@/services/api/agent'

const toolNameKeys: Record<string, string> = {
  list_jobs: 'craterAgent.toolName.listJobs',
  get_job_diagnostic_snapshot: 'craterAgent.toolName.jobDiagnostic',
  get_job_diagnostic_snapshots: 'craterAgent.toolName.jobDiagnostics',
  get_job_scheduling_diagnosis: 'craterAgent.toolName.schedulingDiagnosis',
  list_nodes: 'craterAgent.toolName.listNodes',
  get_node_capacity: 'craterAgent.toolName.nodeCapacity',
  get_cluster_capacity: 'craterAgent.toolName.clusterCapacity',
  get_gpu_utilization: 'craterAgent.toolName.gpuUtilization',
  get_job_resource_metrics: 'craterAgent.toolName.jobResourceMetrics',
  get_node_network_metrics: 'craterAgent.toolName.nodeNetworkMetrics',
  get_job_logs: 'craterAgent.toolName.jobLogs',
  get_account_queue: 'craterAgent.toolName.accountQueue',
  get_resource_quota: 'craterAgent.toolName.resourceQuota',
  get_node_health: 'craterAgent.toolName.nodeHealth',
  list_models: 'craterAgent.toolName.models',
  list_datasets: 'craterAgent.toolName.datasets',
  list_images: 'craterAgent.toolName.images',
  get_storage_quota: 'craterAgent.toolName.storageQuota',
  get_job_detail: 'craterAgent.toolName.jobDetail',
  find_job_by_pod: 'craterAgent.toolName.jobByPod',
  list_job_pods: 'craterAgent.toolName.jobPods',
  check_job_admission: 'craterAgent.toolName.jobAdmission',
  estimate_job_cost: 'craterAgent.toolName.jobCost',
  list_job_templates: 'craterAgent.toolName.jobTemplates',
  get_job_template: 'craterAgent.toolName.jobTemplate',
  get_model_detail: 'craterAgent.toolName.modelDetail',
  get_dataset_detail: 'craterAgent.toolName.datasetDetail',
  get_image_detail: 'craterAgent.toolName.imageDetail',
  list_download_tasks: 'craterAgent.toolName.downloadTasks',
  list_storage_files: 'craterAgent.toolName.storageFiles',
  get_file_metadata: 'craterAgent.toolName.fileMetadata',
  get_current_account: 'craterAgent.toolName.currentAccount',
  list_my_accounts: 'craterAgent.toolName.myAccounts',
  list_admin_users: 'craterAgent.toolName.adminUsers',
  list_admin_accounts: 'craterAgent.toolName.adminAccounts',
  get_account_resource_usage: 'craterAgent.toolName.accountUsage',
  get_billing_summary: 'craterAgent.toolName.billingSummary',
  get_resource_prices: 'craterAgent.toolName.resourcePrices',
  get_billing_history: 'craterAgent.toolName.billingHistory',
  get_platform_info: 'craterAgent.toolName.platformInfo',
  list_approval_orders: 'craterAgent.toolName.approvalOrders',
  get_approval_order: 'craterAgent.toolName.approvalOrder',
  get_platform_policies: 'craterAgent.toolName.platformPolicies',
  list_tensorboards: 'craterAgent.toolName.tensorboards',
  get_tensorboard_source_config: 'craterAgent.toolName.tensorboardSource',
  navigate_to_page: 'craterAgent.toolName.navigate',
  prepare_job_clone: 'craterAgent.clone.title',
  navigate_to_job_detail: 'craterAgent.toolName.navigateJobDetail',
  propose_form_patch: 'craterAgent.toolName.formPatch',
}

export function toolDisplayName(toolName: string, t: TFunction) {
  const key = Object.prototype.hasOwnProperty.call(toolNameKeys, toolName)
    ? toolNameKeys[toolName]
    : undefined
  return t(key ?? 'craterAgent.toolName.unknown')
}

export function toolStatusLabel(status: AgentToolStatus, t: TFunction, reused = false) {
  const label = t(`craterAgent.toolStatus.${status}`)
  return reused ? `${t('craterAgent.toolStatus.reused')} · ${label}` : label
}
