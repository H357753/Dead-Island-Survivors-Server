// 本文件把配置名翻成可读中文：本地化表能查到的用本地化，查不到的按词根拆。
//
// 原版只给物品、岛屿、界面文案留了本地化键；任务名（RadioTower_CollectSupply_1）
// 和部分地点名只有配置名，客户端靠场景资产渲染，没有对应文案。这里的原则是
// 「宁可露出英文片段，也不编一个误导的中文」——拼不出来就原样保留。
package panel

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"di7d/server/internal/game"
)

// l10nRow 是 server/localization.json 的一行；只保留面板用得到的三种语言。
type l10nRow struct {
	Zh string `json:"zh"`
	En string `json:"en"`
	Ct string `json:"ct"`
}

// l10nCache 按文件 mtime 失效：重新跑 tools/gen_item_catalog.py 后不必重启面板。
var l10nCache struct {
	mu    sync.Mutex
	mod   time.Time
	table map[string]l10nRow
}

func (s *Server) l10n() map[string]l10nRow {
	path := filepath.Join(s.dataDir(), "localization.json")
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	l10nCache.mu.Lock()
	defer l10nCache.mu.Unlock()
	if l10nCache.table != nil && info.ModTime().Equal(l10nCache.mod) {
		return l10nCache.table
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return l10nCache.table
	}
	var table map[string]l10nRow
	if err := json.Unmarshal(raw, &table); err != nil {
		return l10nCache.table
	}
	l10nCache.table, l10nCache.mod = table, info.ModTime()
	return table
}

// islandName 返回岛屿中文名。原版键是 Island_00…Island_12，两位数字对齐岛序；
// 查不到时退回配置里的 name（Island_1），不硬编中文。
func (s *Server) islandName(index int, fallback string) string {
	key := fmt.Sprintf("Island_%02d", index)
	if row, ok := s.l10n()[key]; ok && row.Zh != "" {
		return row.Zh
	}
	return fallback
}

// placeWords 只收 islands.json 里真实出现的地点前缀；没收录的按单词原样显示。
var placeWords = map[string]string{
	"Temple":         "神庙",
	"TempleVillage":  "神庙村",
	"RadioTower":     "无线电塔",
	"GasStation":     "加油站",
	"HotelBeach":     "酒店海滩",
	"FishingVillage": "渔村",
	"Monastic":       "修道院",
	"Sanctuary":      "避难所",
	"Church":         "教堂",
	"Harbor":         "港口",
	"Village":        "村庄",
	"Lighthouse":     "灯塔",
	"Bunker":         "地堡",
	"Market":         "市场",
	"Airport":        "机场",
	"Docks":          "码头",
	"Farm":           "农场",
	"Beach":          "海滩",
	"Cave":           "洞穴",
	"Mall":           "商场",
	"Motel":          "汽车旅馆",
	"School":         "学校",
	"Stadium":        "体育场",
	"Suburbs":        "郊区",
	"Tower":          "塔",
	"Bridge":         "桥",
	"Factory":        "工厂",
	"Prison":         "监狱",
	"Station":        "车站",
	"Town":           "城镇",
	"Tunnel":         "隧道",
	"University":     "大学",
	"Warehouse":      "仓库",
	"Laboratory":     "实验室",
	"Lab":            "实验室",
}

// taskWords 是任务名里的动作段，与 side.mode 的官方枚举一致。
var taskWords = map[string]string{
	"Reactivate":        "重启设施",
	"ReactivateDefense": "重启防御",
	"CollectSupply":     "收集补给",
	"RescueSurvivors":   "营救幸存者",
	"Onslaught":         "猛烈突袭",
	"DefendCamp":        "守住营地",
	"KillHorde":         "清剿尸群",
	"Combat":            "战斗",
	"Boss":              "首领",
}

// modeName 是 side.mode / 事件模式的官方叫法（见 docs/架构与玩法/任务体系.md §3.2）。
func modeName(mode int) string {
	switch mode {
	case 1:
		return "重启设施"
	case 2:
		return "猛烈突袭"
	case 3:
		return "营救幸存者"
	case 4:
		return "收集补给"
	case 5:
		return "教程战斗"
	case 6:
		return "岛屿首领"
	}
	return "未知模式"
}

// tierName 是营地任务档位。第 4 档叫「极难」而不是「首领」：
// 「首领」是尸群类型/模型（Boss），与任务类型「首领击杀」同名，容易让人误读档位。
// 客户端弹窗对 tier3 尸群显示的难度文字就是 VeryHard（极难）。
func tierName(tier int) string {
	switch tier {
	case 0:
		return "简单"
	case 1:
		return "普通"
	case 2:
		return "困难"
	case 3:
		return "极难"
	}
	return "未知档位"
}

