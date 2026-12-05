// 本文件是「配置表 · 岛屿」页的读写接口：一岛一页地改岛屿静态参数。
//
// 与「岛屿参数」（起始钢材）和「尸群奖励」（按任务类型 × 四档的奖励表）不同，
// 这一页改的是岛屿自身的三个静态字段：
//   - startMetal                                   起始钢材
//   - goal                                         幸存者最大人数
//   - stages.<i>.campLevelRewards.<j>.amount|numCards  各阶段进度奖励
//
// 数据源是 server/islands.json，服务端启动时读进内存，改完必须重启才生效，
// 所以写接口一律带 restart:true——不能假装已经生效。
//
// 读接口绕过 game.Store 的内存副本直接解析文件：写完文件后内存里还是旧值，
// 拿内存渲染会让用户以为没保存成功（与 rewards.go 同一条理由）。
package panel

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"di7d/server/internal/game"
	"di7d/server/internal/gamedata"
	"di7d/server/internal/jsonfile"
)

// islandConfigStage 是一个阶段的进度奖励行。
type islandConfigStage struct {
	Index           int                  `json:"index"`
	ZombieLevel     int                  `json:"zombieLevel"`
	SurvivorsNeeded int                  `json:"survivorsNeeded"`
	MetalGoal       int                  `json:"metalGoal"`
	TrapLimit       int                  `json:"trapLimit"`
	Rewards         []islandConfigReward `json:"rewards"`
}

// islandConfigReward 是阶段奖励里的一件物品。
//
// guid 是写回时的定位键；amount 与 numCards 是这一页真正能改的两个数。
// zh 查不到时为空，前端回落配置名——不编造译文。
type islandConfigReward struct {
	GUID     string `json:"guid"`
	Item     string `json:"item"`
	Zh       string `json:"zh"`
	Amount   int    `json:"amount"`
	NumCards int    `json:"numCards"`
}

// islandConfigTutorialStage 是教程岛一个关卡（H01–H07）的奖励行。
//
// 只暴露面板需要改的东西：关卡名、尸群 id、以及 rewards 里每项的 guid/数量。
// hordeLevel / mutationType / roadPos 也一并给出——它们是只读展示，
// 用来解释「为什么这一关的模型是这样」，但**不在本页可改范围**（改错会直接
// 让模型消失或尸群浮在半路，属于需要谨慎处理的三包字段）。
type islandConfigTutorialStage struct {
	Index        int                  `json:"index"`
	Horde        string               `json:"horde"`
	Name         string               `json:"name"`
	HordeLevel   int                  `json:"hordeLevel"`
	MutationType int                  `json:"mutationType"`
	RoadPos      float64              `json:"roadPos"`
	Rewards      []islandConfigReward `json:"rewards"`
}

// islandConfigIsland 是一座岛的配置视图。
type islandConfigIsland struct {
	ConfigID   string              `json:"configId"`
	Name       string              `json:"name"`
	RawName    string              `json:"rawName"`
	Index      int                 `json:"index"`
	Goal       int                 `json:"goal"`
	StartMetal int                 `json:"startMetal"`
	Tutorial   bool                `json:"tutorial"`
	Current    bool                `json:"current"`
	Finished   bool                `json:"finished"`
	Stages     []islandConfigStage `json:"stages"`
	// TutorialStages 只有教程岛非空：H01–H07 七场战斗的通关奖励，
	// 面板按「阶段奖励」同样的表格排布渲染，让每个关卡都能单独改。
	TutorialStages []islandConfigTutorialStage `json:"tutorialStages"`
	// BoxCount 是这座岛在 box_data 里可用的箱子档位数，供「宝箱参数」占位栏显示，
	// 让用户知道这里未来会挂什么，而不是一片空白。
	BoxCount int `json:"boxCount"`
}

