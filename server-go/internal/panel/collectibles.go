// 本文件是「收集品分类」：把可升级物品按自定义分类归档，供配置表页筛选后
// 批量调整升级消耗，也供玩家存档页按同一套分类浏览已解锁的收集品。
//
// 只影响面板展示与筛选，与游戏里发什么卡、掉什么箱子无关——这一点与
// box_sources.go 完全同构，因此文件形状也刻意保持一致（categories + assignments），
// 前端「分类看板」组件才能一套代码复用到两处。
//
// 数据存 server/collectible_sources.json：分类表 + 物品→分类覆盖表。
// 文件缺失/损坏时用内置分类与自动判定，零迁移成本。
package panel

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"di7d/server/internal/gamedata"
	"di7d/server/internal/jsonfile"
)

// collectibleCategory 是收集品分类看板的一列。
//
// 与箱子分类一样，内置/自定义只是来源标记（恢复默认与出厂色需要它），
// 网页上不区分：任意分类都能改名、改色、删除、打「默认隐藏」标签。
type collectibleCategory struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Builtin bool   `json:"builtin"`
	Hidden  bool   `json:"hidden"`
	Color   string `json:"color"`
}

// collectiblePalette 是分类的自动配色，按 key 稳定取色：重建后不跳色。
var collectiblePalette = []string{
	"#4a86e8", "#6aa84f", "#e6b800", "#c0392b",
	"#8e7cc3", "#e67c73", "#46bdc6", "#9e9e9e",
}

func collectibleColor(key string) string {
	h := 0
	for _, r := range key {
		h = (h*31 + int(r)) % (1 << 20)
	}
	if h < 0 {
		h = -h
	}
	return collectiblePalette[h%len(collectiblePalette)]
}

// builtinCollectibleCategories 是内置分类：与 upgrade_costs.json 的 type 一一对应。
//
// 顺序即看板列顺序。内置分类可删除，「恢复默认」会重建。
// key 用英文是为了稳定：中文名会随本地化改动，key 变了覆盖就全失效。
var builtinCollectibleCategories = []collectibleCategory{
	{Key: "weapon", Label: "武器", Builtin: true, Color: "#4a86e8"},
	{Key: "trap", Label: "陷阱与设施", Builtin: true, Color: "#6aa84f"},
	{Key: "hero", Label: "英雄", Builtin: true, Color: "#e6b800"},
	{Key: "consumable", Label: "消耗品", Builtin: true, Color: "#8e7cc3"},
	{Key: "shippart", Label: "船部件", Builtin: true, Color: "#46bdc6"},
}

// autoCollectibleCategory 按升级表的 type 字段自动分类。
//
// type 取值来自原版 BaseGameItemConfig：2 武器、3 陷阱与设施、4 船部件、
// 6 消耗品、7 英雄。未知 type 归到 "other"，不猜测，避免把新类别错塞进现有列。
func autoCollectibleCategory(typeCode int) string {
	switch typeCode {
	case 2:
		return "weapon"
	case 3:
		return "trap"
	case 4:
		return "shippart"
	case 6:
		return "consumable"
	case 7:
		return "hero"
	}
	return "other"
}

// autoCollectibleLabel 返回自动分类的固定中文名（不受分类删除/改名影响）。
func autoCollectibleLabel(key string) string {
	switch key {
	case "weapon":
		return "武器"
	case "trap":
		return "陷阱与设施"
	case "shippart":
		return "船部件"
	case "consumable":
		return "消耗品"
	case "hero":
		return "英雄"
	}
	return "其他"
}

func (s *Server) collectibleSourcesPath() string {
	return filepath.Join(s.dataDir(), "collectible_sources.json")
}

