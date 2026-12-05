// 箱子来源归类：只影响网页展示（宝箱页下拉分组、来源标记、来源看板），
// 与游戏后端发放入口无关——把箱子归到哪个分类都不会改变它是否真的掉落。
//
// 数据存 server/box_sources.json：分类表 + 箱子→分类覆盖表。
// 文件缺失/损坏时用内置分类与自动判定（autoBoxCategory），零迁移成本。
package panel

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"di7d/server/internal/jsonfile"
)

// boxSourceCategory 是箱子来源看板的一列，也是宝箱页下拉的 optgroup 依据。
// 内置/自定义只是来源标记（用于恢复默认与出厂色），网页上不区分；
// 用户可对任意分类改名、改色、删除、打「默认隐藏」标签。
type boxSourceCategory struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	Builtin bool   `json:"builtin"`
	Hidden  bool   `json:"hidden"` // 默认隐藏标签：宝箱页选择栏默认不列，可点按钮展开
	Color   string `json:"color"`  // 看板列头的分类色（可改）
}

// boxSourcesFile 是 server/box_sources.json 的结构。
type boxSourcesFile struct {
	Categories  []boxSourceCategory
	Assignments map[string]string
	// BoxOrder 是「分类 key → 该分类内的箱子 configId 顺序」。
	//
	// 为什么要存：用户会按自己的心智给同一分类里的箱子排先后（哪个先看、
	// 哪个常用）。缺省时按中文名排——那是稳定的，但不是用户想要的顺序。
	// 没列进数组的箱子按中文名排在后面，这样新增箱子不会打乱已有顺序。
	BoxOrder map[string][]string
}

// boxCategoryPalette 是自定义分类的自动配色；按 key 稳定取色，重建后不跳色。
var boxCategoryPalette = []string{
	"#4a86e8", "#6aa84f", "#e6b800", "#c0392b",
	"#8e7cc3", "#e67c73", "#46bdc6", "#9e9e9e",
}

// boxCategoryColor 给没有显式颜色的分类分配一个稳定颜色。
func boxCategoryColor(key string) string {
	h := 0
	for _, r := range key {
		h = (h*31 + int(r)) % (1 << 20)
	}
	if h < 0 {
		h = -h
	}
	return boxCategoryPalette[h%len(boxCategoryPalette)]
}

// builtinBoxCategories 是内置分类：按「打开方式 + 获取渠道」自动判定。
// 顺序即看板列顺序；内置分类可以被删除，「恢复默认」会把它们重建回来。
var builtinBoxCategories = []boxSourceCategory{
	{Key: "slot", Label: "需解锁", Builtin: true, Color: "#6aa84f"},
	{Key: "instant", Label: "立即打开", Builtin: true, Color: "#4a86e8"},
	{Key: "shop", Label: "商店购买", Builtin: true, Color: "#e6b800"},
	{Key: "unreachable", Label: "无法正常获取", Builtin: true, Color: "#c0392b"},
}

// deprecatedBoxCategories 是旧版内置分类：读取旧配置时丢弃这些分类，
// 指向它们的覆盖也一并丢弃（回退到新的自动判定），避免旧分类与旧覆盖残留。
var deprecatedBoxCategories = map[string]bool{
	"basic": true, "superior": true, "normal": true, "tutorial": true,
}

// autoBoxCategory 按「打开方式 + 获取渠道」给箱子自动分类：
// 商店发货清单里的箱子 → shop；明确无正常渠道的 → unreachable；
// 其余看 openType：Slot → slot（需解锁），Instant → instant（立即打开）。
func (s *Server) autoBoxCategory(configID, name string, openType int) string {
	shop := s.shopBoxNames()
	isShop := shop[configID] || shop[name]
	return autoBoxCategoryOf(name, openType, isShop)
}

// autoBoxCategoryOf 是纯判定，便于单测覆盖。
func autoBoxCategoryOf(name string, openType int, isShopBox bool) string {
	if isShopBox {
		return "shop"
	}
	if boxUnobtainable(name) {
		return "unreachable"
	}
	if openType == openingTypeSlot {
		return "slot"
	}
	return "instant"
}

