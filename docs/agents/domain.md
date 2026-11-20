# 领域文档

Engineering skills 探索 codebase 时，应如何消费这个 repo 的 domain documentation。

## 布局：single-context

本 repo **不是 monorepo**（无 `pnpm-workspace.yaml` / `package.json` 的 `workspaces` / `packages/*` 等多包信号）⇒ 只有一个 context，词汇表与 ADR 全 repo 唯一：

```
/
├── GLOSSARY.md          ← 全 repo 唯一词汇表
├── docs/
│   ├── adr/             ← 全 repo 唯一 ADR 目录
│   ├── agents/          ← 本 skill 产出的配置（issue tracker / triage labels / domain）
│   └── requirements.md
└── spec/                ← 契约真相源（铁律 1）
```

## 探索前先读取这些

- repo 根目录的 **`GLOSSARY.md`**。
- **`docs/adr/`**：读取与你即将处理区域相关的 ADRs。

如果这些文件不存在，**静默继续**。不要标记缺失；不要提前建议创建。`/domain-modeling` skill（经由 `/grill-with-docs` 和 `/improve-codebase-architecture` 调用）会在 terms 或 decisions 实际被解决时懒创建它们。

> 若将来真的变成 multi-context（根目录出现 `GLOSSARY-MAP.md`），下面的消费规则仍然适用，但布局改为：根目录 `GLOSSARY-MAP.md` 指向每个 context 的 `GLOSSARY.md`，并额外检查 `src/<context>/docs/adr/` 里的 context-scoped 决策。

## 使用 glossary 的词汇

当你的输出命名某个 domain concept 时（issue title、refactor proposal、hypothesis、test name），使用 `GLOSSARY.md` 中定义的 term。不要漂移到 glossary 明确避免的 synonyms。

如果你需要的概念还不在 glossary 中，这是一个信号：要么你正在发明项目没有使用的语言（重新考虑），要么确实存在缺口（为 `/domain-modeling` 记录）。

## 标记 ADR 冲突

如果你的输出与现有 ADR 矛盾，明确指出，而不是静默覆盖：

> _Contradicts ADR-0007 (event-sourced orders), but worth reopening because…_
