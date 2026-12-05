// 本文件是面板的存档视图接口：岛屿进度与银行物品。
//
// 写回一律走定点更新（只改一个 JSON 路径），不做整档重编码：
// 存档里还有尸群、事件、侧任务这些面板不展示的结构，重编码会把它们冲掉。
package panel

import (
	"encoding/json"
	"net/http"
	"path/filepath"

	"di7d/server/internal/game"
	"di7d/server/internal/gamedata"
	"di7d/server/internal/jsonfile"
)

// 面板允许直接改的岛屿字段白名单。
//
// stage 不在其中：普通岛的阶段由 survivors 反推，教程岛的阶段在
// island_state.json 且绑定任务链，直接改会让客户端卡在错误的营地任务上。
var islandEditable = map[string]bool{
	"survivors":     true,
	"survivorsPeak": true,
	"metal":         true,
}

// islandViews 返回带中文名的岛屿进度视图。
// 数据表里只有 Island_1 这种配置名，展示层统一换成本地化名。
func (s *Server) islandViews() []game.IslandProgressView {
	views := s.Game.IslandProgressViews()
	for i := range views {
		views[i].Name = s.islandName(views[i].Index, views[i].Name)
	}
	return views
}

func (s *Server) handleIslands(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载，无法读取存档")
		return
	}
	respondData(w, http.StatusOK, islandsView{
		Current: s.Game.CurrentIsland(),
		Islands: s.islandViews(),
	})
}

// islandsView 是岛屿页的 data 形状：当前岛 + 全部岛的进度。
type islandsView struct {
	Current string                    `json:"current"`
	Islands []game.IslandProgressView `json:"islands"`
}

type islandPatch struct {
	ConfigID string `json:"configId"`
	Field    string `json:"field"`
	Value    int    `json:"value"`
}

func (s *Server) handleIslandWrite(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	var p islandPatch
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}
	if !islandEditable[p.Field] {
		writeErr(w, http.StatusBadRequest, "字段 %q 不允许从面板修改", p.Field)
		return
	}
	if p.Value < 0 {
		writeErr(w, http.StatusBadRequest, "%s 不能为负数", p.Field)
		return
	}
	if s.Game.IslandDef(p.ConfigID) == nil {
		writeErr(w, http.StatusNotFound, "未知岛屿 %q", p.ConfigID)
		return
	}
	if p.ConfigID == "5dd065cdce6f9fa469755238ff44af37" {
		writeErr(w, http.StatusBadRequest, "教程岛的进度由 island_state.stage 折算，面板不支持直接改")
		return
	}

	progressPath := filepath.Join(s.savesDir(), "islands_progress.json")
	backup, err := s.backupFile(progressPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "备份失败：%v", err)
		return
	}
	if err := gamedata.Update(s.savesDir(), "islands_progress.json",
		[]string{p.ConfigID, p.Field}, p.Value); err != nil {
		writeErr(w, http.StatusInternalServerError, "写入失败：%v", err)
		return
	}

	// 幸存者有两本账：岛屿进度与 Currency_Survivors 库存。
	// 只有改的是"当前岛"时才同步库存——非当前岛的库存归另一座岛，
	// 顺手改会让当前岛顶部数字立刻错位。
	if p.Field == "survivors" && p.ConfigID == s.Game.CurrentIsland() {
		if err := s.setSurvivorStock(p.Value); err != nil {
			writeErr(w, http.StatusInternalServerError, "岛屿进度已写入，但库存同步失败：%v", err)
			return
		}
	}
	respondWrite(w, writeResult{
		Changed: map[string]any{"configId": p.ConfigID, "field": p.Field, "value": p.Value},
		Backup:  backup,
		Data:    islandsView{Current: s.Game.CurrentIsland(), Islands: s.islandViews()},
	})
}

type currentIslandReq struct {
	ConfigID string `json:"configId"`
}

// 切换当前岛：写 current_island.json。
//
// 客户端下一次拉 Profile 就会换到新岛，并触发幸存者库存同步（syncSurvivorStock），
// 面板必须提示这个副作用。
func (s *Server) handleCurrentIsland(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	var req currentIslandReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}
	if s.Game.IslandDef(req.ConfigID) == nil {
		writeErr(w, http.StatusNotFound, "未知岛屿 %q", req.ConfigID)
		return
	}
	path := filepath.Join(s.savesDir(), "current_island.json")
	backup, err := s.backupFile(path)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "备份失败：%v", err)
		return
	}
	if err := jsonfile.Write(path, map[string]any{"configId": req.ConfigID}); err != nil {
		writeErr(w, http.StatusInternalServerError, "写入失败：%v", err)
		return
	}
	respondWrite(w, writeResult{
		Changed: map[string]any{"current": req.ConfigID},
		Backup:  backup,
	})
}

