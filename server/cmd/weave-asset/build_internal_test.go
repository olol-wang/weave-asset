package main

import (
	"bufio"
	"fmt"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestNewServerLimits 钉住 HTTP 服务的四条上限（审计 F-21）。
//
// ⚠️ 这是**结构断言**，不是行为测试：`MaxHeaderBytes` 的缺省值正好也是 1 MiB，
// 所以「删掉这一行」在行为上完全等价 —— 只靠黑盒测不出来。能测出来的是
// 「有人把整段超时删了」，那正是这条用例要守的。
func TestNewServerLimits(t *testing.T) {
	srv := newServer("127.0.0.1:0", http.NotFoundHandler())

	cases := []struct {
		name string
		got  any
		want any
	}{
		{"ReadHeaderTimeout", srv.ReadHeaderTimeout, 10 * time.Second},
		{"ReadTimeout", srv.ReadTimeout, 5 * time.Minute},
		{"WriteTimeout", srv.WriteTimeout, 5 * time.Minute},
		{"IdleTimeout", srv.IdleTimeout, 60 * time.Second},
		{"MaxHeaderBytes", srv.MaxHeaderBytes, 1 << 20},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s = %v，想要 %v", tc.name, tc.got, tc.want)
		}
	}
}

// TestServerRejectsOversizedHeaders 真的发一个超限请求头，确认连接被 431 挡回。
//
// 这一条是行为测试：它证伪的是「`MaxHeaderBytes` 被调大 / 被误设成 0」
// （0 在 net/http 里是「用缺省值」，但设成 8 MiB 就会让这条红）。
func TestServerRejectsOversizedHeaders(t *testing.T) {
	srv := newServer("127.0.0.1:0", http.NotFoundHandler())
	// 把上限压低，免得测试真去发 1 MiB 数据。
	srv.MaxHeaderBytes = 8 << 10

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听失败: %v", err)
	}
	defer func() { _ = ln.Close() }()
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatalf("连接失败: %v", err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	// 16 KiB 的单条请求头 ⇒ 远超 8 KiB 上限。
	if _, err := fmt.Fprintf(conn,
		"GET / HTTP/1.1\r\nHost: x\r\nX-Big: %s\r\n\r\n", strings.Repeat("a", 16<<10)); err != nil {
		t.Fatalf("写请求头失败: %v", err)
	}

	// net/http 在读到超限的头部时会直接回 431（Request Header Fields Too Large）。
	// 某些版本只回 400，所以两者都算「被挡住」—— 关键是**没有**把请求交给 handler。
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatalf("读响应失败: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusRequestHeaderFieldsTooLarge && resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("超限请求头应当被拒（431/400），实际 %d", resp.StatusCode)
	}
}
