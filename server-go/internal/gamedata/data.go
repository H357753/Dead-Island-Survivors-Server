// Package gamedata 是 server/ 下只读游戏数据的强类型模型。
//
// 之前所有表都是 map[string]any + num()/obj()/arr() 取值，字段名写错要到运行时
// 才炸，面板也没法知道一个字段该填什么类型。这里把 11 张表定死成 struct：
//   - 加载时一次解析并校验，字段名写错在编译期就暴露；
//   - 面板按 struct 生成表单，不需要再维护一份字段清单；
//   - 写回走 Update（定点改一个路径），不用整体重编码，未知字段和文件顺序都保住。
//
// 只读数据在进程内只加载一次（见 game.Store），改文件必须重启服务端。
package gamedata

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// 文件名常量：面板写回时要按表定位到具体文件。
const (
	FileIslands        = "islands.json"
	FileConfig         = "islands_config.json"
	FileRoads          = "island_roads.json"
	FileShop           = "shop_data.json"
	FileBoxes          = "box_data.json"
	FileCards          = "card_unlocks.json"
	FileUpgrades       = "upgrade_costs.json"
	FileTraps          = "trap_build_costs.json"
	FileConsumables    = "consumables_data.json"
	FileHordeTemplates = "horde_templates.json"
	FileAchievements   = "achievements_data.json"
	FileGemCosts       = "gem_costs.json"
	FileCampUpgrades   = "camp_upgrade.json"
)

// Data 是全部只读数据的聚合。
//
// 字段全部是指针或 map：面板要在加载后按需回写单个文件，
// 值语义的拷贝会让"读到的"和"写回的"不是同一份。
type Data struct {
	Islands      map[string]*Island
	Config       *Config
	Roads        map[string]*IslandRoads
	Shop         *Shop
	Boxes        *Boxes
	Cards        *CardUnlocks
	Upgrades     *Upgrades
	Traps        *Traps
	Consumables  *Consumables
	Hordes       *HordeTemplates
	Achievements []Achievement
	GemCosts     *GemCosts
	CampUpgrades *CampUpgrades
}

// Load 读取一个 server 目录下的全部数据表。
//
// 严格模式：任何一张表缺失或结构不符都返回错误，避免服务端带着半份数据启动。
func Load(dir string) (*Data, error) { return load(dir, true) }

// LoadLoose 是给测试与一次性工具用的容错版本：文件缺失时留空，只有 JSON
// 语法错误才算失败。服务端启动必须用 Load——少一张表就该起不来。
func LoadLoose(dir string) (*Data, error) { return load(dir, false) }

