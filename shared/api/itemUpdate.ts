export interface ItemUpdateOptions {
  enabled: boolean
  source?: string
}

export type ItemUpdatePreview = { submitted: true } | {
  submitted: false
  release: string
  import_code: string
}

export function itemUpdateOptions(enabled: boolean, saved: boolean, source: string): ItemUpdateOptions | undefined {
  if (enabled === saved && (!enabled || !source)) return undefined
  return enabled ? { enabled, source } : { enabled }
}
