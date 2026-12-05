// 本文件是面板的岛屿任务详情：把 islands.json 的静态任务链与
// islands_progress.json 的运行时状态拼成一张可读页面。
//
// 只读，不写任何存档——任务实例的生成/清退由服务端引擎负责，
// 面板直接改 sideMissions 会让 objectId 与客户端缓存对不上。
package panel

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"time"

	"di7d/server/internal/game"
	"di7d/server/internal/gamedata"
	"di7d/server/internal/jsonfile"
)

type questView struct {
	Island   questIsland   `json:"island"`
	Progress questProgress `json:"progress"`
	Stages   []questStage  `json:"stages"`
	Runtime  questRuntime  `json:"runtime"`
}

type questIsland struct {
	ConfigID   string `json:"configId"`
	Name       string `json:"name"`
	RawName    string `json:"rawName"`
	Index      int    `json:"index"`
	Goal       int    `json:"goal"`
	StartMetal int    `json:"startMetal"`
	Tutorial   bool   `json:"tutorial"`
	Current    bool   `json:"current"`
}

type questProgress struct {
	Survivors     int   `json:"survivors"`
	SurvivorsPeak int   `json:"survivorsPeak"`
	Metal         int   `json:"metal"`
	StageIndex    int   `json:"stageIndex"`
	CampLevel     int   `json:"campLevel"`
	EventAnchorAt int64 `json:"eventAnchorAt"`
	EventSeq      int   `json:"eventSeq"`
	EventCount    int   `json:"eventCount"`
}

type questStage struct {
	Index           int              `json:"index"`
	ZombieLevel     int              `json:"zombieLevel"`
	SurvivorsNeeded int              `json:"survivorsNeeded"`
	MetalGoal       int              `json:"metalGoal"`
	TrapLimit       int              `json:"trapLimit"`
	Active          bool             `json:"active"`
	Reached         bool             `json:"reached"`
	Camps           []questTask      `json:"camps"`
	Sides           []questTask      `json:"sides"`
	Events          []questTask      `json:"events"`
	Rewards         []questRewardRow `json:"rewards"`
}

type questTask struct {
	Title      string `json:"title"`
	Subtitle   string `json:"subtitle"`
	GUID       string `json:"guid"`
	Tier       int    `json:"tier"`
	TierName   string `json:"tierName"`
	Mode       int    `json:"mode"`
	ModeName   string `json:"modeName"`
	HordeLevel int    `json:"hordeLevel"`
	HordeSpeed int    `json:"hordeSpeed"`
	Boss       bool   `json:"boss"`
	BoxReward  bool   `json:"boxReward"`
	Weight     int    `json:"weight"`
	LocationID string `json:"locationId"`
}

type questRewardGroup struct {
	Kind  string           `json:"kind"`
	Label string           `json:"label"`
	Items []questRewardRow `json:"items"`
}

type questRewardRow struct {
	GUID   string `json:"guid"`
	Name   string `json:"name"`
	Config string `json:"config"`
	Level  int    `json:"level"`
	Easy   int    `json:"easy"`
	Medium int    `json:"medium"`
	Hard   int    `json:"hard"`
	Boss   int    `json:"boss"`
	Amount int    `json:"amount"`
	Cards  int    `json:"cards"`
	// IsBox 标记这一条是箱子奖励：只有箱子能用 op=level 调档位，
	// 前端据此决定要不要给档位选择器——给非箱子物品一个改不了的控件，
	// 比不给更让人困惑。
	IsBox bool `json:"isBox,omitempty"`
	// Chance 是该箱子被抽中的掉落概率（百分比 0~100）。
	//
	// 语义边界：这是「多个箱子中抽中这一个的概率」，不是宝箱参数里的 pct
	//（箱内某稀有度卡被抽中的比例）。两者都在岛屿页出现，措辞必须分开。
	// 缺省（0）且该档位只有这一个箱子时表示必得；该档位有 ≥2 个箱子时，
	// 0 表示「配置为 0%」，由前端按「是否只有一个箱子」决定要不要显示它。
	Chance int `json:"chance"`
	// ChanceApplicable 表示这一行「当前是否可以配概率」：只有该档位里
	// 存在 ≥2 个箱子时才为 true。由后端算而不是前端自己数，避免前端
	// 数错导致单箱子档位也显示概率框（方案明确要求单箱子不显示概率）。
	ChanceApplicable bool `json:"chanceApplicable,omitempty"`
}

