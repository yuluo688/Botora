// Default Vitest navigator language to Simplified Chinese so existing tests
// run deterministically under happy-dom while i18n tests can override explicitly.
if (typeof navigator !== 'undefined') {
  Object.defineProperty(navigator, 'language', {
    value: 'zh-CN',
    configurable: true,
  })
  Object.defineProperty(navigator, 'languages', {
    value: ['zh-CN', 'zh'],
    configurable: true,
  })
}
