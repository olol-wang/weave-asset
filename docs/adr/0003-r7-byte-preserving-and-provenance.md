# R7 取「保字节」口径 ＋ 与 cms-kny 的差异显式登记

Status: accepted

2026-11-20 逐条核对 cms-kny 的实现后发现：**spec 声称「从 cms-kny 原样搬出的规格」这句话不成立** —— 15 处出入。
其中最要紧的一条是 R7：spec 要求「剥离 EXIF 后**图像数据一个字节都不改**」，而 cms-kny 对 JPEG/PNG/GIF 一律
decode→encode **重编码**（JPEG 质量 90），只有 WebP 才做段级摘除。

**决定**：weave-asset 按 **spec 的保字节口径**实现（R7 不动），并把两者的差异**显式登记**在
[`spec/provenance.md`](../../spec/provenance.md)；A7 的验收口径从「与 cms-kny 字节级一致」改为
「**有意差异已登记 ＋ cms-kny 现有测试继续全绿**」。

## 为什么选保字节而不是对齐 cms-kny

- 重编码＝**上传即降质**（JPEG 质量 90 重算）。契约宁可要求实现多写代码，也不要让用户悄悄损失画质。
- 纯 Go 能做到：标准库没有段级 API，但自己写「容器手术」只需约 160 行（JPEG marker 遍历 ＋ PNG `eXIf` ＋ WebP RIFF chunk）。
  ⚠️ 没有成熟的纯 Go 第三方库可选：`dsoprea/go-jpeg-image-structure` 停更且属「重组」，
  `jotadrilo/exif` 是 0 star 新项目且 `Strip` 会连 JFIF/XMP/ICC 一起删。
- 字节级一致这条验收口径**本身已被证伪** —— 两种口径不可能同时成立，必须选一个并说清楚。

## Consequences

- 契约向量必须能证伪「是否重新编码」：新增 `pixel_bytes_identical` 断言
  （剥离后文件的图像数据段必须与原始文件逐字节相同）—— 只断言「不含 EXIF」会被重编码的实现蒙混过关。
- 每个实现（Go / .NET / Java / Node）都要自己写段级剥离 ⇒ **契约要多语言都能实现的形状**，不能写成「调用某个库」。
- 「与 cms-kny 的差异」从此是**一等公民**：差异不登记就是 bug（`provenance.md` 是它的真相源）。
