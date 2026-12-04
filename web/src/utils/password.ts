import { translate, type MessageKey } from '@/composables/useLocale'

const passwordClasses: ReadonlyArray<{ key: MessageKey; pattern: RegExp }> = [
  { key: 'password.class.upper', pattern: /\p{Lu}/u },
  { key: 'password.class.lower', pattern: /\p{Ll}/u },
  { key: 'password.class.digit', pattern: /\p{Nd}/u },
  { key: 'password.class.symbol', pattern: /[\p{P}\p{S}]/u },
]

export function describePasswordPolicy(minimum: number): string {
  return translate('password.policy', { minimum })
}

export function passwordValidationError(password: string, minimum: number): string {
  if (new TextEncoder().encode(password).byteLength > 72) return translate('password.tooLong')
  if (Array.from(password).length < minimum) return translate('password.tooShort', { minimum })

  const missing = passwordClasses.filter(({ pattern }) => !pattern.test(password))
  if (!missing.length) return ''
  const sep = translate('routines.listSeparator')
  return translate('password.missingClasses', {
    classes: missing.map(({ key }) => translate(key)).join(sep),
  })
}
