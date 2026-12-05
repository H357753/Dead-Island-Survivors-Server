# APK 内嵌服务端

> 状态：现行。最后核对：2026-11-27。适用范围：`tools/build_apk_embedded.ps1` 与 `dist-apk/Dead-Island-embedded.apk`。

## 1. 解决什么

原流程要求 PC 上常驻 `dead-island-server.exe`，设备通过 `adb reverse tcp:8080 tcp:8080` 把本机 8080 当真服务器。这带来三个硬依赖：必须有 PC、每次开机都要重新反代、离开电脑就玩不了。

内嵌方案把 Go 服务端编译成 Android 可执行文件，随 APK 一起安装，游戏启动时由 app 自己拉起子进程。客户端连的仍然是 `127.0.0.1:8080`（DLL 里的 `ServerUrl` 早在补丁阶段就改成了这个地址），因此**客户端侧零改动**——服务端只是从「另一台机器上的进程」变成「同一个设备上的进程」。

装完即玩：不需要 PC，不需要 adb，不需要反代。

## 2. 产物

| 产物 | 体积 | 说明 |
|---|---:|---|
| `dist-apk/Dead-Island-embedded.apk` | 49.6 MB | 可直接 `adb install` 签名包 |
| `.tmp/apkbuild/bin/libdi7d-<abi>.so` | 6.9 MB ×2 | Go 服务端交叉编译产物 |

与基线 `patched/Dead-Island-forceflag-final.apk`（32.0 MB）相比多出的 17.6 MB 全部是内嵌资源：服务端表格 1.3 MB、外置 gamedata 17.8 MB、两个 ABI 的服务端二进制 13.9 MB。

## 3. 构建

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File tools\build_apk_embedded.ps1
```

参数：

| 参数 | 默认 | 说明 |
|---|---|---|
| `-Base` | `patched\Dead-Island-forceflag-final.apk` | 基线 APK |
| `-OutApk` | `dist-apk\Dead-Island-embedded.apk` | 产物路径 |
| `-Abis` | `x86,armeabi-v7a` | 目标架构 |
| `-SkipGo` | 关 | 跳过 Go 编译，复用旧二进制（只调 Java 时用） |

耗时约 21 秒（Go 两个架构 + dex 往返 + 签名的合计）。中间文件全在 `.tmp/apkbuild/`，不污染仓库。

安装：

```powershell
tools\platform-tools\adb.exe install -r -d dist-apk\Dead-Island-embedded.apk
```

OBB 仍需单独推送一次（1.1 GB，装不进 APK，也无法重新下载）：

```powershell
tools\platform-tools\adb.exe push apk\main.92507.com.dsfishlabs.disurvivors.obb `
  /sdcard/Android/obb/com.dsfishlabs.disurvivors/main.92507.com.dsfishlabs.disurvivors.obb
```

## 4. 关键设计取舍

### 4.1 二进制放 `lib/<abi>/`，不放 `assets/`

Android 只允许从 `apk_data_file`（安装时系统解压的 `nativeLibraryDir`）执行代码。`assets/` 里的文件由 app 自己解压，落在 `app_data_file`，从 Android 10 起受 W^X 限制**直接拒绝执行**。

所以 Go 二进制命名成 `libdi7d.so` 放进 `lib/`，借系统的 native 库解压机制拿到 `apk_data_file` 上下文与 `755` 权限。实测确认：

```text
/data/app/com.dsfishlabs.disurvivors-*/lib/x86/libdi7d.so
  -rwxr-xr-x u:object_r:apk_data_file:s0
```

### 4.2 只做 32 位，不新增 64 位目录

原版 APK 的 `lib/` 只有 `armeabi-v7a` 和 `x86`，Unity 与 Mono 都没有 64 位版本。**新增 `arm64-v8a` 或 `x86_64` 目录会让系统把 `primaryCpuAbi` 判成 64 位，随后在 64 位目录找不到 `libunity.so`，游戏必然崩溃**。因此只能沿用既有的两个 ABI，Go 按 `GOARCH=386/arm` 交叉编译，恰好覆盖模拟器（x86）与真机（armeabi-v7a）。

顺带的好处：`armeabi-v7a` 能被 arm64 设备通过兼容层运行，真机不需要单独的 64 位包。

### 4.3 `GOOS=linux` 而非 `GOOS=android`

`GOOS=android` 强制要求开 cgo 做外部链接（`android/386 requires external (cgo) linking`），而本机没装 NDK。GOOS=linux 与 android 的系统调用约定一致，`CGO_ENABLED=0` 产出的静态 ELF 可直接在 Android 上跑——已在模拟器实测确认。代价是不能用 Android 特有的 API，但本服务端只用标准库的 `net`/`os`/`http`，无影响。

### 4.4 数据走 `assets/`，启动时解压

