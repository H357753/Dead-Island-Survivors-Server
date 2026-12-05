// 本文件是「箱子在哪些岛启用」的覆盖层，服务于「配置表 · 岛屿」的宝箱参数栏位。
//
// 语义边界（改动前先读，别把它当成宝箱分类）：
//   - box_sources.go   → 箱子**叫什么分组**，纯展示，跨岛同一套
//   - 本文件            → 箱子在**哪座岛参与尸群奖励抽签**，按岛分开
//
// 两者都叫「箱子…」但轴不同：前者是展示维度，后者是玩法开关。
//
// 关掉一个箱子不会删除它的档位参数（box_data.json 不动），也不会删掉奖励表里
// 已经引用它的条目——只是抽取时跳过它。这样重新启用就能恢复，不用重配。
//
// 数据存 server/box_island_enabled.json，形如：
//
//	{"_说明": "...", "disabled": {"<箱子guid>": [<岛序>, ...]}}
//
// 文件缺失 / 损坏 = 全部启用（零迁移成本，与 box_sources.json 同一套回退思路）。
package panel

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"

	"di7d/server/internal/jsonfile"
)

// boxIslandEnabledPath 是覆盖层文件位置。
func (s *Server) boxIslandEnabledPath() string {
	return filepath.Join(s.dataDir(), "box_island_enabled.json")
}

// boxIslandDisabled 读出「箱子 guid → 被禁用的岛序集合」。
//
// 只保存**禁用**项而不是启用项：箱子总数固定、岛屿数也固定，但默认状态是启用，
// 存禁用集合能让文件在绝大多数情况下是空的（此时根本没有这个文件），
// 也避免新增一座岛要回填 38 条启用记录。
func (s *Server) boxIslandDisabled() map[string]map[int]bool {
	out := map[string]map[int]bool{}
	raw := jsonfile.ReadMap(s.boxIslandEnabledPath())
	for guid, v := range obj(raw["disabled"]) {
		set := map[int]bool{}
		for _, idx := range arr(v) {
			// 只接受 0~99 的整数岛序：越界值多半是手改坏了文件，直接丢弃而不是带进判定。
			if n := num(idx); n >= 0 && n <= 99 {
				set[n] = true
			}
		}
		if len(set) > 0 {
			out[guid] = set
		}
	}
	return out
}

// boxEnabledAt 判断某个箱子在某座岛是否启用。未登记即启用。
func (s *Server) boxEnabledAt(guid string, islandIndex int) bool {
	set, ok := s.boxIslandDisabled()[guid]
	if !ok {
		return true
	}
	return !set[islandIndex]
}

// boxIslandStateView 是启用开关接口的 data 形状。
//
// Disabled 用「guid → 岛序数组」而不是嵌套 map：前端按需查，
// 数组也让文件保持手改友好（顺序无关，写入时排序）。
type boxIslandStateView struct {
	File     string           `json:"file"`
	Disabled map[string][]int `json:"disabled"`
}

// boxIslandState 组装当前覆盖层，数组排序保证同一份数据每次输出一致。
func (s *Server) boxIslandState() boxIslandStateView {
	state := s.boxIslandDisabled()
	out := make(map[string][]int, len(state))
	for guid, set := range state {
		list := make([]int, 0, len(set))
		for idx := range set {
			list = append(list, idx)
		}
		sort.Ints(list)
		out[guid] = list
	}
	return boxIslandStateView{File: "server/box_island_enabled.json", Disabled: out}
}

func (s *Server) handleBoxIslandState(w http.ResponseWriter, r *http.Request) {
	respondData(w, http.StatusOK, s.boxIslandState())
}

// boxIslandPatch 是写入请求。
//
// 只认一种操作：把「某箱子在某岛」设为启用或禁用。
// 不提供「整体覆盖」——那会让前端一次失误就把所有岛的开关冲掉。
type boxIslandPatch struct {
	GUID    string `json:"guid"`
	Island  int    `json:"island"`
	Enabled *bool  `json:"enabled"`
}

