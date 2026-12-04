import { onBeforeUnmount, onMounted, ref } from 'vue'

export function useMediaQuery(query: string) {
  const getMedia = (): MediaQueryList | null =>
    typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      ? window.matchMedia(query)
      : null

  const matches = ref<boolean>(getMedia()?.matches ?? false)
  let media: MediaQueryList | null = null

  function handleChange(event: MediaQueryListEvent): void {
    matches.value = event.matches
  }

  onMounted(() => {
    media = getMedia()
    if (!media) return
    matches.value = media.matches
    if (typeof media.addEventListener === 'function') {
      media.addEventListener('change', handleChange)
    }
  })

  onBeforeUnmount(() => {
    if (media && typeof media.removeEventListener === 'function') {
      media.removeEventListener('change', handleChange)
    }
  })

  return matches
}