// boxUnobtainable 是明确没有正常获取渠道的箱子（测试箱、未接入礼包等）。
// 其余没在商店也不在名单里的箱子，按打开方式归「需解锁 / 立即打开」。
func boxUnobtainable(name string) bool {
	switch {
	case strings.HasPrefix(name, "GachaBox_Special_"),
		strings.HasPrefix(name, "GachaBox_Test_"):
		return true
	case name == "GachaBox_IslandFinished",
		name == "GachaBox_Bundle_Starter_Magic",
		name == "GachaBox_CardPurchaseDummy":
		return true
	}
	return false
}

// autoBoxLabel 返回自动分类的固定中文名（不受分类删除/改名影响）。
func autoBoxLabel(key string) string {
	switch key {
	case "slot":
		return "需解锁"
	case "instant":
		return "立即打开"
	case "shop":
		return "商店购买"
	case "unreachable":
		return "无法正常获取"
	}
	return key
}

func (s *Server) boxSourcesPath() string { return filepath.Join(s.dataDir(), "box_sources.json") }

// boxSources 读取覆盖配置并与内置分类合并：内置分类始终存在且排在最前，
// 自定义分类按文件顺序追加；非法/失效的覆盖条目直接丢弃。
func (s *Server) boxSources() boxSourcesFile {
	out := boxSourcesFile{
		Categories:  append([]boxSourceCategory{}, builtinBoxCategories...),
		Assignments: map[string]string{},
	}
	raw := jsonfile.ReadMap(s.boxSourcesPath())
	if raw == nil {
		return out
	}
	// 分类集合与顺序以文件为准（支持排序与删除内置分类）；文件里没有分类表
	// （或全是坏数据）时才回落到内置分类。内置分类的 key / 内置标记 / 颜色固定，
	// 显示名可改。
	builtinByKey := map[string]boxSourceCategory{}
	for _, c := range out.Categories {
		builtinByKey[c.Key] = c
	}
	ordered := make([]boxSourceCategory, 0, len(out.Categories))
	seen := map[string]bool{}
	if cats := arr(raw["categories"]); len(cats) > 0 {
		for _, v := range cats {
			c := obj(v)
			key, label := str(c["key"]), str(c["label"])
			if key == "" || label == "" || seen[key] || deprecatedBoxCategories[key] {
				continue
			}
			seen[key] = true
			if builtin, ok := builtinByKey[key]; ok {
				// 内置分类只是出厂预置：显示名/默认隐藏/颜色以文件为准，
				// key 与出厂色由内置定义提供（「恢复默认」会重置回出厂色）。
				builtin.Label = label
				builtin.Hidden = c["hidden"] == true
				if col := str(c["color"]); validHexColor(col) {
					builtin.Color = col
				}
				ordered = append(ordered, builtin)
				continue
			}
			ordered = append(ordered, boxSourceCategory{
				Key: key, Label: label, Hidden: c["hidden"] == true, Color: str(c["color"]),
			})
		}
	}
	if len(ordered) > 0 {
		// 旧版配置迁移：文件里还带着已废弃的内置分类（基础箱/特级箱/正常可获取/教程）时，
		// 把内置分类统一换回新定义（slot/instant/shop/unreachable）并补全缺失项，
		// 否则迁移后的看板/下拉会没有这几列可落。新文件保存后不再触发补全，
		// 用户删除内置分类的行为仍然有效。
		migrated := false
		for _, v := range arr(raw["categories"]) {
			if deprecatedBoxCategories[str(obj(v)["key"])] {
				migrated = true
				break
			}
		}
		if migrated {
			seenKeys := map[string]bool{}
			for _, c := range ordered {
				seenKeys[c.Key] = true
			}
			next := make([]boxSourceCategory, 0, len(ordered)+len(builtinBoxCategories))
			for _, c := range ordered {
				if b, ok := builtinByKey[c.Key]; ok {
					next = append(next, b)
				} else {
					next = append(next, c)
				}
			}
			for _, c := range builtinBoxCategories {
				if !seenKeys[c.Key] {
					next = append(next, c)
				}
			}
			ordered = next
		}
		out.Categories = ordered
	}
	// 旧文件没有 color 或自定义分类未带颜色时补一个稳定色，保证看板不出现空色块。
	for i := range out.Categories {
		if out.Categories[i].Color == "" {
			out.Categories[i].Color = boxCategoryColor(out.Categories[i].Key)
		}
	}
	valid := map[string]bool{}
	for _, c := range out.Categories {
		valid[c.Key] = true
	}
	for k, v := range obj(raw["assignments"]) {
		key := str(v)
		// 指向旧版内置分类的覆盖一并丢弃：箱子回退到新的自动判定。
		if valid[key] && !deprecatedBoxCategories[key] {
			out.Assignments[k] = key
		}
	}
	// 箱子顺序同样只保留合法分类的条目：分类被删后它那段顺序就没有意义了。
	out.BoxOrder = map[string][]string{}
	if raw := jsonfile.ReadMap(s.boxSourcesPath()); raw != nil {
		for catKey, list := range obj(raw["boxOrder"]) {
			if !valid[catKey] {
				continue
			}
			ids := make([]string, 0, len(arr(list)))
			seen := map[string]bool{}
			for _, v := range arr(list) {
				id := str(v)
				// 去重：手改过的文件可能重复，重复项会让排序结果不确定。
				if id == "" || seen[id] {
					continue
				}
				seen[id] = true
				ids = append(ids, id)
			}
			if len(ids) > 0 {
				out.BoxOrder[catKey] = ids
			}
		}
	}
	return out
}

