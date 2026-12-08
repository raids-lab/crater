import {
  CheckIcon,
  CopyIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlusIcon,
  Trash2Icon,
  XIcon,
} from 'lucide-react'
import { type FormEvent, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Input } from '@/components/ui/input'

import { PaginationNav } from '@/components/query-table/pagination'

import type { AgentConversation } from '@/services/api/agent'

import { useClampPageIndex } from '@/hooks/use-remote-table-state'

import { cn } from '@/lib/utils'

const historyPageSize = 10

type ConversationSidebarProps = {
  conversations: AgentConversation[]
  activeConversationID: string
  busy: boolean
  onCreate: () => void
  onSelect: (conversation: AgentConversation) => void
  onRename: (conversationID: string, title: string) => void
  onDelete: (conversationID: string) => void
  onCopyID: (conversationID: string) => void
}

export function ConversationSidebar({
  conversations,
  activeConversationID,
  busy,
  onCreate,
  onSelect,
  onRename,
  onDelete,
  onCopyID,
}: ConversationSidebarProps) {
  const { t } = useTranslation()
  const [editingID, setEditingID] = useState<string>()
  const [editingTitle, setEditingTitle] = useState('')
  const [deleteTarget, setDeleteTarget] = useState<AgentConversation>()
  const [menuOpenID, setMenuOpenID] = useState<string>()
  const [pageIndex, setPageIndex] = useState(0)
  useClampPageIndex(pageIndex, historyPageSize, conversations.length, setPageIndex)
  const offset = pageIndex * historyPageSize
  const untitled = t('craterAgent.untitledConversation')

  const beginRename = (conversation: AgentConversation) => {
    setEditingID(conversation.id)
    setEditingTitle(conversation.title)
  }

  const cancelRename = () => {
    setEditingID(undefined)
    setEditingTitle('')
  }

  const submitRename = (event: FormEvent) => {
    event.preventDefault()
    const title = editingTitle.trim()
    if (!editingID || !title) return
    onRename(editingID, title)
    cancelRename()
  }

  return (
    <aside className="bg-muted/45 flex h-full w-full shrink-0 flex-col border-r">
      <div className="flex h-11 items-center justify-between gap-1.5 px-2.5">
        <span className="text-muted-foreground min-w-0 truncate text-xs font-medium">
          {t('craterAgent.history')}
        </span>
        <Button
          type="button"
          variant="ghost"
          size="icon"
          className="text-muted-foreground size-7 shrink-0"
          disabled={busy}
          aria-label={t('craterAgent.newConversation')}
          title={t('craterAgent.newConversation')}
          onClick={() => {
            setPageIndex(0)
            onCreate()
          }}
        >
          <PlusIcon className="size-4" />
        </Button>
      </div>
      <div key={pageIndex} className="min-h-0 min-w-0 flex-1 overflow-x-hidden overflow-y-auto">
        <div className="w-full min-w-0 space-y-0.5 px-2 pb-2">
          {!conversations.some((conversation) => conversation.id === activeConversationID) && (
            <div className="bg-accent text-accent-foreground truncate rounded-md px-2 py-2 text-xs font-medium">
              {t('craterAgent.newConversation')}
            </div>
          )}
          {conversations.length === 0 && (
            <p className="text-muted-foreground px-2 py-4 text-xs leading-5">
              {t('craterAgent.emptyHistory')}
            </p>
          )}
          {conversations.slice(offset, offset + historyPageSize).map((conversation) =>
            editingID === conversation.id ? (
              <form
                key={conversation.id}
                className="bg-background flex items-center gap-1 rounded-lg border p-1"
                onSubmit={submitRename}
              >
                <Input
                  autoFocus
                  value={editingTitle}
                  className="h-8 min-w-0 flex-1 text-xs"
                  maxLength={80}
                  aria-label={t('craterAgent.renameConversation')}
                  onChange={(event) => setEditingTitle(event.target.value)}
                  onKeyDown={(event) => {
                    if (event.key === 'Escape') cancelRename()
                  }}
                />
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="size-7 shrink-0"
                  aria-label={t('craterAgent.cancelEdit')}
                  title={t('craterAgent.cancelEdit')}
                  onClick={cancelRename}
                >
                  <XIcon className="size-3.5" />
                </Button>
                <Button
                  type="submit"
                  variant="ghost"
                  size="icon"
                  className="size-7 shrink-0"
                  disabled={!editingTitle.trim()}
                  aria-label={t('craterAgent.saveTitle')}
                  title={t('craterAgent.saveTitle')}
                >
                  <CheckIcon className="size-3.5" />
                </Button>
              </form>
            ) : (
              <div
                key={conversation.id}
                className={cn(
                  'group relative flex items-center rounded-md transition-colors',
                  conversation.id === activeConversationID
                    ? 'bg-accent text-accent-foreground font-medium'
                    : 'text-muted-foreground hover:bg-accent/70 hover:text-accent-foreground'
                )}
              >
                <button
                  type="button"
                  className="focus-visible:ring-ring min-w-0 flex-1 truncate rounded-md py-2 pr-8 pl-2 text-left text-xs focus-visible:ring-2 focus-visible:ring-inset"
                  disabled={busy}
                  aria-current={conversation.id === activeConversationID ? 'true' : undefined}
                  title={conversation.title || untitled}
                  onClick={() => onSelect(conversation)}
                >
                  {conversation.title || untitled}
                </button>
                <DropdownMenu
                  open={menuOpenID === conversation.id}
                  onOpenChange={(menuOpen) => {
                    setMenuOpenID(menuOpen ? conversation.id : undefined)
                  }}
                >
                  <DropdownMenuTrigger asChild>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      className={cn(
                        'bg-accent pointer-events-none absolute right-0.5 z-20 size-6 shrink-0 opacity-0',
                        'transition-opacity group-hover:pointer-events-auto group-hover:opacity-100',
                        'group-focus-within:pointer-events-auto group-focus-within:opacity-100',
                        'focus-visible:pointer-events-auto focus-visible:opacity-100 focus-visible:ring-2',
                        'focus-visible:ring-ring data-[state=open]:pointer-events-auto data-[state=open]:opacity-100'
                      )}
                      disabled={busy}
                      aria-label={t('craterAgent.conversationActions')}
                      title={t('craterAgent.conversationActions')}
                    >
                      <MoreHorizontalIcon className="size-4" />
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end" side="right">
                    <DropdownMenuItem onSelect={() => beginRename(conversation)}>
                      <PencilIcon />
                      {t('common.rename')}
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={() => onCopyID(conversation.id)}>
                      <CopyIcon />
                      {t('craterAgent.copyConversationID')}
                    </DropdownMenuItem>
                    <DropdownMenuItem
                      variant="destructive"
                      onSelect={() => setDeleteTarget(conversation)}
                    >
                      <Trash2Icon />
                      {t('common.delete')}
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              </div>
            )
          )}
        </div>
      </div>
      {conversations.length > historyPageSize && (
        <div className="border-t p-1">
          <PaginationNav
            compact
            disabled={busy}
            currentPage={pageIndex + 1}
            totalPages={Math.ceil(conversations.length / historyPageSize)}
            onPageChange={(page) => setPageIndex(page - 1)}
          />
        </div>
      )}
      <AlertDialog
        open={deleteTarget !== undefined}
        onOpenChange={(dialogOpen) => {
          if (!dialogOpen) setDeleteTarget(undefined)
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('craterAgent.deleteConversationTitle')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('craterAgent.deleteConversationDescription', {
                title: deleteTarget?.title || untitled,
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('craterAgent.cancelEdit')}</AlertDialogCancel>
            <AlertDialogAction asChild>
              <Button
                variant="destructive"
                onClick={() => {
                  if (deleteTarget) onDelete(deleteTarget.id)
                  setDeleteTarget(undefined)
                }}
              >
                {t('craterAgent.deleteConversation')}
              </Button>
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </aside>
  )
}
