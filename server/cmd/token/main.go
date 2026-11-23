// Command token 签一个 HS256 测试令牌。
//
// 服务**只验签、不管用户**（auth.md §1）⇒ 令牌一律由宿主签发。
// 这个命令是**开发 / 运维自测**用的 helper：真实宿主按自己的方式签即可
// （声明结构见 `spec/auth.md` §2：`sub` / `scope` / `storage_prefix` / `iat` / `exp`）。
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func main() {
	secret := flag.String("secret", os.Getenv("WEAVE_ASSET_SECRET"), "HS256 共享密钥（也可用 WEAVE_ASSET_SECRET）")
	scopes := flag.String("scopes", "asset:read,asset:write", "scope 列表（逗号分隔）")
	subject := flag.String("sub", "u_dev", "宿主用户 id（仅用于审计，服务不解释它）")
	prefix := flag.String("storage-prefix", "", "**存储目录**前缀限制（形如 2026/11；空 ＝ 全部目录）")
	legacyFolder := flag.String("folder", "", "已废弃：请改用 -storage-prefix（保留是为了不打断旧脚本）")
	ttl := flag.Duration("ttl", time.Hour, "令牌有效期")
	flag.Parse()

	/*
	 * ⚠️ 密钥走命令行会留在 shell history 与 `ps` / 进程列表里（审计 F-23）。
	 * 不禁止（旧脚本会断），但明确警告一次：推荐 `export WEAVE_ASSET_SECRET=…` 后省略参数。
	 */
	secretFromFlag := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "secret" {
			secretFromFlag = true
		}
	})
	if secretFromFlag {
		fmt.Fprintln(os.Stderr, "⚠️ 不建议用 -secret 传密钥：它会留在 shell history 与进程列表里，建议 export WEAVE_ASSET_SECRET=… 后省略该参数")
	}

	if *secret == "" {
		fmt.Fprintln(os.Stderr, "缺少密钥：给 -secret 或设 WEAVE_ASSET_SECRET")
		os.Exit(2)
	}
	// 旧名兼容：给 -folder 也认，但要明确告诉人「它约束的是存储目录，不是素材文件夹」。
	if *legacyFolder != "" {
		fmt.Fprintln(os.Stderr, "⚠️ -folder 已废弃：它约束的是**存储目录前缀**（不是素材文件夹），请改用 -storage-prefix")
		if *prefix == "" {
			*prefix = *legacyFolder
		}
	}
	scopeList := make([]string, 0, 4)
	for _, s := range strings.Split(*scopes, ",") {
		if s = strings.TrimSpace(s); s != "" {
			scopeList = append(scopeList, s)
		}
	}
	claims := jwt.MapClaims{
		"sub":   *subject,
		"scope": scopeList,
		"exp":   time.Now().Add(*ttl).Unix(),
	}
	if *prefix != "" {
		claims["storage_prefix"] = *prefix
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(*secret))
	if err != nil {
		fmt.Fprintf(os.Stderr, "签令牌失败: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(token)
}
