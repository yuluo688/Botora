<script lang="ts">
import { computed, defineComponent, h, type VNodeChild } from 'vue'
import { parseMarkdown, type MarkdownBlock, type MarkdownInline } from '@/utils/markdown'

function renderInline(nodes: MarkdownInline[]): VNodeChild[] {
  return nodes.map((part, index) => {
    switch (part.type) {
      case 'code':
        return h('code', { key: index }, part.text)
      case 'strong':
        return h('strong', { key: index }, part.text)
      case 'link':
        return h(
          'a',
          {
            key: index,
            href: part.href,
            target: '_blank',
            rel: 'noreferrer noopener',
          },
          part.label,
        )
      case 'text':
        return part.text
    }
  })
}

function renderBlock(block: MarkdownBlock, index: number) {
  switch (block.type) {
    case 'code':
      return h('pre', { key: index }, h('code', block.code))
    case 'heading':
      return h(`h${block.level}`, { key: index }, renderInline(block.inlines))
    case 'list':
      return h(
        block.ordered ? 'ol' : 'ul',
        { key: index },
        block.items.map((item, itemIdx) => h('li', { key: itemIdx }, renderInline(item))),
      )
    case 'blockquote':
      return h('blockquote', { key: index }, renderInline(block.inlines))
    case 'paragraph':
      return h('p', { key: index }, renderInline(block.inlines))
  }
}

export default defineComponent({
  name: 'MarkdownText',
  props: {
    text: {
      type: String,
      default: '',
    },
  },
  setup(props) {
    const rendered = computed(() =>
      parseMarkdown(props.text).map((block, index) => renderBlock(block, index)),
    )
    return () => h('div', { class: 'markdown-text' }, rendered.value)
  },
})
</script>
