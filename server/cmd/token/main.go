// Command token 签一个 HS256 测试令牌。
//
// 服务**只验签、不管用户**（auth.md §1）⇒ 令牌一律由宿主签发。
// 这个命令是**开发 / 运维自测**用的 helper：真实宿主按自己的方式签即可
// （声明结构见 `spec/auth.md` §2：`sub` / `scope` / `folder` / `exp`）。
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
	folder := flag.String("folder", "", "目录前缀限制（空 ＝ 全部目录）")
	ttl := flag.Duration("ttl", time.Hour, "令牌有效期")
	flag.Parse()

	if *secret == "" {
		fmt.Fprintln(os.Stderr, "缺少密钥：给 -secret 或设 WEAVE_ASSET_SECRET")
		os.Exit(2)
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
	if *folder != "" {
		claims["folder"] = *folder
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(*secret))
	if err != nil {
		fmt.Fprintf(os.Stderr, "签令牌失败: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(token)
}
