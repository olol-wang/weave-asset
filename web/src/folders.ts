/**
 * 素材文件夹（R13 的**逻辑路径**）的纯工具。
 *
 * ⚠️ 与鉴权里的 `storage_prefix` 是两件事：这里的路径只进库表 `folders`、
 * 不参与落盘寻址（`storage_path` 是 ULID 派生的 `YYYY/MM/<id>.<ext>`）。
 */

/** 拼文件夹路径（`''` = 根；两侧都不留多余斜杠）。 */
export function joinFolder(parent: string, child: string): string {
  const head = parent.replace(/^\/+|\/+$/g, '')
  const tail = child.replace(/^\/+|\/+$/g, '')
  if (!head) return tail
  if (!tail) return head
  return `${head}/${tail}`
}

/** 路径 → 面包屑分段。 */
export function splitFolder(path: string): string[] {
  return path ? path.split('/').filter(Boolean) : []
}
