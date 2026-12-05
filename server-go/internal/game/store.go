// 本文件是 game 包的装配与持久化入口：Store 定义、只读数据/存档读写、
// 岛屿进度的读改写辅助。业务规则在各自的域文件里。
package game

import (
	"encoding/json"
	"log"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"time"

	"di7d/server/internal/applog"
	"di7d/server/internal/gamedata"
	"di7d/server/internal/jsonfile"
)

// Store 是游戏状态的入口：既持有目录，也持有“时间”和“随机数”这两个外部输入。
//
// 时间与随机数之所以做成字段，是因为几乎所有业务规则都依赖它们：
// 尸群倒计时、开箱计时、商店每日刷新、掉落随机。直接调 s.now()/rand
// 会让这些规则无法确定性测试，只能靠等待真实时间流逝。
type Store struct {
	DataDir  string
	SavesDir string

	// AccountID 是这份存档所属的账号 id，客户端拿它当 profileId。
	// 为空时按默认账号处理（见 playerID），测试夹具就是这种形态。
	AccountID string

	// Data 是 server/ 下只读数据的强类型模型，启动时加载一次。
	// 新增代码一律走它；s.data() 保留给还没迁移的调用点。
	// 多账号共享同一份，见 AccountTable.storeLocked。
	Data *gamedata.Data

	// clock 返回"现在"。nil 时回落到 s.now()。
	clock func() time.Time
	// randIntn 返回 [0,n) 的整数。nil 时回落到 rand.Intn。
	randIntn func(n int) int
	// randFloat 返回 [0,1) 的浮点数。nil 时回落到 rand.Float64。
	randFloat func() float64

	// dataMu/dataCache 是只读游戏数据的进程内缓存。
	// islands_data.json 有 300KB+，每个请求要读它十几次；
	// 不缓存的话每次都要重新读盘并解析 JSON。
	dataMu    sync.RWMutex
	dataCache map[string]map[string]any

	// dailyMu/dailyKey 保护每日重置：同一营业日只执行一次。
	// Handler 已经串行化请求，但 Store 也可能被测试/工具直接使用，锁仍必要。
	dailyMu  sync.Mutex
	dailyKey string

	// cardOnce 保证 card_unlocks 的校验只做一次；cardMax 是表里的最高解锁序号
	// （-1 表示表为空），用于把岛屿索引夹进客户端真实存在的区间。
	cardOnce sync.Once
	cardMax  int
}

// New 创建一个 Store：dataDir 放只读游戏数据，savesDir 放可写存档。
//
// 数据表加载失败直接返回错误：半份数据启动起来只会在第一个请求上炸，
// 不如在启动时把错的那张表名报出来。
func New(dataDir, savesDir string) (*Store, error) {
	data, err := gamedata.Load(dataDir)
	if err != nil {
		return nil, err
	}
	return &Store{DataDir: dataDir, SavesDir: savesDir, Data: data, AccountID: LocalAccountID}, nil
}

// MustNew 是测试与一次性工具用的宽松构造：缺表留空，只有 JSON 语法错误才 panic。
func MustNew(dataDir, savesDir string) *Store {
	data, err := gamedata.LoadLoose(dataDir)
	if err != nil {
		panic("加载游戏数据失败: " + err.Error())
	}
	return &Store{DataDir: dataDir, SavesDir: savesDir, Data: data, AccountID: LocalAccountID}
}

// playerID 返回这份存档所属账号的 profileId。
//
// 客户端会把它填进所有 {profileId} 路径段，事件归属、营地主人也用它判断；
// AccountID 为空的手工 Store（测试夹具）回落到默认账号。
func (s *Store) playerID() string {
	if s.AccountID != "" {
		return s.AccountID
	}
	return LocalAccountID
}

// now 是包内唯一的取时间入口。统一用 UTC，避免服务器本地时区影响倒计时。
func (s *Store) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now().UTC()
}

// randN 是包内唯一的取随机整数入口。
func (s *Store) randN(n int) int {
	if n <= 0 {
		return 0
	}
	if s.randIntn != nil {
		return s.randIntn(n)
	}
	return rand.Intn(n)
}

// randF 是包内唯一的取随机浮点数入口。
func (s *Store) randF() float64 {
	if s.randFloat != nil {
		return s.randFloat()
	}
	return rand.Float64()
}

// WithClock 替换时间源，返回自身便于链式调用；只应在测试里使用。
func (s *Store) WithClock(clock func() time.Time) *Store {
	s.clock = clock
	// 换时间源后营业日可能完全不同，清掉缓存让下次 DailyTick 重新判定。
	s.dailyKey = ""
	return s
}

// WithRand 替换随机源，返回自身便于链式调用；只应在测试里使用。
func (s *Store) WithRand(intn func(int) int, float func() float64) *Store {
	s.randIntn = intn
	s.randFloat = float
	return s
}

