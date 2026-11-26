export interface TokenUsageTotals {
  input_tokens: number
  output_tokens: number
  total_tokens: number
  responses: number
  reported_responses: number
}

export interface BotTokenUsage extends TokenUsageTotals {
  bot_id: string
  name: string
  archived: boolean
}

export interface ModelTokenUsage extends TokenUsageTotals {
  provider_id: string
  provider_name: string
  protocol: string
  model_id: string
}

export interface TokenUsageReport {
  total: TokenUsageTotals
  by_bot: BotTokenUsage[]
  by_model: ModelTokenUsage[]
}
