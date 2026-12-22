import { invoke } from '@tauri-apps/api/core'
import type { AccountChatLogs } from '@/types/chatLog'

export interface LocalHistory {
  accounts: AccountChatLogs[]
  archived_keys: string[]
  total: number
}

const imports = new Map<string, Promise<number>>()

// Opening the archive while the startup scan is running shares the same transaction.
export function importChatHistory(ownerId: number, wowPath: string, force = false): Promise<number> {
  const key = JSON.stringify([ownerId, wowPath])
  const pending = imports.get(key)
  if (pending) return pending
  const request = invoke<number>('import_chat_history', { ownerId, wowPath, force })
    .finally(() => imports.delete(key))
  imports.set(key, request)
  return request
}

export function loadChatHistory(ownerId: number, limit: number) {
  return invoke<LocalHistory>('load_chat_history', { ownerId, limit })
}

export function markChatArchived(ownerId: number, keys: string[]) {
  return invoke<void>('mark_chat_archived', { ownerId, keys })
}

export function loadChatProfiles(ownerId: number, keys: string[]) {
  return invoke<Record<string, string>>('chat_history_profiles', { ownerId, keys })
}