const (
	TutorialIsland = "5dd065cdce6f9fa469755238ff44af37"
	Island1        = "32d076732bc8f2a4ea70fffb3bb9b936"
	CoinGUID       = "0404921f06bb1ca46a90555443fcbb91"
	MetalGUID      = "544b05124b0e85a4a8101bca4c6bc21f"
	GemsGUID       = "c245f78c0be83be43b34656f0a25b4a0"
	SurvivorsGUID  = "312e4b7c81f49b7458dfef84e9058b96"
	WorkerGUID     = "955f65c2f40709148a3eeff4da18d7dc"
	BarricadeGUID  = "051b073c8e8a6214fb34382e9271e37e"
	TurretGUID     = "ce3da73cf3d46bc4e815ad27d048248a"
	FlamerGUID     = "8c99ddd78150d4e468661107bab51b57"
	ShipDefGUID    = "acaca6ca13b15764d966a9aaa41c696d"
	CannonGUID     = "9e61fe7e87c8db3408b6209179a9af1f"
	ThrasherGUID   = "a177b6af12bd02d4090deca8840eb322"
	SlicerGUID     = "ed9f562f3da85ab4bb69ae61b1160dda"
	HeroGUID       = "454951d645b56834d8c7996375c79126"
	WeaponGUID     = "6dcb65933b60da648a8a57fb8c25f67c"
	HealthpackGUID = "cf4b6de613e002f40bdaec5977e138da"
	GrenadeGUID    = "d8e6b1748e4dcf849b25cd5266a2d70c"
	MarshandaGUID  = "ef4d8e0e50f1b4447bec603c6928dcb1"
	KrisGUID       = "ed3d8846b1978f64b99b213cc66e606a"
	// BasicBoxGUID 是原版 MetaGameGlobalConfig.BasicBox（GachaBox_BoxCycle_Silver，
	// 显示名 Ordinary Suitcase 普通手提箱）。营地尸群胜利补箱子时在它和
	// SuperiorBoxGUID（特级金箱）之间随机，与尸群类型无关。
	BasicBoxGUID = "ff7bcd9f4bbda514fbf806a048cdf77a"
	// SuperiorBoxGUID 是原版 GachaBox_BoxCycle_Gold（显示名 Superior Suitcase 特级手提箱）。
	SuperiorBoxGUID = "b3704e54b8f632f468ea6142acf45494"
)

// readMap 读取并解析一个 JSON 文件；文件不存在或解析失败时返回空 map，
// 调用方按缺省值处理（读失败属于正常路径，不阻塞启动）。
func readMap(file string) map[string]any { return jsonfile.ReadMap(file) }

// data 读取 DataDir 下的只读游戏数据，按文件名缓存。
//
// 只读数据在进程生命周期内不会变化，所以解析一次即可；修改数据文件后需要重启服务。
// 返回值是共享对象，调用方只能读、不能改——所有调用点都只做 obj/num/arr 取值。
func (s *Store) data(name string) map[string]any {
	s.dataMu.RLock()
	cached, ok := s.dataCache[name]
	s.dataMu.RUnlock()
	if ok {
		return cached
	}
	m := readMap(filepath.Join(s.DataDir, name))
	if len(m) == 0 {
		// 兼容拆分前的数据目录：只有 islands_data.json 时就地拆分，不必重跑生成器。
		if legacy := s.splitLegacyIslandsData(name); legacy != nil {
			m = legacy
		}
	}
	s.dataMu.Lock()
	if s.dataCache == nil {
		s.dataCache = make(map[string]map[string]any, 8)
	}
	s.dataCache[name] = m
	s.dataMu.Unlock()
	return m
}

// splitLegacyIslandsData 从合并版 islands_data.json 里取出拆分后应属 name 的部分。
//
// 2026-10-24 把“全局参数 + 13 座岛”的单文件拆成了
// islands_config.json（全局参数）与 islands.json（逐岛定义）。
// 保留这个回退，是为了让旧备份/旧部署目录仍能直接启动。
func (s *Store) splitLegacyIslandsData(name string) map[string]any {
	legacy := readMap(filepath.Join(s.DataDir, "islands_data.json"))
	if len(legacy) == 0 {
		return nil
	}
	switch name {
	case "islands.json":
		return obj(legacy["islands"])
	case "islands_config.json":
		cfg := make(map[string]any, len(legacy))
		for k, v := range legacy {
			if k == "islands" {
				continue
			}
			cfg[k] = v
		}
		return cfg
	}
	return nil
}

// islandDefs 返回 13 座岛的静态定义，键为 configId。
//
// 这是迁移期的兼容入口：Profile 视图还按 map 取值（协议层重构时一并替换）。
// 新代码用 Islands()。
func (s *Store) islandDefs() map[string]any { return s.data("islands.json") }

