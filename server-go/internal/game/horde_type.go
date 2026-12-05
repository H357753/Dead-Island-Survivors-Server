// 本文件定义存档中“一股尸群”的结构化表示，用来替代散落各处的
// map[string]any 字段访问。字段名写错在编译期就会报错，而不再是静默取到 0。
//
// 只做“存取转换”，不含业务规则；规则仍在 horde.go。
package game

// Horde 是 islands_progress.json 里 raidHordes[] 的一个元素。
//
// 存档是唯一的真值来源：mapOut() 必须能原样写回 hordeFromMap() 读到的内容，
// 否则老存档会被悄悄改写（例如 raid-17 没有 mutationType，写回时不能凭空补 0，
// 否则 hordeMutationType 的回退逻辑就失效了）。present/extra 两个字段就是为此存在。
type Horde struct {
	ID              string   // 客户端对象 id，形如 horde-i1-raid-17
	Kind            string   // survivor：抵达后打营地；loot：打空营地；boss：Boss 袭击
	Spawn           string   // 出生点 locationId
	Target          string   // 目标营地 locationId
	TargetKind      string   // player（玩家营地）/ other（其他营地）
	MissionConfigID string   // 对应岛屿营地任务的 guid，决定奖励与难度档位
	HordeLevel      int      // 尸群等级：1~3 普通，4 = Boss 模型
	MutationType    int      // EMutationType：0 Zombie / 1 Mutated / 2 Elite / 3 Boss
	HordeSeed       int      // 客户端据此生成尸群外观
	DepartureAt     int64    // 出发时间（毫秒时间戳）
	ArrivalAt       int64    // 抵达目标营地的时间（毫秒时间戳）
	LegMs           int64    // 单段行军时长（毫秒），生成时锁定，见 hordeLegDuration
	Rewards         []Reward // 击败后掉落的物品

	// present 记录原始对象里实际出现过哪些键；nil 表示“由代码新建”，
	// 此时按“非零值才写回”处理。两者共同保证往返无损。
	present map[string]bool
	// extra 保存未建模的键，写回时原样带上，避免升级后丢字段。
	extra map[string]any
}

// 已知键名集中在这里，避免在十几个地方重复手写字符串。
const (
	hordeKeyID              = "id"
	hordeKeyKind            = "kind"
	hordeKeySpawn           = "spawn"
	hordeKeyTarget          = "target"
	hordeKeyTargetKind      = "targetKind"
	hordeKeyMissionConfigID = "missionConfigId"
	hordeKeyHordeLevel      = "hordeLevel"
	hordeKeyMutationType    = "mutationType"
	hordeKeyHordeSeed       = "hordeSeed"
	hordeKeyDepartureAt     = "departureAt"
	hordeKeyArrivalAt       = "arrivalAt"
	hordeKeyLegMs           = "legMs"
	hordeKeyRewards         = "rewards"
)

// hordeKnownKeys 是 Horde 已建模的全部键，用于区分 present 与 extra。
var hordeKnownKeys = []string{
	hordeKeyID, hordeKeyKind, hordeKeySpawn, hordeKeyTarget, hordeKeyTargetKind,
	hordeKeyMissionConfigID, hordeKeyHordeLevel, hordeKeyMutationType,
	hordeKeyHordeSeed, hordeKeyDepartureAt, hordeKeyArrivalAt, hordeKeyLegMs,
	hordeKeyRewards,
}

// hordeFromMap 把存档里的 JSON 对象读成 Horde。
func hordeFromMap(m map[string]any) Horde {
	h := Horde{
		ID:              str(m[hordeKeyID]),
		Kind:            str(m[hordeKeyKind]),
		Spawn:           str(m[hordeKeySpawn]),
		Target:          str(m[hordeKeyTarget]),
		TargetKind:      str(m[hordeKeyTargetKind]),
		MissionConfigID: str(m[hordeKeyMissionConfigID]),
		HordeLevel:      num(m[hordeKeyHordeLevel]),
		MutationType:    num(m[hordeKeyMutationType]),
		HordeSeed:       num(m[hordeKeyHordeSeed]),
		DepartureAt:     int64(num(m[hordeKeyDepartureAt])),
		ArrivalAt:       int64(num(m[hordeKeyArrivalAt])),
		LegMs:           int64(num(m[hordeKeyLegMs])),
		present:         make(map[string]bool, len(m)),
	}
	for _, k := range hordeKnownKeys {
		if _, ok := m[k]; ok {
			h.present[k] = true
		}
	}
	for _, rv := range arr(m[hordeKeyRewards]) {
		r := obj(rv)
		h.Rewards = append(h.Rewards, Reward{
			GUID:   str(r["guid"]),
			Amount: num(r["amount"]),
			Cards:  num(r["cards"]),
		})
	}
	for k, v := range m {
		if h.present[k] {
			continue
		}
		if h.extra == nil {
			h.extra = make(map[string]any, 2)
		}
		h.extra[k] = v
	}
	return h
}

