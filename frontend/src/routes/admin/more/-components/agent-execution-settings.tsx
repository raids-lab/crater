import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

import {
  type AgentExecutionPolicy,
  apiAdminGetAgentExecutionPolicy,
  apiAdminUpdateAgentExecutionPolicy,
} from '@/services/api/system-config'
import { markApiErrorHandled } from '@/services/client'

const policyKey = ['admin', 'system-config', 'agent-execution'] as const
const fields = {
  maxSteps: [2, 30],
  maxToolCalls: [1, 60],
  maxRepeatedToolCalls: [1, 3],
  maxConcurrentToolCalls: [1, 8],
  totalTimeoutSeconds: [60, 240],
  stepTimeoutSeconds: [5, 120],
  summaryReserveSeconds: [10, 90],
} as const satisfies Record<keyof AgentExecutionPolicy, readonly [number, number]>

const names = Object.keys(fields) as (keyof AgentExecutionPolicy)[]

export function AgentExecutionSettings() {
  const { t } = useTranslation()
  const client = useQueryClient()
  const [draft, setDraft] = useState<Partial<Record<keyof AgentExecutionPolicy, string>>>()
  const query = useQuery({
    queryKey: policyKey,
    queryFn: () => apiAdminGetAgentExecutionPolicy().then((result) => result.data),
  })
  const mutation = useMutation({
    mutationFn: apiAdminUpdateAgentExecutionPolicy,
    onSuccess: (result) => {
      client.setQueryData(policyKey, result.data)
      setDraft(undefined)
      toast.success(t('systemConfig.agentExecution.saved'))
    },
    onError: (error) => {
      markApiErrorHandled(error)
      toast.error(t('systemConfig.agentExecution.saveError'))
    },
  })

  const current = query.data?.policy
  const policy = Object.fromEntries(
    names.map((name) => [name, Number(draft?.[name] ?? current?.[name])])
  ) as unknown as AgentExecutionPolicy
  const fieldsValid = names.every((name) => {
    const [minimum, maximum] = fields[name]
    return Number.isInteger(policy[name]) && policy[name] >= minimum && policy[name] <= maximum
  })
  const valid =
    fieldsValid &&
    policy.maxConcurrentToolCalls <= policy.maxToolCalls &&
    policy.maxRepeatedToolCalls <= policy.maxToolCalls &&
    policy.stepTimeoutSeconds <= policy.totalTimeoutSeconds &&
    policy.summaryReserveSeconds <= policy.totalTimeoutSeconds - 20
  const changed = !!current && names.some((name) => policy[name] !== current[name])

  return (
    <Card>
      <form
        onSubmit={(event) => {
          event.preventDefault()
          if (valid && changed && !mutation.isPending) mutation.mutate(policy)
        }}
      >
        <CardHeader>
          <CardTitle>{t('systemConfig.agentExecution.title')}</CardTitle>
          <CardDescription>{t('systemConfig.agentExecution.description')}</CardDescription>
        </CardHeader>
        <CardContent className="mt-4">
          {query.isPending && <p role="status">{t('systemConfig.agentExecution.loading')}</p>}
          {query.isError && (
            <div className="flex items-center gap-3">
              <p role="alert">{t('systemConfig.agentExecution.loadError')}</p>
              <Button type="button" variant="outline" onClick={() => void query.refetch()}>
                {t('systemConfig.agentExecution.retry')}
              </Button>
            </div>
          )}
          {current && (
            <div className="space-y-4">
              <div className="grid gap-4 sm:grid-cols-2">
                {names.map((name) => {
                  const [minimum, maximum] = fields[name]
                  return (
                    <div key={name} className="space-y-1">
                      <Label htmlFor={`agent-execution-${name}`}>
                        {t(`systemConfig.agentExecution.${name}`)}
                      </Label>
                      <Input
                        id={`agent-execution-${name}`}
                        type="number"
                        min={minimum}
                        max={maximum}
                        step={1}
                        required
                        value={draft?.[name] ?? current[name]}
                        disabled={mutation.isPending || query.isError}
                        onChange={(event) => setDraft({ ...draft, [name]: event.target.value })}
                      />
                      <p className="text-muted-foreground text-xs">
                        {t('systemConfig.agentExecution.range', {
                          min: minimum,
                          max: maximum,
                          default: query.data?.defaults[name],
                        })}
                      </p>
                    </div>
                  )
                })}
              </div>
              {!valid && (
                <p role="alert" className="text-destructive text-sm">
                  {t(
                    `systemConfig.agentExecution.${fieldsValid ? 'combinationError' : 'fieldError'}`
                  )}
                </p>
              )}
            </div>
          )}
        </CardContent>
        {query.data && !query.isError && (
          <CardFooter className="mt-4 justify-end gap-3 border-t pt-4">
            <Button
              type="button"
              variant="outline"
              disabled={mutation.isPending}
              onClick={() => {
                const defaults = query.data.defaults
                setDraft(Object.fromEntries(names.map((name) => [name, String(defaults[name])])))
              }}
            >
              {t('systemConfig.agentExecution.defaults')}
            </Button>
            <Button type="submit" disabled={!valid || !changed || mutation.isPending}>
              {t(
                mutation.isPending
                  ? 'systemConfig.agentExecution.saving'
                  : 'systemConfig.agentExecution.save'
              )}
            </Button>
          </CardFooter>
        )}
      </form>
    </Card>
  )
}
