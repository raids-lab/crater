import { BotIcon, PanelLeftCloseIcon, PanelLeftOpenIcon, XIcon } from 'lucide-react'
import {
  type KeyboardEvent,
  type PointerEvent,
  type ReactNode,
  useEffect,
  useRef,
  useState,
} from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Sheet,
  SheetClose,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from '@/components/ui/sheet'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'

import { cn } from '@/lib/utils'

const panelWidthStorageKey = 'crater_agent_panel_width'
const defaultPanelWidth = 760
const minimumPanelWidth = 560
const maximumPanelWidth = 1100

function clampPanelWidth(width: number) {
  if (typeof window === 'undefined') return defaultPanelWidth
  const viewportMaximum = Math.max(320, Math.min(maximumPanelWidth, window.innerWidth - 16))
  const viewportMinimum = Math.min(minimumPanelWidth, viewportMaximum)
  return Math.min(viewportMaximum, Math.max(viewportMinimum, width))
}

function initialPanelWidth() {
  if (typeof window === 'undefined') return defaultPanelWidth
  const storedWidth = Number(localStorage.getItem(panelWidthStorageKey))
  if (!Number.isFinite(storedWidth) || storedWidth <= 0) return defaultPanelWidth
  return Math.min(maximumPanelWidth, Math.max(minimumPanelWidth, storedWidth))
}

type ResizeHandleProps = {
  panelWidth: number
  setPanelWidth: (width: number) => void
}

function ResizeHandle({ panelWidth, setPanelWidth }: ResizeHandleProps) {
  const { t } = useTranslation()
  const startRef = useRef<{ pointerX: number; panelWidth: number } | null>(null)
  const currentWidthRef = useRef(panelWidth)
  currentWidthRef.current = panelWidth

  useEffect(
    () => () => {
      document.body.style.cursor = ''
      document.body.style.userSelect = ''
    },
    []
  )

  const startResize = (event: PointerEvent<HTMLDivElement>) => {
    startRef.current = { pointerX: event.clientX, panelWidth: clampPanelWidth(panelWidth) }
    event.currentTarget.setPointerCapture(event.pointerId)
    document.body.style.cursor = 'ew-resize'
    document.body.style.userSelect = 'none'
  }

  const resize = (event: PointerEvent<HTMLDivElement>) => {
    const start = startRef.current
    if (!start) return
    const nextWidth = clampPanelWidth(start.panelWidth + start.pointerX - event.clientX)
    currentWidthRef.current = nextWidth
    setPanelWidth(nextWidth)
  }

  const finishResize = (event: PointerEvent<HTMLDivElement>) => {
    if (!startRef.current) return
    startRef.current = null
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId)
    }
    document.body.style.cursor = ''
    document.body.style.userSelect = ''
    localStorage.setItem(panelWidthStorageKey, String(currentWidthRef.current))
  }

  const resizeWithKeyboard = (event: KeyboardEvent<HTMLDivElement>) => {
    let nextWidth = clampPanelWidth(panelWidth)
    if (event.key === 'ArrowLeft') nextWidth += 24
    else if (event.key === 'ArrowRight') nextWidth -= 24
    else if (event.key === 'Home') nextWidth = minimumPanelWidth
    else if (event.key === 'End') nextWidth = maximumPanelWidth
    else return

    event.preventDefault()
    nextWidth = clampPanelWidth(nextWidth)
    setPanelWidth(nextWidth)
    localStorage.setItem(panelWidthStorageKey, String(nextWidth))
  }

  return (
    <div
      role="separator"
      tabIndex={0}
      aria-label={t('craterAgent.resize')}
      aria-orientation="vertical"
      aria-valuemin={minimumPanelWidth}
      aria-valuemax={maximumPanelWidth}
      aria-valuenow={Math.round(clampPanelWidth(panelWidth))}
      className="group absolute inset-y-0 -left-1.5 z-50 hidden w-3 cursor-ew-resize touch-none outline-none min-[576px]:block"
      onKeyDown={resizeWithKeyboard}
      onPointerCancel={finishResize}
      onPointerDown={startResize}
      onPointerMove={resize}
      onPointerUp={finishResize}
    >
      <span className="bg-border group-hover:bg-primary group-focus-visible:bg-primary absolute inset-y-0 left-1/2 w-px transition-colors" />
    </div>
  )
}

interface AgentPanelLayoutProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  showLauncher: boolean
  history: ReactNode
  children: ReactNode
}

export function AgentPanelLayout({
  open,
  onOpenChange,
  showLauncher,
  history,
  children,
}: AgentPanelLayoutProps) {
  const { t } = useTranslation()
  const [panelWidth, setPanelWidth] = useState(initialPanelWidth)
  const [historyOpen, setHistoryOpen] = useState(
    () => typeof window === 'undefined' || window.innerWidth >= 640
  )
  const historyActionLabel = historyOpen
    ? t('craterAgent.collapseHistory')
    : t('craterAgent.expandHistory')

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      {showLauncher && (
        <SheetTrigger asChild>
          <Button
            aria-label={t('craterAgent.open')}
            data-crater-agent-launcher=""
            className="fixed right-6 bottom-6 z-40 size-14 rounded-full shadow-xl"
            size="icon"
          >
            <BotIcon className="size-6" />
          </Button>
        </SheetTrigger>
      )}
      <SheetContent
        showCloseButton={false}
        className="w-auto max-w-[calc(100vw-1rem)]! gap-0 p-0"
        style={{ width: panelWidth }}
      >
        <ResizeHandle panelWidth={panelWidth} setPanelWidth={setPanelWidth} />
        <SheetHeader className="flex h-13 shrink-0 flex-row items-center justify-between gap-3 border-b px-4 py-0 text-left">
          <SheetTitle className="flex min-w-0 items-center gap-2 text-base">
            <BotIcon aria-hidden="true" className="text-primary size-4 shrink-0" />
            Crater-Agent
          </SheetTitle>
          <SheetDescription className="sr-only">{t('craterAgent.description')}</SheetDescription>
          <div className="text-muted-foreground flex items-center gap-1">
            <Tooltip>
              <TooltipTrigger asChild>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="size-8"
                  aria-label={historyActionLabel}
                  aria-expanded={historyOpen}
                  onClick={() => setHistoryOpen((current) => !current)}
                >
                  {historyOpen ? <PanelLeftCloseIcon /> : <PanelLeftOpenIcon />}
                </Button>
              </TooltipTrigger>
              <TooltipContent side="bottom">{historyActionLabel}</TooltipContent>
            </Tooltip>
            <Tooltip>
              <TooltipTrigger asChild>
                <SheetClose asChild>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    className="size-8"
                    aria-label={t('craterAgent.close')}
                  >
                    <XIcon />
                  </Button>
                </SheetClose>
              </TooltipTrigger>
              <TooltipContent side="bottom">{t('craterAgent.close')}</TooltipContent>
            </Tooltip>
          </div>
        </SheetHeader>
        <div className="flex min-h-0 flex-1 overflow-hidden">
          <div
            className={cn(
              'h-full shrink-0 overflow-hidden motion-safe:transition-[width] motion-safe:duration-200',
              historyOpen ? 'w-28 min-[400px]:w-36 sm:w-44' : 'w-0'
            )}
            inert={!historyOpen}
          >
            {history}
          </div>
          <section className="flex min-w-0 flex-1 flex-col">{children}</section>
        </div>
      </SheetContent>
    </Sheet>
  )
}
