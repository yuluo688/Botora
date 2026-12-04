import { translate } from '@/composables/useLocale'
import type { MessageQuote } from '@/types'

const flashTimers = new WeakMap<HTMLElement, ReturnType<typeof setTimeout>>()

export function formatQuoteSender(quote: MessageQuote, fallbackSender = ''): string {
  const named = quote.sender_name?.trim()
  if (named) return named
  if (quote.role === 'user') return translate('common.you')
  if (quote.role === 'assistant' || quote.role === 'bot') return fallbackSender || translate('common.bot')
  return fallbackSender
}

export function formatQuotePreview(text: string): string {
  return text.replace(/\s+/g, ' ').trim()
}

export function jumpToMessageElement(logEl: HTMLElement | null, key: string): boolean {
  if (!logEl || !key) return false
  const target = Array.from(logEl.querySelectorAll<HTMLElement>('[data-message-key]')).find(
    (el) => el.dataset.messageKey === key,
  )
  if (!target) return false
  target.scrollIntoView?.({ behavior: 'smooth', block: 'center' })
  const prevTimer = flashTimers.get(target)
  if (prevTimer) clearTimeout(prevTimer)
  target.classList.remove('quote-target-flash')
  void target.offsetWidth
  target.classList.add('quote-target-flash')
  flashTimers.set(
    target,
    setTimeout(() => {
      target.classList.remove('quote-target-flash')
      flashTimers.delete(target)
    }, 1600),
  )
  return true
}