// Islands 返回强类型的岛屿定义表。
func (s *Store) Islands() map[string]*gamedata.Island { return s.Data.Islands }

// IslandDef 按 configId 取一座岛的静态定义；不存在返回 nil。
func (s *Store) IslandDef(configID string) *gamedata.Island { return s.Data.Islands[configID] }

// config 返回全局平衡参数（已经强类型化）。
func (s *Store) config() *gamedata.Config { return s.Data.Config }

// save 读取 SavesDir 下的存档文件。
func (s *Store) save(name string) map[string]any { return readMap(filepath.Join(s.SavesDir, name)) }

// writeMap 以紧凑 JSON 原子写入文件（先临时文件再 rename）。
// 生产路径走 writeSave/writeSaveRaw（带日志与 diff）；这个保留给测试夹具。
func writeMap(file string, m map[string]any) error { return jsonfile.Write(file, m) }

// writeSave 以紧凑 JSON 原子写入 SavesDir 下的存档；失败会打日志并返回错误。
// 调用点大多用 _ = 忽略返回值，但至少不会静默丢失写入失败。
func (s *Store) writeSave(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		log.Printf("序列化存档失败 %s: %v", name, err)
		return err
	}
	return s.writeSaveRaw(name, b)
}

// writeSaveRaw 原子写入已序列化的存档，并把“旧内容 → 新内容”的字段级 diff
// 记进日志（applog 的 SAVE 行）。日志本身失败不影响写入结果。
//
// 写之前读一次旧文件：存档都很小（最大 6KB），换来进程被杀后仍能查到
// “哪一次请求把 survivors 从 4 改成了 3”。
func (s *Store) writeSaveRaw(name string, raw []byte) error {
	path := filepath.Join(s.SavesDir, name)
	old, _ := os.ReadFile(path) // 新存档/读失败时 diff 会显示为全新增
	if err := jsonfile.WriteRaw(path, raw); err != nil {
		log.Printf("写入存档失败 %s: %v", name, err)
		return err
	}
	applog.Save(name, old, raw)
	return nil
}

// saveSchemaVersion 是 islands_progress.json 中每座岛存档的结构版本。
//
// 改动存档字段（重命名、改语义、拆分）时把它 +1，并在 migrateIslandProgress
// 里补一段对应升级逻辑；业务代码只面对当前版本的形状。
//
// v2：尸群增加 legMs（单段行军时长）。改 roadHours 之前生成的尸群没有该字段，
// 读档时按新节奏换算一次，否则在途尸群会继续用旧节奏走完（抵达时间不变短、也不变长）。
//
// v3：事件栏改为账本（eventLog）。旧的 raidEvents 迁进账本，现存尸群补 9/10，
// 之后 eventLog 是 islandEvents 的唯一来源；迁移在 seedEventLog 里完成。
// v4：事件归属（playerProfileId）按营地主人填。v3 一律写 1001，会把无主 AI 营地
// 说成“我的营地”；migrateEventOwners 修正现存尸群对应的事件。
// v5：清掉没有归属的 9/10（客户端会渲染成 "{0}"），规则同 migrateEventOwners。
// v6：侧任务记录模式/档位/奖励（mode/tier/rewards，按岛屿 IslandMissionRewards 锁定），
// 并新增限时任务（事件尸群）：eventHorde / eventAnchorAt / eventSeq。
// 老存档缺这些键时由业务层按当前阶段补齐（侧任务奖励现算、事件从最早事件时间起算），
// 不需要一次性改写。
const saveSchemaVersion = 6

// loadIslandProgress 读取某座岛的进度对象（不存在时返回空对象），
// 读取时就地升级到当前存档版本，业务层不必再写兼容分支。
func (s *Store) loadIslandProgress(cfg string) map[string]any {
	p := obj(s.save("islands_progress.json")[cfg])
	ver := num(p["schemaVersion"])
	needSeed := len(p) > 0 && ver < 3
	needOwners := len(p) > 0 && ver < 5
	if len(p) > 0 && ver < 2 {
		// 先按新节奏换算在途尸群并落盘，再向下走；顺序反了就再也判断不出
		// “需要换算”。只在这一版升级时写一次，之后 schemaVersion>=2 直接跳过。
		if s.repaceInFlightHordes(cfg, p) {
			s.saveIslandProgress(cfg, p)
		}
	}
	migrateIslandProgress(p)
	// survivor 尸群的历史奖励里没有 Currency_Survivors（旧逻辑只在结算时兜底），
	// 任务卡会少画「幸存者×1」；营地尸群的钞票则要在改表后重新对上。
	// 两个回填都幂等，合并成一次落盘，避免连续写两遍存档。
	rewardsFixed := s.backfillSurvivorHordeRewards(p)
	if s.backfillHordeCoins(cfg, p) {
		rewardsFixed = true
	}
	if rewardsFixed {
		s.saveIslandProgress(cfg, p)
	}
	// 事件账本必须在 migrate 之后补：migrate 会把版本号盖成当前版本，
	// 版本号判断要提前记下来，否则永远进不来。
	if needSeed && s.seedEventLog(cfg, p) {
		s.saveIslandProgress(cfg, p)
	}
	if needOwners && s.migrateEventOwners(cfg, p) {
		s.saveIslandProgress(cfg, p)
	}
	return p
}