type questRuntime struct {
	Hordes        []runtimeRow `json:"hordes"`
	Sides         []runtimeRow `json:"sides"`
	Cooldowns     []runtimeRow `json:"cooldowns"`
	Events        []runtimeRow `json:"events"`
	EventAnchorAt int64        `json:"eventAnchorAt"`
	EventLog      int          `json:"eventLog"`
	// HordesLegal 是营地尸群组成是否合法，以及合法区间与缺位原因。
	// 「移除」只删一条，删完可能落在非法组成上；面板必须能把这件事说出来，
	// 判定口径与服务端进岛检查同源（game.RaidHordeLegality）。
	HordesLegal hordeLegalityRow `json:"hordesLegal"`
}

// hordeLegalityRow 是尸群组成合法性在前端的形状。
//
// issue 给机器码（too_few / too_many / missing_kind / protected_illegal），
// 中文措辞由前端按码表翻译——面板文案不从这里下发，避免两处各写一份。
type hordeLegalityRow struct {
	Applicable bool     `json:"applicable"`
	Legal      bool     `json:"legal"`
	Issue      string   `json:"issue,omitempty"`
	Count      int      `json:"count"`
	Loot       int      `json:"loot"`
	Survivor   int      `json:"survivor"`
	Minimum    int      `json:"minimum"`
	Maximum    int      `json:"maximum"`
	Protected  bool     `json:"protected"`
	Missing    []string `json:"missing,omitempty"`
}

type runtimeRow struct {
	ID     string `json:"id,omitempty"` // 尸群 id，供「立即抵达 / 移除」定位
	Slot   int    `json:"slot"`         // 侧任务槽位（0 是合法槽位，不能用 omitempty），供「删除」定位
	Title  string `json:"title"`
	Detail string `json:"detail"`
	At     int64  `json:"at"`    // 毫秒时间戳：抵达 / 到期 / 可再刷
	State  string `json:"state"` // 在途 / 已抵达 / 存活 / 冷却中
}

// rewardLabels 是奖励表分组的官方叫法，见 docs/架构与玩法/任务体系.md §3。
var rewardLabels = map[string]string{
	"CampMission":       "营地尸群",
	"ReactivateMission": "重启设施",
	"LootMission":       "收集补给",
	"SurvivorMission":   "营救幸存者",
	"OnslaughtMission":  "限时突袭",
	"BossKill":          "首领击杀",
}

func (s *Server) handleIslandQuests(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	id := r.PathValue("configId")
	def := s.Game.IslandDef(id)
	if def == nil {
		writeErr(w, http.StatusNotFound, "未知岛屿 %q", id)
		return
	}
	respondData(w, http.StatusOK, s.buildQuestView(id, def))
}

func (s *Server) buildQuestView(id string, def *gamedata.Island) questView {
	progress := jsonfile.ReadMap(filepath.Join(s.savesDir(), "islands_progress.json"))
	p := obj(progress[id])
	survivors := num(p["survivors"])
	// 阶段只由幸存者数决定：取「门槛已满足」的最后一个阶段。
	stageIdx := 0
	for i, st := range def.Stages {
		if survivors >= st.SurvivorsNeeded {
			stageIdx = i
		}
	}

	view := questView{
		Island: questIsland{
			ConfigID:   id,
			Name:       s.islandName(def.Index, def.Name),
			RawName:    def.Name,
			Index:      def.Index,
			Goal:       def.Goal,
			StartMetal: def.StartMetal,
			Tutorial:   id == game.TutorialIsland,
			Current:    s.Game.CurrentIsland() == id,
		},
		Progress: questProgress{
			Survivors:     survivors,
			SurvivorsPeak: num(p["survivorsPeak"]),
			Metal:         num(p["metal"]),
			StageIndex:    stageIdx,
			CampLevel:     stageIdx + 1,
			EventAnchorAt: int64(num(p["eventAnchorAt"])),
			EventSeq:      num(p["eventSeq"]),
			EventCount:    len(arr(p["eventLog"])),
		},
	}

	for i, st := range def.Stages {
		stage := questStage{
			Index:           i,
			ZombieLevel:     st.ZombieLevel,
			SurvivorsNeeded: st.SurvivorsNeeded,
			MetalGoal:       st.MetalGoal,
			TrapLimit:       st.TrapLimit,
			Active:          i == stageIdx,
			Reached:         survivors >= st.SurvivorsNeeded,
			Camps:           make([]questTask, 0, len(st.Camps)),
			Sides:           make([]questTask, 0, len(st.Sides)),
			Events:          make([]questTask, 0, len(st.Events)),
			Rewards:         make([]questRewardRow, 0, len(st.CampLevelRewards)),
		}
		for _, c := range st.Camps {
			stage.Camps = append(stage.Camps, questTask{
				Title:      "营地 " + c.Key,
				Subtitle:   c.Name,
				GUID:       c.GUID,
				Tier:       c.Tier,
				TierName:   tierName(c.Tier),
				HordeLevel: c.HordeLevel,
				HordeSpeed: c.HordeSpeed,
				Boss:       c.Tier == 3,
				BoxReward:  c.BoxReward,
				Weight:     c.Weight,
			})
		}
		for _, sd := range st.Sides {
			title, _ := readableTask(sd.Name)
			// tier 在侧任务里是变体编号，不是难度档位，塞进界面会误导，故不填 TierName。
			stage.Sides = append(stage.Sides, questTask{
				Title:      title,
				Subtitle:   sd.Name,
				GUID:       sd.GUID,
				Tier:       sd.Tier,
				Mode:       sd.Mode,
				ModeName:   modeName(sd.Mode),
				LocationID: sd.LocationID,
			})
		}
		for _, ev := range st.Events {
			title, _ := readableTask(ev.Name)
			stage.Events = append(stage.Events, questTask{
				Title:     title,
				Subtitle:  ev.Name,
				GUID:      ev.GUID,
				Mode:      ev.Mode,
				ModeName:  modeName(ev.Mode),
				BoxReward: ev.BoxReward,
			})
		}
		for _, rw := range st.CampLevelRewards {
			stage.Rewards = append(stage.Rewards, s.campRewardRow(rw))
		}
		view.Stages = append(view.Stages, stage)
	}

	view.Runtime = s.questRuntime(def, p, view.Stages)
	view.Runtime.HordesLegal = s.hordeLegalityRow(id, p)
	return view
}