func load(dir string, strict bool) (*Data, error) {
	d := &Data{}

	islands, err := loadIslands(dir)
	if err != nil {
		if strict {
			return nil, err
		}
		islands = map[string]*Island{}
	}
	d.Islands = islands

	cfg, err := loadConfig(dir)
	if err != nil {
		if strict {
			return nil, err
		}
		cfg = DefaultConfig()
	}
	d.Config = cfg

	tables := []struct {
		name string
		v    any
	}{
		{FileRoads, &d.Roads},
		{FileShop, &d.Shop},
		{FileBoxes, &d.Boxes},
		{FileCards, &d.Cards},
		{FileUpgrades, &d.Upgrades},
		{FileTraps, &d.Traps},
		{FileConsumables, &d.Consumables},
		{FileHordeTemplates, &d.Hordes},
		{FileAchievements, &d.Achievements},
		{FileGemCosts, &d.GemCosts},
		{FileCampUpgrades, &d.CampUpgrades},
	}
	for _, t := range tables {
		if err := readJSON(filepath.Join(dir, t.name), t.v); err != nil && strict {
			return nil, err
		}
	}
	if strict {
		if err := d.Validate(); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// loadIslands 优先读拆分后的 islands.json，找不到再回退到拆分前的
// islands_data.json（旧备份、旧部署目录仍能起来）。
func loadIslands(dir string) (map[string]*Island, error) {
	var m map[string]*Island
	if err := readJSON(filepath.Join(dir, FileIslands), &m); err == nil {
		return m, nil
	}
	var legacy struct {
		Islands map[string]*Island `json:"islands"`
	}
	if err := readJSON(filepath.Join(dir, "islands_data.json"), &legacy); err != nil {
		return nil, fmt.Errorf("islands.json 不可用，islands_data.json 也无法回退: %w", err)
	}
	return legacy.Islands, nil
}

func loadConfig(dir string) (*Config, error) {
	var c Config
	if err := readJSON(filepath.Join(dir, FileConfig), &c); err == nil {
		return &c, nil
	}
	// 拆分前全局参数与 islands 同在 islands_data.json，去掉 islands 键后即配置。
	var raw map[string]json.RawMessage
	if err := readJSON(filepath.Join(dir, "islands_data.json"), &raw); err != nil {
		return nil, fmt.Errorf("islands_config.json 不可用，islands_data.json 也无法回退: %w", err)
	}
	delete(raw, "islands")
	b, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// DefaultConfig 是发行版的关键节奏参数，只在数据文件缺失时兜底（测试目录）。
func DefaultConfig() *Config {
	return &Config{
		RaidHours:                            48,
		RoadHours:                            4,
		NightRaidStartHour:                   23,
		NightRaidEndHour:                     8,
		RaidFactors:                          RaidFactors{Level1: 1, Level2: 1, Level3: 1, Boss: 1},
		KillSurvivorPerHordeLevel:            map[string]int{"1": 1, "2": 1, "3": 1, "4": 2},
		HordeSpeedMultipliers:                SpeedMultipliers{Slow: 0.5, Normal: 1, Fast: 1.5},
		PollingIntervalInSeconds:             32,
		MaxHordeRewardsPerDay:                10000,
		MaxIslandEvents:                      20,
		EventLogLimit:                        200,
		SpawnOnlyOneMovingHordePerSpawnPoint: true,
		MutationDurationInHours:              3,
		HordeCloseToCampValue:                0.99,
		BonusBoxMaxAmount:                    200,
		BonusBoxOpensPerDay:                  5,
	}
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("读取 %s 失败: %w", filepath.Base(path), err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("解析 %s 失败: %w", filepath.Base(path), err)
	}
	return nil
}

// Validate 检查跨表不变量。
//
// 只查"错了会让服务端起不来或算错账"的项，不查数值合理性——
// 数值是调参的自由度，由面板的范围提示负责。
func (d *Data) Validate() error {
	if len(d.Islands) == 0 {
		return errors.New("islands.json 里没有任何岛屿")
	}
	byIndex := make(map[int]string, len(d.Islands))
	for id, is := range d.Islands {
		if is == nil {
			return fmt.Errorf("islands.json 里 %s 是 null", id)
		}
		if prev, ok := byIndex[is.Index]; ok {
			return fmt.Errorf("岛屿 index 重复：%s 与 %s 都是 %d", prev, id, is.Index)
		}
		byIndex[is.Index] = id
	}
	if d.Config == nil {
		return errors.New("islands_config.json 解析为空")
	}
	if d.Config.RoadHours <= 0 {
		return fmt.Errorf("roadHours 必须大于 0，当前 %d", d.Config.RoadHours)
	}
	if d.Config.RaidHours <= 0 {
		return fmt.Errorf("raidHours 必须大于 0，当前 %d", d.Config.RaidHours)
	}
	for kind, tpl := range d.Hordes.All() {
		if tpl.Level <= 0 {
			return fmt.Errorf("horde_templates.%s.level 必须大于 0", kind)
		}
	}
	if d.Shop != nil && len(d.Shop.Offers)+len(d.Shop.Products) == 0 {
		return errors.New("shop_data.json 没有任何商品")
	}
	if d.Boxes != nil && len(d.Boxes.Boxes) == 0 {
		return errors.New("box_data.json 没有任何箱子")
	}
	return nil
}

// IslandByIndex 按岛序返回定义，供"第 N 座岛"这类逻辑使用。
func (d *Data) IslandByIndex(index int) (*Island, string) {
	for id, is := range d.Islands {
		if is.Index == index {
			return is, id
		}
	}
	return nil, ""
}

// SortedIslandIDs 按 index 升序返回岛屿 configId。
func (d *Data) SortedIslandIDs() []string {
	ids := make([]string, 0, len(d.Islands))
	for id := range d.Islands {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return d.Islands[ids[i]].Index < d.Islands[ids[j]].Index })
	return ids
}

// Edit 是 UpdateMany 的一次定点赋值，path/value 语义与 Update 相同。
type Edit struct {
	Path  []string
	Value any
	// Create 允许在**最后一层**新建缺失的键。
	//
	// 默认 false：路径拼错时必须报错，否则一次手滑就会在数据表里
	// 静默长出一个没人读的键。只有「这个字段本来就可能不存在」的写入点
	// （例如奖励条目的可选字段 chance）才置 true。
	// 中间层级永远不允许新建——那说明路径本身写错了。
	Create bool
}

// Update 定点修改一个 JSON 路径的值并写回文件（单条便捷入口）。
func Update(dir, file string, path []string, value any) error {
	return UpdateMany(dir, file, []Edit{{Path: path, Value: value}})
}

// UpdateOrCreate 与 Update 相同，但允许在最后一层新建缺失的键。
func UpdateOrCreate(dir, file string, path []string, value any) error {
	return UpdateMany(dir, file, []Edit{{Path: path, Value: value, Create: true}})
}

// UpdateMany 定点修改若干 JSON 路径的值并一次性写回文件。
//
// 走的是"读整份 → 改值 → 重新编码"，而不是 struct 整体序列化，
// 这样能保住：当前 struct 没建模的字段、`_说明` 这类注释块、原文件的
// 换行符（CRLF/LF）与 HTML 转义习惯（< > & 不被转成 \u003c）。
//
// 已知代价：对象内部的键序会按字母序重排（反序列化到 map 后无序），
// 数组顺序不受影响。要彻底保住键序得手写 JSON 扫描做字节级替换，
// 那比"键序变化"更容易写坏数据文件，暂不做。
//
// path 用 JSON 键名表示，数组用下标（如 "stages.0.camps.2.hordeLevel"）。
// 面板批量保存奖励表时用本函数：逐条调 Update 会把整份文件重编码 N 遍，
// 既慢，也会把键序重排的 diff 放大 N 倍，看不出真正改了哪几个数。
func UpdateMany(dir, file string, edits []Edit) error {
	if len(edits) == 0 {
		return errors.New("没有要写入的改动")
	}
	full := filepath.Join(dir, file)
	root, raw, err := readRawObjectBytes(full)
	if err != nil {
		return err
	}
	for _, e := range edits {
		if len(e.Path) == 0 {
			return errors.New("空路径")
		}
		cur := any(root)
		for i, key := range e.Path[:len(e.Path)-1] {
			next, err := descend(cur, key)
			if err != nil {
				return fmt.Errorf("%s[%d]=%q: %w", file, i, key, err)
			}
			cur = next
		}
		last := e.Path[len(e.Path)-1]
		if err := assign(cur, last, e.Value, e.Create); err != nil {
			return fmt.Errorf("%s.%s: %w", file, last, err)
		}
	}
	// 用 Encoder 而不是 MarshalIndent：后者会把 < > & 转成 \u003c 之类的
	// HTML 转义，这些表里有中文说明含尖括号，写一次就整段变样。
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(root); err != nil {
		return err
	}
	out := buf.Bytes()
	// 源文件是 CRLF 就写回 CRLF。这些表由 Windows 侧的生成器写出，
	// 统一成 LF 会让每次改一个值都产生整文件 diff，看不出真正改了什么。
	if bytes.Contains(raw, []byte("\r\n")) {
		out = bytes.ReplaceAll(out, []byte("\n"), []byte("\r\n"))
	}
	return os.WriteFile(full, out, 0o644)
}

func readRawObject(path string) (map[string]any, error) {
	m, _, err := readRawObjectBytes(path)
	return m, err
}

// readRawObjectBytes 同时返回原始字节：Update 要靠它判断换行符与缩进习惯。
func readRawObjectBytes(path string) (map[string]any, []byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, nil, fmt.Errorf("解析 %s 失败: %w", filepath.Base(path), err)
	}
	return m, b, nil
}

func descend(cur any, key string) (any, error) {
	switch node := cur.(type) {
	case map[string]any:
		v, ok := node[key]
		if !ok {
			return nil, errors.New("键不存在")
		}
		return v, nil
	case []any:
		i, err := parseIndex(key, len(node))
		if err != nil {
			return nil, err
		}
		return node[i], nil
	default:
		return nil, fmt.Errorf("无法从 %T 继续下钻", cur)
	}
}

// assign 在 cur 上把 key 设为 value。create 为 true 时允许新建缺失的键。
func assign(cur any, key string, value any, create bool) error {
	switch node := cur.(type) {
	case map[string]any:
		if _, ok := node[key]; !ok && !create {
			return errors.New("键不存在")
		}
		node[key] = value
		return nil
	case []any:
		i, err := parseIndex(key, len(node))
		if err != nil {
			return err
		}
		node[i] = value
		return nil
	default:
		return fmt.Errorf("无法在 %T 上赋值", cur)
	}
}

func parseIndex(s string, n int) (int, error) {
	var i int
	if _, err := fmt.Sscanf(s, "%d", &i); err != nil {
		return 0, fmt.Errorf("下标 %q 不是整数", s)
	}
	if i < 0 || i >= n {
		return 0, fmt.Errorf("下标 %d 越界（长度 %d）", i, n)
	}
	return i, nil
}
