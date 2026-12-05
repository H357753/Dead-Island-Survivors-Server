// 本文件是面板的物品库：把 server/item_catalog.json 的静态目录与存档持有量合并，
// 并支持把单件物品直接写进银行（等价于「解锁」）。
//
// 发放必须按 guid 分流：货币不在同一处——金币/宝石在 shop_bank 顶层，金属在岛屿进度，
// 幸存者是双账本。一律写 items[guid] 会出现「面板说发了、游戏里没变」。
package panel

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"di7d/server/internal/game"
	"di7d/server/internal/gamedata"
	"di7d/server/internal/jsonfile"
)

// itemRow 是 item_catalog.json 的一行；由 tools/gen_item_catalog.py 生成。
type itemRow struct {
	Name       string `json:"name"` // 配置名，银行里的 guid 对应物
	Zh         string `json:"zh"`
	En         string `json:"en"`
	L10n       string `json:"l10n"` // 命中的本地化键，空表示译文是补的
	Kind       string `json:"kind"`
	Type       int    `json:"type"`
	Rarity     int    `json:"rarity"`
	Box        bool   `json:"box"`
	Deprecated bool   `json:"deprecated"`
}

type itemCatalogFile struct {
	Items map[string]itemRow `json:"items"`
}

var catalogCache struct {
	mu    sync.Mutex
	mod   time.Time
	items map[string]itemRow
}

// itemCatalog 读取物品目录，按文件 mtime 缓存：重新生成目录后无需重启面板。
func (s *Server) itemCatalog() map[string]itemRow {
	path := filepath.Join(s.dataDir(), "item_catalog.json")
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	catalogCache.mu.Lock()
	defer catalogCache.mu.Unlock()
	if catalogCache.items != nil && info.ModTime().Equal(catalogCache.mod) {
		return catalogCache.items
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return catalogCache.items
	}
	var file itemCatalogFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return catalogCache.items
	}
	catalogCache.items, catalogCache.mod = file.Items, info.ModTime()
	return catalogCache.items
}

// itemInCatalog 报告 guid 是否是物品目录里登记过的配置。
//
// 写接口用它兜底「凭空塞 guid」：目录是客户端认识的配置全集，
// 目录里有的物品即使银行没有条目、升级账本也没记录，仍然是合法目标
// （船部件、营地设施的等级就只在 upgrades.json 里，银行从没写过它们）。
func (s *Server) itemInCatalog(guid string) bool {
	if guid == "" {
		return false
	}
	_, ok := s.itemCatalog()[guid]
	return ok
}

// itemView 是物品库的一行：静态目录 + 当前持有量。
type itemView struct {
	GUID       string `json:"guid"`
	Name       string `json:"name"`
	Zh         string `json:"zh"`
	En         string `json:"en"`
	Kind       string `json:"kind"`
	Rarity     int    `json:"rarity"`
	Box        bool   `json:"box"`
	Deprecated bool   `json:"deprecated"`
	Localized  bool   `json:"localized"` // false 表示中文名是补的，不是原版文案
	Amount     int    `json:"amount"`
	Cards      int    `json:"cards"`
	Level      int    `json:"level"`

	// 下面三个是升级账本（upgrades.json）的原始值，0 表示没有升级记录。
	// Cards/Level 已经是合并后的游戏口径：等级取 max(银行, 账本)，卡数扣掉 SpentCards。
	LedgerLevel int `json:"ledgerLevel"`
	SpentCards  int `json:"spentCards"`
	SpentCoins  int `json:"spentCoins"`

	// Unlock 是首次能开出该物品的岛序（card_unlocks.json，0=教程岛，与客户端
	// Island.GetIslandIndex 同口径）；-1 表示不在卡池里（箱子按实例发、
	// 次级货币不参与抽卡），不是数据缺失。
	Unlock     int    `json:"unlock"`
	UnlockName string `json:"unlockName"` // 同岛序的中文名，供按岛分组时直接显示

	// 箱子专用：按当前岛定档后的档位、耗时与宝石价。面板拿它显示“点了会得到什么”，
	// 不填时前端按“未知档位”处理，不猜数。
	BoxLevel int     `json:"boxLevel,omitempty"`
	BoxHours float64 `json:"boxHours,omitempty"`
	BoxPrice int     `json:"boxPrice,omitempty"`

	// Noise 标记目录里的无用/测试条目；默认不返回，带 include=noise 时才下发，
	// 供「显示已隐藏」开关查看（发放仍可用 guid 走 /api/items/grant）。
	Noise bool `json:"noise,omitempty"`
}

