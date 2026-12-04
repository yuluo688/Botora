<script lang="ts">
import { computed, defineComponent, h, onBeforeUnmount, ref, type PropType, type VNodeChild } from 'vue'
import { useLocale } from '@/composables/useLocale'
import { copyTextToClipboard } from '@/utils/clipboard'
import Icon from './Icon.vue'
import {
  parseMarkdown,
  type MarkdownAttachmentRef,
  type MarkdownBlock,
  type MarkdownInline,
} from '@/utils/markdown'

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
          part.download
            ? {
                key: index,
                href: part.href,
                download: part.download,
                class: 'markdown-download-link',
              }
            : {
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

export default defineComponent({
  name: 'MarkdownText',
  props: {
    text: {
      type: String,
      default: '',
    },
    botId: {
      type: String,
      default: '',
    },
    taskId: {
      type: String,
      default: '',
    },
    attachments: {
      type: Array as PropType<MarkdownAttachmentRef[]>,
      default: () => [],
    },
  },
  setup(props) {
    const { t } = useLocale()
    const copiedIndex = ref<number | null>(null)
    let timer: ReturnType<typeof setTimeout> | undefined

    onBeforeUnmount(() => clearTimeout(timer))

    async function copyCode(code: string, index: number): Promise<void> {
      if (await copyTextToClipboard(code)) {
        copiedIndex.value = index
        clearTimeout(timer)
        timer = setTimeout(() => {
          if (copiedIndex.value === index) copiedIndex.value = null
        }, 1600)
      }
    }

    function renderBlock(block: MarkdownBlock, index: number) {
      switch (block.type) {
        case 'code': {
          const copied = copiedIndex.value === index
          return h('div', { key: index, class: 'code-block' }, [
            h('div', { class: 'code-block-head' }, [
              h('span', { class: 'code-lang' }, block.lang || t('common.code')),
              h(
                'button',
                {
                  type: 'button',
                  class: 'code-copy-btn',
                  'aria-label': copied ? t('common.copiedCode') : t('common.copyCode'),
                  onClick: () => void copyCode(block.code, index),
                },
                [
                  h(Icon, { name: copied ? 'check' : 'copy', size: 12 }),
                  h('span', copied ? t('common.copied') : t('common.copy')),
                ],
              ),
            ]),
            h('pre', h('code', block.code)),
          ])
        }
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

    const rendered = computed(() =>
      parseMarkdown(props.text, {
        botId: props.botId,
        taskId: props.taskId,
        attachments: props.attachments,
      }).map((block, index) => renderBlock(block, index)),
    )
    return () => h('div', { class: 'markdown-text' }, rendered.value)
  },
})
</script>
