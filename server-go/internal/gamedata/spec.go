package gamedata

import (
	"fmt"
	"strconv"
)

// Field 是面板要展示的一个可调项。
//
// 元数据放在数据层而不是面板里：字段能不能调、调到什么范围、改了要不要重启，
// 由数据模型自己说了算；面板只负责渲染，不维护第二份字段清单。
type Field struct {
	ID    string  `json:"id"`
	Group string  `json:"group"`
	Name  string  `json:"name"`
	Desc  string  `json:"desc"`
	Kind  string  `json:"kind"` // int / float / bool
	Unit  string  `json:"unit,omitempty"`
	Value any     `json:"value"`
	Min   float64 `json:"min,omitempty"`
	Max   float64 `json:"max,omitempty"`
	Risk  string  `json:"risk"` // low / normal / high
	Note  string  `json:"note,omitempty"`
	// Reason 说明"为什么不能调"，只在 Implemented=false 时有值。
	// 区分开这几种情况：服务端漏实现、客户端自己算、服务端没有这套机制。
	Reason      string `json:"reason,omitempty"`
	Implemented bool   `json:"implemented"`

	file string
	path []string
}

// ConfigFields 返回全局参数的全部可调项，按面板分组顺序排列。
//
// Implemented=false 的项服务端目前不读——面板要置灰并说明，
// 不能让人以为改了就生效。
func (d *Data) ConfigFields() []Field {
	c := d.Config
	if c == nil {
		c = DefaultConfig()
	}
	fields := []Field{
		// 节奏
		{ID: "raidHours", Group: "节奏", Name: "袭击窗口", Unit: "小时", Kind: "int",
			Desc:  "尸群抵达营地后，玩家还有多久可以防守；归零即判定营地遭袭。",
			Value: c.RaidHours, Min: 1, Max: 720, Risk: "normal", Implemented: true,
			file: FileConfig, path: []string{"raidHours"}},
		{ID: "roadHours", Group: "节奏", Name: "单段行军时长", Unit: "小时", Kind: "int",
			Desc:  "尸群走完一条道路所需时间。改小会让尸群更快抵达。",
			Value: c.RoadHours, Min: 1, Max: 72, Risk: "high", Implemented: true,
			Note: "改完还要把游戏数据一起同步过去，否则尸群会停在路上不动。",
			file: FileConfig, path: []string{"roadHours"}},
		{ID: "raidProtectionHours", Group: "节奏", Name: "袭击后保护", Unit: "小时", Kind: "int",
			Desc:  "营地被袭击后的免袭击时长；0 表示不保护。",
			Value: c.RaidProtectionHours, Min: 0, Max: 720, Risk: "low", Implemented: true,
			file: FileConfig, path: []string{"raidProtectionHours"}},
		{ID: "nightRaidStartHour", Group: "节奏", Name: "夜间免袭击起", Unit: "点", Kind: "int",
			Desc:  "本地时间整点，与结束时间组成免袭击窗口，允许跨零点（如 23 到 8）。",
			Value: c.NightRaidStartHour, Min: 0, Max: 23, Risk: "normal", Implemented: true,
			Note: "窗口内不生成新的尸群，白天自动恢复。",
			file: FileConfig, path: []string{"nightRaidStartHour"}},
		{ID: "nightRaidEndHour", Group: "节奏", Name: "夜间免袭击止", Unit: "点", Kind: "int",
			Desc:  "免袭击窗口的结束整点（不含）。",
			Value: c.NightRaidEndHour, Min: 0, Max: 23, Risk: "normal", Implemented: true,
			Note: "窗口内不生成新的尸群，白天自动恢复。",
			file: FileConfig, path: []string{"nightRaidEndHour"}},
		{ID: "pollingIntervalInSeconds", Group: "节奏", Name: "客户端轮询间隔", Unit: "秒", Kind: "int",
			Desc:  "游戏多久向服务器确认一次岛屿状态，决定营地被袭击后多快能发现。",
			Value: c.PollingIntervalInSeconds, Min: 5, Max: 300, Risk: "high", Implemented: false,
			Note: "这一项由游戏自己决定，改这里没有效果。",
			file: FileConfig, path: []string{"pollingIntervalInSeconds"}},

		// 尸群
		{ID: "speed.slow", Group: "尸群", Name: "慢速倍率", Kind: "float",
			Desc:  "Slow 尸群的行军速度倍率，越小走得越慢。",
			Value: c.HordeSpeedMultipliers.Slow, Min: 0.1, Max: 3, Risk: "normal", Implemented: false,
			Note: "这一项由游戏自己决定，改这里没有效果。",
			file: FileConfig, path: []string{"hordeSpeedMultipliers", "slow"}},
		{ID: "speed.normal", Group: "尸群", Name: "常速倍率", Kind: "float",
			Desc:  "Normal 尸群的行军速度倍率。",
			Value: c.HordeSpeedMultipliers.Normal, Min: 0.1, Max: 3, Risk: "normal", Implemented: false,
			Note: "这一项由游戏自己决定，改这里没有效果。",
			file: FileConfig, path: []string{"hordeSpeedMultipliers", "normal"}},
		{ID: "speed.fast", Group: "尸群", Name: "快速倍率", Kind: "float",
			Desc:  "Fast 尸群的行军速度倍率。",
			Value: c.HordeSpeedMultipliers.Fast, Min: 0.1, Max: 3, Risk: "normal", Implemented: false,
			Note: "这一项由游戏自己决定，改这里没有效果。",
			file: FileConfig, path: []string{"hordeSpeedMultipliers", "fast"}},
		{ID: "hordeIdleInHours", Group: "尸群", Name: "路点停留时长", Unit: "小时", Kind: "int",
			Desc:  "尸群抵达一个路点后原地停留的时间；0 表示不停留。",
			Value: c.HordeIdleInHours, Min: 0, Max: 72, Risk: "normal", Implemented: false,
			Note: "这一项由游戏自己决定，改这里没有效果。",
			file: FileConfig, path: []string{"hordeIdleInHours"}},
		{ID: "mutationDurationInHours", Group: "尸群", Name: "变异持续", Unit: "小时", Kind: "int",
			Desc:  "尸群变异状态的持续时间。",
			Value: c.MutationDurationInHours, Min: 0, Max: 48, Risk: "normal", Implemented: false,
			Note: "这一项由游戏自己决定，改这里没有效果。",
			file: FileConfig, path: []string{"mutationDurationInHours"}},
		{ID: "hordeCloseToCampValue", Group: "尸群", Name: "逼近判定阈值", Kind: "float",
			Desc:  "行程进度超过该值时，界面把尸群标成逼近营地（0~1）。",
			Value: c.HordeCloseToCampValue, Min: 0.1, Max: 1, Risk: "low", Implemented: false,
			Note: "这一项由游戏自己决定，改这里没有效果。",
			file: FileConfig, path: []string{"hordeCloseToCampValue"}},
		{ID: "spawnOnlyOneMovingHorde", Group: "尸群", Name: "每出生点仅一支在途尸群", Kind: "bool",
			Desc:  "开启后同一个出生点同时只会有一支移动中的尸群。",
			Value: c.SpawnOnlyOneMovingHordePerSpawnPoint, Risk: "normal", Implemented: true,
			Note: "关掉后同一出生点可能同时冒出多股尸群。",
			file: FileConfig, path: []string{"spawnOnlyOneMovingHordePerSpawnPoint"}},

		// 袭击与损失
		{ID: "raid.level1", Group: "袭击与损失", Name: "1 级尸群掠夺比例", Kind: "float",
			Desc:  "营地被 1 级尸群攻破时损失的资源比例（1 表示全损）。",
			Value: c.RaidFactors.Level1, Min: 0, Max: 5, Risk: "high", Implemented: false,
			Note: "这一项由游戏自己决定，改这里没有效果。",
			file: FileConfig, path: []string{"raidFactors", "level1"}},
		{ID: "raid.level2", Group: "袭击与损失", Name: "2 级尸群掠夺比例", Kind: "float",
			Desc:  "同上，2 级尸群。",
			Value: c.RaidFactors.Level2, Min: 0, Max: 5, Risk: "high", Implemented: false,
			Note: "这一项由游戏自己决定，改这里没有效果。",
			file: FileConfig, path: []string{"raidFactors", "level2"}},
		{ID: "raid.level3", Group: "袭击与损失", Name: "3 级尸群掠夺比例", Kind: "float",
			Desc:  "同上，3 级尸群。",
			Value: c.RaidFactors.Level3, Min: 0, Max: 5, Risk: "high", Implemented: false,
			Note: "这一项由游戏自己决定，改这里没有效果。",
			file: FileConfig, path: []string{"raidFactors", "level3"}},
		{ID: "raid.boss", Group: "袭击与损失", Name: "Boss 尸群掠夺比例", Kind: "float",
			Desc:  "同上，Boss 级尸群。",
			Value: c.RaidFactors.Boss, Min: 0, Max: 5, Risk: "high", Implemented: false,
			Note: "这一项由游戏自己决定，改这里没有效果。",
			file: FileConfig, path: []string{"raidFactors", "boss"}},

		{ID: "kill.1", Group: "袭击与损失", Name: "1 级尸群杀人数", Kind: "int",
			Desc:  "无人防守时，1 级尸群攻破营地杀死的幸存者数。",
			Value: c.KillSurvivors(1), Min: 0, Max: 10, Risk: "high", Implemented: true,
			file: FileConfig, path: []string{"killSurvivorPerHordeLevel", "1"}},
		{ID: "kill.2", Group: "袭击与损失", Name: "2 级尸群杀人数", Kind: "int",
			Desc:  "同上，2 级尸群。",
			Value: c.KillSurvivors(2), Min: 0, Max: 10, Risk: "high", Implemented: true,
			file: FileConfig, path: []string{"killSurvivorPerHordeLevel", "2"}},
		{ID: "kill.3", Group: "袭击与损失", Name: "3 级尸群杀人数", Kind: "int",
			Desc:  "同上，3 级尸群。",
			Value: c.KillSurvivors(3), Min: 0, Max: 10, Risk: "high", Implemented: true,
			file: FileConfig, path: []string{"killSurvivorPerHordeLevel", "3"}},
		{ID: "kill.4", Group: "袭击与损失", Name: "Boss 尸群杀人数", Kind: "int",
			Desc:  "同上，Boss 级尸群。",
			Value: c.KillSurvivors(4), Min: 0, Max: 10, Risk: "high", Implemented: true,
			file: FileConfig, path: []string{"killSurvivorPerHordeLevel", "4"}},

		// 奖励与事件栏
		{ID: "maxHordeRewardsPerDay", Group: "奖励与事件", Name: "每日尸群奖励上限", Kind: "int",
			Desc:  "每天通过尸群战斗能拿到的奖励次数上限；10000 表示不限。",
			Value: c.MaxHordeRewardsPerDay, Min: 0, Max: 100000, Risk: "normal", Implemented: false,
			Note: "这一项由游戏自己决定，改这里没有效果。",
			file: FileConfig, path: []string{"maxHordeRewardsPerDay"}},
		{ID: "maxIslandEvents", Group: "奖励与事件", Name: "事件栏下发条数", Kind: "int",
			Desc:  "islands/my 响应里只带最新的这么多条事件，更早的走分页接口。",
			Value: c.MaxIslandEvents, Min: 5, Max: 100, Risk: "low", Implemented: true,
			file: FileConfig, path: []string{"maxIslandEvents"}},
		{ID: "eventLogLimit", Group: "奖励与事件", Name: "事件账本保留条数", Kind: "int",
			Desc:  "存档里保留多少条历史事件；超出后丢弃最旧的。",
			Value: c.EventLogLimit, Min: 20, Max: 2000, Risk: "low", Implemented: true,
			file: FileConfig, path: []string{"eventLogLimit"}},

		// 手提箱
		{ID: "bonusBoxMaxAmount", Group: "手提箱", Name: "所需击杀数", Kind: "int",
			Desc:  "攒够这么多击杀才能开一次手提箱。",
			Value: c.BonusBoxMaxAmount, Min: 1, Max: 10000, Risk: "normal", Implemented: true,
			file: FileConfig, path: []string{"bonusBoxMaxAmount"}},
		{ID: "bonusBoxOpensPerDay", Group: "手提箱", Name: "每日可开次数", Kind: "int",
			Desc:  "每天最多开几次手提箱，每日 08:00 重置。",
			Value: c.BonusBoxOpensPerDay, Min: 1, Max: 50, Risk: "normal", Implemented: true,
			file: FileConfig, path: []string{"bonusBoxOpensPerDay"}},
		{ID: "bonusBoxTriggerCooldownInHours", Group: "手提箱", Name: "触发冷却", Unit: "小时", Kind: "int",
			Desc:  "两次手提箱触发之间的最短间隔。",
			Value: c.BonusBoxTriggerCooldownInHours, Min: 0, Max: 72, Risk: "low", Implemented: false,
			Note: "这一项由游戏自己决定，改这里没有效果。",
			file: FileConfig, path: []string{"bonusBoxTriggerCooldownInHours"}},
	}
	for i := range fields {
		if !fields[i].Implemented {
			fields[i].Reason = unimplementedReason[fields[i].ID]
		}
	}
	return fields
}

