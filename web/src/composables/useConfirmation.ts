import { onBeforeUnmount, shallowRef } from 'vue'
import type { IconName } from '@/types'

export interface ConfirmationOptions {
  title: string
  text: string
  confirm: string
  icon?: IconName
  tone?: 'primary' | 'danger'
}

export type ConfirmationRequest = (options: ConfirmationOptions) => Promise<boolean>

export function useConfirmation() {
  const confirmation = shallowRef<ConfirmationOptions | null>(null)
  let resolve: ((accepted: boolean) => void) | null = null

  function resolveConfirmation(accepted: boolean): void {
    const complete = resolve
    resolve = null
    confirmation.value = null
    complete?.(accepted)
  }

  function requestConfirmation(options: ConfirmationOptions): Promise<boolean> {
    if (resolve) return Promise.resolve(false)
    return new Promise((complete) => {
      resolve = complete
      confirmation.value = options
    })
  }

  onBeforeUnmount(() => resolveConfirmation(false))

  return { confirmation, requestConfirmation, resolveConfirmation }
}