// categoryByKey 返回分类定义；未知 key 返回 false。
func categoryByKey(cats []boxSourceCategory, key string) (boxSourceCategory, bool) {
	for _, c := range cats {
		if c.Key == key {
			return c, true
		}
	}
	return boxSourceCategory{}, false
}

// boxOrderRanker 把「分类顺序 → 分类内自定义顺序 → 中文名」这一套排序固定成
// 唯一实现，凡是给网页输出「箱子列表」的接口都必须用它。
//
// 为什么要收成一处：入参是泛型（看板行与下拉项是两种结构），所以用 configId/中文名
// 两个取值的函数代替具体类型。曾经 boxCatalog 自己按中文名排一份，结果同一份
// boxOrder 在看板与「加入手提箱」下拉里给出两种顺序。
//
// 中文名兜底用 Unicode 码点比较，不用 localeCompare：Go 端没有拼音表，
// 前端也不能自己再排一次（两套算法对「普通/特级/皇家」的顺序正好相反）。
type boxOrderRanker struct {
	catRank   map[string]int            // 分类 key → 分类表里的位置
	orderRank map[string]map[string]int // 分类 key → configId → 用户排的位置
}

func newBoxOrderRanker(state boxSourcesFile) boxOrderRanker {
	r := boxOrderRanker{
		catRank:   make(map[string]int, len(state.Categories)),
		orderRank: make(map[string]map[string]int, len(state.BoxOrder)),
	}
	for i, c := range state.Categories {
		r.catRank[c.Key] = i
	}
	for catKey, ids := range state.BoxOrder {
		m := make(map[string]int, len(ids))
		for i, id := range ids {
			m[id] = i
		}
		r.orderRank[catKey] = m
	}
	return r
}

// less 报告 a 是否排在 b 之前。group/configID/zh 分别由调用方从自己的行里取。
func (r boxOrderRanker) less(groupA, configA, zhA string, groupB, configB, zhB string) bool {
	ca, okA := r.catRank[groupA]
	cb, okB := r.catRank[groupB]
	// 未知分类（分类被删后残留的箱子）排最后：catRank 缺省是 0，必须先判存在。
	if okA != okB {
		return okA
	}
	if okA && ca != cb {
		return ca < cb
	}
	ra, okRa := r.orderRank[groupA][configA]
	rb, okRb := r.orderRank[groupB][configB]
	// 没进 boxOrder 的排在已排好的之后：新增箱子不能插到用户排好的部分中间。
	if okRa != okRb {
		return okRa
	}
	if okRa && ra != rb {
		return ra < rb
	}
	if zhA != zhB {
		return zhA < zhB
	}
	return configA < configB
}

