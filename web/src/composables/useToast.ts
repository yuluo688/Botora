import { onBeforeUnmount, ref } from 'vue'

export function useToast(defaultDuration = 2600) {
  const toast = ref('')
  let timer: ReturnType<typeof setTimeout> | undefined

  function clearToast(): void {
    clearTimeout(timer)
    timer = undefined
    toast.value = ''
  }

  function showToast(text: string, duration = defaultDuration): void {
    toast.value = text
    clearTimeout(timer)
    timer = setTimeout(() => {
      toast.value = ''
      timer = undefined
    }, duration)
  }

  onBeforeUnmount(() => {
    clearTimeout(timer)
  })

  return {
    toast,
    showToast,
    clearToast,
  }
}