// islandConfigView 是整页的数据：侧边栏要的岛列表 + 当前选中岛的完整配置。
type islandConfigView struct {
	Current string                `json:"current"`
	File    string                `json:"file"`
	Islands []islandConfigSummary `json:"islands"`
	Island  *islandConfigIsland   `json:"island"`
	// BoxEnabled 是「箱子 guid → 在本岛是否启用」，宝箱参数表每行首列的开关读它。
	// 只给当前岛这一层：宝箱参数本来就是按岛的，跨岛的全量开关由 /api/box-islands 提供。
	BoxEnabled map[string]bool `json:"boxEnabled"`
}

// islandConfigSummary 是侧边栏的一行。
type islandConfigSummary struct {
	ConfigID string `json:"configId"`
	Name     string `json:"name"`
	Index    int    `json:"index"`
	Tutorial bool   `json:"tutorial"`
	Finished bool   `json:"finished"`
	Current  bool   `json:"current"`
}

// roadPos 把 JSON 数值读成 float64（roadPos 是 0~1 小数，用 num() 会截断成 0）。
func roadPos(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return f
		}
	}
	return 0
}

// islandConfigs 解析 islands.json 的全部岛屿配置（按岛序）。
func (s *Server) islandConfigs() ([]islandConfigSummary, map[string]*islandConfigIsland) {
	root := jsonfile.ReadMap(filepath.Join(s.dataDir(), gamedata.FileIslands))
	cur := s.currentIslandID()
	finished := map[string]bool{}
	for _, v := range arr(jsonfile.ReadMap(filepath.Join(s.savesDir(), "islands_finished.json"))["finished"]) {
		if id := str(v); id != "" {
			finished[id] = true
		}
	}
	if jsonfile.ReadMap(filepath.Join(s.savesDir(), "island_finished.json"))["finished"] == true {
		finished[game.TutorialIsland] = true
	}

	ids := make([]string, 0, len(root))
	for id := range root {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		return num(obj(root[ids[i]])["index"]) < num(obj(root[ids[j]])["index"])
	})

	summaries := make([]islandConfigSummary, 0, len(ids))
	full := make(map[string]*islandConfigIsland, len(ids))
	boxCount := s.islandBoxCount()
	for _, id := range ids {
		raw := obj(root[id])
		idx := num(raw["index"])
		name := s.islandName(idx, str(raw["name"]))
		sum := islandConfigSummary{
			ConfigID: id, Name: name, Index: idx,
			Tutorial: id == game.TutorialIsland,
			Finished: finished[id], Current: id == cur,
		}
		summaries = append(summaries, sum)

		view := &islandConfigIsland{
			ConfigID: id, Name: name, RawName: str(raw["name"]), Index: idx,
			Goal: num(raw["goal"]), StartMetal: num(raw["startMetal"]),
			Tutorial: sum.Tutorial, Current: sum.Current, Finished: sum.Finished,
			BoxCount: boxCount,
		}
		for i, sv := range arr(raw["stages"]) {
			st := obj(sv)
			stage := islandConfigStage{
				Index:           i,
				ZombieLevel:     num(st["zombieLevel"]),
				SurvivorsNeeded: num(st["survivorsNeeded"]),
				MetalGoal:       num(st["metalGoal"]),
				TrapLimit:       num(st["trapLimit"]),
				Rewards:         make([]islandConfigReward, 0, 8),
			}
			for _, rv := range arr(st["campLevelRewards"]) {
				r := obj(rv)
				guid, item := str(r["guid"]), str(r["item"])
				stage.Rewards = append(stage.Rewards, islandConfigReward{
					GUID: guid, Item: item, Zh: s.itemName(guid, ""),
					Amount: num(r["amount"]), NumCards: num(r["numCards"]),
				})
			}
			view.Stages = append(view.Stages, stage)
		}
		// 教程岛的关卡奖励：H01–H07，逐关可改。
		for i, tv := range arr(raw["tutorialStages"]) {
			t := obj(tv)
			ts := islandConfigTutorialStage{
				Index: i, Horde: str(t["horde"]), Name: str(t["name"]),
				HordeLevel: num(t["hordeLevel"]), MutationType: num(t["mutationType"]),
				RoadPos: roadPos(t["roadPos"]),
				Rewards: make([]islandConfigReward, 0, 4),
			}
			// hordeLevel=0 在服务端会被映射成 1，这里同步展示映射后的值，
			// 免得面板显示 0 而游戏里是 Level1 模型，看起来像"面板不对"。
			if ts.HordeLevel <= 0 {
				ts.HordeLevel = 1
			}
			for _, rv := range arr(t["rewards"]) {
				r := obj(rv)
				guid, item := str(r["guid"]), str(r["item"])
				ts.Rewards = append(ts.Rewards, islandConfigReward{
					GUID: guid, Item: item, Zh: s.itemName(guid, ""),
					Amount: num(r["amount"]), NumCards: num(r["numCards"]),
				})
			}
			view.TutorialStages = append(view.TutorialStages, ts)
		}
		full[id] = view
	}
	return summaries, full
}

