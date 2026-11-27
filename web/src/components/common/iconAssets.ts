const files = import.meta.glob<string>('../../assets/icons/*.svg', {
  eager: true,
  query: '?raw',
  import: 'default',
})

const aliases: Partial<Record<string, string>> = {
  sliders: 'settings',
  'chevron-down': 'down',
  arrow: 'send',
  reply: 'quote',
}

interface IconAsset {
  viewBox: string
  markup: string
}

// Preserve the geometry of the SVG layers exported from Botora · 界面重设计.
const icons: Partial<Record<string, IconAsset>> = Object.fromEntries(
  Object.entries(files).map(([path, source]) => {
    const name = path.slice(path.lastIndexOf('/') + 1, -4)
    const match = source.match(/<svg[^>]+viewBox="([^"]+)"[^>]*>([\s\S]*?)<\/svg>/)
    if (!match) throw new Error(`Invalid Figma icon SVG: ${name}`)
    const [, viewBox, body] = match
    const markup = body.trim()
      .replace(/stroke="#[a-f0-9]{6}"/gi, 'stroke="currentColor"')
      .replace(/clip0_\d+_\d+/g, 'FIGMA_ICON_CLIP')
      .replace(/fill="#131614"/gi, 'fill="var(--icon-bg, var(--main))"')
    return [name, { viewBox, markup }]
  }),
)

export function getIcon(name: string): IconAsset | undefined {
  return icons[aliases[name] ?? name]
}
