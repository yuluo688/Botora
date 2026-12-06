import { reactive } from 'vue'
import { getResolvedLocale } from '@/composables/useLocale'
import type {
  AppSettings, Bot, ChatGroup, ChatTurn, Conversation, GroupConversation, GroupMessage,
  GroupMessageSubmissionRequest, GroupRun, MessageSubmissionRequest, ModelProvider, Routine, SettingsResponse,
  SystemUpdateStatus, TailscaleStatus, Task, WorkspaceFileEntry
} from '@/types'

const createdAt = '2026-12-05T10:06:00+08:00'

export function openPreview(english: boolean) {
  let turnId = 0
  const bots = reactive<Bot[]>([
    {
      id: 'b1',
      name: english ? 'Research Bot' : '研究助手',
      role: english ? 'Find and organize public sources' : '核对并整理公开资料',
      appearance: { color: 'blue', shape: 'square', eyes: 'round', style: 'volume' },
      pinned: false,
      queued: 0
    },
    {
      id: 'b2',
      name: english ? 'Writing Bot' : '写作搭档',
      role: '',
      appearance: { color: 'red', shape: 'capsule', eyes: 'curious', style: 'volume' },
      pinned: false,
      queued: 0
    },
    {
      id: 'b3',
      name: english ? 'Coding Bot' : '代码助手',
      role: '',
      appearance: { color: 'mint', shape: 'hexagon', eyes: 'focused', style: 'volume' },
      pinned: false,
      queued: 0
    }
  ])
  const examples = english ? [
    ['Organize the project notes into a short brief and list the items I should review.',
      'I grouped the notes by decision, open question, and next action.\n\n**Please review** the launch scope and the order of the remaining tasks.'],
    ['Draft an announcement for the next version.',
      'Lead with the changes users will notice, then link to the installation guide.'],
    ['Review the rollout checklist.',
      'Verify the build, test the main workflows, and prepare the rollback steps.']
  ] : [
    ['把项目资料整理成一份简报，并列出需要我确认的事项。',
      '我把资料分成了已确认的决定、待讨论的问题和接下来的任务。\n\n**请你确认**首发范围和剩余任务的优先级。'],
    ['为下一版写一份发布公告。',
      '先写用户能感受到的变化，再补上安装入口和升级步骤。'],
    ['检查一下发布清单。',
      '先确认构建，再跑通主要流程，最后准备回退步骤。']
  ]
  const files = bots.map((bot, index) => {
    const name = ['project-brief.md', 'release-draft.md', 'rollout-checklist.md'][index]
    const content = '## ' + bot.name + '\n\n' + examples[index][1]
    return {
      botId: bot.id,
      name,
      path: name,
      directory: false,
      size: new Blob([content]).size,
      updated_at: createdAt,
      content,
      version: 'example',
      downloadUrl: 'data:text/markdown;charset=utf-8,' + encodeURIComponent(content)
    } satisfies WorkspaceFileEntry & {
      botId: string
      content: string
      version: string
      downloadUrl: string
    }
  })
  const conversations = reactive(Object.fromEntries(bots.map((bot, index) => {
    const id = ++turnId
    const conversation: Conversation = {
      id: 'example-' + bot.id,
      turns: [{
        id,
        task_id: 'example-' + id,
        kind: 'chat',
        prompt: examples[index][0],
        reply: examples[index][1],
        state: 'succeeded',
        message: '',
        created_at: createdAt
      }]
    }
    return [bot.id, conversation]
  })))
  const groupReplies = Object.fromEntries(bots.map(({ id }, index) => [id, examples[index][1]]))
  const group: ChatGroup = {
    id: 'release-group',
    name: english ? 'Release prep' : '发布筹备群',
    topic: english ? 'Prepare the release brief, announcement, and checklist.' : '一起准备发布简报、公告和验收清单。',
    mode: 'discuss',
    max_rounds: 0,
    pinned: false,
    member_ids: bots.map(bot => bot.id),
    members: [...bots],
    preview: groupReplies.b3,
    last_message_at: createdAt
  }
  const groups = reactive([group])
  const groupConversations = reactive<Record<string, GroupConversation>>({
    [group.id]: {
      id: group.id,
      group,
      messages: [
        {
          id: ++turnId, group_id: group.id, sender_type: 'user', state: 'succeeded', created_at: createdAt,
          body: english ? 'What do we still need to review before the release?' : '发布前还有哪些事项要确认？'
        },
        ...bots.map(({ id }): GroupMessage => ({
          id: ++turnId, group_id: group.id, sender_type: 'bot', sender_bot_id: id, round: 1,
          body: groupReplies[id], state: 'succeeded', created_at: createdAt
        }))
      ]
    }
  })
  const reply = english
    ? 'This is a sample reply. You can switch Bots or open Workspace to read the example files.'
    : '这是一条示例回复。你也可以切换 Bot，或打开工作区查看示例文件。'
  const unavailable = english ? 'This action is available in an installed copy of Botora.' : '安装 Botora 后可使用此操作。'
  const emptyGroup = english ? 'Send a message to start the discussion.' : '先发送一条消息，开始群聊讨论。'
  const routines: Routine[] = [{
    id: 'sample-daily',
    bot_id: bots[0].id,
    name: english ? 'Review project notes' : '整理项目资料',
    goal: english ? 'Summarize new decisions and open questions.' : '汇总今天新增的决定和待确认事项。',
    kind: 'bot',
    schedule: 'daily',
    at: '09:00',
    zone: 'Asia/Shanghai',
    enabled: true,
    next_at: Math.floor(Date.now() / 1000) + 86400
  }]
  const providers: ModelProvider[] = [
    {
      id: 'openai', name: 'OpenAI', protocol: 'responses', endpoint: 'https://openai.example.com/v1/responses',
      has_key: true, models: [{ id: 'gpt-6.2-astra', display_name: 'GPT-6.2 Astra' }]
    },
    {
      id: 'anthropic', name: 'Anthropic', protocol: 'anthropic', endpoint: 'https://anthropic.example.com/v1/messages',
      has_key: true, models: [{ id: 'claude-fable-5-2', display_name: 'Claude Fable 5.2' }]
    },
    {
      id: 'gemini', name: 'Google', protocol: 'gemini', endpoint: 'https://gemini.example.com/v1beta',
      has_key: true, models: [{ id: 'gemini-4-carbon', display_name: 'Gemini 4 Carbon' }]
    }
  ]
  const appSettings = reactive<SettingsResponse>({
    settings: {
      revision: 1,
      providers,
      default_provider_id: providers[0].id, default_model_id: providers[0].models[0].id, use_default_for_unspecified: true,
      token_usage_enabled: false, remote_access: { local_only: true, require_https: false }, tailscale: { mode: 'off' }
    },
    session: { csrf: '', settings: true, password_minimum: 8, chat: true, chat_open: false, token_usage_enabled: false },
    https: false,
    linux: false,
    auto_start_supported: false,
    remote_access: { local_only: true, require_https: false },
    notice: english ? 'Changes apply to this preview session.' : '修改只作用于本次演示。'
  })
  state = {
    bots, conversations, groups, groupConversations, groupReplies, appSettings, files, routines,
    unavailable, emptyGroup, reply, nextTurn: () => ++turnId
  }
  return state
}