// collectibleSources 读取覆盖配置并与内置分类合并。
//
// 与 boxSources 同一套语义：分类集合与顺序以文件为准（支持排序与删除内置分类），
// 文件里没有分类表时才回落到内置分类；非法覆盖条目直接丢弃。
func (s *Server) collectibleSources() ([]collectibleCategory, map[string]string) {
	cats := append([]collectibleCategory{}, builtinCollectibleCategories...)
	assign := map[string]string{}
	raw := jsonfile.ReadMap(s.collectibleSourcesPath())
	if raw == nil {
		for i := range cats {
			if cats[i].Color == "" {
				cats[i].Color = collectibleColor(cats[i].Key)
			}
		}
		return cats, assign
	}
	builtinByKey := map[string]collectibleCategory{}
	for _, c := range cats {
		builtinByKey[c.Key] = c
	}
	ordered := make([]collectibleCategory, 0, len(cats))
	seen := map[string]bool{}
	for _, v := range arr(raw["categories"]) {
		c := obj(v)
		key, label := str(c["key"]), str(c["label"])
		if key == "" || label == "" || seen[key] {
			continue
		}
		seen[key] = true
		if builtin, ok := builtinByKey[key]; ok {
			builtin.Label = label
			builtin.Hidden = c["hidden"] == true
			if col := str(c["color"]); validHexColor(col) {
				builtin.Color = col
			}
			ordered = append(ordered, builtin)
			continue
		}
		ordered = append(ordered, collectibleCategory{
			Key: key, Label: label, Hidden: c["hidden"] == true, Color: str(c["color"]),
		})
	}
	if len(ordered) > 0 {
		cats = ordered
	}
	for i := range cats {
		if cats[i].Color == "" {
			cats[i].Color = collectibleColor(cats[i].Key)
		}
	}
	valid := map[string]bool{}
	for _, c := range cats {
		valid[c.Key] = true
	}
	for k, v := range obj(raw["assignments"]) {
		if key := str(v); valid[key] {
			assign[k] = key
		}
	}
	return cats, assign
}

// collectibleItem 是收集品看板 / 筛选器的一行。
//
// MaxLevel 与 Levels 交给前端画「N 级」与逐级编辑：
// 升级消耗是逐级的，只给一个总数无法定位到具体格子。
type collectibleItem struct {
	GUID   string `json:"guid"`
	Name   string `json:"name"`
	Zh     string `json:"zh"`
	Type   int    `json:"type"`
	Rarity int    `json:"rarity"`
	// RarityName 是稀有度的中文名。由后端给而不让前端映射，是因为升级表里的
	// rarity 是原版枚举（0 通用 / 1 稀有 / 2 史诗 / 3 传说），前端各处都会用到，
	// 映射表只应存在一处——散在前端就会有一处写成「精良」而别处写「稀有」。
	RarityName string             `json:"rarityName"`
	AutoKey    string             `json:"autoKey"`
	AutoName   string             `json:"autoName"`
	Group      string             `json:"group"`
	Levels     []collectibleLevel `json:"levels"`
}

// collectibleRarityNames 是升级表 rarity 枚举的中文名，下标即枚举值。
//
// 用词取自游戏本地化表的 RarityType_* 条目（Common=通用、Rare=稀有、
// Epic=史诗、Legendary=传说），不是通用说法「普通/传奇」：面板要和游戏里
// 看到的字一致，否则同一档在两边叫两个名字。
var collectibleRarityNames = []string{"通用", "稀有", "史诗", "传说"}

// collectibleRarityName 把枚举翻成中文；越界返回空串，由调用方决定怎么兜底，
// 不编造一个「未知」塞进界面。
func collectibleRarityName(rarity int) string {
	if rarity < 0 || rarity >= len(collectibleRarityNames) {
		return ""
	}
	return collectibleRarityNames[rarity]
}

// collectibleLevel 是某一级的升级花费。
type collectibleLevel struct {
	Cards int `json:"cards"`
	Coins int `json:"coins"`
}