// cardUnlockFile 是 card_unlocks.json 的读取视图；只取面板要用的 cards 表。
type cardUnlockFile struct {
	Cards map[string]int `json:"cards"`
}

// unlockCache 按文件 mtime 失效，与 catalogCache 同思路：重跑生成器后刷新页面即生效。
var unlockCache struct {
	mu    sync.Mutex
	mod   time.Time
	cards map[string]int
}

// itemUnlocks 读取 guid → 首次解锁岛序。表缺失或损坏时返回空表：
// 物品库只把解锁岛当展示维度，缺这张表不该让整页打不开。
func (s *Server) itemUnlocks() map[string]int {
	path := filepath.Join(s.dataDir(), "card_unlocks.json")
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	unlockCache.mu.Lock()
	defer unlockCache.mu.Unlock()
	if unlockCache.cards != nil && info.ModTime().Equal(unlockCache.mod) {
		return unlockCache.cards
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return unlockCache.cards
	}
	var file cardUnlockFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return unlockCache.cards
	}
	unlockCache.cards, unlockCache.mod = file.Cards, info.ModTime()
	return unlockCache.cards
}

// unlockIslandName 把岛序翻成中文名。教程岛就是 0 号（Island_00「新希望」），
// 本地化缺失时用「教程岛」兜底，不把裸序号当名字。
func (s *Server) unlockIslandName(index int) string {
	if index <= 0 {
		return s.islandName(0, "教程岛")
	}
	if name := s.islandName(index, ""); name != "" {
		return name
	}
	return fmt.Sprintf("岛屿 %d", index)
}

// upgradeLedgerRow 是 upgrades.json 的一行：升级账本（等级 + 已花卡与金币）。
//
// 面板必须合并它：客户端看到的等级与卡数来自 game.buildInventory——
// 等级取 max(shop_bank, 账本)，卡数再扣掉 spentCards。只看 shop_bank
// 会把升过级的物品全显示成 1 级、卡数还多算已投进去的那部分。
type upgradeLedgerRow struct {
	Level      int `json:"level"`
	SpentCards int `json:"spentCards"`
	SpentCoins int `json:"spentCoins"`
}

// upgradeLedger 读当前账号的升级账本。文件缺失时返回空表（新账号没有升级记录）。
func (s *Server) upgradeLedger() map[string]upgradeLedgerRow {
	raw := jsonfile.ReadMap(filepath.Join(s.savesDir(), "upgrades.json"))
	out := make(map[string]upgradeLedgerRow, len(raw))
	for guid, v := range raw {
		m := obj(v)
		out[guid] = upgradeLedgerRow{
			Level:      num(m["level"]),
			SpentCards: num(m["spentCards"]),
			SpentCoins: num(m["spentCoins"]),
		}
	}
	return out
}

// upgradeCostRow 只取升级表的卡耗；其余字段（name/rarity/coins）面板用不上。
type upgradeCostRow struct {
	Levels []struct {
		Cards int `json:"cards"`
	} `json:"levels"`
}

var upgradeCostCache struct {
	mu    sync.Mutex
	mod   time.Time
	items map[string]upgradeCostRow
}