interface PreviewState {
  bots: Bot[]
  conversations: Record<string, Conversation>
  groups: ChatGroup[]
  groupConversations: Record<string, GroupConversation>
  groupReplies: Record<string, string>
  appSettings: SettingsResponse
  files: Array<WorkspaceFileEntry & { botId: string; content: string; version: string; downloadUrl: string }>
  routines: Routine[]
  unavailable: string
  emptyGroup: string
  reply: string
  nextTurn: () => number
}

let state: PreviewState | undefined

function taskForTurn(botId: string, turn: ChatTurn): Task {
  return {
    id: turn.task_id, bot_id: botId, kind: turn.kind, goal: turn.prompt,
    state: turn.state, message: turn.message, version: turn.task_version ?? 1,
    created_at: turn.created_at, updated_at: turn.created_at
  }
}

function finishGroupRun(preview: PreviewState, conversation: GroupConversation, trigger: GroupMessage, targets: string[]): GroupRun {
  const { group, messages } = conversation
  const timestamp = new Date().toISOString()
  const run: GroupRun = {
    id: 'demo-run-' + preview.nextTurn(), group_id: group.id, trigger_message_id: trigger.id,
    state: 'completed', current_round: 1, max_rounds: group.max_rounds, bot_reply_count: targets.length,
    created_at: timestamp, updated_at: timestamp
  }
  for (const botId of targets) {
    messages.push({
      id: preview.nextTurn(), group_id: group.id, sender_type: 'bot', sender_bot_id: botId,
      group_run_id: run.id, round: 1, body: preview.groupReplies[botId], state: 'succeeded', created_at: timestamp
    })
  }
  group.last_run = run
  group.preview = messages[messages.length - 1].body
  group.last_message_at = timestamp
  return run
}