服务端表格（15 个 JSON）与外置 gamedata（17.8 MB）都不改代码，打进了 `assets/di7d/`：

```text
assets/di7d/
  version            内容哈希，变了才重新解压
  server/*.json      只读表格 → /data/user/0/<pkg>/files/di7d/server/
  gamedata/*         → /sdcard/Android/data/<pkg>/files/gamedata/
```

有两点必须保持：

- **`saves/` 不进 APK**。存档在 `server/saves/`，玩家资产，跨版本必须保留；解压逻辑刷新表格时显式跳过这个子树。
- **解压顺序**：先起服务端再铺 gamedata。表格只有 1.3 MB 几毫秒就绪，18 MB 的 gamedata 与 Go 进程并行，Unity 的首次请求不必排在它后面。实测从进程启动到 `server ready on 8080` 约 120 ms。

### 4.5 注入点选 `Application.onCreate`

`io.fabric.unity.android.FabricApplication.onCreate` 早于 Unity 初始化，客户端第一个 HTTP 请求发出前 8080 已就绪。改动只有两处，都在 dex 里，不碰 AndroidManifest 与资源：

1. 新增 `com/dsfishlabs/disurvivors/Di7dBoot` 类（含两个匿名内部类）；
2. 在 `FabricApplication.onCreate` 的 `invoke-super` 之后插一行 `invoke-static {p0}, Di7dBoot;->start(Landroid/content/Context;)V`。

引导逻辑在后台线程执行：解压资源 → `ProcessBuilder` 拉起 `libdi7d.so` → 持续抽干子进程输出（防止管道写满把服务端卡死）→ 轮询端口就绪。

## 5. 首次安装后的注意事项

### 5.1 存储权限

`targetSdk=26`，WRITE_EXTERNAL_STORAGE 属危险权限，首次启动会弹「允许 DEAD ISLAND 存储文件」。**必须先同意**，否则游戏停在 `UnityDownloaderActivity`，连服务端都还没到。命令行可免弹窗：

```powershell
adb shell pm grant com.dsfishlabs.disurvivors android.permission.WRITE_EXTERNAL_STORAGE
adb shell pm grant com.dsfishlabs.disurvivors android.permission.READ_EXTERNAL_STORAGE
```

### 5.2 旧凭据会导致 401，必须清两处

客户端把凭据（`AuthInfo`）存成 `keyChainStore.dat`，且**存两份**：内部 `files/` 与外部存储根 `/sdcard/`。`LoadAndroid` 优先读外部那份，所以只清内部等于没清。

从旧部署（adb reverse 时期）升级过来时，服务端账号表是全新的，而客户端还拿着旧 token，表现是冷启动反复 `POST /api/v1/di7d-revival-v1` 返 **401 + errorCode=1**，卡在认证。清两处即可：

```powershell
adb shell rm -f /sdcard/keyChainStore.dat
adb shell rm -f /data/user/0/com.dsfishlabs.disurvivors/files/keyChainStore.dat
```

`pm clear` **不够**——它清 `shared_prefs` 与内部 `files/`，但外部存储根那份是 `sdcard_rw` 域写的，会留下。

清掉后客户端走匿名注册，`anonymousLogin` → `/callback` → `/users/1001` → `islands/my` 正常返回。

### 5.3 重置账号必须两侧一起清，否则教程不触发

`server/saves/accounts.json` 只是**账号表**（id/password/token），它和客户端存档是两套独立状态。只删账号表会留下一份「服务端认为全新、客户端认为有进度」的矛盾状态，典型表现是**进游戏后不播教程，也不切到 Island_1**。

原因是教程标志位存在客户端存档里，且以服务端 savegame 为载体：

- `TutorialTracker.Load()` 读 `ServerSavegame.GetString("TutorialFlags")`，用 4 个 int 拼成 `BitArray`；
- 该键缺失时 `GetString` 返回空串，`"".Split(';')` 只得到 `[""]`，`int.TryParse` 失败后 4 个 int 全是 0，`_Flags` 变成**全 false**；
- 于是客户端既没有「教程已完成」，也没有任何「待执行教程步骤」，`IslandTutorialManager` 走到不播教程的分支。

判定链（`IslandTutorialManager.Initialize`，反编译源码）：`-SkipTutorial` 命令行开关 → `Tutorial.SkipTutorialNextStart` 偏好 → `IsTutorialFinished`（看 `ClientState.FinishedIslands` 是否含教程岛）→ 岛屿配置是否教程岛。前两项默认为假，所以卡点落在教程标志与已完成岛列表的矛盾上。

要让教程完整重来，两侧状态必须一起清：