// readableTask 把 RadioTower_CollectSupply_1 拆成「无线电塔 · 收集补给」。
//
// 只取前两段：第三段是变体编号，显示出来只会让人以为有多个任务。
func readableTask(name string) (string, string) {
	// 教程任务没有地点词根：Island_GameEntry_H01_Combat 拆出来是「Island · GameEntry」，
	// 界面认不出。教程战斗是整段教学关的统称，直接给可读名。
	if strings.HasPrefix(name, "Island_GameEntry") {
		return "教程战斗", ""
	}
	parts := strings.Split(name, "_")
	place, action := "", ""
	if len(parts) > 0 {
		place = placeWords[parts[0]]
		if place == "" {
			place = parts[0]
		}
	}
	if len(parts) > 1 {
		action = taskWords[parts[1]]
		if action == "" {
			action = parts[1]
		}
	}
	switch {
	case place != "" && action != "":
		return place + " · " + action, place
	case place != "":
		return place, place
	}
	return name, ""
}

// skipLocWords 是地点配置名里的结构词：它们描述「这是第几个侧任务点」，
// 不是地名的一部分，直接拼进中文会变成「地点 3 侧任务 无线电塔」。
var skipLocWords = map[string]bool{
	"Location": true, "SideMission": true, "Event": true, "Camp": true, "Mission": true,
}

// readableLocation 把 Location_3_SideMission_Radio_Tower 拧成「无线电塔」。
//
// 先按整词拼接查词典（Radio+Tower → RadioTower），查不到再逐段翻译；
// 两样都不中时保留原文，不造词。
func readableLocation(name string) string {
	var words []string
	for _, p := range strings.Split(name, "_") {
		if p == "" || skipLocWords[p] || (p[0] >= '0' && p[0] <= '9') {
			continue
		}
		words = append(words, p)
	}
	if len(words) == 0 {
		return name
	}
	if zh, ok := placeWords[strings.Join(words, "")]; ok {
		return zh
	}
	out := make([]string, 0, len(words))
	for _, w := range words {
		if zh, ok := placeWords[w]; ok {
			out = append(out, zh)
		} else {
			out = append(out, w)
		}
	}
	return strings.Join(out, " ")
}

// 下面三个视图函数是「展示名本地化」的唯一出口：game 包只产出配置名
// （Consumable_Grenade / Island_1），面板要的是玩家看到的文案。
// 保留 game 的原始 Kind 与数值，只换名称字段。

func (s *Server) bankView() game.BankView {
	v := s.Game.Bank()
	for i := range v.Items {
		v.Items[i].Name = s.itemName(v.Items[i].GUID, v.Items[i].Name)
	}
	return v
}

func (s *Server) boxViews() []game.BoxInstanceView {
	list := s.Game.BoxInstances()
	for i := range list {
		list[i].IslandName = s.islandName(list[i].IslandIndex, list[i].IslandName)
		// 箱子名同样优先用本地化：GachaBox_BoxCycle_Silver → 银质手提箱。
		list[i].Name = s.itemName(list[i].ConfigID, list[i].Name)
	}
	return list
}

// campKeyRe 抓营地任务配置名里的阶段坐标（Camp_1.1 / Camp_3.4）。
var campKeyRe = regexp.MustCompile(`Camp_(\d+\.\d+)`)

// readableCamp 把 Island_1_FishingVillage_Camp_1.1_Easy 缩成「营地 1.1」。
// 教程营地没有这个坐标：配置名（Island_GameEntry_H01_Combat）对用户没有意义，
// 教程岛又只有这一处营地，统一写成「教程营地」。
func readableCamp(name string) string {
	if m := campKeyRe.FindStringSubmatch(name); m != nil {
		return "营地 " + m[1]
	}
	if strings.HasPrefix(name, "Island_GameEntry") {
		return "教程营地"
	}
	return name
}

func (s *Server) campViews() []game.CampView {
	list := s.Game.Camps()
	for i := range list {
		if def := s.Game.IslandDef(list[i].IslandID); def != nil {
			list[i].IslandName = s.islandName(def.Index, list[i].IslandName)
		}
		list[i].LayoutName = readableCamp(list[i].LayoutName)
		// 设施名走物品目录的中文名：Barricade → 路障，Trap_Cannon → 大炮。
		// 目录查不到时留空，前端回落到配置名，不编造译文。
		for j := range list[i].Items {
			list[i].Items[j].Zh = s.itemName(list[i].Items[j].ConfigID, "")
		}
	}
	return list
}