// repaceInFlightHordes 把没有 legMs 的在途尸群换算到当前 roadHours，
// 返回是否真的改写过（调用方据此决定要不要落盘）。
//
// 只改时间、不改位置：按“已走完总行程的比例”重算出发时间，因此客户端
// 插值出来的世界位置不变，只有 ETA 变长（或变短）。已抵达的尸群不动
// （它们的 arrivalAt 是袭击倒计时的起点，改了会让倒计时跳变）。
func (s *Store) repaceInFlightHordes(cfg string, p map[string]any) bool {
	nowMs := s.now().UnixMilli()
	leg := s.roadSegment()
	if leg <= 0 {
		return false
	}
	list := raidHordes(p)
	changed := false
	for i := range list {
		h := &list[i]
		if h.LegMs > 0 || h.DepartureAt <= 0 || h.ArrivalAt <= nowMs {
			continue // 已经是新格式，或已经抵达（含抵达后的袭击窗口）
		}
		route := s.roadPath(cfg, h.Spawn, h.Target)
		if len(route) == 0 {
			continue
		}
		oldTotal := h.ArrivalAt - h.DepartureAt
		if oldTotal <= 0 {
			continue
		}
		progress := float64(nowMs-h.DepartureAt) / float64(oldTotal)
		if progress < 0 {
			progress = 0
		}
		if progress > 1 {
			progress = 1
		}
		newTotal := leg.Milliseconds() * int64(len(route))
		h.DepartureAt = nowMs - int64(progress*float64(newTotal))
		h.ArrivalAt = h.DepartureAt + newTotal
		h.LegMs = leg.Milliseconds()
		changed = true
		log.Printf("repace horde=%s legs=%d progress=%.2f eta=%s",
			h.ID, len(route), progress,
			time.Duration(h.ArrivalAt-nowMs)*time.Millisecond)
	}
	if changed {
		setRaidHordes(p, list)
	}
	return changed
}

// migrateIslandProgress 把旧存档升级到 saveSchemaVersion。
//
// 必须是幂等的：每次读存档都会跑一遍，且只有写回时才落盘。
//
// v0 → v1：缺字段补默认值，不改动任何已有数据。
// v1 → v2：尸群增加 legMs；在途尸群的换算由 repaceInFlightHordes 完成
// （需要读岛屿数据与当前 roadHours，所以放在 loadIslandProgress 里做）。
// v2 → v3：事件栏账本 eventLog；由 seedEventLog 完成（需要岛屿定义与好友营地，
// 同样放在 loadIslandProgress 里做），本函数只负责盖版本号。
func migrateIslandProgress(p map[string]any) {
	if len(p) == 0 {
		return
	}
	if num(p["schemaVersion"]) < 1 {
		// v0 的存档可能缺 survivors/metal（早期版本只在用到时才写），
		// 补齐默认值，避免后续 num() 读到 0 时语义不清。
		if _, ok := p["survivors"]; !ok {
			p["survivors"] = 0
		}
		if _, ok := p["metal"]; !ok {
			p["metal"] = 0
		}
		// raidHordes 必须是数组，否则各处的 arr() 会得到 nil，
		// 追加尸群时出现 nil map 写入的边界问题。
		if _, ok := p["raidHordes"].([]any); !ok {
			p["raidHordes"] = []any{}
		}
	}
	p["schemaVersion"] = saveSchemaVersion
}

// saveIslandProgress 把某座岛的进度写回 islands_progress.json，其余岛保持不动。
func (s *Store) saveIslandProgress(cfg string, p map[string]any) {
	// 落盘前统一盖章：新建的岛屿对象也带上版本号，避免“新档老档混着”。
	p["schemaVersion"] = saveSchemaVersion
	all := s.save("islands_progress.json")
	all[cfg] = p
	_ = s.writeSave("islands_progress.json", all)
}

// updateIslandProgress 对某座岛的进度做“读-改-写”；fn 返回 false 时跳过写入。
func (s *Store) updateIslandProgress(cfg string, fn func(p map[string]any) bool) {
	all := s.save("islands_progress.json")
	p := obj(all[cfg])
	if !fn(p) {
		return
	}
	all[cfg] = p
	_ = s.writeSave("islands_progress.json", all)
}
