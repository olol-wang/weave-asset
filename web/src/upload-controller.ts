/**
 * 上传队列 —— 从 `element.ts` 里搬出来的第一块（审计 F-15 的三段拆分之一）。
 *
 * ⚠️ 为什么用 lit 的 `ReactiveController`：状态搬出元素之后，lit **不会**再因为
 *    这些字段变化自动重渲染。每次改状态都必须显式 `host.requestUpdate()`
 *    —— 漏一个的表现是「数据变了、界面不动」，而这类 bug 单元测试未必抓得住。
 *    这里的写法是：所有状态变更集中在 `touch()` 前后，保证「改了就刷」。
 *
 * ⚠️ 宿主接口只放**方法**：`element` 的 `activeKind` / `client()` 都是私有成员，
 *    私有成员无法满足 interface（TS 会报错），所以由 element 提供薄转发方法。
 */
import type { ReactiveController, ReactiveControllerHost } from 'lit'

import type { AssetApi } from './api.ts'
import { joinFolder } from './folders.ts'
import type { PickerMessages } from './i18n.ts'

/** 上传计划里的一项（失败时连 `File` 一起留着，供一键重试）。 */
export interface UploadItem {
  file: File
  /** 目标素材文件夹（文件夹上传时是相对子目录，R14 隐式建）。 */
  folder: string
  /** 失败清单里显示的相对路径（`photos/2024/a.jpg`）或文件名。 */
  label: string
}

/** 控制器需要宿主（element）提供的几件事。 */
export interface UploadHost extends ReactiveControllerHost {
  /** 现造的 API 客户端（element 每次按当前属性造）。 */
  makeClient(): AssetApi
  /** 当前素材文件夹（上传目标）。 */
  currentFolder(): string
  /** 当前类型筛选（决定 `accept`）。 */
  currentKind(): string
  /** 文案表（宿主现算：`resolveMessages(locale, overrides)`）。 */
  currentMessages(): PickerMessages
  /** 把失败翻译成一句人话。 */
  describeFailure(code: string, fallback: string, detail?: Record<string, unknown>): string
  /** 一次性提示。 */
  notify(text: string): void
  /** 收起上传菜单（菜单状态留在 element）。 */
  hideUploadMenu(): void
  /** 上传结束后刷新列表。 */
  reloadList(): Promise<void>
  /** 开始上传前清掉旧的错误条。 */
  clearError(): void
}

/** 「不限类型」时给浏览器的白名单全集（别写通配：那会让用户以为 SVG 也能传）。 */
const ACCEPT_BY_KIND: Record<string, string> = {
  image: 'image/jpeg,image/png,image/gif,image/webp',
  video: 'video/mp4,video/webm',
  audio: 'audio/mpeg,audio/wav,audio/ogg',
  document: '.pdf,.doc,.docx,.xls,.xlsx',
}

export class UploadController implements ReactiveController {
  uploading = false
  /** 失败清单的**文本**（给「复制清单」用）。 */
  uploadFailures: string[] = []
  /** 失败清单的**条目**（带 `File`，给重试用）。 */
  failedUploads: UploadItem[] = []
  uploadTotal = 0
  uploadDone = 0

  private abort: AbortController | null = null

  constructor(private readonly host: UploadHost) {
    host.addController(this)
  }

  /**
   * 脱离 DOM 时中止在途上传。
   *
   * ⚠️ 不中止的话，元素被移除后请求仍会跑完，并把结果写进一个已经没人看的列表。
   */
  hostDisconnected(): void {
    this.abort?.abort()
  }

  /**
   * 上传按钮的 `accept`：跟着当前类型走。
   *
   * ⚠️ `accept` 只是浏览器的**过滤器**，不是准入校验（R4/R5 在服务端）。
   */
  accept(): string {
    const active = this.host
      .currentKind()
      .split(',')
      .map((part) => part.trim())
      .filter(Boolean)
    if (!active.length) return Object.values(ACCEPT_BY_KIND).join(',')
    return active
      .map((kind) => ACCEPT_BY_KIND[kind] ?? '')
      .filter(Boolean)
      .join(',')
  }