// boxSourceItem 是来源看板的一行（一个箱子）。
type boxSourceItem struct {
	ConfigID    string  `json:"configId"`
	Zh          string  `json:"zh"`
	Name        string  `json:"name"`
	HoursToOpen float64 `json:"hoursToOpen"`
	Slot        bool    `json:"slot"`      // 是否进手提箱栏位（Instant 型只能由客户端自动打开）
	AutoGroup   string  `json:"autoGroup"` // 自动判定分类 key
	AutoLabel   string  `json:"autoLabel"` // 自动分类的中文名（内置语义，不受分类删除/改名影响）
	Group       string  `json:"group"`     // 覆盖后分类
}

// boxSourceItems 列出**全部**箱子配置及其自动/当前分类。
//
// 分类是网页版全局的：商店箱、史诗手提箱这类不进手提箱栏位的 Instant 箱子
// 也要能归类与查看（否则它们没有入口出现在面板里）；是否进栏位由 Slot 标出来，
// 宝箱页「加入手提箱」下拉仍只列 Slot 箱子。
func (s *Server) boxSourceItems() []boxSourceItem {
	if s.Game == nil || s.Game.Data.Boxes == nil {
		return []boxSourceItem{}
	}
	state := s.boxSources()
	slot := s.boxSlotCatalog()
	out := make([]boxSourceItem, 0, len(s.Game.Data.Boxes.Boxes))
	for configID, def := range s.Game.Data.Boxes.Boxes {
		if def == nil {
			continue
		}
		autoKey := s.autoBoxCategory(configID, def.Name, def.OpenType)
		group := autoKey
		if ov := state.Assignments[configID]; ov != "" {
			group = ov
		}
		out = append(out, boxSourceItem{
			ConfigID:    configID,
			Zh:          s.itemName(configID, def.Name),
			Name:        def.Name,
			HoursToOpen: def.HoursToOpen,
			Slot:        slot[configID],
			AutoGroup:   autoKey,
			AutoLabel:   autoBoxLabel(autoKey),
			Group:       group,
		})
	}
	// 排序：分类顺序 → 分类内自定义顺序 → 中文名兜底，统一走 boxOrderRanker。
	//
	// 分类顺序决定段的先后（与看板列序一致）；段内先按用户拖出来的 BoxOrder，
	// 没进 BoxOrder 的（新箱子、或从没排过的分类）按中文名排在段尾——
	// 这样新增一个箱子不会打乱用户已经排好的部分。
	ranker := newBoxOrderRanker(state)
	sort.SliceStable(out, func(i, j int) bool {
		return ranker.less(out[i].Group, out[i].ConfigID, out[i].Zh,
			out[j].Group, out[j].ConfigID, out[j].Zh)
	})
	return out
}

func (s *Server) handleBoxSources(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	state := s.boxSources()
	respondData(w, http.StatusOK, boxSourcesView{
		Categories: state.Categories,
		Boxes:      s.boxSourceItems(),
		BoxOrder:   state.BoxOrder,
	})
}

// boxSourcesView 是箱子来源归类接口的 data 形状。
type boxSourcesView struct {
	Categories []boxSourceCategory `json:"categories"`
	Boxes      []boxSourceItem     `json:"boxes"`
	// BoxOrder 透出「分类内自定义顺序」，供排查与「顺序是否已保存」的核对。
	// 前端渲染不依赖它——Boxes 已经按这个顺序排好了，多一份只会让两处可能不一致。
	BoxOrder map[string][]string `json:"boxOrder,omitempty"`
}