func (s *Server) handleBoxIslandWrite(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	var p boxIslandPatch
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}
	if p.GUID == "" {
		writeErr(w, http.StatusBadRequest, "缺少箱子 guid")
		return
	}
	if p.Enabled == nil {
		writeErr(w, http.StatusBadRequest, "缺少 enabled")
		return
	}
	// 箱子必须真实存在于 box_data，否则这个开关永远不会被任何抽取读到。
	if s.Game.Data.Boxes == nil || s.Game.Data.Boxes.Boxes[p.GUID] == nil {
		writeErr(w, http.StatusNotFound, "箱子 %q 不在 box_data.json 里", p.GUID)
		return
	}
	// 岛序必须对应一座真实存在的岛：越界的开关同样永远不生效。
	valid := false
	for _, is := range s.Game.Data.Islands {
		if is != nil && is.Index == p.Island {
			valid = true
			break
		}
	}
	if !valid {
		writeErr(w, http.StatusBadRequest, "岛序 %d 不存在", p.Island)
		return
	}

	state := s.boxIslandDisabled()
	set := state[p.GUID]
	if *p.Enabled {
		delete(set, p.Island)
	} else {
		if set == nil {
			set = map[int]bool{}
		}
		set[p.Island] = true
		// 先挂回 state 再做下面的统计：防护要看到「包含本次改动」的全貌。
		// 早先的顺序是统计在前、赋值在后，导致 disabledHere 永远少算这一个，
		// 防护形同虚设（实测连停 38 个全部通过）。
		state[p.GUID] = set
	}

	// 一道防护：不允许把某座岛的箱子全部停用。
	//
	// 全停掉之后，这座岛的尸群奖励永远抽不到任何箱子，而界面上看是「正常保存成功」——
	// 这种状态没有任何合理用途，却极容易由一次误操作（连点、脚本批量写）造成。
	// 实测中确实出现过 36 个箱子全被写成停用，恢复要靠删文件，代价太大。
	if !*p.Enabled {
		total := 0
		disabledHere := 0
		if s.Game.Data.Boxes != nil {
			for guid := range s.Game.Data.Boxes.Boxes {
				total++
				// 必须显式判断 map 是否为 nil 再取键：对 nil map 取下标会返回零值，
				// 那样统计出来永远是 0 个停用，这道防护就等于没写（实测踩过）。
				if set, ok := state[guid]; ok && set[p.Island] {
					disabledHere++
				}
			}
		}
		if total > 0 && disabledHere >= total {
			writeErr(w, http.StatusBadRequest,
				"不能把这座岛的箱子全部停用（%d/%d 已停）：至少保留一个，否则尸群奖励永远抽不到箱子",
				disabledHere, total)
			return
		}
	}
	if len(set) == 0 {
		delete(state, p.GUID)
	} else {
		state[p.GUID] = set
	}

	// 落盘前把 set 转成有序数组，避免同一份状态每次写出不同的键序。
	disabled := make(map[string]any, len(state))
	for guid, s := range state {
		list := make([]int, 0, len(s))
		for idx := range s {
			list = append(list, idx)
		}
		sort.Ints(list)
		disabled[guid] = list
	}
	backup, err := s.backupFile(s.boxIslandEnabledPath())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "备份失败：%v", err)
		return
	}
	if err := jsonfile.Write(s.boxIslandEnabledPath(), map[string]any{
		"_说明":      "箱子在哪些岛停用（只影响尸群奖励抽签，不影响箱子本身的档位参数）",
		"disabled": disabled,
	}); err != nil {
		writeErr(w, http.StatusInternalServerError, "写入失败：%v", err)
		return
	}
	respondWrite(w, writeResult{
		Changed: map[string]any{
			"guid": p.GUID, "island": p.Island, "enabled": *p.Enabled,
		},
		Backup: backup,
		Data:   s.boxIslandState(),
	})
}

// islandIndexName 是错误信息里用来描述岛序的辅助：找不到时原样返回序号，
// 不编造岛名。
func (s *Server) islandIndexName(index int) string {
	if s.Game != nil {
		if is, _ := s.Game.Data.IslandByIndex(index); is != nil {
			return s.islandName(index, is.Name)
		}
	}
	return "岛序 " + strconv.Itoa(index)
}