```powershell
# 1. 停游戏
adb shell am force-stop com.dsfishlabs.disurvivors

# 2. 服务端侧：账号表 + 该账号的整个存档目录
Remove-Item server\saves\accounts.json -Force
Remove-Item server\saves\accounts\1001 -Recurse -Force

# 3. 客户端侧：两处凭据
adb shell rm -f /sdcard/keyChainStore.dat
adb shell rm -f /data/user/0/com.dsfishlabs.disurvivors/files/keyChainStore.dat

# 4. 客户端侧：PlayerPrefs 里缓存的整份 savegame
adb shell pm clear com.dsfishlabs.disurvivors
adb shell pm grant com.dsfishlabs.disurvivors android.permission.WRITE_EXTERNAL_STORAGE
adb shell pm grant com.dsfishlabs.disurvivors android.permission.READ_EXTERNAL_STORAGE
```

第 4 步不可省：`shared_prefs/com.dsfishlabs.disurvivors.v2.playerprefs.xml` 里有一条 `cached_serversavegame`，是**整份 savegame 的 URL 编码副本**，同样缺 `TutorialFlags`。只清服务端存档不清这条，客户端仍会拿旧缓存启动。

各级存档的归属必须分清楚：

| 文件 | 归属 | 删账号表时 |
|---|---|---|
| `saves/accounts.json` | 账号表（id/password/token） | 被删 |
| `saves/accounts/<id>/savegame_<id>.json` | 客户端存档，`TutorialFlags` 在这里 | **留存**，是矛盾来源 |
| `saves/accounts/<id>/islands_progress.json` | 服务端岛屿进度 | 留存 |
| `saves/accounts/<id>/current_island.json` | 当前岛，缺失时默认教程岛 | 留存 |
| `/sdcard/keyChainStore.dat` | 客户端凭据（外部副本） | 留存 |
| `shared_prefs/*.xml` 的 `cached_serversavegame` | 客户端存档缓存 | 留存 |

### 5.4 卸载会清 OBB

`adb uninstall` 会删掉 `/sdcard/Android/obb/<pkg>/`，重装后游戏回到资源下载界面。OBB 官方已下线且无法重建，**升级时用 `install -r -d` 覆盖安装，不要先 uninstall**。

## 6. 验证

装好后按顺序确认：

```powershell
# 1. 二进制已解压且可执行
adb shell "ls -lZ /data/app/com.dsfishlabs.disurvivors-*/lib/x86/libdi7d.so"

# 2. 引导日志
adb logcat -s DI7D:*
#   unpack server data, version=...
#   srv: DI7D native Go server listening on 127.0.0.1:8080
#   server ready on 8080

# 3. 服务端在设备内可达
adb shell "curl -s http://127.0.0.1:8080/api/v1/di7d-revival-v1"

# 4. 请求日志有完整的认证与岛屿链路
adb shell "tail -30 /data/user/0/com.dsfishlabs.disurvivors/files/di7d/logs/*.log"
#   期望看到：
#   POST .../anonymousLogin 302 → EVT auth.register account=1001
#   GET  .../users/1001 200
#   GET  .../islands/hasJoined 200
#   GET  .../islands/my 200
```

服务端日志落在设备私有目录 `files/di7d/logs/server-YYYY-MM-DD.log`，格式与 PC 版一致（`REQ`/`RES`/`SAVE`/`EVT`）。

## 7. 已知限制

| 限制 | 说明 |
|---|---|
| OBB 仍需推送一次 | 1.1 GB，装不进 APK；官方已下线，无法省略 |
| 首次启动需授权 | 存储权限弹窗必须同意，否则卡在下载界面 |
| 改动 dex 属侵入式 | 基线 APK 升级后需要重新跑一次构建；反汇编→注入→汇编在脚本里完成 |
| 面板不可用 | `dead-island-panel.exe` 是 Windows GUI 程序，没有内嵌进 APK；设备端调数值需要改 `server/*.json` 后重打包 |
| 存档位置变了 | PC 版存档在仓库 `server/saves/`，内嵌版在设备 `files/di7d/server/saves/`，两者不互通 |
| SELinux 依机型 | 实测环境为 Permissive。部分厂商 ROM 若对 `apk_data_file` 收紧 exec 策略，子进程会被拒，日志表现为 `server exited early` |

## 8. 脚本与文件

| 路径 | 作用 |
|---|---|
| `tools/build_apk_embedded.ps1` | 一键构建：交叉编译 → 准备 assets → 编译引导类 → dex 注入 → 组装 → 签名 |
| `tools/apk/patch_dex_boot.py` | 对 smali 树注入 `Di7dBoot.start` 调用，幂等，带注入位置校验 |
| `tools/apk/assemble_apk.py` | 以基线 APK 为模板重写 zip：换 dex、加 so、加 assets |
| `tools/apk/extract_entry.py` | 从 APK 取单个条目的原始字节 |
| `tools/apk/java/com/dsfishlabs/disurvivors/Di7dBoot.java` | 引导类源码：解压资源、拉起 Go 子进程、等端口就绪 |
