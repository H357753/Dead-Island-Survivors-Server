// 本文件负责“岛屿进度 / 营地等级奖励”（进度条上的宝箱）。
//
// 契约（客户端 CampLevelProgressUI / NewCampLevelScreen + 旧 TS 实现）：
//   - id 形如 clr-<岛索引>-<阶段>-tier，一个营地等级 = 一条；
//   - 只有“活得够”的等级才进 campLevelRewardsToCollect；
//   - 领取时把该等级的全部奖励一次性返回（客户端一个奖励箱装齐）；
//   - 重复领 / 未达成 / 未知 id → 400 RewardUnknown。
//
// 关键细节：阶段 s 的奖励门槛是**下一阶段**的 survivorsNeeded
// （客户端把 reward slot i-1 和 spawnConfigs[i].SurvivorsNeeded 配对），
// 最后一阶段才用自身门槛。Island_1 第一箱因此需要 2 个幸存者，不是进岛就送。
package game

import (
	"strconv"
	"strings"
)

// campRewardsFile 记录已领的进度奖励 id。
const campRewardsFile = "camp_rewards.json"

// campRewardID 拼出某岛某阶段的奖励 id（islandIdx 取自 islands.json 的 index）。
func campRewardID(islandIdx, stage int) string {
	return "clr-" + strconv.Itoa(islandIdx) + "-" + strconv.Itoa(stage) + "-tier"
}

// parseCampRewardID 解析 clr-<岛索引>-<阶段>-tier。
func parseCampRewardID(id string) (islandIdx, stage int, ok bool) {
	parts := strings.Split(strings.TrimSpace(id), "-")
	if len(parts) != 4 || parts[0] != "clr" || parts[3] != "tier" {
		return 0, 0, false
	}
	a, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, false
	}
	b, err := strconv.Atoi(parts[2])
	if err != nil {
		return 0, 0, false
	}
	return a, b, true
}

// campLevelRequirement 返回某阶段奖励的幸存者门槛：下一阶段的 survivorsNeeded，
// 最后一阶段用自身（与客户端 reward slot 的配对方式一致）。
func campLevelRequirement(def map[string]any, stage int) (int, bool) {
	stages := arr(def["stages"])
	if stage < 0 || stage >= len(stages) {
		return 0, false
	}
	req := num(obj(stages[stage])["survivorsNeeded"])
	if stage+1 < len(stages) {
		req = num(obj(stages[stage+1])["survivorsNeeded"])
	}
	return req, true
}

// campLevelEarned 判断某阶段奖励是否已达成（rescued = 该岛已救幸存者数）。
func campLevelEarned(def map[string]any, stage, rescued int) bool {
	req, ok := campLevelRequirement(def, stage)
	return ok && rescued >= req
}

// campRewards 取某岛某阶段的奖励（资产原样，不过滤）。
//
// 2026-10-25 修正：之前按 `box_data.islandCards` 的“首次解锁岛”过滤，
// 但这张表是**抽卡商店**的排期，不是进度宝箱的口径。资产
// `IslandConfig.SpawnConfigs[stage].CampLevelRewards` 里写什么就发什么
// （OBB 与重建后的 gamedata 两份一致：stage0 = 武器卡 x1 + 手雷卡 x4）。
func (s *Store) campRewards(def map[string]any, stage int) []Reward {
	stages := arr(def["stages"])
	if stage < 0 || stage >= len(stages) {
		return nil
	}
	out := []Reward{}
	for _, rv := range arr(obj(stages[stage])["campLevelRewards"]) {
		e := obj(rv)
		guid := str(e["guid"])
		if guid == "" {
			continue
		}
		out = append(out, Reward{GUID: guid, Amount: num(e["amount"]), Cards: num(e["numCards"])})
	}
	return out
}

// islandDefByIndex 按 islands.json 里的 index 找岛定义。
func (s *Store) islandDefByIndex(islandIdx int) map[string]any {
	for _, v := range s.islandDefs() {
		def := obj(v)
		if num(def["index"]) == islandIdx {
			return def
		}
	}
	return nil
}

// islandIndexOf 返回某岛的 index（找不到按 0）。
func (s *Store) islandIndexOf(configID string) int {
	return num(obj(s.islandDefs()[configID])["index"])
}

// survivorsReached 返回本岛“达到过”的最高幸存者数。
//
// 进度宝箱按第一次达到门槛发放：尸群袭击会把幸存者打少（horde.go 的
// raidSurvivorLoss），如果只看当前人数，已经能领的箱子会重新锁上。
func survivorsReached(p map[string]any) int {
	return max(num(p["survivors"]), num(p["survivorsPeak"]))
}

// bumpSurvivorsPeak 把当前幸存者数记进高水位；返回是否发生变化（需要落盘）。
func bumpSurvivorsPeak(p map[string]any) bool {
	cur := num(p["survivors"])
	if cur <= num(p["survivorsPeak"]) {
		return false
	}
	p["survivorsPeak"] = cur
	return true
}

// rescuedSurvivors 返回当前岛已达到的幸存者数（教程岛按阶段解锁数折算）。
func (v *profileView) rescuedSurvivors() int {
	if v.tutorial {
		return v.tutorialSurvivors()
	}
	return survivorsReached(v.curProg)
}

// campRewardsToCollect 生成档案里的待领 id 列表（只算当前岛）。
func (v *profileView) campRewardsToCollect() []any {
	out := []any{}
	if len(v.def) == 0 {
		return out
	}
	islandIdx := num(v.def["index"])
	rescued := v.rescuedSurvivors()
	granted := map[string]bool{}
	for _, g := range arr(v.s.save(campRewardsFile)["granted"]) {
		granted[str(g)] = true
	}
	for stage := range arr(v.def["stages"]) {
		if len(v.s.campRewards(v.def, stage)) == 0 {
			continue
		}
		if !campLevelEarned(v.def, stage, rescued) {
			continue
		}
		id := campRewardID(islandIdx, stage)
		if granted[id] {
			continue
		}
		out = append(out, id)
	}
	return out
}

// CollectCampReward 领取一个进度奖励：校验 id/门槛/重复 → 发奖 → 记已领。
// 返回 {playerProfileResponse, itemRewardResponse}；失败返回 {"error"}。
func (s *Store) CollectCampReward(rewardID string) map[string]any {
	islandIdx, stage, ok := parseCampRewardID(rewardID)
	if !ok {
		return map[string]any{"error": "reward"}
	}
	// 只允许当前岛：金属奖励要落到当前岛池，别的岛领取会串账。
	if s.islandIndexOf(s.CurrentIsland()) != islandIdx {
		return map[string]any{"error": "reward"}
	}
	def := s.islandDefByIndex(islandIdx)
	if len(def) == 0 {
		return map[string]any{"error": "reward"}
	}
	v := s.newProfileView()
	if !campLevelEarned(def, stage, v.rescuedSurvivors()) {
		return map[string]any{"error": "reward"}
	}
	state := s.save(campRewardsFile)
	granted := arr(state["granted"])
	for _, g := range granted {
		if str(g) == rewardID {
			return map[string]any{"error": "reward"}
		}
	}
	rewards := s.campRewards(def, stage)
	if len(rewards) == 0 {
		return map[string]any{"error": "reward"}
	}
	items := s.grantRewards(rewards)
	state["granted"] = append(granted, rewardID)
	_ = s.writeSave(campRewardsFile, state)
	return map[string]any{"playerProfileResponse": s.Profile(), "itemRewardResponse": s.itemReward(items, []any{}, []any{})}
}
