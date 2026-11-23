# Triage 标签

Skills 使用五个 canonical triage roles。这个文件把这些 roles 映射到此 repo issue tracker 中实际使用的 label 字符串。

| Label in mattpocock/skills | Label in our tracker | Meaning                                  |
| -------------------------- | -------------------- | ---------------------------------------- |
| `needs-triage`             | `needs-triage`       | Maintainer needs to evaluate this issue  |
| `needs-info`               | `needs-info`         | Waiting on reporter for more information |
| `ready-for-agent`          | `ready-for-agent`    | Fully specified, ready for an AFK agent  |
| `ready-for-human`          | `ready-for-human`    | Requires human implementation            |
| `wontfix`                  | `wontfix`            | Will not be actioned                     |

当某个 skill 提到 role（例如 "apply the AFK-ready triage label"）时，使用此表中对应的 label 字符串。

编辑 "Label in our tracker" 列，使其匹配你实际使用的 vocabulary。

> 本 repo 用的是**本地 markdown tracker**（见 `issue-tracker.md`）⇒ 这五个字符串不是 Gitee label，而是 issue 文件里 `Status:` 行的取值。
> 现在 tracker 里没有别的标签词汇，所以保持与 role 同名。

## `.out-of-scope/` 拒绝知识库

`triage` 把**被拒绝的 enhancement** close 掉时会写 `.out-of-scope/<concept>.md`，triage 开始时也会读它做去重。

- 位置：**仓库根** `.out-of-scope/` —— `triage` skill 硬编码读这个路径，挪进 `.scratch/` 就读不到。
- 入库策略：**不入库**（`.gitignore` 整目录忽略），与 `.scratch/` 同为**本机私有**。
- 只记被拒绝的 enhancement；「已经实现」的不写（见 triage skill 的 `OUT-OF-SCOPE.md`）。
