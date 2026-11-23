module gitee.com/juzee_admin/weave-asset/server

go 1.26.0

// 工具链下限（不是语言版本）：1.27.4 起才修掉 GO-2026-6859
// （net/http 的 MaxBytesReader 超限置 Connection: close 与 handler 写头竞态 ⇒ panic）。
// 本机 Go 低于它时，GOTOOLCHAIN=auto 会按这一行自动取 1.27.4。
toolchain go1.27.4

require (
	github.com/aliyun/aliyun-oss-go-sdk v3.0.2+incompatible
	github.com/golang-jwt/jwt/v5 v5.3.1
	github.com/huaweicloud/huaweicloud-sdk-go-obs v3.26.6+incompatible
	github.com/oklog/ulid/v2 v2.1.2
	golang.org/x/image v0.48.0
	modernc.org/sqlite v1.62.0
)

require (
	github.com/dustin/go-humanize v1.1.0 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/ncruces/go-strftime v1.1.0 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	golang.org/x/net v0.63.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
	golang.org/x/time v0.16.0 // indirect
	gopkg.in/check.v1 v1.0.0-20201130134442-10cb98267c6c // indirect
	modernc.org/libc v1.80.1 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.12.1 // indirect
)
