import type {
  AgentActionContext,
  AgentFormRuntime,
  AgentPageContext,
  AgentResourceContext,
} from './agent-context'

export function buildPageContext(
  actionContext: AgentActionContext | undefined,
  runtime: AgentFormRuntime | undefined,
  resourceContext: AgentResourceContext | undefined,
  pathname: string
): AgentPageContext | undefined {
  const currentRuntime =
    runtime && normalizedRoute(runtime.capability.route) === normalizedRoute(pathname)
      ? runtime
      : undefined
  const currentAction =
    actionContext && normalizedRoute(actionContext.route) === normalizedRoute(pathname)
      ? actionContext
      : undefined
  const currentPageResource =
    resourceContext && normalizedRoute(resourceContext.route) === normalizedRoute(pathname)
      ? resourceContext
      : undefined
  const currentActionResource =
    currentAction?.resource &&
    normalizedRoute(currentAction.resource.route) === normalizedRoute(pathname)
      ? currentAction.resource
      : undefined
  const currentResource = currentPageResource ?? currentActionResource
  if (!currentAction && !currentRuntime && !currentResource) return undefined

  const effectiveAction: AgentActionContext = currentAction ?? {
    action: currentResource ? 'diagnose-job' : 'assist-form',
    title: currentResource ? 'Job diagnosis' : currentRuntime!.capability.title,
    prompt: currentResource
      ? 'Diagnose the current Crater job using available read-only evidence.'
      : 'Assist with the currently open Crater form.',
    route: currentResource ? currentResource.route : currentRuntime!.capability.route,
    capabilityId: currentResource ? undefined : currentRuntime!.capability.id,
  }
  const compatibleRuntime =
    currentRuntime &&
    (!effectiveAction.capabilityId || currentRuntime.capability.id === effectiveAction.capabilityId)
      ? currentRuntime
      : undefined
  const currentValues = compatibleRuntime?.snapshot() ?? {}
  return {
    route: effectiveAction.route,
    action: effectiveAction.action,
    title: effectiveAction.title,
    prompt: effectiveAction.prompt,
    form: compatibleRuntime
      ? {
          capabilityId: compatibleRuntime.capability.id,
          instanceId: compatibleRuntime.instanceId,
          schemaVersion: compatibleRuntime.capability.schemaVersion,
          title: compatibleRuntime.capability.title,
          fields: compatibleRuntime.fields,
          currentValues,
          defaultValuePaths: compatibleRuntime.defaultValuePaths?.(currentValues),
          options: compatibleRuntime.options(),
          feedback: compatibleRuntime.feedback?.(),
        }
      : undefined,
    resource:
      effectiveAction.action === 'diagnose-job' && currentResource
        ? {
            kind: currentResource.kind,
            jobName: currentResource.jobName,
            status: currentResource.status,
            jobType: currentResource.jobType,
          }
        : undefined,
  }
}

export function normalizedRoute(route: string) {
  return route.length > 1 ? route.replace(/\/+$/, '') : route
}

export function matchesAgentForm(
  runtime: AgentFormRuntime | undefined,
  pathname: string,
  path: string,
  capabilityId: string
): runtime is AgentFormRuntime {
  return (
    runtime?.capability.id === capabilityId &&
    normalizedRoute(runtime.capability.route) === normalizedRoute(path) &&
    normalizedRoute(pathname) === normalizedRoute(path)
  )
}