// unimplementedReason 记录每个未接入参数的真实原因。
//
// 这些参数是从原版资产抄过来的规格，服务端没有对应实现。分成三类：
//   - 客户端特性：值由客户端自己读资产或自己算，服务端不下发也不参与；
//   - 无对应机制：服务端这套逻辑不存在（比如袭击根本没有资源掠夺）；
//   - 待存档支持：要新增每日计数字段才能落地，属于存档层重构。
//
// 分类写在这里而不是面板里：面板只负责显示，判断依据跟着数据走。
var unimplementedReason = map[string]string{
	"pollingIntervalInSeconds":       "客户端特性",
	"raid.level1":                    "无对应机制",
	"raid.level2":                    "无对应机制",
	"raid.level3":                    "无对应机制",
	"raid.boss":                      "无对应机制",
	"speed.slow":                     "字段含义未定",
	"speed.normal":                   "字段含义未定",
	"speed.fast":                     "字段含义未定",
	"hordeIdleInHours":               "无对应机制",
	"mutationDurationInHours":        "客户端特性",
	"hordeCloseToCampValue":          "客户端特性",
	"maxHordeRewardsPerDay":          "待存档支持",
	"bonusBoxTriggerCooldownInHours": "无对应机制",
}

// SetConfigField 校验并写入一个可调项，然后把 Config 刷新成新值。
//
// 写回走定点更新：只改这一个键，文件里的 `_说明` 与其余字段原样保留。
// 只读数据是进程内缓存的，调用方要提示"重启服务端后生效"。
func (d *Data) SetConfigField(dir, id string, value any) error {
	f, ok := d.fieldByID(id)
	if !ok {
		return invalid("未知参数 %q", id)
	}
	v, err := coerceField(f, value)
	if err != nil {
		return err
	}
	if err := Update(dir, f.file, f.path, v); err != nil {
		return err
	}
	cfg, err := loadConfig(dir)
	if err != nil {
		return err
	}
	d.Config = cfg
	return nil
}