// hordeLegalityRow 把玩法层的判定翻成前端的形状。
//
// 判定只读、不落盘：面板与服务端共享同一份 islands_progress.json，
// 在这里顺手写回会与服务端下一次轮询竞争（见 game/horde_legality.go 的文件头）。
func (s *Server) hordeLegalityRow(configID string, p map[string]any) hordeLegalityRow {
	if s.Game == nil || configID == "" {
		return hordeLegalityRow{Applicable: true}
	}
	v := s.Game.RaidHordeLegality(configID, p)
	return hordeLegalityRow{
		Applicable: v.Applicable, Legal: v.Legal, Issue: string(v.Issue),
		Count: v.Count, Loot: v.Loot, Survivor: v.Survivor,
		Minimum: v.Minimum, Maximum: v.Maximum, Protected: v.Protected,
		Missing: v.MissingKinds,
	}
}

// campRewardRow 是阶段进度奖励：只有一次性数量与卡数。
func (s *Server) campRewardRow(item gamedata.ItemAmount) questRewardRow {
	return questRewardRow{
		GUID: item.GUID, Config: item.Item, Amount: item.Amount, Cards: item.NumCards,
		Name: s.itemName(item.GUID, item.Item),
	}
}

// itemName 优先用本地化中文名，目录里没有就退回配置名。
func (s *Server) itemName(guid, config string) string {
	if it, ok := s.itemCatalog()[guid]; ok && it.Zh != "" {
		return it.Zh
	}
	return config
}