// handleIslandConfig 返回整页配置；?configId= 指定选中岛，缺省用当前岛。
func (s *Server) handleIslandConfig(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("configId"))
	if id == "" {
		id = s.currentIslandID()
	}
	view, err := s.islandConfigViewOf(id)
	if err != nil {
		writeErr(w, err.status, "%s", err.message)
		return
	}
	respondData(w, http.StatusOK, view)
}

// apiError 是读视图时的可预期错误（unknown island 之类），
// 让调用方能把状态码与文案一起往上抛，避免每个 handler 各写一遍分支。
type apiError struct {
	status  int
	message string
}

func (s *Server) islandConfigViewOf(id string) (islandConfigView, *apiError) {
	summaries, full := s.islandConfigs()
	def, ok := full[id]
	if !ok {
		return islandConfigView{}, &apiError{http.StatusNotFound, "未知岛屿 " + strconv.Quote(id)}
	}
	// 宝箱参数的「启用」状态只给当前岛这一层：切岛就换一份。
	// 箱子表里的全部箱子都给出布尔值（含已禁用的），前端据此决定复选框勾选状态。
	enabled := map[string]bool{}
	if s.Game != nil && s.Game.Data.Boxes != nil {
		for guid := range s.Game.Data.Boxes.Boxes {
			enabled[guid] = s.boxEnabledAt(guid, def.Index)
		}
	}
	return islandConfigView{
		Current:    s.currentIslandID(),
		File:       "server/islands.json",
		Islands:    summaries,
		Island:     def,
		BoxEnabled: enabled,
	}, nil
}

// islandConfigPatch 是配置表岛屿页的写入请求。
//
// 三种 kind 分别对应页面上三个可编辑块，字段互不复用：
//   - goal        {"kind":"goal","configId":…,"value":N}
//   - startMetal  {"kind":"startMetal","configId":…,"value":N}
//   - stageReward {"kind":"stageReward","configId":…,"stage":i,"guid":…,"field":"amount","value":N}
//
// field 只认 amount / numCards：阶段奖励没有别的可改维度，
// 放开任意字段等于把整份 islands.json 交给前端拼路径。
type islandConfigPatch struct {
	Kind     string `json:"kind"`
	ConfigID string `json:"configId"`
	Stage    int    `json:"stage"`
	GUID     string `json:"guid"`
	Field    string `json:"field"`
	Value    int    `json:"value"`
}