// boxSourcesPatch 是来源看板的保存请求：
//   - items：把箱子移动到指定分类
//   - addCategory：新增自定义分类（自动生成 key）
//   - removeCategory：删除自定义分类（内置不可删、仍有箱子不可删）
//   - renameCategory：重命名自定义分类（内置分类名固定）
//   - order：调整分类列顺序（必须包含全部分类）
//   - reset：恢复自动判定（删除覆盖）
//   - resetAll：清空所有覆盖与自定义分类，回到内置分类
type boxSourcesPatch struct {
	Items []struct {
		ConfigID string `json:"configId"`
		Group    string `json:"group"`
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
	// BoxOrder 是「某个分类内箱子的新顺序」：{"category":"slot","ids":["a","b"]}。
	// 只提交一个分类，不整体覆盖——排列是多分类并存的状态，整体覆盖会让
	// 一次失误冲掉别的分类已排好的顺序。
	BoxOrder *struct {
		Category string   `json:"category"`
		IDs      []string `json:"ids"`
	} `json:"boxOrder"`
}

func (s *Server) handleBoxSourcesWrite(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	var p boxSourcesPatch
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}
	state := s.boxSources()
	// 一键恢复默认：清空覆盖与自定义分类，后续请求体里的其他字段照常处理（相当于在默认视图上操作）。
	if p.ResetAll {
		state.Categories = append([]boxSourceCategory{}, builtinBoxCategories...)
		state.Assignments = map[string]string{}
	}
	valid := map[string]bool{}
	for _, c := range state.Categories {
		valid[c.Key] = true
	}

	if p.AddCategory != "" {
		label := strings.TrimSpace(p.AddCategory)
		if label == "" {
			writeErr(w, http.StatusBadRequest, "分类名不能为空")
			return
		}
		for _, c := range state.Categories {
			if c.Label == label {
				writeErr(w, http.StatusBadRequest, "分类「%s」已存在", label)
				return
			}
		}
		key := "custom"
		for i := 1; ; i++ {
			k := "custom-" + strconv.Itoa(i)
			if !valid[k] {
				key = k
				break
			}
		}
		state.Categories = append(state.Categories, boxSourceCategory{
			Key: key, Label: label, Color: boxCategoryColor(key),
		})
		valid[key] = true
	}

	if p.RemoveCategory != "" {
		if cat, ok := categoryByKey(state.Categories, p.RemoveCategory); !ok {
			writeErr(w, http.StatusBadRequest, "未知分类 %q", p.RemoveCategory)
			return
		} else if len(state.Categories) <= 1 {
			writeErr(w, http.StatusBadRequest, "至少保留一个分类")
			return
		} else {
			// 显式覆盖与「自动归类到该分类」的箱子都算占用：删列前必须先把箱子移到
			// 别的分类，否则这些箱子会失去分类、在看板里静默消失。范围是全部箱子，
			// 不只是能进栏位的那些。
			for configID, def := range s.Game.Data.Boxes.Boxes {
				if def == nil {
					continue
				}
				group := s.autoBoxCategory(configID, def.Name, def.OpenType)
				if ov := state.Assignments[configID]; ov != "" {
					group = ov
				}
				if group == p.RemoveCategory {
					writeErr(w, http.StatusConflict, "分类「%s」里还有箱子（%s），先把它们移走再删", cat.Label, configID)
					return
				}
			}
		}
		remain := make([]boxSourceCategory, 0, len(state.Categories))
		for _, c := range state.Categories {
			if c.Key != p.RemoveCategory {
				remain = append(remain, c)
			}
		}
		state.Categories = remain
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
		for i := range state.Categories {
			if state.Categories[i].Key == key {
				idx = i
			}
		}
		if idx < 0 {
			writeErr(w, http.StatusBadRequest, "未知分类 %q", key)
			return
		}
		for _, c := range state.Categories {
			if c.Key != key && c.Label == label {
				writeErr(w, http.StatusBadRequest, "分类「%s」已存在", label)
				return
			}
		}
		// 内置分类只固定 key / 默认收起 / 颜色，显示名允许改。
		state.Categories[idx].Label = label
	}

	if p.SetColor != nil {
		key := strings.TrimSpace(p.SetColor.Key)
		color := strings.TrimSpace(p.SetColor.Color)
		if !validHexColor(color) {
			writeErr(w, http.StatusBadRequest, "颜色必须是 #rrggbb 格式")
			return
		}
		idx := -1
		for i := range state.Categories {
			if state.Categories[i].Key == key {
				idx = i
			}
		}
		if idx < 0 {
			writeErr(w, http.StatusBadRequest, "未知分类 %q", key)
			return
		}
		// 分类平等：内置分类也能改颜色（「恢复默认」会重置回出厂色）。
		state.Categories[idx].Color = color
	}

	if p.SetHidden != nil {
		key := strings.TrimSpace(p.SetHidden.Key)
		idx := -1
		for i := range state.Categories {
			if state.Categories[i].Key == key {
				idx = i
			}
		}
		if idx < 0 {
			writeErr(w, http.StatusBadRequest, "未知分类 %q", key)
			return
		}
		state.Categories[idx].Hidden = p.SetHidden.Hidden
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
		if len(seen) != len(state.Categories) {
			writeErr(w, http.StatusBadRequest, "排序必须包含全部分类（当前 %d 个，提交 %d 个）", len(state.Categories), len(seen))
			return
		}
		byKey := map[string]boxSourceCategory{}
		for _, c := range state.Categories {
			byKey[c.Key] = c
		}
		ordered := make([]boxSourceCategory, 0, len(state.Categories))
		for _, k := range p.Order {
			ordered = append(ordered, byKey[k])
		}
		state.Categories = ordered
	}

	if p.BoxOrder != nil {
		catKey := strings.TrimSpace(p.BoxOrder.Category)
		if !valid[catKey] {
			writeErr(w, http.StatusBadRequest, "未知分类 %q", p.BoxOrder.Category)
			return
		}
		ids := make([]string, 0, len(p.BoxOrder.IDs))
		seen := map[string]bool{}
		for _, id := range p.BoxOrder.IDs {
			id = strings.TrimSpace(id)
			if id == "" || seen[id] {
				continue
			}
			// 每个 id 必须是真实箱子，且当前归在这个分类下：
			// 允许排别的分类的箱子会让看板出现「排了但看不到」的幽灵条目。
			if s.Game == nil || s.Game.Data.Boxes == nil || s.Game.Data.Boxes.Boxes[id] == nil {
				writeErr(w, http.StatusBadRequest, "箱子 %q 不在箱子数据表里", id)
				return
			}
			group := s.autoBoxCategory(id, s.Game.Data.Boxes.Boxes[id].Name, s.Game.Data.Boxes.Boxes[id].OpenType)
			if ov := state.Assignments[id]; ov != "" {
				group = ov
			}
			if group != catKey {
				writeErr(w, http.StatusBadRequest,
					"箱子 %q 现在属于分类 %q，不能排进 %q", id, group, catKey)
				return
			}
			seen[id] = true
			ids = append(ids, id)
		}
		if state.BoxOrder == nil {
			state.BoxOrder = map[string][]string{}
		}
		if len(ids) == 0 {
			delete(state.BoxOrder, catKey)
		} else {
			state.BoxOrder[catKey] = ids
		}
	}

	for _, it := range p.Items {
		configID := strings.TrimSpace(it.ConfigID)
		group := strings.TrimSpace(it.Group)
		if !valid[group] {
			writeErr(w, http.StatusBadRequest, "未知分类 %q", it.Group)
			return
		}
		// 归类是网页版全局的：全部箱子配置都能移动（含不进手提箱栏位的商店箱），
		// 不再限定「加入手提箱」目录。
		if s.Game.Data.Boxes.Boxes[configID] == nil {
			writeErr(w, http.StatusBadRequest, "箱子 %q 不在箱子数据表里，不能归类", it.ConfigID)
			return
		}
		state.Assignments[configID] = group
	}
	for _, id := range p.Reset {
		delete(state.Assignments, strings.TrimSpace(id))
	}

	// 分类表与覆盖表按 JSON 对象写回；文件不存在时 backupFile 返回空，不视为失败。
	backup, err := s.backupFile(s.boxSourcesPath())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "备份失败：%v", err)
		return
	}
	if err := jsonfile.Write(s.boxSourcesPath(), map[string]any{
		"_说明":         "箱子来源归类（仅面板展示，不影响游戏发放）；缺省或删除条目回落自动判定",
		"categories":  state.Categories,
		"assignments": state.Assignments,
		"boxOrder":    state.BoxOrder,
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, "写入失败：%v", err)
		return
	}
	// 归类只影响网页展示，不改变真实发放入口；回整份新状态让看板直接重绘。
	respondWrite(w, writeResult{
		Backup: backup,
		Data: boxSourcesView{
			Categories: state.Categories,
			Boxes:      s.boxSourceItems(),
			BoxOrder:   state.BoxOrder,
		},
	})
}

// validHexColor 校验 #rrggbb 颜色，避免把任意字符串写进样式。
func validHexColor(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for _, r := range s[1:] {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
			continue
		}
		return false
	}
	return true
}
