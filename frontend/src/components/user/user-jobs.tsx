/**
 * User Jobs Overview Component
 *
 * This component displays a list of jobs for a specific user.
 * It is designed to be used in the user detail view where we don't need
 * to show the user column (since we're already viewing a specific user's jobs)
 * and in the user view, we don't show the name column.
 */
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ColumnDef } from '@tanstack/react-table'
import { Trash2Icon } from 'lucide-react'
import { useCallback, useMemo } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { jobColumns } from '@/components/job/job-columns'
import { JobActionsMenu } from '@/components/job/overview/job-actions-menu'
import { getRemoteJobToolbarConfig } from '@/components/job/statuses'
import { RemoteDataTable } from '@/components/query-table/remote'
import { buildFacetQueryKey, buildRemoteQueryKey } from '@/components/query-table/remote-state'

import {
  IJobInfo,
  apiAdminGetUserJobFacets,
  apiAdminGetUserJobList,
  apiGetUserJobFacets,
  apiGetUserJobs,
  apiJobDeleteForAdmin,
} from '@/services/api/vcjob'

import useIsAdmin from '@/hooks/use-admin'
import useJobTableState from '@/hooks/use-job-table-state'

// Define the props for the component
interface UserJobsOverviewProps {
  /**
   * The username for which to display jobs
   */
  username: string
}

export function UserJobsOverview({ username }: UserJobsOverviewProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const isAdmin = useIsAdmin()
  const resourceKey = `user-jobs-${username}-${isAdmin}`
  const tableState = useJobTableState(`user_jobs_overview_${username}_${isAdmin}`, {
    sorting: [{ id: 'createdAt', desc: true }],
    columnFilters: [{ id: 'days', value: ['30'] }],
  })

  // Fetch user jobs data
  const userJobsQuery = useQuery({
    queryKey: [...buildRemoteQueryKey(resourceKey, tableState.params), username, isAdmin],
    queryFn: async ({ signal }) =>
      (
        await (isAdmin
          ? apiAdminGetUserJobList(username, tableState.params, signal)
          : apiGetUserJobs(username, tableState.params, signal))
      ).data,
    placeholderData: keepPreviousData,
  })
  const facetsQuery = useQuery({
    queryKey: [...buildFacetQueryKey(resourceKey, tableState.params), username, isAdmin],
    queryFn: async ({ signal }) =>
      (
        await (isAdmin
          ? apiAdminGetUserJobFacets(username, tableState.params, signal)
          : apiGetUserJobFacets(username, tableState.params, signal))
      ).data,
  })

  const refetchJobs = useCallback(async () => {
    await Promise.all([
      queryClient.invalidateQueries({ queryKey: ['remote-list', resourceKey] }),
      queryClient.invalidateQueries({ queryKey: ['remote-list-facets', resourceKey] }),
    ])
  }, [queryClient, resourceKey])

  // Only admin view can delete jobs, so always use admin delete API
  const { mutate: deleteJob } = useMutation({
    mutationFn: apiJobDeleteForAdmin,
    onSuccess: async () => {
      await refetchJobs()
      toast.success(t('jobs.successMessage'))
    },
  })

  const toolbarConfig = getRemoteJobToolbarConfig(facetsQuery.data)

  // Define table columns
  const userJobsColumns = useMemo<ColumnDef<IJobInfo>[]>(() => {
    const columns: ColumnDef<IJobInfo>[] = [
      ...jobColumns({ layout: 'user', billingVisible: false, showName: isAdmin }),
      ...(isAdmin
        ? ([
            {
              id: 'actions',
              enableHiding: false,
              cell: ({ row }) => {
                const jobInfo = row.original
                return (
                  <JobActionsMenu
                    jobInfo={jobInfo}
                    onDelete={deleteJob}
                    isAdminView={true}
                    onLockSuccess={refetchJobs}
                  />
                )
              },
            },
          ] as ColumnDef<IJobInfo>[])
        : []),
    ]

    return columns
  }, [deleteJob, isAdmin, refetchJobs])

  return (
    <RemoteDataTable
      info={{
        description: t(
          isAdmin ? 'jobs.userJobsDescription.admin' : 'jobs.userJobsDescription.user'
        ),
      }}
      query={userJobsQuery}
      state={tableState}
      columns={userJobsColumns}
      getRowId={(row) => row.jobName}
      toolbarConfig={toolbarConfig}
      initialColumnVisibility={{ nodes: false }}
      multipleHandlers={
        isAdmin
          ? [
              {
                title: (rows) => t('jobs.handlers.stopOrDeleteTitle', { count: rows.length }),
                description: (rows) => (
                  <>
                    {t('jobs.handlers.stopOrDeleteDescription', {
                      jobs: rows.map((row) => row.original.name).join(', '),
                    })}
                  </>
                ),
                icon: <Trash2Icon className="text-destructive" />,
                handleSubmit: (rows) => {
                  rows.forEach((row) => {
                    deleteJob(row.original.jobName)
                  })
                },
                isDanger: true,
              },
            ]
          : undefined
      }
    />
  )
}
