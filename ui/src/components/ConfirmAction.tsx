import { useRef, useState, type ReactElement, type ReactNode } from 'react'

import { AlertDialog } from '@/design-system/components/AlertDialog'
import { Banner } from '@/design-system/components/Banner'
import { Button } from '@/design-system/components/Button'

import { errorMessage } from './QueryState'

export interface ConfirmActionProps {
  /** The button that opens the question. Left out when a menu item opens it through `open`. */
  trigger?: ReactElement
  /** For a question opened from elsewhere, such as a menu item: whether it is showing. */
  open?: boolean
  /** Called when the question opens or closes, with `open`. */
  onOpenChange?: (open: boolean) => void
  /** The question, naming the thing: "Delete rate-limit?" */
  title: string
  /** What happens, and that it cannot be undone. */
  description: ReactNode
  /** Says what the button does: "Delete middleware", never "OK". */
  actionLabel: string
  onConfirm: () => Promise<unknown>
}

/**
 * Asks before something that cannot be undone. The dialog stays open while
 * the action runs and shows the server's reason if it fails, so the answer
 * is never lost behind a closed dialog. Cancel takes the first focus.
 */
export function ConfirmAction({
  trigger,
  title,
  description,
  actionLabel,
  onConfirm,
  open: openProp,
  onOpenChange,
}: ConfirmActionProps) {
  const [ownOpen, setOwnOpen] = useState(false)
  const open = openProp ?? ownOpen
  const setOpen = (next: boolean) => {
    setOwnOpen(next)
    onOpenChange?.(next)
  }
  const [running, setRunning] = useState(false)
  const [failure, setFailure] = useState<string | null>(null)
  const cancelRef = useRef<HTMLButtonElement>(null)

  const changeOpen = (next: boolean) => {
    if (running) return
    setOpen(next)
    if (!next) setFailure(null)
  }

  const confirm = async () => {
    setRunning(true)
    setFailure(null)
    try {
      await onConfirm()
      setOpen(false)
    } catch (error) {
      setFailure(errorMessage(error))
    } finally {
      setRunning(false)
    }
  }

  return (
    <AlertDialog open={open} onOpenChange={changeOpen}>
      {trigger ? <AlertDialog.Trigger render={trigger} /> : null}
      <AlertDialog.Popup width={480} initialFocus={cancelRef}>
        <AlertDialog.Title>{title}</AlertDialog.Title>
        <AlertDialog.Description>{description}</AlertDialog.Description>
        {failure ? <Banner type="danger" title="That didn't work">{failure}</Banner> : null}
        <div className="flex flex-col-reverse gap-2 sm:flex-row sm:justify-end">
          <AlertDialog.Close
            disabled={running}
            render={
              <Button ref={cancelRef} appearance="secondary">
                Cancel
              </Button>
            }
          />
          <Button appearance="destructive" disabled={running} onClick={() => void confirm()}>
            {actionLabel}
          </Button>
        </div>
      </AlertDialog.Popup>
    </AlertDialog>
  )
}