// setSurvivorStock 把 Currency_Survivors 库存改成 n（双账本的另一本）。
func (s *Server) setSurvivorStock(n int) error {
	path := filepath.Join(s.savesDir(), "shop_bank.json")
	bank := jsonfile.ReadMap(path)
	items := obj(bank["items"])
	if items == nil {
		items = map[string]any{}
	}
	item := obj(items[survivorsGUID])
	if item == nil {
		item = map[string]any{}
	}
	item["amount"] = n
	items[survivorsGUID] = item
	bank["items"] = items
	return jsonfile.Write(path, bank)
}

func (s *Server) handleBank(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	respondData(w, http.StatusOK, s.bankView())
}

type bankPatch struct {
	GUID   string `json:"guid"`
	Coins  *int   `json:"coins"`
	Gems   *int   `json:"gems"`
	Amount *int   `json:"amount"`
	Cards  *int   `json:"cards"`
	Level  *int   `json:"level"`
}

func (s *Server) handleBankWrite(w http.ResponseWriter, r *http.Request) {
	if s.Game == nil {
		writeErr(w, http.StatusServiceUnavailable, "游戏数据未加载")
		return
	}
	var p bankPatch
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}
	for _, v := range []struct {
		name string
		p    *int
	}{{"coins", p.Coins}, {"gems", p.Gems}, {"amount", p.Amount}, {"cards", p.Cards}, {"level", p.Level}} {
		if v.p != nil && *v.p < 0 {
			writeErr(w, http.StatusBadRequest, "%s 不能为负数", v.name)
			return
		}
	}

	path := filepath.Join(s.savesDir(), "shop_bank.json")
	bank := jsonfile.ReadMap(path)
	if p.Coins != nil {
		bank["coins"] = *p.Coins
	}
	if p.Gems != nil {
		bank["gems"] = *p.Gems
	}
	if p.GUID != "" {
		items := obj(bank["items"])
		item := obj(items[p.GUID])
		if item == nil {
			// 银行里没有条目不代表改不了：船部件、营地设施这类物品的等级记在
			// upgrades.json，持有状态也可能只体现在客户端快照里，银行账本从没写过它们。
			// 以前这里一律 404，收集品页读的是物品目录（能列出这些物品）却写不进去，
			// 表现就是「改了没反应」。
			//
			// 仍然拒绝目录里查不到的 guid：凭空塞一个会让客户端拿到不认识的配置。
			if !s.itemInCatalog(p.GUID) {
				writeErr(w, http.StatusNotFound, "物品目录里没有 %q，不能凭空写入", p.GUID)
				return
			}
			item = map[string]any{}
		}
		// 与银行页同口径：面板的等级/卡数是游戏里的实际值，写盘前换算回
		// 银行字段与 upgrades.json（见 resolveItemWrite 的注释）。
		iw := s.resolveItemWrite(p.GUID, p.Level, p.Cards)
		if p.Amount != nil {
			item["amount"] = *p.Amount
		}
		if iw.bankCards != nil {
			item["cards"] = *iw.bankCards
		}
		if iw.bankLevel != nil {
			item["level"] = *iw.bankLevel
		}
		items[p.GUID] = item
		bank["items"] = items
		if iw.ledger != nil {
			up := jsonfile.ReadMap(filepath.Join(s.savesDir(), "upgrades.json"))
			up[p.GUID] = map[string]any{
				"level":      iw.ledger.Level,
				"spentCards": iw.ledger.SpentCards,
				"spentCoins": iw.ledger.SpentCoins,
			}
			if err := s.writeWithBackup(filepath.Join(s.savesDir(), "upgrades.json"), up); err != nil {
				writeErr(w, http.StatusInternalServerError, "写入升级账本失败：%v", err)
				return
			}
		}
	}

	backup, err := s.backupFile(path)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "备份失败：%v", err)
		return
	}
	if err := jsonfile.Write(path, bank); err != nil {
		writeErr(w, http.StatusInternalServerError, "写入失败：%v", err)
		return
	}

	// 改过幸存者库存就等于改了岛屿进度的另一本账，必须同步回岛屿进度，
	// 否则客户端顶部进度与营地头顶人数会打架。
	if p.GUID == survivorsGUID && p.Amount != nil {
		if err := gamedata.Update(s.savesDir(), "islands_progress.json",
			[]string{s.Game.CurrentIsland(), "survivors"}, *p.Amount); err != nil {
			writeErr(w, http.StatusInternalServerError, "银行已写入，但岛屿进度同步失败：%v", err)
			return
		}
	}
	changed := map[string]any{"guid": p.GUID}
	if p.Coins != nil {
		changed["coins"] = *p.Coins
	}
	if p.Gems != nil {
		changed["gems"] = *p.Gems
	}
	if p.Amount != nil {
		changed["amount"] = *p.Amount
	}
	if p.Cards != nil {
		changed["cards"] = *p.Cards
	}
	if p.Level != nil {
		changed["level"] = *p.Level
	}
	respondWrite(w, writeResult{Changed: changed, Backup: backup, Data: s.bankView()})
}
