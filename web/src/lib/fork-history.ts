import type { Message } from '@/api'

export interface ForkHistorySource {
  name: string
  display_name?: string
}

export interface ForkHistory {
  is_copy: boolean
  source?: ForkHistorySource
  copied_at?: string
  messages: Message[]
  more: boolean
  next_cursor?: string
}
