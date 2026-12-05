# 项目长期记忆（Dead Island 本地私服）

> 详细规则以 `.dsh/AGENT.md` 为唯一入口；这里只留跨会话最容易忘的几条。

- 结构：客户端原版 APK（少量 IL 补丁）+ 原版 OBB + 外置 gamedata；PC 上 `server-go/dead-island-server.exe`
  顶替官方后端，设备通过 `adb reverse tcp:8080` 访问 `127.0.0.1:8080`。
- 业务流程在 `server-go/internal/game/`，HTTP/协议在 `internal/native/`；存档只写 `server/saves/`。
- 每次改服务端都要：gofmt → go vet → go test ./... → `tools\build_go_engine.ps1` → 隔离 :8099 冒烟
  → 主服 :8080 → 真机验证（非战斗界面）。
- 主服用 `启动控制面板.bat` 前台常驻；工具后台跑起来的进程会被会话回收。
- 日志：`logs/server-YYYY-MM-DD.log`（REQ/RES/SAVE/EVT，保留 14 天），进程被杀后从这里复盘；
  `SAVE` 行带字段级 diff，查“谁把 survivors 改了”先看它。
- 幸存者两本账（岛屿进度 + `Currency_Survivors` 库存）必须相等，统一走 `internal/game/survivors.go`。
- 数值真值在 `gamedata/build/gamedesign`（OBB 导出 + 本地补丁），`server/*.json` 是可编辑镜像；不要重建 OBB。
- 客户端补丁是叠加链：`kick → locale(时间单位) → boxui(箱子档位)`，每层基于 `patched/*-final.apk`
  再打；脚本按字节/IL 形状定位，换 APK 先 `--check`，装完回拉 `base.apk` 校验关键字节。
- 箱子档位约定：`GameItemReward.Level = -1` 表示“跟随当前岛”，任务奖励表直接写岛序；
  服务端 `rollBoxRewards(level = 当前岛索引)`，箱子的界面档位应等于服务端档位。
- **教程模式判据**（客户端两条独立开关，任一条错都会表现为“教程没生效”）：
  ① `islands/my.configId` 必须是 `5dd065cd…`；② `campLevel` 必须 < `ShopUnlockCampLevel`(=2)，
  否则 `IslandHud.TutorialDestroyButtons` 不销毁商店按钮。`campLevel` 按 `survivorsNeeded`
  门槛算（教程岛只有 0/1 两档）→ H01–H04 恒为 1、H05 救人后才变 2，**不能写 `stage>0 → 2`**。
- **`camp_items.json` 的键是战斗场景 GUID**（`LevelInstance.GetCurrentLevelGUID()`），
  不是 `campLocation`。写错键 = 服务端“写进去了”玩家营地却是空的。
- **`IslandConfig.StarterTraps` / `StartAmountMetal` 客户端都不消费**（只有字段声明，
  全仓无读取点），预置摆件与起始钢材都必须服务端主动下发。教程岛预置 = 2 台 `Trap_AutoTurret`
  @(25,46)/(22,40)、`metalPaid=0`、`itemId=camp-starter-<x>-<y>`（确定性，别用时间戳）。
- **起始钢材判据是「进度里有没有 `metal` 字段」，不是「有没有该岛条目」**：`processWorld`
  （含 `EnsureRaidHordeCount`）会先给没进过的岛写出只有 sideMissions/raidHordes 的条目。
  `finish/v2` 的下一岛预览必须用 `IslandPreview`（只读），用 `IslandFor` 会把下一岛进度
  提前落盘，令 `createJoin` 判成"已来过"而一颗钢材都不发（2026-12-01 的 bug）。
  **口径：只在解锁新岛时发一次；返回旧岛不补发、也不重置余额**（`metal` 字段已存在 ⇒ 直接返回）。
- **客户端 `Island.Client.Config` 已有值时不发 `createJoin`**：实测整轮教程只有 `islands/my`
  与 `playerProfiles/my`。任何“进岛时做一次”的初始化都不能只挂在 `JoinIsland` 上，
  要么挂 `Profile`（每次登录/开战都拉），要么做成读取侧幂等兜底。
- 改快照类测试后若同一用例反复失败，先查输出里有没有时间戳/随机 id（如 `UnixNano()`）。
- **教程尸群必须“在途”**：`campLevel<=1` 时客户端 `IslandVisual.OverrideHordePositionForTutorial`
  会按 `TutorialSteps[].HordeRoadPosition` 改写 arrivalTime 与 destination，但**不改 locationId**。
  服务端若说 `locationId == 营地`（已抵达），尸群会浮在半路。H03 位置错误即此。
- **TutorialSteps 真值在 OBB 的 `assets/prefabs_globals`**（不在 gamedesign、不在 tutorial 场景包）；
  脚本 `.tmp/dump_tutorial_steps_scene.py`（先跑 `.tmp/extract_tutorial_bundle.py`）。
  11 个步骤、HordeTarget 全是 PlayerCamp、roadPos：H03/H05/H06/H07=0.5、H04=0.0，无 H01/H02。
- **教程箱按阶段下发**：`WinTutorial` stage>=2 才发 box[stage]，`gachaBoxes()` 必须过滤 `hNN <= stage`。
- Python 脚本读中文路径会乱码（`__file__`/`getcwd()` 都不可靠），**在项目根目录用相对路径**运行。
