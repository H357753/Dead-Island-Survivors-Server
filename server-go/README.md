# server-go

Dead Island Survivors 的服务端，纯 Go 实现：不依赖 Bun / Node / goja，无内嵌 JavaScript，
编译产物是单个约 10 MB 的 Windows 可执行文件 `dead-island-server.exe`。

TypeScript 版服务端已退役；`server/` 现在只放游戏数据与存档。

## 构建

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File tools\build_go_engine.ps1
```

脚本会依次执行 `go fmt` / `go test` / `go build`，测试不通过不产出二进制。

## 运行

```text
启动控制面板.bat   → http://127.0.0.1:8090 → 启动服务端
```

或：

```powershell
server-go\dead-island-server.exe -addr :8080 -root . -base http://127.0.0.1:8080
```

未实现的路由返回 501 并在控制台打印 `UNHANDLED`，没有兜底引擎。

## 布局

```text
server-go/
  cmd/di7d-server/main.go   HTTP 入口（参数：-addr / -root / -base / -log）
  internal/game/            业务规则：store / profile / friends / island / horde /
                            battle / box / shop / camp / achievement / transaction / daily
  internal/native/          路由分派与协议细节（Serve → dispatch → serveXxx）
  internal/applog/          日志（REQ / RES / SAVE / EVT，按天切分）
  internal/jsonx/           JSON 取值与序列化小工具
  internal/jsonfile/        存档原子读写
  testdata/golden/          录制的 Profile / Island 响应，供黄金对拍
```

数据与存档仍在 `server/`，字节级兼容 TS 版。

## 测试

```powershell
cd server-go
go test ./...                                # 221 个测试，7 个包
$env:UPDATE_GOLDEN = "1"; go test ./internal/game -run Golden   # 重录黄金样本
```

`go vet ./...` 与 `gofmt -l .` 必须干净。测试策略见 [`docs/历史归档/测试与结构分析.md`](../docs/历史归档/测试与结构分析.md)。
