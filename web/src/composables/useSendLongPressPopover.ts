import { onBeforeUnmount, ref, watch, type Ref } from 'vue'
import { isTouchContextMenu } from '@/composables/useChatThread'

const SEND_LONG_PRESS_MS = 450
const SEND_LONG_PRESS_MOVE_PX = 12

export function useSendLongPressPopover(options: {
  enabled: Ref<boolean>
  triggerButton: Ref<HTMLButtonElement | null>
  popoverEl: Ref<HTMLButtonElement | null>
  isStopMode: Ref<boolean>
  onStop: () => void
  onPopoverAction: () => void
}) {
  const popoverOpen = ref(false)
  let sendPress: { x: number; y: number; timer: ReturnType<typeof setTimeout> } | null = null
  let suppressSendClick = false
  let suppressClearTimer: ReturnType<typeof setTimeout> | null = null

  function clearSendPress(): void {
    if (sendPress) {
      clearTimeout(sendPress.timer)
      sendPress = null
    }
  }

  function clearSuppressReset(): void {
    if (suppressClearTimer) {
      clearTimeout(suppressClearTimer)
      suppressClearTimer = null
    }
  }

  function removeSuppressReleaseListeners(): void {
    if (typeof document === 'undefined') return
    document.removeEventListener('pointerup', scheduleSuppressReset, true)
    document.removeEventListener('pointercancel', scheduleSuppressReset, true)
  }

  function scheduleSuppressReset(): void {
    removeSuppressReleaseListeners()
    clearSuppressReset()
    suppressClearTimer = setTimeout(() => {
      suppressSendClick = false
      suppressClearTimer = null
    }, 400)
  }

  function closePopover(): void {
    popoverOpen.value = false
  }

  function onDocumentPointerDown(event: PointerEvent): void {
    if (!popoverOpen.value) return
    const target = event.target as Node | null
    if (
      target &&
      !options.popoverEl.value?.contains(target) &&
      !options.triggerButton.value?.contains(target)
    ) {
      closePopover()
    }
  }

  function onDocumentKeyDown(event: KeyboardEvent): void {
    if (event.key === 'Escape' && popoverOpen.value) {
      closePopover()
    }
  }

  watch(popoverOpen, (open) => {
    if (typeof document === 'undefined') return
    if (open) {
      document.addEventListener('pointerdown', onDocumentPointerDown, true)
      document.addEventListener('keydown', onDocumentKeyDown, true)
    } else {
      document.removeEventListener('pointerdown', onDocumentPointerDown, true)
      document.removeEventListener('keydown', onDocumentKeyDown, true)
    }
  })

  watch(options.enabled, (enabled) => {
    if (!enabled) {
      clearSendPress()
      closePopover()
    }
  })

  function reset(): void {
    clearSendPress()
    closePopover()
  }

  onBeforeUnmount(() => {
    clearSendPress()
    clearSuppressReset()
    removeSuppressReleaseListeners()
    if (typeof document !== 'undefined') {
      document.removeEventListener('pointerdown', onDocumentPointerDown, true)
      document.removeEventListener('keydown', onDocumentKeyDown, true)
    }
  })

  function onPointerDown(event: PointerEvent): void {
    clearSendPress()
    clearSuppressReset()
    removeSuppressReleaseListeners()
    suppressSendClick = false
    if (!options.enabled.value) return
    if (event.isPrimary === false) return
    if (event.pointerType === 'mouse' && event.button !== 0) return
    const startX = event.clientX
    const startY = event.clientY
    sendPress = {
      x: startX,
      y: startY,
      timer: setTimeout(() => {
        sendPress = null
        if (!options.enabled.value) return
        popoverOpen.value = true
        suppressSendClick = true
        if (typeof document !== 'undefined') {
          document.addEventListener('pointerup', scheduleSuppressReset, true)
          document.addEventListener('pointercancel', scheduleSuppressReset, true)
        }
      }, SEND_LONG_PRESS_MS),
    }
  }

  function onPointerMove(event: PointerEvent): void {
    if (!sendPress) return
    if (Math.hypot(event.clientX - sendPress.x, event.clientY - sendPress.y) > SEND_LONG_PRESS_MOVE_PX) {
      clearSendPress()
    }
  }

  function onPointerEnd(): void {
    clearSendPress()
  }

  function onButtonClick(event: MouseEvent): void {
    if (suppressSendClick) {
      suppressSendClick = false
      clearSuppressReset()
      removeSuppressReleaseListeners()
      event.preventDefault()
      event.stopPropagation()
      return
    }
    closePopover()
    if (options.isStopMode.value) {
      options.onStop()
    }
  }

  function onButtonContextMenu(event: MouseEvent): void {
    if (isTouchContextMenu(event) || sendPress !== null || popoverOpen.value) {
      event.preventDefault()
    }
  }

  function triggerPopoverAction(): void {
    closePopover()
    options.onPopoverAction()
  }

  return {
    popoverOpen,
    closePopover,
    reset,
    onPointerDown,
    onPointerMove,
    onPointerEnd,
    onButtonClick,
    onButtonContextMenu,
    triggerPopoverAction,
  }
}