// upgradeCosts 读 server/upgrade_costs.json，按 mtime 缓存。
func (s *Server) upgradeCosts() map[string]upgradeCostRow {
	path := filepath.Join(s.dataDir(), "upgrade_costs.json")
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	upgradeCostCache.mu.Lock()
	defer upgradeCostCache.mu.Unlock()
	if upgradeCostCache.items != nil && info.ModTime().Equal(upgradeCostCache.mod) {
		return upgradeCostCache.items
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return upgradeCostCache.items
	}
	var file struct {
		Items map[string]upgradeCostRow `json:"items"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return upgradeCostCache.items
	}
	upgradeCostCache.items, upgradeCostCache.mod = file.Items, info.ModTime()
	return upgradeCostCache.items
}

// upgradeCostAt 返回升到 level 级累计要花的卡数。
//
// 口径与账本一致：levels[1..level-1]，levels[0]（1 张）从未被消耗——
// 实测 4 级的嗞嗞 spentCards=20 = 2+6+12，而不是 1+2+6+12。等级上限是 len(levels)，
// 超出按满级夹住，避免写进客户端读不了的等级。
func (s *Server) upgradeCostAt(guid string, level int) (capped, cards int, ok bool) {
	row, ok := s.upgradeCosts()[guid]
	if !ok || len(row.Levels) == 0 {
		return level, 0, false
	}
	if level < 0 {
		level = 0
	}
	if level > len(row.Levels) {
		level = len(row.Levels)
	}
	sum := 0
	for i := 1; i < level; i++ {
		sum += row.Levels[i].Cards
	}
	return level, sum, true
}

// itemWrite 是「游戏口径 → 存储口径」换算后的写入计划。
// 指针为 nil 表示该字段不用写；ledger 非 nil 表示要更新 upgrades.json。
type itemWrite struct {
	bankLevel *int
	bankCards *int
	ledger    *upgradeLedgerRow
}

// resolveItemWrite 把面板输入（等级、剩余卡数）换算回两个存档文件。
//
// 不换算会踩两个坑：等级被账本 max 覆盖（面板写 5 级、游戏还是 4 级），
// 卡数被 spentCards 再扣一次（用户填 30，游戏里变 10）。
// 没有升级定义的物品退回写 shop_bank.level，那条路径 buildInventory 也认。
func (s *Server) resolveItemWrite(guid string, level, cards *int) itemWrite {
	cur := s.upgradeLedger()[guid]
	lv, spent := cur.Level, cur.SpentCards
	out := itemWrite{}
	writeLedger := false

	if level != nil {
		if capped, cost, ok := s.upgradeCostAt(guid, *level); ok {
			lv, spent, writeLedger = capped, cost, true
		} else {
			v := *level
			out.bankLevel = &v
		}
	}
	if writeLedger {
		out.ledger = &upgradeLedgerRow{Level: lv, SpentCards: spent, SpentCoins: cur.SpentCoins}
		// 银行侧等级要一起降到目标值：读取时取 max，留着旧的高等级会盖住降级。
		v := lv
		out.bankLevel = &v
	}
	if cards != nil {
		v := *cards + spent
		out.bankCards = &v
	}
	return out
}

// heldAmounts 汇总所有"持有量"来源，键为 guid。
func (s *Server) heldAmounts() map[string]itemView {
	out := map[string]itemView{}
	bank := jsonfile.ReadMap(filepath.Join(s.savesDir(), "shop_bank.json"))
	for guid, raw := range obj(bank["items"]) {
		m := obj(raw)
		out[guid] = itemView{Amount: num(m["amount"]), Cards: num(m["cards"]), Level: num(m["level"])}
	}
	cur := s.currentIslandID()
	progress := jsonfile.ReadMap(filepath.Join(s.savesDir(), "islands_progress.json"))
	ip := obj(progress[cur])
	// 货币是绝对账本，以顶层字段为准（items 里的同 guid 条目只是历史残留）。
	out[game.CoinGUID] = itemView{Amount: num(bank["coins"])}
	out[game.GemsGUID] = itemView{Amount: num(bank["gems"])}
	out[game.MetalGUID] = itemView{Amount: num(ip["metal"])}
	out[game.SurvivorsGUID] = itemView{Amount: num(ip["survivors"])}
	return out
}

// noiseItem 判断银行里不该铺出来的条目。
//
// 三类噪音：目录里标了 deprecated 的废弃配置（5 把被归成消耗品的枪、4 种未上架
// 次级货币）、只在教程流程里按固定 itemId 生成的教程奖励箱（GachaBox_GameEntry_*，
// 从银行发出去只会得到一个永远开不了箱的实例）、以及测试箱与占位箱。
// 用规则而不是 guid 白名单：换 APK 重新生成目录后依旧生效。
func noiseItem(guid string, row itemRow) bool {
	if row.Deprecated {
		return true
	}
	if strings.HasSuffix(row.Name, "_NotInUse") || strings.HasSuffix(guid, "_NotInUse") {
		return true
	}
	switch {
	case strings.HasPrefix(row.Name, "GachaBox_Test_"),
		strings.HasPrefix(row.Name, "GachaBox_GameEntry_"),
		row.Name == "GachaBox_CardPurchaseDummy":
		return true
	}
	return false
}

// handleItems 不依赖 game.Store：数据表坏掉时物品库仍应可用，
// 它只需要 item_catalog.json 与存档目录。
func (s *Server) handleItems(w http.ResponseWriter, r *http.Request) {
	view, err := s.itemList(showNoiseFor(r))
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "%v", err)
		return
	}
	respondData(w, http.StatusOK, view)
}

// itemList 组装物品目录视图。抽出来是为了让写接口能在同一个请求里
// 回一份新快照，而不必内部再走一次 handler（那会重复写响应）。
func (s *Server) itemList(showNoise bool) (itemListView, error) {
	catalog := s.itemCatalog()
	if len(catalog) == 0 {
		return itemListView{}, errItemCatalogMissing
	}
	// 无用/测试条目默认不铺：118 件里 22 件是废弃配置、教程箱、测试/占位箱，
	// 混在「未登记解锁岛」里只会让人以为数据坏了。需要时用 include=noise 看全集。
	held := s.heldAmounts()
	unlocks := s.itemUnlocks()
	ledger := s.upgradeLedger()
	rows := make([]itemView, 0, len(catalog))
	noise := make([]string, 0, 22)
	for guid, row := range catalog {
		// 货币与工人都不进行物品库：
		//   - 货币由「资源总览」页与「岛屿进度」页按落点各自维护，两边都列会变成两个入口改同一个数；
		//   - 可用工人由 workers.json 决定，银行里的 Special_Builder 只是库存账面
		//     残留（buildInventory 固定补 1），发它不会让人数变化，属于假物品。
		if currencyGUIDs[guid] || guid == game.WorkerGUID {
			continue
		}
		isNoise := noiseItem(guid, row)
		if isNoise {
			noise = append(noise, guid)
			if !showNoise {
				continue
			}
		}
		v := itemView{
			GUID:       guid,
			Name:       row.Name,
			Zh:         row.Zh,
			En:         row.En,
			Kind:       row.Kind,
			Rarity:     row.Rarity,
			Box:        row.Box,
			Deprecated: row.Deprecated,
			Localized:  row.L10n != "",
			Unlock:     -1,
			Noise:      isNoise,
		}
		if row.Box && s.Game != nil {
			if meta, ok := s.Game.BoxMetaOf(guid); ok {
				v.BoxLevel, v.BoxHours, v.BoxPrice = meta.Level, meta.HoursToOpen, meta.PriceGems
			}
		}
		if idx, ok := unlocks[guid]; ok {
			v.Unlock = idx
			v.UnlockName = s.unlockIslandName(idx)
		}
		if h, ok := held[guid]; ok {
			v.Amount, v.Cards, v.Level = h.Amount, h.Cards, h.Level
		}
		// 账本里的物品即使银行没有条目（卖掉但升级记录还在）也要显示等级：
		// buildInventory 会把账本等级并进背包，面板少这一条就会显示「未持有 · 无等级」。
		if led, ok := ledger[guid]; ok {
			v.LedgerLevel, v.SpentCards, v.SpentCoins = led.Level, led.SpentCards, led.SpentCoins
			if led.Level > v.Level {
				v.Level = led.Level
			}
			v.Cards = max(0, v.Cards-led.SpentCards)
		}
		rows = append(rows, v)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Kind != rows[j].Kind {
			return rows[i].Kind < rows[j].Kind
		}
		if rows[i].Zh != rows[j].Zh {
			return rows[i].Zh < rows[j].Zh
		}
		return rows[i].Name < rows[j].Name
	})
	return itemListView{Items: rows, Hidden: noise}, nil
}

// itemListView 是物品目录接口的 data 形状。
// Hidden 只在 ?include=noise 时有值：标记哪些是「无用/测试」条目，
// 前端据此给出提示，而不是自己去比对配置名前缀。
type itemListView struct {
	Items  []itemView `json:"items"`
	Hidden []string   `json:"hidden,omitempty"`
}

// itemGrantReq 用指针区分「没传」与「传了 0」。
type itemGrantReq struct {
	GUID   string `json:"guid"`
	Amount *int   `json:"amount"`
	Cards  *int   `json:"cards"`
	Level  *int   `json:"level"`
}

// currencyGUIDs 是四种货币：它们的落点不在 items[guid]，也允许目录里缺条目——
// 本地化表重建后目录可能暂时不含某条货币，不该因此写不进去。
var currencyGUIDs = map[string]bool{
	game.CoinGUID:      true,
	game.GemsGUID:      true,
	game.MetalGUID:     true,
	game.SurvivorsGUID: true,
}

// handleItemGrant 把一件物品写进存档。
//
// 箱子不走这里：箱子实例由 boxes.json 管理，塞进银行只会被 buildInventory 跳过，
// 玩家看不到任何变化——那种"成功"是假的，所以直接拒绝并给出正确入口。
func (s *Server) handleItemGrant(w http.ResponseWriter, r *http.Request) {
	var p itemGrantReq
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}
	row, ok := s.itemCatalog()[p.GUID]
	if !ok && !currencyGUIDs[p.GUID] {
		writeErr(w, http.StatusNotFound, "未知物品 %q", p.GUID)
		return
	}
	if row.Box {
		writeErr(w, http.StatusBadRequest,
			"箱子不是库存物品：%q 要按实例发，请到「箱子」页调整档位或立即开箱", row.Zh)
		return
	}
	if p.GUID == game.WorkerGUID {
		writeErr(w, http.StatusBadRequest,
			"工人不存放在银行：可用工人由 workers.json 决定，请到「资源总览」页修改")
		return
	}
	for _, f := range []struct {
		name string
		v    *int
	}{{"数量", p.Amount}, {"卡数", p.Cards}, {"等级", p.Level}} {
		if f.v != nil && *f.v < 0 {
			writeErr(w, http.StatusBadRequest, "%s不能为负数", f.name)
			return
		}
	}
	if p.Amount == nil && p.Cards == nil && p.Level == nil {
		writeErr(w, http.StatusBadRequest, "没有要写入的字段")
		return
	}

	bankPath := filepath.Join(s.savesDir(), "shop_bank.json")
	progressPath := filepath.Join(s.savesDir(), "islands_progress.json")
	cur := s.currentIslandID()

	// 备份与写入按"落到哪个文件"分组：货币只碰一个文件，物品碰 bank。
	switch p.GUID {
	case game.CoinGUID, game.GemsGUID:
		if p.Amount == nil {
			writeErr(w, http.StatusBadRequest, "货币只接受数量")
			return
		}
		bank := jsonfile.ReadMap(bankPath)
		if p.GUID == game.CoinGUID {
			bank["coins"] = *p.Amount
		} else {
			bank["gems"] = *p.Amount
		}
		if err := s.writeWithBackup(bankPath, bank); err != nil {
			writeErr(w, http.StatusInternalServerError, "%v", err)
			return
		}
	case game.MetalGUID:
		if p.Amount == nil {
			writeErr(w, http.StatusBadRequest, "货币只接受数量")
			return
		}
		if _, err := s.backupFile(progressPath); err != nil {
			writeErr(w, http.StatusInternalServerError, "备份失败：%v", err)
			return
		}
		if err := gamedata.Update(s.savesDir(), "islands_progress.json",
			[]string{cur, "metal"}, *p.Amount); err != nil {
			writeErr(w, http.StatusInternalServerError, "写入失败：%v", err)
			return
		}
	case game.SurvivorsGUID:
		if p.Amount == nil {
			writeErr(w, http.StatusBadRequest, "幸存者只接受数量")
			return
		}
		if cur == game.TutorialIsland {
			writeErr(w, http.StatusBadRequest, "教程岛的幸存者由 island_state.stage 折算，不能直接写")
			return
		}
		if _, err := s.backupFile(progressPath); err != nil {
			writeErr(w, http.StatusInternalServerError, "备份失败：%v", err)
			return
		}
		if err := gamedata.Update(s.savesDir(), "islands_progress.json",
			[]string{cur, "survivors"}, *p.Amount); err != nil {
			writeErr(w, http.StatusInternalServerError, "写入岛屿进度失败：%v", err)
			return
		}
		if err := s.setSurvivorStock(*p.Amount); err != nil {
			writeErr(w, http.StatusInternalServerError, "岛屿进度已写入，但库存同步失败：%v", err)
			return
		}
	default:
		bank := jsonfile.ReadMap(bankPath)
		items := obj(bank["items"])
		if items == nil {
			items = map[string]any{}
		}
		item := obj(items[p.GUID])
		if item == nil {
			item = map[string]any{}
		}
		// 面板输入的是游戏口径（等级 = 实际等级，卡数 = 剩余卡数），
		// 写盘前换算回银行字段与升级账本，否则会出现「改完没变化」。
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
		// 先写账本再写银行：两个文件无法一次原子提交，账本落盘后银行失败时
		// 只是「等级生效、数量没变」，重试即可；反过来会出现卡数已加、等级没升。
		if iw.ledger != nil {
			ledgerPath := filepath.Join(s.savesDir(), "upgrades.json")
			up := jsonfile.ReadMap(ledgerPath)
			up[p.GUID] = map[string]any{
				"level":      iw.ledger.Level,
				"spentCards": iw.ledger.SpentCards,
				"spentCoins": iw.ledger.SpentCoins,
			}
			if err := s.writeWithBackup(ledgerPath, up); err != nil {
				writeErr(w, http.StatusInternalServerError, "写入升级账本失败：%v", err)
				return
			}
		}
		if err := s.writeWithBackup(bankPath, bank); err != nil {
			writeErr(w, http.StatusInternalServerError, "%v", err)
			return
		}
	}

	// 发放的语义是「写一个新值进去」，回整份物品目录让调用方直接重渲染。
	changed := map[string]any{"guid": p.GUID}
	if p.Amount != nil {
		changed["amount"] = *p.Amount
	}
	if p.Cards != nil {
		changed["cards"] = *p.Cards
	}
	if p.Level != nil {
		changed["level"] = *p.Level
	}
	view, err := s.itemList(showNoiseFor(r))
	if err != nil {
		// 写入已经成功，快照组装失败不该报错掩盖结果：只回改动本身。
		respondWrite(w, writeResult{Changed: changed})
		return
	}
	respondWrite(w, writeResult{Changed: changed, Data: view})
}

// errItemCatalogMissing 是物品目录未生成时的统一错误，读写两侧共用同一句提示。
var errItemCatalogMissing = errors.New(
	"没有读到 server/item_catalog.json，先跑 tools/gen_item_catalog.py 生成")

// showNoiseFor 复现 handleItems 的过滤口径，供写接口回快照时使用。
func showNoiseFor(r *http.Request) bool {
	return r.URL.Query().Get("include") == "noise"
}

// writeWithBackup 备份后原子写入，错误信息带文件名，便于定位是哪一步失败。
func (s *Server) writeWithBackup(path string, v any) error {
	if _, err := s.backupFile(path); err != nil {
		return err
	}
	return jsonfile.Write(path, v)
}
