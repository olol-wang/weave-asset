/**
 * 列表数据源 —— 从 `element.ts` 里搬出来的第二块（审计 F-15）。
 *
 * 它负责「怎么取、怎么防竞态」：资产列表、文件夹子级、翻页、`ready` 的等待点。
 * 页面状态的**请求参数**（`folder`/`query`/`sort`/`order`/`kind`…）仍留在 element ——
 * 那些同时也是渲染与交互的输入，搬走会让模板大面积改名而收益为零。
 *
 * ⚠️ 与 `UploadController` 同一套约定：状态在 controller 里，每次变更显式
 *    `host.requestUpdate()`（controller 内字段不会自动触发重渲染）。
 *
 * ⚠️ 竞态由 `LatestRequest` 槽负责（代际号 ＋ 参数指纹）——
 *    这是 F-01 的修复核心，三条并发测试（切文件夹 / 翻页 / reload 作废）守着它。
 */
import type { ReactiveController, ReactiveControllerHost } from 'lit'

import type { AssetApi } from './api.ts'
import type { Asset, AssetSort, Folder, SortOrder } from './types.ts'

/** 一次列表请求的全部参数（由 element 按当前状态现算）。 */
export interface ListQueryParts {
  kind: string
  q: string
  prefix: string
  folder: string
  limit: number
  offset: number
  sort: AssetSort
  order: SortOrder
}

/** 控制器需要宿主提供的几件事（只放方法）。 */
export interface ListHost extends ReactiveControllerHost {
  makeClient(): AssetApi
  /** 当前请求参数（每次现取，避免 controller 持有过期快照）。 */
  listQuery(): ListQueryParts
  /** 文件夹块：当前 parent、类型筛选、是否搜索态（搜索态不显示文件夹块）。 */
  foldersQuery(): { parent: string; kind: string; searching: boolean }
  /** 失败统一出口（定文案 ＋ 派 `error` 事件）。 */
  fail(caught: unknown): void
  /** 清掉错误条。 */
  clearError(): void
}

/**
 * 一个「只认最新一轮」的请求槽：代际号 ＋ 参数指纹 ＋ pending 复用。
 *
 * ⚠️ 判据必须是**参数指纹**：只判 `pending` 会把「刚切到另一个文件夹」也当成
 *    同一轮，于是新目录的请求永远发不出去，旧响应还会把内容盖回来（F-01）。
 * ⚠️ 只有**当前这一代**有资格清在途状态：旧请求的 finally 会先于新请求完成，
 *    若它也清，会把新请求的 pending 一起抹掉。
 *
 * 资产与文件夹各持一个槽 —— 以前是同一套 20 行逻辑写两遍，`invalidate()` 还要
 * 手工维护 6 个字段；新增第三种数据源时不必再抄一遍。
 */
class LatestRequest {
  private seq = 0
  private pending: Promise<void> | null = null
  private currentKey = ''

  /** 在途请求（`ready` 用它等数据，而不只是等渲染）。 */
  get inflight(): Promise<void> | null {
    return this.pending
  }

  run(
    key: string,
    load: (isCurrent: () => boolean) => Promise<void>,
    onSettle?: () => void,
  ): Promise<void> {
    // 同一组参数已经在飞 ⇒ 复用（别并发打两次）。
    if (this.pending && this.currentKey === key) return this.pending
    const seq = ++this.seq
    const isCurrent = (): boolean => seq === this.seq
    const run = load(isCurrent).finally(() => {
      if (!isCurrent()) return
      this.pending = null
      this.currentKey = ''
      onSettle?.()
    })
    this.pending = run
    this.currentKey = key
    return run
  }

  /**
   * 让在途请求作废：下一次 `run` 一定发新请求。
   *
   * 只置空 pending 是不够的 —— 旧响应的 `seq` 仍等于当前代，它照样会写 state。
   */
  invalidate(): void {
    this.seq += 1
    this.pending = null
    this.currentKey = ''
  }
}

export class ListController implements ReactiveController {
  items: Asset[] = []
  folders: Folder[] = []
  total = 0

  private readonly assets = new LatestRequest()
  private readonly folderList = new LatestRequest()

  constructor(private readonly host: ListHost) {
    host.addController(this)
  }

