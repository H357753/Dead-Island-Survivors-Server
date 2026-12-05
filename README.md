# Dead Island Survivors 本地服务端

Android 游戏 Dead Island: Survivors 的本地服务端复活工程。PC 上跑原生 Go 服务端替代官方后端，  
客户端通过 `adb reverse tcp:8080` 连接，含 APK IL 补丁与外置 gamedata 数据管线。

**从这里开始**：[docs/README.md](docs/README.md)（项目概览、三步上手、硬约束、文档地图）

常用入口：

```text
启动控制面板.bat        启动面板（启停服务端、日志、存档、数值）
一键重装游戏.bat        重装 APK / OBB / gamedata
```

服务端启停、日志、存档与数值调整都在面板里；开发时改代码后自动重建重启用
`tools\watch_server.ps1`（原 `监听重启服务器.bat` 已归档）。

文档导航见 [docs/README.md §6](docs/README.md)，归档账本见 [docs/历史归档/过时内容账本.md](docs/历史归档/过时内容账本.md)。