  /**
   * 上传一批文件。
   *
   * @param keepStructure 文件夹上传时为 true：按 `webkitRelativePath` 建目录
   *   （本地 `photos/2024/a.jpg` ⇒ 库里同名子文件夹）。
   */
  async uploadFiles(files: File[], keepStructure = false): Promise<void> {
    if (!files.length) return
    const base = this.host.currentFolder()
    const plan: UploadItem[] = files.map((file) => {
      const relative =
        keepStructure && typeof (file as File & { webkitRelativePath?: string }).webkitRelativePath === 'string'
          ? ((file as File & { webkitRelativePath?: string }).webkitRelativePath ?? '')
          : ''
      const segments = relative.split('/').filter(Boolean)
      // 去掉文件名本身，剩下的就是相对目录（可能为空）。
      const folder = segments.length > 1 ? joinFolder(base, segments.slice(0, -1).join('/')) : base
      return { file, folder, label: relative || file.name }
    })
    await this.run(plan)
  }

  /** 用户点「取消上传」：中止在途请求，后面的文件不再发。 */
  cancel(): void {
    if (!this.uploading) return
    this.abort?.abort()
    this.host.notify(this.host.currentMessages().uploadCancelled)
  }

  /** 重试失败项（只重发失败的那些，成功的不重来）。 */
  async retryFailed(): Promise<void> {
    const plan = this.failedUploads
    if (!plan.length || this.uploading) return
    await this.run(plan)
  }

  /** 重置（element 的 `resetState` 用）。 */
  reset(): void {
    this.abort?.abort()
    this.abort = null
    this.uploading = false
    this.uploadDone = 0
    this.uploadTotal = 0
    this.uploadFailures = []
    this.failedUploads = []
    this.touch()
  }

  /**
   * 跑一批上传（首传与「重试失败项」共用）。
   *
   * ⚠️ **串行**：低配后端（2C2G）＋ 异步派生图，并发只会互相拖慢。
   * ⚠️ 取消用 `AbortController`：`signal.aborted` 之后不再发下一个，
   *    且**不把中断记成失败** —— 用户主动取消不该出现在失败清单里。
   */
  private async run(plan: UploadItem[]): Promise<void> {
    if (!plan.length) return
    this.uploading = true
    this.uploadFailures = []
    this.failedUploads = []
    this.uploadTotal = plan.length
    this.uploadDone = 0
    this.host.clearError()
    this.touch()

    const controller = new AbortController()
    this.abort = controller
    try {
      for (const item of plan) {
        if (controller.signal.aborted) break
        try {
          await this.host.makeClient().upload(item.file, {
            filename: item.file.name,
            folder: item.folder,
            signal: controller.signal,
          })
        } catch (caught) {
          if (controller.signal.aborted) break
          this.record(item, caught)
        }
        this.uploadDone += 1
        this.touch()
      }
      await this.host.reloadList()
    } finally {
      this.uploading = false
      this.abort = null
      this.host.hideUploadMenu()
      this.touch()
    }
  }

  /** 记一条失败（文本给复制清单，原样的 `File` 留给重试）。 */
  private record(item: UploadItem, caught: unknown): void {
    const shaped = caught as { code?: unknown; detail?: unknown }
    const code = typeof shaped?.code === 'string' ? shaped.code : 'storage_error'
    const detail =
      typeof shaped?.detail === 'object' && shaped.detail !== null
        ? (shaped.detail as Record<string, unknown>)
        : undefined
    const fallback =
      caught instanceof Error ? caught.message : this.host.currentMessages().errors.storage_error
    this.failedUploads = [...this.failedUploads, item]
    this.uploadFailures = [
      ...this.uploadFailures,
      `${item.label} — ${this.host.describeFailure(code, fallback, detail)}`,
    ]
    this.touch()
  }

  /** 状态变了就通知宿主重渲染（lit 的 controller 不会自动触发）。 */
  private touch(): void {
    this.host.requestUpdate()
  }
}