// questRuntime 汇总当前岛已经生成的任务实例与在途尸群。
func (s *Server) questRuntime(def *gamedata.Island, p map[string]any, stages []questStage) questRuntime {
	out := questRuntime{
		// 四个切片预置为空数组：Go 的 nil slice 会序列化成 null，
		// 前端直接读 .length 就会炸，而「没有在途尸群」是常态。
		Hordes:        []runtimeRow{},
		Sides:         []runtimeRow{},
		Cooldowns:     []runtimeRow{},
		Events:        []runtimeRow{},
		EventAnchorAt: int64(num(p["eventAnchorAt"])),
		EventLog:      len(arr(p["eventLog"])),
	}
	now := time.Now().UnixMilli()

	titleByGUID := map[string]string{}
	for _, st := range stages {
		for _, t := range st.Camps {
			titleByGUID[t.GUID] = t.Title
		}
		for _, t := range st.Sides {
			titleByGUID[t.GUID] = t.Title
		}
		for _, t := range st.Events {
			// 事件尸群的 missionGuid 指向事件任务，不补进来的话面板只能显示「限时尸群」。
			titleByGUID[t.GUID] = t.Title
		}
	}
	placeByLoc := map[string]string{}
	for _, loc := range def.SideLocations {
		placeByLoc[loc.ID] = readableLocation(loc.Name)
	}

	for _, raw := range arr(p["sideMissions"]) {
		m := obj(raw)
		expires := int64(num(m["expiresAt"]))
		state := "存活"
		if expires > 0 && expires <= now {
			state = "已过期"
		}
		title := titleByGUID[str(m["missionGuid"])]
		if title == "" {
			title = "侧任务槽位 " + strconv.Itoa(num(m["slot"]))
		}
		out.Sides = append(out.Sides, runtimeRow{
			Slot:   num(m["slot"]),
			Title:  title,
			Detail: placeByLoc[str(m["locationId"])],
			At:     expires,
			State:  state,
		})
	}
	for _, raw := range arr(p["sideCooldowns"]) {
		m := obj(raw)
		out.Cooldowns = append(out.Cooldowns, runtimeRow{
			Slot:   num(m["slot"]),
			Title:  placeByLoc[str(m["locationId"])],
			Detail: "槽位 " + strconv.Itoa(num(m["slot"])),
			At:     int64(num(m["availableAt"])),
			State:  "冷却中",
		})
	}
	for _, raw := range arr(p["raidHordes"]) {
		m := obj(raw)
		arrival := int64(num(m["arrivalAt"]))
		state := "已抵达"
		if arrival > now {
			state = "在途"
		}
		title := titleByGUID[str(m["missionConfigId"])]
		if title == "" {
			title = "尸群 " + str(m["id"])
		}
		out.Hordes = append(out.Hordes, runtimeRow{
			ID:     str(m["id"]),
			Title:  title,
			Detail: "目标 " + str(m["target"]),
			At:     arrival,
			State:  state,
		})
	}
	if ev := obj(p["eventHorde"]); ev != nil {
		// 存档里只记 spawnedAt，到期时刻要按岛屿的 eventStaysHours 现算；
		// 直接读 expiresAt 会得到 0，面板就会显示成「没有倒计时」。
		spawnedAt := int64(num(ev["spawnedAt"]))
		stayHours := def.EventStaysHours
		if stayHours <= 0 {
			stayHours = 24
		}
		expires := spawnedAt + int64(stayHours)*3600*1000
		state := "存活"
		if expires > 0 && expires <= now {
			state = "已过期"
		}
		title := titleByGUID[str(ev["missionGuid"])]
		if title == "" {
			title = "限时尸群"
		}
		out.Events = append(out.Events, runtimeRow{
			Title:  title,
			Detail: "事件地点",
			At:     expires,
			State:  state,
		})
	}
	return out
}

// questActionReq 是面板对任务运行时的操作请求。
//
// 所有动作只改存档字段，让服务端引擎在下次轮询自行推进：直接伪造任务实例
// （生成 sideMissions 条目）会让 objectId 与客户端缓存对不上。
type questActionReq struct {
	Action string `json:"action"`
	Stage  int    `json:"stage"`
	ID     string `json:"id"`
	Kind   string `json:"kind"` // horde-add 的尸群类型：loot / survivor
	Mode   int    `json:"mode"` // side-add 的侧任务模式：1/3/4
	Slot   int    `json:"slot"` // side-remove 的侧任务槽位
}