function saveSettings(preview: PreviewState, settings: AppSettings) {
  const previous = preview.appSettings.settings
  for (const provider of settings.providers ?? []) {
    provider.has_key = Boolean(provider.api_key || provider.has_key || previous.providers?.find(item => item.id === provider.id)?.has_key)
    delete provider.api_key
  }
  if (settings.tailscale) delete settings.tailscale.auth_key
  settings.revision = previous.revision + 1
  preview.appSettings.settings = settings
  preview.appSettings.remote_access = settings.remote_access
}

// The docs build routes product API calls here. This transport serves the workspace preview in memory.
export async function fetchPreview(input: string, init?: RequestInit): Promise<Response> {
  const unavailable = () => Response.json({
    code: 'preview_only', message: state?.unavailable ?? 'Workspace preview is unavailable.'
  }, { status: 403 })
  if (!state || !input.startsWith('/api/')) return unavailable()

  const { pathname, searchParams } = new URL(input, 'https://preview.invalid')
  const method = init?.method ?? 'GET'
  if (pathname === '/api/settings') {
    if (method === 'GET') return Response.json(state.appSettings)
    if (method === 'PUT' && typeof init?.body === 'string') {
      saveSettings(state, JSON.parse(init.body))
      return Response.json(state.appSettings)
    }
  }
  if (pathname === '/api/locale' && method === 'PUT' && typeof init?.body === 'string') {
    return Response.json({ locale: JSON.parse(init.body).locale, resolved: getResolvedLocale() })
  }
  if (method === 'GET') {
    if (pathname === '/api/skills') return Response.json({ skills: [] })
    if (pathname === '/api/evolution/telemetry') return Response.json({ items: [] })
    if (['/api/skill-drafts', '/api/settings/password-vault', '/api/settings/password-vault/personal'].includes(pathname)) {
      return Response.json([])
    }
    if (pathname === '/api/settings/tailscale') {
      return Response.json({
        mode: 'off', active: false, state: 'disabled', summary: state.unavailable,
        client_installed: false, client_https_ready: false, tsnet_cert_ready: false
      } satisfies TailscaleStatus)
    }
    if (pathname === '/api/system/update') {
      const settings = state.appSettings.settings
      return Response.json({
        current_version: '1.0.0-dev', commit: '', schema_version: 2, install_kind: 'dev',
        can_self_update: false, can_self_restart: false, env_reason: state.unavailable,
        preferences: {
          auto_check: settings.update_auto_check ?? false, auto_download: settings.update_auto_download ?? false,
          channel: settings.update_channel ?? 'stable', mirror_url: settings.update_mirror_url ?? ''
        },
        state: 'idle', progress: 0, update_available: false, schema_compatible: false, signature_verified: false,
        ready_to_install: false, blockers: { active_tasks: 0, queued_tasks: 0, manual_takeovers: 0, wait_idle_pending: false }
      } satisfies SystemUpdateStatus)
    }
  }
  if (pathname === '/api/routines' && method === 'GET') return Response.json(state.routines)
  if (pathname === '/api/all-files' && method === 'GET') {
    const source = searchParams.get('source_bot')
    return Response.json(state.files.filter(file => !source || source === file.botId).map(file => ({
      id: file.botId + '/' + file.path,
      name: file.name,
      path: file.path,
      size: file.size,
      created_at: file.updated_at,
      kind: 'file',
      download_url: file.downloadUrl
    })))
  }

  const [, , resource, id, area, item, action] = pathname.split('/')
  if (resource === 'groups') {
    const conversation = state.groupConversations[id]
    if (!conversation) return unavailable()
    const { group, messages } = conversation
    if (area === 'conversation' && method === 'GET') {
      const before = Number(searchParams.get('before'))
      return Response.json(before ? { ...conversation, messages: messages.filter(message => message.id < before) } : conversation)
    }
    if (area === 'messages' && !item && method === 'POST' && typeof init?.body === 'string') {
      const payload = JSON.parse(init.body) as GroupMessageSubmissionRequest
      const message: GroupMessage = {
        id: state.nextTurn(), group_id: group.id, sender_type: 'user', body: payload.text, quote: payload.quote,
        state: 'succeeded', created_at: new Date().toISOString()
      }
      messages.push(message)
      const mentioned = group.member_ids.filter(botId => payload.mentions?.includes(botId))
      const run = finishGroupRun(state, conversation, message, mentioned.length ? mentioned : group.member_ids)
      return Response.json({ run, message })
    }
    if (area === 'messages' && item && !action && method === 'DELETE') {
      const message = messages.find(message => message.id === Number(item))
      if (message) message.deleted = true
      return new Response(null, { status: 204 })
    }
    if (area === 'continue' && method === 'POST') {
      const trigger = [...messages].reverse().find(message => message.sender_type === 'user' && !message.deleted)
      if (trigger) return Response.json(finishGroupRun(state, conversation, trigger, group.member_ids))
      return Response.json({ message: state.emptyGroup }, { status: 409 })
    }
    return unavailable()
  }

  const botId = id
  if (resource !== 'bots' || !state.bots.some(bot => bot.id === botId)) return unavailable()

  const conversation = state.conversations[botId]
  if (area === 'conversation' && method === 'GET') {
    const before = Number(searchParams.get('before'))
    return Response.json(before ? { ...conversation, turns: conversation.turns.filter(turn => turn.id < before) } : conversation)
  }
  if (area === 'messages' && !item && method === 'POST' && typeof init?.body === 'string') {
    const payload = JSON.parse(init.body) as MessageSubmissionRequest
    if (!payload.text.trim()) return unavailable()
    const id = state.nextTurn()
    const turn: ChatTurn = {
      id, task_id: 'example-' + id, kind: 'chat', prompt: payload.text, quote: payload.quote,
      state: 'succeeded', reply: state.reply, message: '', created_at: new Date().toISOString()
    }
    conversation.turns.push(turn)
    return Response.json(taskForTurn(botId, turn))
  }
  if (area === 'messages' && item) {
    const turn = conversation.turns.find(entry => entry.task_id === item)
    if (turn && method === 'DELETE' && (action === 'user' || action === 'assistant')) {
      if (action === 'user') turn.prompt_deleted = true
      else turn.reply_deleted = true
      return new Response(null, { status: 204 })
    }
    if (turn && method === 'POST' && action === 'regenerate') {
      turn.reply = state.reply
      turn.reply_deleted = false
      turn.task_version = (turn.task_version ?? 1) + 1
      return Response.json(taskForTurn(botId, turn))
    }
  }
  if (area === 'files' && method === 'GET') {
    const path = searchParams.get('path') ?? ''
    const file = state.files.find(entry => entry.botId === botId)
    if (item === 'text' && file?.path === path) {
      return Response.json({ content: file.content, version: file.version })
    }
    if (!item && file && !path) {
      return Response.json([{
        name: file.name, path: file.path, directory: file.directory,
        size: file.size, updated_at: file.updated_at
      }])
    }
  }
  if (area === 'routines' && item) {
    const index = state.routines.findIndex(routine => routine.bot_id === botId && routine.id === item)
    if (index >= 0 && action === 'runs' && method === 'GET') return Response.json([])
    if (index >= 0 && method === 'PATCH' && typeof init?.body === 'string') {
      state.routines[index].enabled = Boolean(JSON.parse(init.body).enabled)
      return Response.json(state.routines[index])
    }
    if (index >= 0 && method === 'DELETE') {
      state.routines.splice(index, 1)
      return new Response(null, { status: 204 })
    }
  }
  return unavailable()
}
