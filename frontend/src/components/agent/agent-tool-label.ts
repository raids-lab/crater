import type { TFunction } from 'i18next'

const toolNameKeys: Record<string, string> = {
  list_jobs: 'craterAgent.toolName.listJobs',
  get_job_diagnostic_snapshot: 'craterAgent.toolName.jobDiagnostic',
  get_job_diagnostic_snapshots: 'craterAgent.toolName.jobDiagnostics',
  get_job_scheduling_diagnosis: 'craterAgent.toolName.schedulingDiagnosis',
  list_nodes: 'craterAgent.toolName.listNodes',
  get_node_capacity: 'craterAgent.toolName.nodeCapacity',
  get_cluster_capacity: 'craterAgent.toolName.clusterCapacity',
  navigate_to_page: 'craterAgent.toolName.navigate',
  navigate_to_job_detail: 'craterAgent.toolName.navigateJobDetail',
  propose_form_patch: 'craterAgent.toolName.formPatch',
}

export function toolDisplayName(toolName: string, t: TFunction) {
  const key = toolNameKeys[toolName]
  return key ? t(key) : toolName
}