// collectibleItems 列出 upgrade_costs.json 里的全部物品并挂上分类。
func (s *Server) collectibleItems() []collectibleItem {
	d, err := gamedata.LoadLoose(s.dataDir())
	if err != nil || d.Upgrades == nil {
		return []collectibleItem{}
	}
	// 只要覆盖表：分类表本身不参与物品列表组装（每件物品只带自己的 group key）。
	// 用 _ 接住分类表是刻意的——它的作用是让 collectibleSources 顺带把「指向已删分类
	// 的覆盖」丢掉，那些物品因此回落到自动判定，不会带上一个不存在的列名。
	_, assign := s.collectibleSources()
	out := make([]collectibleItem, 0, len(d.Upgrades.Items))
	for guid, it := range d.Upgrades.Items {
		if it == nil {
			continue
		}
		auto := autoCollectibleCategory(it.Type)
		group := auto
		if ov := assign[guid]; ov != "" {
			group = ov
		}
		levels := make([]collectibleLevel, 0, len(it.Levels))
		for _, l := range it.Levels {
			levels = append(levels, collectibleLevel{Cards: l.Cards, Coins: l.Coins})
		}
		out = append(out, collectibleItem{
			GUID: guid, Name: it.Name, Zh: s.itemName(guid, ""),
			Type: it.Type, Rarity: it.Rarity,
			RarityName: collectibleRarityName(it.Rarity),
			AutoKey:    auto, AutoName: autoCollectibleLabel(auto),
			Group: group, Levels: levels,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Zh != out[j].Zh {
			return out[i].Zh < out[j].Zh
		}
		return out[i].GUID < out[j].GUID
	})
	return out
}

// collectibleSourcesView 是分类接口的 data 形状。
type collectibleSourcesView struct {
	Categories []collectibleCategory `json:"categories"`
	Items      []collectibleItem     `json:"items"`
}

func (s *Server) handleCollectibleSources(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	cats, _ := s.collectibleSources()
	respondData(w, http.StatusOK, collectibleSourcesView{
		Categories: cats,
		Items:      s.collectibleItems(),
	})
}

// collectibleSourcesPatch 与 boxSourcesPatch 同形，字段语义一一对应。
type collectibleSourcesPatch struct {
	Items []struct {
		GUID  string `json:"guid"`
		Group string `json:"group"`
	} `json:"items"`
	AddCategory    string `json:"addCategory"`
	RemoveCategory string `json:"removeCategory"`
	RenameCategory *struct {
		Key   string `json:"key"`
		Label string `json:"label"`
	} `json:"renameCategory"`
	SetColor *struct {
		Key   string `json:"key"`
		Color string `json:"color"`
	} `json:"setColor"`
	SetHidden *struct {
		Key    string `json:"key"`
		Hidden bool   `json:"hidden"`
	} `json:"setHidden"`
	Order    []string `json:"order"`
	Reset    []string `json:"reset"`
	ResetAll bool     `json:"resetAll"`
}

func (s *Server) handleCollectibleSourcesWrite(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	var p collectibleSourcesPatch
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}
	cats, assign := s.collectibleSources()
	if p.ResetAll {
		cats = append([]collectibleCategory{}, builtinCollectibleCategories...)
		assign = map[string]string{}
		// 重置后分类表回到出厂定义，无颜色的项要补上稳定色，
		// 否则「恢复默认」会在界面上留下一列没有色点的分类。
		for i := range cats {
			if cats[i].Color == "" {
				cats[i].Color = collectibleColor(cats[i].Key)
			}
		}
	}
	valid := map[string]bool{}
	for _, c := range cats {
		valid[c.Key] = true
	}
	// itemsByGUID 用于「分类里还有物品时不能删」的判定，避免物品失去分类后在看板里静默消失。
	itemsByGUID := map[string]string{}
	for _, it := range s.collectibleItems() {
		itemsByGUID[it.GUID] = it.Group
	}

	if p.AddCategory != "" {
		label := strings.TrimSpace(p.AddCategory)
		if label == "" {
			writeErr(w, http.StatusBadRequest, "分类名不能为空")
			return
		}
		for _, c := range cats {
			if c.Label == label {
				writeErr(w, http.StatusBadRequest, "分类「%s」已存在", label)
				return
			}
		}
		key := ""
		for i := 1; ; i++ {
			k := "custom-" + strconv.Itoa(i)
			if !valid[k] {
				key = k
				break
			}
		}
		cats = append(cats, collectibleCategory{Key: key, Label: label, Color: collectibleColor(key)})
		valid[key] = true
	}

	if p.RemoveCategory != "" {
		label := p.RemoveCategory
		for _, c := range cats {
			if c.Key == p.RemoveCategory {
				label = c.Label
			}
		}
		if !valid[p.RemoveCategory] {
			writeErr(w, http.StatusBadRequest, "未知分类 %q", p.RemoveCategory)
			return
		}
		if len(cats) <= 1 {
			writeErr(w, http.StatusBadRequest, "至少保留一个分类")
			return
		}
		for guid, group := range itemsByGUID {
			if group == p.RemoveCategory {
				writeErr(w, http.StatusConflict, "分类「%s」里还有收集品（%s），先把它们移走再删", label, guid)
				return
			}
		}
		remain := make([]collectibleCategory, 0, len(cats))
		for _, c := range cats {
			if c.Key != p.RemoveCategory {
				remain = append(remain, c)
			}
		}
		cats = remain
		delete(valid, p.RemoveCategory)
	}

	if p.RenameCategory != nil {
		key := strings.TrimSpace(p.RenameCategory.Key)
		label := strings.TrimSpace(p.RenameCategory.Label)
		if label == "" {
			writeErr(w, http.StatusBadRequest, "分类名不能为空")
			return
		}
		idx := -1
		for i := range cats {
			if cats[i].Key == key {
				idx = i
			}
		}
		if idx < 0 {
			writeErr(w, http.StatusBadRequest, "未知分类 %q", key)
			return
		}
		for _, c := range cats {
			if c.Key != key && c.Label == label {
				writeErr(w, http.StatusBadRequest, "分类「%s」已存在", label)
				return
			}
		}
		cats[idx].Label = label
	}

	if p.SetColor != nil {
		color := strings.TrimSpace(p.SetColor.Color)
		if !validHexColor(color) {
			writeErr(w, http.StatusBadRequest, "颜色必须是 #rrggbb 格式")
			return
		}
		idx := -1
		for i := range cats {
			if cats[i].Key == p.SetColor.Key {
				idx = i
			}
		}
		if idx < 0 {
			writeErr(w, http.StatusBadRequest, "未知分类 %q", p.SetColor.Key)
			return
		}
		cats[idx].Color = color
	}

	if p.SetHidden != nil {
		idx := -1
		for i := range cats {
			if cats[i].Key == p.SetHidden.Key {
				idx = i
			}
		}
		if idx < 0 {
			writeErr(w, http.StatusBadRequest, "未知分类 %q", p.SetHidden.Key)
			return
		}
		cats[idx].Hidden = p.SetHidden.Hidden
	}

	if len(p.Order) > 0 {
		seen := map[string]bool{}
		for _, k := range p.Order {
			if !valid[k] {
				writeErr(w, http.StatusBadRequest, "排序里包含未知分类 %q", k)
				return
			}
			seen[k] = true
		}
		if len(seen) != len(cats) {
			writeErr(w, http.StatusBadRequest, "排序必须包含全部分类（当前 %d 个，提交 %d 个）", len(cats), len(seen))
			return
		}
		byKey := map[string]collectibleCategory{}
		for _, c := range cats {
			byKey[c.Key] = c
		}
		ordered := make([]collectibleCategory, 0, len(cats))
		for _, k := range p.Order {
			ordered = append(ordered, byKey[k])
		}
		cats = ordered
	}

	for _, it := range p.Items {
		group := strings.TrimSpace(it.Group)
		if !valid[group] {
			writeErr(w, http.StatusBadRequest, "未知分类 %q", it.Group)
			return
		}
		if _, ok := itemsByGUID[it.GUID]; !ok {
			writeErr(w, http.StatusBadRequest, "收集品 %q 不在升级花费表里，不能归类", it.GUID)
			return
		}
		assign[it.GUID] = group
	}
	for _, id := range p.Reset {
		delete(assign, strings.TrimSpace(id))
	}

	backup, err := s.backupFile(s.collectibleSourcesPath())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "备份失败：%v", err)
		return
	}
	if err := jsonfile.Write(s.collectibleSourcesPath(), map[string]any{
		"_说明":         "收集品分类（仅面板展示与筛选，不影响升级数值本身）；缺省或删除条目回落按类别自动判定",
		"categories":  cats,
		"assignments": assign,
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, "写入失败：%v", err)
		return
	}
	respondWrite(w, writeResult{
		Backup: backup,
		Data: collectibleSourcesView{
			Categories: cats,
			Items:      s.collectibleItems(),
		},
	})
}
