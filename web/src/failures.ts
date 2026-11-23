/**
 * 失败归一化与文案策略 —— 面板里所有「把 caught 变成一句人话」的地方共用。
 *
 * ⚠️ 以前只是拆包（`failureOf`）搬进了 api.ts，而「哪些 detail 覆盖文案」的判定
 *    仍留在元素方法里、经 `ListHost` / `UploadHost` 回灌给 controller。
 *    两半分开时，改兜底口径要同时动元素与 controller，漏一处就是两种提示口径。
 */
import { formatMessage, type PickerMessages } from './i18n.ts'

/** 归一化后的失败信息（给提示 / 事件 / 上传清单共用）。 */
export interface FailureParts {
  /** 稳定错误码（不认识的一律 `storage_error`）。 */
  code: string
  /** 结构化上下文。 */
  detail?: Record<string, unknown>
  /** 兜底文案：`Error.message`，否则调用方给的内置文案。 */
  fallback: string
}

/** 把任意 `caught` 归一化成契约错误的「码 / detail / 兜底文案」。 */
export function failureOf(caught: unknown, fallbackMessage: string): FailureParts {
  const shaped = caught as { code?: unknown; detail?: unknown }
  const code = typeof shaped?.code === 'string' ? shaped.code : 'storage_error'
  const detail =
    typeof shaped?.detail === 'object' && shaped.detail !== null
      ? (shaped.detail as Record<string, unknown>)
      : undefined
  const fallback = caught instanceof Error ? caught.message : fallbackMessage
  return { code, detail, fallback }
}

/**
 * 把失败翻译成一句人话。
 *
 * - `too_large` 用契约给的 `detail.max_bytes`（errors.md §4 明确要求用它）；
 * - `invalid_request` 的 `detail.reason` 比通用文案具体得多（R13/R14）；
 * - 其余按 `code` 查面板文案，不认识的回落服务端 `message`。
 */
export function describeFailure(messages: PickerMessages, failure: FailureParts): string {
  const { code, detail, fallback } = failure
  if (code === 'too_large' && typeof detail?.max_bytes === 'number') {
    const bytes = detail.max_bytes as number
    const mb = bytes / (1024 * 1024)
    const max = `${mb.toFixed(mb >= 1 ? 0 : 1)} MB`
    return formatMessage(messages.tooLargeLimit, { max })
  }
  const reason = typeof detail?.reason === 'string' ? detail.reason : ''
  if (reason && messages.reasons[reason]) return messages.reasons[reason]
  return messages.errors[code] ?? fallback
}