// handleQuestAction 执行一次任务操作并返回该岛最新的任务视图。
//
// 支持的动作：
//   - stage：把「最高幸存者数」抬到该阶段门槛（阶段判定只看高水位）
//   - horde-arrive：把在途尸群的抵达时间拨到过去，下一次轮询进入袭击窗口
//   - horde-remove：从 raidHordes 删掉一只尸群
//   - horde-add：按 kind 手动生成一只营地尸群（loot/survivor）
//   - side-add：按 mode 手动生成一个侧任务（当前阶段的空闲地点）
//   - side-remove：按 slot 删除一个侧任务
//   - side-respawn：清空侧任务冷却，引擎下一轮按地点补刷
//   - event-trigger：把事件锚点提前到「早就该刷」，引擎下一轮刷出限时任务
//   - event-remove：直接清掉当前存活的限时尸群
func (s *Server) handleQuestAction(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	id := r.PathValue("configId")
	def := s.Game.IslandDef(id)
	if def == nil {
		writeErr(w, http.StatusNotFound, "未知岛屿 %q", id)
		return
	}
	var req questActionReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}

	progressPath := filepath.Join(s.savesDir(), "islands_progress.json")
	progress := jsonfile.ReadMap(progressPath)
	p := obj(progress[id])
	if p == nil {
		p = map[string]any{}
		progress[id] = p
	}
	now := time.Now().UnixMilli()

	switch req.Action {
	case "stage":
		if req.Stage < 0 || req.Stage >= len(def.Stages) {
			writeErr(w, http.StatusBadRequest, "阶段 %d 越界（0~%d）", req.Stage, len(def.Stages)-1)
			return
		}
		if id == game.TutorialIsland {
			writeErr(w, http.StatusBadRequest, "教程岛的阶段由 island_state.stage 推进，不能直接跳")
			return
		}
		target := def.Stages[req.Stage].SurvivorsNeeded
		// 阶段判定只看「达到过的最高幸存者数」（campStageIndex → survivorsReached），
		// 所以这里只抬高水位：不改当前存活人数（那会莫名增减玩家现有幸存者），
		// 也天然不会回退到更低阶段。
		if peak := num(p["survivorsPeak"]); peak < target {
			p["survivorsPeak"] = target
		}
	case "horde-arrive":
		found := false
		for _, v := range arr(p["raidHordes"]) {
			h := obj(v)
			if str(h["id"]) != req.ID {
				continue
			}
			h["arrivalAt"] = now - 1000
			// 出发时间同步前移，否则客户端按「已走时长/总时长」插值会把兵线算到终点之外。
			if d := int64(num(h["departureAt"])); d > 0 {
				h["departureAt"] = now - 2000
			}
			found = true
		}
		if !found {
			writeErr(w, http.StatusNotFound, "找不到尸群 %q", req.ID)
			return
		}
	case "horde-remove":
		list := arr(p["raidHordes"])
		kept := make([]any, 0, len(list))
		for _, v := range list {
			if str(obj(v)["id"]) != req.ID {
				kept = append(kept, v)
			}
		}
		if len(kept) == len(list) {
			writeErr(w, http.StatusNotFound, "找不到尸群 %q", req.ID)
			return
		}
		p["raidHordes"] = kept
	case "side-respawn":
		cool := arr(p["sideCooldowns"])
		if len(cool) == 0 {
			writeErr(w, http.StatusBadRequest, "没有冷却中的侧任务")
			return
		}
		for _, v := range cool {
			obj(v)["availableAt"] = now - 1000
		}
	case "event-trigger":
		hours := def.EventSpawnAfterHours
		if hours <= 0 {
			hours = 1
		}
		p["eventAnchorAt"] = now - int64(hours)*3600*1000 - 1000
	case "horde-add":
		// 手动加一只营地尸群：生成逻辑与正式刷新同源（newRaidHorde），
		// 只是绕过夜间限制，方便调试。
		if _, ok := s.Game.CheatAddRaidHorde(id, p, req.Kind); !ok {
			writeErr(w, http.StatusConflict, "没有可用的出生点/目标，或尸群类型不支持")
			return
		}
	case "side-add":
		if _, ok := s.Game.CheatAddSideMission(id, p, req.Mode); !ok {
			writeErr(w, http.StatusConflict, "当前阶段没有可用的空闲侧任务地点")
			return
		}
	case "side-remove":
		if !s.Game.CheatRemoveSideMission(p, req.Slot) {
			writeErr(w, http.StatusNotFound, "找不到侧任务槽位 %d", req.Slot)
			return
		}
	case "event-remove":
		if len(obj(p["eventHorde"])) == 0 {
			writeErr(w, http.StatusNotFound, "没有存活的限时尸群")
			return
		}
		delete(p, "eventHorde")
		p["eventAnchorAt"] = now
	default:
		writeErr(w, http.StatusBadRequest, "未知动作 %q", req.Action)
		return
	}

	if _, err := s.backupFile(progressPath); err != nil {
		writeErr(w, http.StatusInternalServerError, "备份失败：%v", err)
		return
	}
	if err := jsonfile.Write(progressPath, progress); err != nil {
		writeErr(w, http.StatusInternalServerError, "写入失败：%v", err)
		return
	}
	// 任务操作写完回整份新视图：面板就地重绘，展开期间也不会闪回旧状态。
	//
	// changed 里额外带上次操作的「尸群组成合法性」结论：删掉一条尸群完全可能
	// 落在非法组成上（低于下限、或只剩一种 kind），而前端只能靠这条结论
	// 说清「现在为什么不合规」。合法性由服务端引擎在下次进岛检查时自行补齐，
	// 面板不替它下结论、也不在这里补员。
	respondWrite(w, writeResult{
		Changed: map[string]any{
			"action":      req.Action,
			"hordesLegal": s.hordeLegalityRow(id, p),
		},
		Data: s.buildQuestView(id, def),
	})
}