// mapOut 把 Horde 写回存档对象。
// 原本存在的键一定写回；原本不存在的键只在值非零时写回（新建尸群的路径），
// 这样老存档缺少 mutationType 的状态不会被改成 0。
func (h Horde) mapOut() map[string]any {
	out := make(map[string]any, len(hordeKnownKeys)+len(h.extra))
	for k, v := range h.extra {
		out[k] = v
	}
	setStr := func(key, v string) {
		if h.present[key] || v != "" {
			out[key] = v
		}
	}
	setInt := func(key string, v int) {
		if h.present[key] || v != 0 {
			out[key] = v
		}
	}
	setInt64 := func(key string, v int64) {
		if h.present[key] || v != 0 {
			out[key] = v
		}
	}
	setStr(hordeKeyID, h.ID)
	setStr(hordeKeyKind, h.Kind)
	setStr(hordeKeySpawn, h.Spawn)
	setStr(hordeKeyTarget, h.Target)
	setStr(hordeKeyTargetKind, h.TargetKind)
	setStr(hordeKeyMissionConfigID, h.MissionConfigID)
	setInt(hordeKeyHordeLevel, h.HordeLevel)
	setInt(hordeKeyMutationType, h.MutationType)
	setInt(hordeKeyHordeSeed, h.HordeSeed)
	setInt64(hordeKeyDepartureAt, h.DepartureAt)
	setInt64(hordeKeyArrivalAt, h.ArrivalAt)
	setInt64(hordeKeyLegMs, h.LegMs)
	if h.present[hordeKeyRewards] || len(h.Rewards) > 0 {
		list := make([]any, 0, len(h.Rewards))
		for _, r := range h.Rewards {
			list = append(list, map[string]any{"guid": r.GUID, "amount": r.Amount, "cards": r.Cards})
		}
		out[hordeKeyRewards] = list
	}
	return out
}

// hasMutationType 报告存档里是否显式存了 mutationType。
// 客户端图标与袭击事件都要区分“确实为 0”和“老存档没这个字段”。
func (h Horde) hasMutationType() bool { return h.present[hordeKeyMutationType] }

// isBoss 判断这股尸群是否按 Boss 处理：
// Boss 模型（hordeLevel ≥ 4）、BOSS 变异（mutationType 3），或显式 kind=boss。
func (h Horde) isBoss() bool {
	return h.Kind == "boss" || h.HordeLevel >= 4 || h.MutationType == 3
}

// targetsCamp 判断这股尸群是否以指定营地为目标。
func (h Horde) targetsCamp(camp string) bool {
	return h.TargetKind == "player" || (camp != "" && h.Target == camp)
}

// arrivedAt 判断尸群是否已在 nowMs 之前抵达目标。
func (h Horde) arrivedAt(nowMs int64) bool {
	return h.ArrivalAt > 0 && nowMs >= h.ArrivalAt
}

// raidHordes 读出某座岛的全部尸群（副本，改完要用 setRaidHordes 写回）。
func raidHordes(p map[string]any) []Horde {
	list := arr(p["raidHordes"])
	out := make([]Horde, 0, len(list))
	for _, v := range list {
		out = append(out, hordeFromMap(obj(v)))
	}
	return out
}

// setRaidHordes 把尸群列表写回岛屿进度。
func setRaidHordes(p map[string]any, list []Horde) {
	out := make([]any, 0, len(list))
	for _, h := range list {
		out = append(out, h.mapOut())
	}
	p["raidHordes"] = out
}