  /**
   * 元素从文档里摘掉时作废在途请求。
   *
   * ⚠️ 不只是省一次无用写入：摘掉之后 `requestUpdate()` 仍会排队，迟到的响应
   *    会去改一个已经不可见的 state。作废之后 `seq` 不相等，`.then` 直接返回。
   */
  hostDisconnected(): void {
    this.invalidate()
  }

  /** 是否正在加载资产（由在途请求推导，不另存第二份状态）。 */
  get loading(): boolean {
    return this.assets.inflight !== null
  }

  /** 在途请求（`ready` 用它等数据，而不只是等渲染）。 */
  get inflight(): Array<Promise<void>> {
    return [this.assets.inflight, this.folderList.inflight].filter(
      (p): p is Promise<void> => p !== null,
    )
  }

  /** 拉一页资产（首页 / 翻页）。 */
  fetchAssets(): Promise<void> {
    const q = this.host.listQuery()
    /*
     * ⚠️ 指纹直接由请求参数派生：`offset` 已经等价编码了「第几页」，
     *    任何会改变响应内容的字段都天然在里面 —— 不会出现「两份清单忘了同步」。
     */
    const run = this.assets.run(
      JSON.stringify(q),
      (isCurrent) =>
        this.host
          .makeClient()
          .list({
            kind: q.kind || undefined,
            q: q.q || undefined,
            prefix: q.prefix || undefined,
            /*
             * ⚠️ 搜索是**全局**的（Q17）：搜索时**不传** `folder`。
             *    非搜索态必须传 —— 包括空串（= 只要根），否则「根」会退化成「全部」。
             */
            ...(q.q ? {} : { folder: q.folder }),
            limit: q.limit,
            offset: q.offset,
            // 排序原样发给服务端（R15 / v0.6.0）—— 本地不重排，见 `sort` 字段的注释。
            sort: q.sort,
            order: q.order,
          })
          .then((pageResult) => {
            // 过期响应：导航已经变过 ⇒ 整条丢弃（items / total / errorText 都不写）。
            if (!isCurrent()) return
            this.items = pageResult.items
            this.total = pageResult.total
            this.host.clearError()
            this.touch()
          })
          .catch((caught: unknown) => {
            if (!isCurrent()) return
            this.host.fail(caught)
          }),
      // loading 由 `assets.inflight` 推导 ⇒ 结算后刷一次，模板才会重读它。
      () => this.touch(),
    )
    // 启动（或复用同一轮）时也刷一次：加载态是推导出来的，得让模板重新读。
    this.touch()
    return run
  }

  /** 拉当前文件夹的直接子级（R16）。搜索态不显示文件夹块。 */
  fetchFolders(): Promise<void> {
    const q = this.host.foldersQuery()
    if (q.searching) {
      this.folders = []
      this.touch()
      return Promise.resolve()
    }
    return this.folderList.run(JSON.stringify(q), (isCurrent) =>
      this.host
        .makeClient()
        .listFolders({ parent: q.parent, kind: q.kind || undefined })
        .then((list) => {
          if (!isCurrent()) return
          this.folders = list.items
          this.touch()
        })
        .catch(() => {
          // 文件夹列表失败不该把整个面板打成错误态：资产还能选。
          if (!isCurrent()) return
          this.folders = []
          this.touch()
        }),
    )
  }

  /** 资产与文件夹一起拉（浏览态）；搜索态由 element 先把文件夹块清空。 */
  fetchAll(): Promise<void> {
    return Promise.all([this.fetchAssets(), this.fetchFolders()]).then(() => undefined)
  }

  /**
   * 重新拉第一页。
   *
   * ⚠️ 只清 state 不够：`fetchAssets` 会在「同参数且仍有 pending」时复用旧请求，
   *    上传 / 改名 / 删除之后就会看到**变更前**的列表。代际号必须在这里也自增，
   *    否则旧响应的 `isCurrent()` 仍为真，它仍会写进 state。
   */
  async reload(): Promise<void> {
    this.invalidate()
    this.items = []
    this.folders = []
    this.total = 0
    this.touch()
    await this.fetchAll()
  }

  /** 让在途的列表请求全部作废：下一次 `fetchAssets` / `fetchFolders` 一定发新请求。 */
  invalidate(): void {
    this.assets.invalidate()
    this.folderList.invalidate()
  }

  /** 状态变了就通知宿主重渲染。 */
  private touch(): void {
    this.host.requestUpdate()
  }
}
