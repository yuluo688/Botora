const passwordClasses = [
  { label: '大写字母', pattern: /\p{Lu}/u },
  { label: '小写字母', pattern: /\p{Ll}/u },
  { label: '数字', pattern: /\p{Nd}/u },
  { label: '符号', pattern: /[\p{P}\p{S}]/u },
]

export function describePasswordPolicy(minimum: number): string {
  return `至少 ${minimum} 位，包含大写字母、小写字母、数字和符号。`
}

export function passwordValidationError(password: string, minimum: number): string {
  if (new TextEncoder().encode(password).byteLength > 72) return '密码不能超过 72 字节'
  if (Array.from(password).length < minimum) return `密码至少需要 ${minimum} 位`

  const missing = passwordClasses.filter(({ pattern }) => !pattern.test(password))
  return missing.length ? `密码还需包含${missing.map(({ label }) => label).join('、')}` : ''
}