func (s *Server) handleIslandConfigWrite(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	var p islandConfigPatch
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}
	if p.ConfigID == "" {
		writeErr(w, http.StatusBadRequest, "缺少 configId")
		return
	}
	if p.Value < 0 {
		writeErr(w, http.StatusBadRequest, "数值不能为负数")
		return
	}
	_, full := s.islandConfigs()
	def, ok := full[p.ConfigID]
	if !ok {
		writeErr(w, http.StatusNotFound, "未知岛屿 %q", p.ConfigID)
		return
	}

	var path []string
	switch p.Kind {
	case "goal":
		path = []string{p.ConfigID, "goal"}
	case "startMetal":
		if def.Tutorial {
			// 教程岛的起始钢材由 H01~H04 通关奖励驱动，服务端不读这里写入的值。
			writeErr(w, http.StatusBadRequest, "教程岛的起始钢材由通关奖励发放，改这里不生效")
			return
		}
		path = []string{p.ConfigID, "startMetal"}
	case "stageReward":
		if p.Stage < 0 || p.Stage >= len(def.Stages) {
			writeErr(w, http.StatusBadRequest, "阶段 %d 越界（0~%d）", p.Stage, len(def.Stages)-1)
			return
		}
		field := strings.TrimSpace(p.Field)
		if field != "amount" && field != "numCards" {
			writeErr(w, http.StatusBadRequest, "阶段奖励只能改 amount / numCards，收到 %q", p.Field)
			return
		}
		idx := -1
		for i, r := range def.Stages[p.Stage].Rewards {
			if strings.EqualFold(r.GUID, p.GUID) {
				idx = i
				break
			}
		}
		if idx < 0 {
			writeErr(w, http.StatusNotFound, "第 %d 阶段奖励里没有物品 %q", p.Stage+1, p.GUID)
			return
		}
		path = []string{p.ConfigID, "stages", strconv.Itoa(p.Stage), "campLevelRewards", strconv.Itoa(idx), field}
	case "tutorialStageReward":
		// 教程岛 H01–H07 的单关奖励：与 stageReward 同形状，只是路径换成
		// tutorialStages.<i>.rewards.<j>.<field>。
		// 只允许教程岛：普通岛的 tutorialStages 恒为空，误改会造出一个
		// 服务端永远不读的影子数组。
		if !def.Tutorial {
			writeErr(w, http.StatusBadRequest, "只有教程岛有教程关卡奖励")
			return
		}
		if p.Stage < 0 || p.Stage >= len(def.TutorialStages) {
			writeErr(w, http.StatusBadRequest, "关卡 %d 越界（0~%d）", p.Stage, len(def.TutorialStages)-1)
			return
		}
		field := strings.TrimSpace(p.Field)
		if field != "amount" && field != "numCards" {
			writeErr(w, http.StatusBadRequest, "关卡奖励只能改 amount / numCards，收到 %q", p.Field)
			return
		}
		idx := -1
		for i, r := range def.TutorialStages[p.Stage].Rewards {
			if strings.EqualFold(r.GUID, p.GUID) {
				idx = i
				break
			}
		}
		if idx < 0 {
			writeErr(w, http.StatusNotFound, "第 %d 关奖励里没有物品 %q", p.Stage+1, p.GUID)
			return
		}
		path = []string{p.ConfigID, "tutorialStages", strconv.Itoa(p.Stage), "rewards", strconv.Itoa(idx), field}
	default:
		writeErr(w, http.StatusBadRequest, "未知 kind：%q", p.Kind)
		return
	}

	fullPath := filepath.Join(s.dataDir(), gamedata.FileIslands)
	backup, err := s.backupFile(fullPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "备份失败：%v", err)
		return
	}
	if err := gamedata.Update(s.dataDir(), gamedata.FileIslands, path, p.Value); err != nil {
		writeErr(w, http.StatusInternalServerError, "写入失败：%v", err)
		return
	}
	view, apiErr := s.islandConfigViewOf(p.ConfigID)
	if apiErr != nil {
		respondWrite(w, writeResult{
			Changed: map[string]any{"kind": p.Kind, "path": path, "value": p.Value},
			Backup:  backup, Restart: true,
		})
		return
	}
	respondWrite(w, writeResult{
		Changed: map[string]any{"kind": p.Kind, "path": path, "value": p.Value},
		Backup:  backup,
		Restart: true,
		Data:    view,
	})
}

// islandBoxCount 返回箱子表里的箱子数，供「宝箱参数」占位栏说明可挂载的范围。
func (s *Server) islandBoxCount() int {
	if s.Game == nil || s.Game.Data.Boxes == nil {
		return 0
	}
	return len(s.Game.Data.Boxes.Boxes)
}