func (d *Data) fieldByID(id string) (Field, bool) {
	for _, f := range d.ConfigFields() {
		if f.ID == id {
			return f, true
		}
	}
	return Field{}, false
}

// ValidationError 表示调用方给的参数值不合法（面板据此返回 400）。
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, args ...any) error {
	return &ValidationError{Msg: fmt.Sprintf(format, args...)}
}

func coerceField(f Field, value any) (any, error) {
	switch f.Kind {
	case "bool":
		b, ok := value.(bool)
		if !ok {
			return nil, invalid("%s 需要布尔值", f.Name)
		}
		return b, nil
	case "int":
		n, err := toFloat(value)
		if err != nil {
			return nil, invalid("%s 需要整数", f.Name)
		}
		if n != float64(int(n)) {
			return nil, invalid("%s 需要整数", f.Name)
		}
		if n < f.Min || n > f.Max {
			return nil, invalid("%s 超出范围 %g~%g", f.Name, f.Min, f.Max)
		}
		return int(n), nil
	case "float":
		n, err := toFloat(value)
		if err != nil {
			return nil, invalid("%s 需要数字", f.Name)
		}
		if n < f.Min || n > f.Max {
			return nil, invalid("%s 超出范围 %g~%g", f.Name, f.Min, f.Max)
		}
		return n, nil
	}
	return nil, invalid("%s 的类型 %q 不受支持", f.Name, f.Kind)
}

func toFloat(v any) (float64, error) {
	switch t := v.(type) {
	case float64:
		return t, nil
	case int:
		return float64(t), nil
	case string:
		return strconv.ParseFloat(t, 64)
	}
	return 0, fmt.Errorf("不是数字: %T", v)
}
