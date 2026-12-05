import { ref, type Ref } from 'vue'
import { sendChatMessage, sendGroupMessage } from '@/api'
import type { ConfirmationOptions, ConfirmationRequest } from '@/composables/useConfirmation'
import { translate } from '@/composables/useLocale'
import {
  ApiError,
  type ChatGroup,
  type ChatImageInfo,
  type GroupMessageSubmissionRequest,
  type GroupSubmissionState,
  type MessageQuote,
  type MessageSubmissionRequest,
  type MessageSubmissionState,
  type SessionInfo,
} from '@/types'
import { formatErrorMessage } from '@/utils/format'
import { createClientRequestId } from '@/utils/requestId'

export function useMessageSubmissions(options: {
  auth: Ref<SessionInfo | null>
  groups: Ref<ChatGroup[]>
  isNarrow: Ref<boolean>
  sessionCycle: () => number
  onSignedOut: () => void
  sync: () => Promise<void>
  requestConfirmation: ConfirmationRequest
  notify: (msg: string) => void
  selectGroup: (groupId: string) => void
}) {
  const drafts = ref<Record<string, string>>({})
  const groupDrafts = ref<Record<string, string>>({})
  const forwardedGroupImages = ref<Record<string, ChatImageInfo[]>>({})
  const submissions = ref<Record<string, MessageSubmissionState>>({})
  const groupSubmissions = ref<Record<string, GroupSubmissionState>>({})

  function hasPendingSend(): boolean {
    return (
      Object.values(submissions.value).some((item) => item.busy || Boolean(item.error)) ||
      Object.values(groupSubmissions.value).some((item) => item.busy || Boolean(item.error))
    )
  }

  async function submitWithRetry<Req, Sub extends { busy?: boolean; error?: string; accepted?: string; sentDraft?: string; preserveDraft?: boolean; request?: Req }>(params: {
    store: Ref<Record<string, Sub>>
    draftStore: Ref<Record<string, string>>
    targetId: string
    retry: boolean
    draft: string
    preserveDraft: boolean
    trimmed: string
    hasAttachments: boolean
    buildRequest: () => Req
    buildNextEntry: (request: Req, previous?: Sub) => Sub
    perform: (request: Req) => Promise<string>
  }): Promise<void> {
    const { store, draftStore, targetId, retry, draft, preserveDraft, trimmed, hasAttachments } = params
    const previous = store.value[targetId]
    const cycle = options.sessionCycle()

    if (
      (!trimmed && !hasAttachments) ||
      previous?.busy ||
      !options.auth.value ||
      !(options.auth.value.chat || options.auth.value.chat_open) ||
      (retry ? !previous?.error : Boolean(previous?.error))
    ) {
      return
    }

    const request = retry && previous?.request ? previous.request : params.buildRequest()
    store.value[targetId] = params.buildNextEntry(request, previous)

    try {
      const accepted = await params.perform(request)
      if (cycle !== options.sessionCycle()) return
      if (!preserveDraft && draftStore.value[targetId] === draft) draftStore.value[targetId] = ''
      store.value[targetId] = { accepted, ...(preserveDraft ? { preserveDraft: true } : {}) } as Sub
      void options.sync()
    } catch (err) {
      if (cycle !== options.sessionCycle()) return
      if (err instanceof ApiError && err.status === 401) {
        options.onSignedOut()
        return
      }
      store.value[targetId].error = formatErrorMessage(err, translate('common.networkUnavailable'))
    } finally {
      if (cycle === options.sessionCycle() && store.value[targetId]) {
        store.value[targetId].busy = false
      }
    }
  }

  async function sendMessage(
    bot: string,
    retry = false,
    media: string[] | { imageIds?: string[]; fileIds?: string[]; quote?: MessageQuote; newTask?: boolean; direct?: boolean } = [],
    resendText?: string,
  ): Promise<void> {
    const previous = submissions.value[bot]
    const draft = retry ? previous?.sentDraft : (resendText ?? drafts.value[bot] ?? '')
    const preserveDraft = retry ? Boolean(previous?.preserveDraft) : resendText !== undefined
    const trimmed = draft?.trim() ?? ''
    const passedImages = Array.isArray(media) ? media : (media.imageIds ?? [])
    const passedFiles = Array.isArray(media) ? [] : (media.fileIds ?? [])
    const passedQuote = Array.isArray(media) ? undefined : media.quote
    const effectiveImages = retry ? (previous?.request?.image_ids ?? []) : passedImages
    const effectiveFiles = retry ? (previous?.request?.file_ids ?? []) : passedFiles
    const effectiveQuote = retry ? previous?.request?.quote : passedQuote
    const direct = !Array.isArray(media) && Boolean(media.direct)
    const newTask = !direct && (resendText !== undefined || (!Array.isArray(media) && Boolean(media.newTask)))

    await submitWithRetry<MessageSubmissionRequest, MessageSubmissionState>({
      store: submissions,
      draftStore: drafts,
      targetId: bot,
      retry,
      draft: draft ?? '',
      preserveDraft,
      trimmed,
      hasAttachments: effectiveImages.length > 0 || effectiveFiles.length > 0,
      buildRequest: () => ({
        text: trimmed,
        client_request_id: createClientRequestId(),
        ...(effectiveImages.length ? { image_ids: effectiveImages } : {}),
        ...(effectiveFiles.length ? { file_ids: effectiveFiles } : {}),
        ...(effectiveQuote ? { quote: effectiveQuote } : {}),
        ...(newTask ? { new_task: true } : {}),
        ...(direct ? { direct: true } : {}),
      }),
      buildNextEntry: (request, prev) => ({
        request,
        sentDraft: draft,
        preserveDraft,
        busy: true,
        error: '',
        accepted: prev?.accepted || '',
      }),
      perform: async (request) => (await sendChatMessage(bot, request)).id,
    })
  }

  async function abandonSubmission<Sub extends { busy?: boolean; error?: string; accepted?: string }>(
    store: Ref<Record<string, Sub>>,
    targetId: string,
    confirmOpts: ConfirmationOptions,
  ): Promise<void> {
    const entry = store.value[targetId]
    if (!entry?.error || entry.busy) return
    const confirmed = await options.requestConfirmation(confirmOpts)
    if (!confirmed || store.value[targetId] !== entry || !entry.error || entry.busy) return
    store.value[targetId] = { accepted: entry.accepted || '' } as Sub
  }

  async function abandonSend(bot: string): Promise<void> {
    await abandonSubmission(submissions, bot, {
      title: options.isNarrow.value
        ? translate('submission.abandonTitleNarrow')
        : translate('submission.abandonTitleWide'),
      text: options.isNarrow.value
        ? translate('submission.abandonTextNarrow')
        : translate('submission.abandonTextWide'),
      confirm: translate('submission.abandonConfirm'),
      icon: 'info',
    })
  }

  async function sendGroupChatMessage(
    groupId: string,
    retry = false,
    payload?: { mentions: string[]; imageIds: string[]; fileIds?: string[]; quote?: MessageQuote; newTask?: boolean; direct?: boolean },
  ): Promise<void> {
    const previous = groupSubmissions.value[groupId]
    const draft = retry ? previous?.sentDraft : (groupDrafts.value[groupId] ?? '')
    const trimmed = draft?.trim() ?? ''
    const mentions = retry ? (previous?.request?.mentions ?? []) : (payload?.mentions ?? [])
    const imageIds = retry ? (previous?.request?.image_ids ?? []) : (payload?.imageIds ?? [])
    const fileIds = retry ? (previous?.request?.file_ids ?? []) : (payload?.fileIds ?? [])
    const quote = retry ? previous?.request?.quote : payload?.quote
    const direct = Boolean(payload?.direct)
    const newTask = !direct && Boolean(payload?.newTask)

    await submitWithRetry<GroupMessageSubmissionRequest, GroupSubmissionState>({
      store: groupSubmissions,
      draftStore: groupDrafts,
      targetId: groupId,
      retry,
      draft: draft ?? '',
      preserveDraft: false,
      trimmed,
      hasAttachments: imageIds.length > 0 || fileIds.length > 0,
      buildRequest: () => ({
        text: trimmed,
        client_request_id: createClientRequestId(),
        ...(mentions.length ? { mentions } : {}),
        ...(imageIds.length ? { image_ids: imageIds } : {}),
        ...(fileIds.length ? { file_ids: fileIds } : {}),
        ...(quote ? { quote } : {}),
        ...(newTask ? { new_task: true } : {}),
        ...(direct ? { direct: true } : {}),
      }),
      buildNextEntry: (request, prev) => ({
        request,
        sentDraft: draft,
        busy: true,
        error: '',
        accepted: prev?.accepted || '',
      }),
      perform: async (request) => String((await sendGroupMessage(groupId, request)).message.id),
    })
  }

  async function abandonGroupSend(groupId: string): Promise<void> {
    await abandonSubmission(groupSubmissions, groupId, {
      title: options.isNarrow.value
        ? translate('submission.abandonGroupTitleNarrow')
        : translate('submission.abandonGroupTitleWide'),
      text: options.isNarrow.value
        ? translate('submission.abandonGroupTextNarrow')
        : translate('submission.abandonGroupTextWide'),
      confirm: translate('submission.abandonConfirm'),
      icon: 'info',
    })
  }

  function forwardImageToGroup(image: ChatImageInfo, groupId: string): void {
    if (!options.groups.value.some((g) => g.id === groupId)) return
    const existing = forwardedGroupImages.value[groupId] ?? []
    forwardedGroupImages.value[groupId] = [...existing, image]
    options.selectGroup(groupId)
    const target = options.groups.value.find((g) => g.id === groupId)
    if (target) options.notify(translate('submission.forwardedImageToGroup', { name: target.name }))
  }

  function consumeForwardedImages(groupId: string): void {
    if (forwardedGroupImages.value[groupId]?.length) {
      delete forwardedGroupImages.value[groupId]
    }
  }

  function resetSubmissions(): void {
    drafts.value = {}
    groupDrafts.value = {}
    forwardedGroupImages.value = {}
    submissions.value = {}
    groupSubmissions.value = {}
  }

  return {
    drafts,
    groupDrafts,
    forwardedGroupImages,
    submissions,
    groupSubmissions,
    hasPendingSend,
    sendMessage,
    abandonSend,
    sendGroupChatMessage,
    abandonGroupSend,
    forwardImageToGroup,
    consumeForwardedImages,
    resetSubmissions,
  }
}
