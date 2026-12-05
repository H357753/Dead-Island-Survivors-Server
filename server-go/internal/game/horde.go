// 本文件是尸群引擎：生成、路线推进、抵达、袭击结算、保护期与数量合法性。
// 客户端契约见 docs/架构与玩法/尸群刷新逻辑.md 与 docs/历史归档/尸群原版对照.md。
package game

import (
	"log"
	"strconv"
	"strings"
	"time"

	"di7d/server/internal/gamedata"
)

// roadPath 返回 from 之后、直到 to 的道路节点序列。
// 客户端 IslandHordeView 用它画红线；第一个节点必须是直连的下一站，
// 不能直接写最终营地。
func (s *Store) roadPath(configID, from, to string) []string {
	if from == "" || to == "" {
		return nil
	}
	if from == to {
		return []string{}
	}
	roads := s.Data.Roads[configID]
	if roads == nil || len(roads.Roads) == 0 {
		return nil
	}
	adj := map[string][]string{}
	for _, r := range roads.Roads {
		a, b := r.A, r.B
		if a == "" || b == "" {
			continue
		}
		adj[a] = append(adj[a], b)
		adj[b] = append(adj[b], a)
	}
	prev := map[string]string{}
	seen := map[string]bool{from: true}
	queue := []string{from}
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		if u == to {
			break
		}
		for _, v := range adj[u] {
			if seen[v] {
				continue
			}
			seen[v] = true
			prev[v] = u
			queue = append(queue, v)
		}
	}
	if !seen[to] {
		return nil
	}
	out := []string{}
	for cur := to; cur != from; cur = prev[cur] {
		out = append(out, cur)
		if len(out) > 64 {
			return nil
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// defaultRoadHours 是数据文件缺少 roadHours 时的单段行军时长。
// 必须与客户端资产 Meta_Game_Global_Config.RoadDurationInHours 保持一致，
// 否则客户端会按另一个值插值，尸群会在路点卡住或瞬移。
const defaultRoadHours = 4

// roadSegment 返回“走完一条路”需要的时间，即原版
// MetaGameGlobalConfig.RoadDurationInHours（资产实测值见 islands_config.json
// 的 roadHours，两者必须同步改）。
//
// 客户端 IslandHordeView.Positioning 用
// `1 - (arrivalTime-now)/(RoadDuration/ServerGameSpeed)` 插值位置，
// 所以这个值和下发的 arrivalTime 必须来自同一口径。
func (s *Store) roadSegment() time.Duration {
	hours := float64(defaultRoadHours)
	if v := s.config().RoadHours; v > 0 {
		hours = float64(v)
	}
	return time.Duration(hours * float64(time.Hour))
}

// hordeLegDuration 返回这股尸群**自己**的单段行军时长。
//
// 不能用当前的 roadSegment()：改过 roadHours 之后，路上已有的尸群还带着
// 按旧值算好的 departureAt/arrivalAt，若按新值重算当前路段，它会在改配置
// 的瞬间跳到另一段路上，ETA 也会跳。所以段长在生成时就锁定进 legMs，
// 新配置只影响此后新生成的尸群；老存档没有 legMs 时按
// (arrivalAt-departureAt)/路数 反推。
func (s *Store) hordeLegDuration(h Horde, route []string) time.Duration {
	if h.LegMs > 0 {
		return time.Duration(h.LegMs) * time.Millisecond
	}
	if len(route) > 0 && h.DepartureAt > 0 && h.ArrivalAt > h.DepartureAt {
		return time.Duration((h.ArrivalAt-h.DepartureAt)/int64(len(route))) * time.Millisecond
	}
	return s.roadSegment()
}

// campStageIndex 返回当前岛屿阶段下标：按 stages[i].survivorsNeeded 与
// “达到过的最高幸存者数”（survivorsReached 高水位）匹配，取最后一个满足的阶段。
//
// 用高水位而非当前人数：袭击减员后，新刷尸群、已有尸群的任务迁移、结算场景
// 与岛屿等级都不应回退到更低阶段。原版“阶段”是岛屿推进进度，减员不回退，
// 与营地等级、进度宝箱同一口径。
func campStageIndex(def, p map[string]any) int {
	return campStageIndexFor(def, survivorsReached(p))
}

// campStageIndexFor 按给定幸存者数取阶段下标，取最后一个满足条件的阶段。
//
// 保留“按传入人数”的版本，让调用方自定口径（当前值或高水位）：
// campLevel 等只需传一个已算好的数，不必拼装存档 map。
func campStageIndexFor(def map[string]any, survivors int) int {
	stages := arr(def["stages"])
	idx := 0
	for i, v := range stages {
		if num(obj(v)["survivorsNeeded"]) <= survivors {
			idx = i
		}
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= len(stages) {
		idx = max(0, len(stages)-1)
	}
	return idx
}

// campMissionForStage 在当前岛屿阶段的营地任务里取任务配置。
//
// 同一个任务 id 只要还在当前阶段就**原样保留**：Boss 尸群的档位是 3，
// 与 kind 推出的 2 档不同，若先按 tier 比较就会被改写成 Hard，Boss 模型随之消失。
// 不在当前阶段时才按 kind 的默认档位（survivor → Hard、loot → Easy）迁移，
// 迁移后仍取第一个满足档位的任务，保证轮询不会把已选好的变体又改回第一条。
func campMissionForStage(def, p map[string]any, missionID, kind string) map[string]any {
	idxs := campStageIndex(def, p)
	camps := arr(obj(arr(def["stages"])[idxs])["camps"])
	if missionID != "" {
		for _, cv := range camps {
			if c := obj(cv); str(c["guid"]) == missionID {
				return c
			}
		}
	}
	tier := 0
	if kind == "survivor" {
		tier = 2
	}
	for _, cv := range camps {
		c := obj(cv)
		if num(c["tier"]) == tier {
			return c
		}
	}
	if len(camps) > 0 {
		return obj(camps[0])
	}
	return map[string]any{}
}

// missionRewardBox 返回该任务胜利时是否额外给一个基础箱。
//
// 对应原版 IslandMissionConfig.ShouldRewardBox(mutationType)：四个布尔按变异类型
// 各管一个，命中就追加 MetaGameGlobalConfig.BasicBox。资产实测营地任务 419/424
// 四个布尔全开（未开的 5 条是教程岛 H03–H07），事件任务 58/58 全开，侧任务全关，
// 所以用单个字段承载；数据由 tools/patch_islands_rewards.py 从资产补进来。
func missionRewardBox(mission map[string]any) bool {
	on, _ := mission["boxReward"].(bool)
	return on
}

// basicBoxReward 是 BasicBox（普通银箱 Ordinary Suitcase）对应的一条奖励。
// 它不在奖励表里，等级写字面 0：由 addBoxAtLevel 按当前岛索引定档。
func basicBoxReward() map[string]any {
	return map[string]any{"guid": BasicBoxGUID, "amount": 1, "cards": 0, "level": 0}
}

// superiorBoxReward 是特级金箱（Superior Suitcase）对应的一条奖励。
// 与 basicBoxReward 一样是独立于奖励表的补箱支路，档位同样按当前岛索引定档。
func superiorBoxReward() map[string]any {
	return map[string]any{"guid": SuperiorBoxGUID, "amount": 1, "cards": 0, "level": 0}
}

// hasBoxReward 判断奖励列表里是否已含箱子（如 Boss 档的传说箱）。
// 原版客户端 HordeInfoDialog.InitRewardsUI 只有在「奖励里没有任何箱子」时才补
// BasicBox（其 flag2 判断），服务端必须复刻同一条规则，否则 Boss 档会同时带
// 传说箱 + 银箱两个箱子。
func hasBoxReward(s *Store, rewards []any) bool {
	if s == nil || s.Data.Boxes == nil {
		return false
	}
	for _, v := range rewards {
		if s.Data.Boxes.Boxes[str(obj(v)["guid"])] != nil {
			return true
		}
	}
	return false
}

// campMissionRewards 取营地任务奖励：按任务档位从岛屿 IslandMissionRewards
// 的 CampMission 列取值。
//
// 原版口径是「任务收益由档位决定」，CampMission 与侧任务的六类奖励同表不同列；
// 之前走 horde_templates 的按 kind 模板，导致 Easy/Hard/Boss 三档收益没有区别，
// Boss 档也就失去了存在意义。
//
// 表为空时返回 nil，调用方回落到 horde_templates，避免缺表的老数据打不出奖励。
func (s *Store) campMissionRewards(def map[string]any, tier int) []Reward {
	return s.missionRewardsFrom(def, "CampMission", tier)
}

// hordeTemplateRewards 是奖励的兜底来源：horde_templates.json 按 kind 配置的模板，
// 支持 rewardVariants（同难度不同箱子外观）。只在 CampMission 表取不到值时使用。
func (s *Store) hordeTemplateRewards(configID, kind string) []any {
	tpl := s.Data.Hordes.Template(configID, kind)
	if tpl == nil {
		return []any{}
	}
	src := tpl.Rewards
	if len(tpl.RewardVariants) > 0 {
		if picked := s.pickRewardVariant(tpl.RewardVariants); picked != nil {
			src = picked.Rewards
		}
	}
	rewards := make([]any, 0, len(src))
	for _, r := range src {
		rewards = append(rewards, map[string]any{"guid": r.ItemConfigID, "amount": r.Amount, "cards": r.NumCards})
	}
	return rewards
}

// missionWeight 返回营地任务条目的抽签权重：缺省 1；显式 0 或负数表示本轮不参与。
func missionWeight(c map[string]any) float64 {
	if _, ok := c["weight"]; !ok {
		return 1
	}
	w := float64(num(c["weight"]))
	if w < 0 {
		return 0
	}
	return w
}

// pickCampMission 在同一档位的所有候选里按 weight 加权抽一个。
// 只有一个候选时等价于原来的“取第一条”，保证旧数据行为不变。
func (s *Store) pickCampMission(camps []any, tier int) map[string]any {
	list := make([]map[string]any, 0, len(camps))
	total := 0.0
	for _, v := range camps {
		c := obj(v)
		if num(c["tier"]) != tier {
			continue
		}
		w := missionWeight(c)
		if w <= 0 {
			continue
		}
		list = append(list, c)
		total += w
	}
	if len(list) == 0 {
		return nil
	}
	if len(list) == 1 {
		return list[0]
	}
	r := s.randF() * total
	acc := 0.0
	for _, c := range list {
		acc += missionWeight(c)
		if r < acc {
			return c
		}
	}
	return list[len(list)-1]
}

// pickRewardVariant 从奖励变体里按 weight 抽一个；没有可用变体时返回 nil。
func (s *Store) pickRewardVariant(variants []gamedata.HordeVariant) *gamedata.HordeVariant {
	type cand struct {
		v *gamedata.HordeVariant
		w float64
	}
	list := make([]cand, 0, len(variants))
	total := 0.0
	for i := range variants {
		v := &variants[i]
		w := 1.0
		if v.Weight > 0 {
			w = float64(v.Weight)
		}
		list = append(list, cand{v, w})
		total += w
	}
	if len(list) == 0 {
		return nil
	}
	if len(list) == 1 {
		return list[0].v
	}
	r := s.randF() * total
	acc := 0.0
	for _, x := range list {
		acc += x.w
		if r < acc {
			return x.v
		}
	}
	return list[len(list)-1].v
}

// newRaidHorde 生成一股补位尸群。营地尸群要么是打玩家营地的幸存者尸群，
// 要么是打其他营地的 loot 尸群；后者抵达时若该营地无人则会被丢弃。
// blockPlayerCamp 为 true 时（保护期/补位）不把玩家营地列为目标。
// 第二个返回值为 false 表示当前岛屿配置不足以生成（缺少任务/出生点/路线）。
func (s *Store) newRaidHorde(configID string, def, p map[string]any, now time.Time, kind, targetHint string, blockPlayerCamp bool) (Horde, bool) {
	return s.newRaidHordeOpt(configID, def, p, now, kind, targetHint, blockPlayerCamp, false)
}

// newRaidHordeOpt 是 newRaidHorde 的实现；allowNight 只给面板调试入口用：
// 按正式规则夜间不发起新尸群，调试时手动添加会一直失败。
func (s *Store) newRaidHordeOpt(configID string, def, p map[string]any, now time.Time, kind, targetHint string, blockPlayerCamp, allowNight bool) (Horde, bool) {
	// 夜间免袭击：窗口内不发起新的尸群，白天自然恢复。
	// 之所以不做"把抵达时间推后"：客户端按 (arrivalAt-departureAt)/RoadDuration
	// 插值位置，推后 ETA 会让尸群在屏幕上倒着走或卡在出生点。
	if !allowNight && s.config().IsNightRaid(now.In(gameZone).Hour()) {
		return Horde{}, false
	}
	stages := arr(def["stages"])
	stageIdx := campStageIndex(def, p)
	if stageIdx < 0 || stageIdx >= len(stages) {
		stageIdx = 0
	}
	stage := obj(stages[stageIdx])
	camps := arr(stage["camps"])
	tier := 0
	if kind == "survivor" {
		// Island_1 的 survivor 尸群使用 Hard；本地数据没有 Normal 档。
		// Boss 档（tier 3）营地尸群已关闭：原版 BossHordeSpawnCount = 0，
		// Boss 只由限时事件尸群（EventHorde）产生，见 event_horde.go。
		tier = 2
	}
	mission := s.pickCampMission(camps, tier)
	if mission == nil && len(camps) > 0 {
		// 连目标档位都没有时按数据首条走，档位以任务自身为准。
		mission = obj(camps[0])
		tier = num(mission["tier"])
	}
	if mission == nil || str(mission["guid"]) == "" {
		return Horde{}, false
	}
	ownCamp := str(def["campLocation"])
	// 现有尸群的占用情况：
	//   出生点只被“还在路上”的尸群占用（已抵达的已经离开出生点）；
	//   目标是所有现存尸群都算，避免两股尸群同路同营地、图标叠在一起。
	// 出生点独占由 SpawnOnlyOneMovingHordePerSpawnPoint 控制，关掉后允许重叠。
	onlyOnePerSpawn := s.config().SpawnOnlyOneMovingHordePerSpawnPoint
	occupiedSpawn := map[string]bool{}
	occupiedTarget := map[string]bool{}
	for _, v := range arr(p["raidHordes"]) {
		h := obj(v)
		if onlyOnePerSpawn && now.UnixMilli() < int64(num(h["arrivalAt"])) {
			occupiedSpawn[str(h["spawn"])] = true
		}
		occupiedTarget[str(h["target"])] = true
	}
	// 目的地与尸群类型彼此独立。玩家营地处于保护期时不允许任何尸群以它为目标，
	// 因此只提供其他营地。
	targets := []string{}
	seenTargets := map[string]bool{}
	if !blockPlayerCamp {
		targets = append(targets, ownCamp)
		seenTargets[ownCamp] = true
	}
	for _, v := range arr(def["allCamps"]) {
		loc := str(v)
		if loc == "" || seenTargets[loc] {
			continue
		}
		seenTargets[loc] = true
		if blockPlayerCamp && loc == ownCamp {
			continue
		}
		targets = append(targets, loc)
	}
	if targetHint != "" && !seenTargets[targetHint] {
		targets = append(targets, targetHint)
	}
	// 目标必须至少能被一个出生点抵达：否则会先抽到一个永远刷不出来的营地，
	// 再因为“找不到能到它的出生点”整次生成失败，尸群数量一路掉到下限以下。
	reachable := make([]string, 0, len(targets))
	for _, t := range targets {
		for _, sv := range arr(def["spawnLocations"]) {
			if len(s.roadPath(configID, str(sv), t)) > 0 {
				reachable = append(reachable, t)
				break
			}
		}
	}
	if len(reachable) > 0 {
		targets = reachable
	}
	if len(targets) == 0 {
		return Horde{}, false
	}
	// 优先选没人打的营地；只有所有营地都被占了才允许重复。
	if freeTargets := filterUnused(targets, occupiedTarget); len(freeTargets) > 0 {
		targets = freeTargets
	}
	target := targets[s.randN(len(targets))]
	targetKind := "other"
	if target == ownCamp {
		targetKind = "player"
	}
	// 挑一个可达且**空闲**的 HordeSpawn。出生点被占用时宁可这次不生成，
	// 也不能把两股尸群叠在同一个点上（客户端会画成一只）。
	spawns := []string{}
	for _, v := range arr(def["spawnLocations"]) {
		loc := str(v)
		if loc == "" || loc == target || occupiedSpawn[loc] || len(s.roadPath(configID, loc, target)) == 0 {
			continue
		}
		spawns = append(spawns, loc)
	}
	if len(spawns) == 0 {
		// 出生点不够用（例如 Island_11 只有 1 个出生点）：此时宁可共用，
		// 也不能让数量跌破合法下限，否则尸群会越来越少。
		if minimum, _ := raidHordeBounds(def); len(raidHordes(p)) < minimum {
			for _, v := range arr(def["spawnLocations"]) {
				loc := str(v)
				if loc == "" || loc == target || len(s.roadPath(configID, loc, target)) == 0 {
					continue
				}
				if occupiedSpawn[loc] {
					spawns = append(spawns, loc)
				}
			}
		}
	}
	if len(spawns) == 0 {
		return Horde{}, false
	}
	spawn := spawns[s.randN(len(spawns))]
	path := s.roadPath(configID, spawn, target)
	if len(path) == 0 {
		return Horde{}, false
	}
	leg := s.roadSegment()
	arrivalAt := now.Add(time.Duration(len(path)) * leg).UnixMilli()
	seq := num(p["raidSeq"]) + 1
	p["raidSeq"] = seq
	index := num(def["index"])
	// 奖励按任务档位从 CampMission 表取；表为空时回落到按 kind 的模板。
	// survivor 尸群奖励用 Medium 档（tier 1）：原版 survivor 尸群任务仍是 Hard
	// （敌人 Walker+Resistor+Floater 不变），但奖励不发钢材（Medium 档 Metal=0）、
	// Coins 按 Medium 档。
	rewardTier := num(mission["tier"])
	if kind == "survivor" {
		rewardTier = 1
	}
	rewards := rewardListJSON(s.campMissionRewards(def, rewardTier))
	if len(rewards) == 0 {
		rewards = s.hordeTemplateRewards(configID, kind)
	}
	// Medium 档的 CampMission 表 Survivors=0，但原版 survivor 尸群的奖励卡第一项
	// 就是「幸存者×1」（docs/数值/原版图片对照审计.md 的原版截图）。以前只靠 WinHorde 结算时
	// 兜底 +1，任务卡上因此少画一项，玩家看不出这波能救人。
	// 写进 rewards 后卡片可见，结算走 survivorsInRewards，兜底自动不再触发。
	if kind == "survivor" && survivorsInRewards(rewardsFromJSON(rewards)) <= 0 {
		rewards = append(rewardListJSON([]Reward{{GUID: SurvivorsGUID, Amount: 1}}), rewards...)
	}
	// 任务布尔命中时额外给一个箱子：这是原版独立于奖励表的第二条支路。
	// 但客户端只在「奖励里没有任何箱子」时才补（见 hasBoxReward），
	// 服务端无条件追加会让 Boss 档同时带传说箱 + 补的箱子两个箱子。
	// 原版营地尸群胜利的补箱在「普通银箱 / 特级金箱」之间随机，与尸群类型无关；
	// 档位仍由 addBoxAtLevel 按当前岛索引定（Island_1→lv1、Island_2→lv2）。
	if missionRewardBox(mission) && !hasBoxReward(s, rewards) {
		if s.randN(2) == 0 {
			rewards = append(rewards, basicBoxReward())
		} else {
			rewards = append(rewards, superiorBoxReward())
		}
	}
	level := num(mission["hordeLevel"])
	if level <= 0 {
		if kind == "survivor" {
			level = 3
		} else {
			level = 1
		}
	}
	// mutationType 必须跟着任务档位走（0 Zombie/1 Mutated/2 Elite/3 Boss），
	// 不能用局部 tier：任务回落到首条时两者会不一致，客户端图标就画错了。
	mutation := tier
	if t := num(mission["tier"]); t >= 0 && t <= 3 {
		mutation = t
	}
	// 先拼成存档对象再转结构体：present 集合由 hordeFromMap 统一生成，
	// 避免手工维护“哪些键要写回”。
	h := hordeFromMap(map[string]any{
		"id":              "horde-i" + strconv.Itoa(index) + "-raid-" + strconv.Itoa(seq),
		"kind":            kind,
		"spawn":           spawn,
		"target":          target,
		"targetKind":      targetKind,
		"missionConfigId": str(mission["guid"]),
		"hordeLevel":      level,
		// 原版模型里 EMutationType 随尸群一起下发：它决定世界图标，
		// 也让袭击结算能发出正确的事件。
		"mutationType": mutation,
		"hordeSeed":    2000 + index*100 + seq*7 + s.randN(97),
		"rewards":      rewards,
		"departureAt":  now.UnixMilli(),
		"arrivalAt":    arrivalAt,
		// 锁定这一代尸群的单段时长：之后改 roadHours 不会让它在路上跳段。
		"legMs": leg.Milliseconds(),
	})
	// 事件栏要能回溯“这股尸群是什么时候从哪儿出发的”。时间戳取出发时刻，
	// 而不是记账时刻，这样轮询多跑几次也不会把事件越推越新。
	// 只记“有主人”的目标：客户端文案是“尸群正在针对 {playerName} 的营地”，
	// 无主 AI 营地也填 1001 会谎称是冲我来的。
	if owner := campOwner(p, def, h.Target, s.playerID()); owner != "" {
		s.appendIslandEvent(p, map[string]any{
			"id": "evt-" + h.ID + "-approach", "type": eventZombiesApproaching,
			"timeStamp": h.DepartureAt, "locationId": h.Spawn, "hordeId": h.ID,
			"mutationType": hordeMutationType(def, p, h), "playerProfileId": owner,
		})
	}
	return h, true
}

// backfillHordeCoins 把在途营地尸群的钞票按当前 CampMission 表的对应档位重算，
// 返回是否改动过。
//
// 档位与生成时一致（见 newRaidHorde 的 rewardTier）：loot 用 easy、survivor 用
// medium。营地尸群的奖励在生成时锁定，改表后已经刷出来的尸群仍带着旧值，
// 玩家点开卡片看到的数字与表对不上；这里只改金额，路线与时间都不动。
func (s *Store) backfillHordeCoins(cfg string, p map[string]any) bool {
	def := obj(s.islandDefs()[cfg])
	if def == nil {
		return false
	}
	want := map[string]int{}
	for _, kind := range []string{"loot", "survivor"} {
		tier := 0
		if kind == "survivor" {
			tier = 1
		}
		for _, r := range s.campMissionRewards(def, tier) {
			if r.GUID == CoinGUID {
				want[kind] = r.Amount
			}
		}
	}
	list := raidHordes(p)
	changed := false
	for i := range list {
		target, ok := want[list[i].Kind]
		if !ok || target <= 0 {
			continue
		}
		for j := range list[i].Rewards {
			if list[i].Rewards[j].GUID == CoinGUID && list[i].Rewards[j].Amount != target {
				list[i].Rewards[j].Amount = target
				changed = true
			}
		}
	}
	if changed {
		setRaidHordes(p, list)
	}
	return changed
}

// filterUnused 返回 values 中不在 used 里的元素，保持原顺序。
func filterUnused(values []string, used map[string]bool) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if !used[v] {
			out = append(out, v)
		}
	}
	return out
}

// sideMissionDuration 返回侧任务的存活时长（基础值 × 0.5~1.5）。
func (s *Store) sideMissionDuration(def map[string]any) time.Duration {
	base := num(def["sideMissionExpiresMinutes"])
	if base <= 0 || base > 1440 {
		base = 240
	}
	// 存活时长随机，约为配置值（4h）的 0.5~1.5 倍。
	factor := 0.5 + s.randF()
	return time.Duration(float64(base) * factor * float64(time.Minute))
}

// sideMissionRespawnDelay 返回侧任务清掉/到期后该地点重新可刷的间隔。
//
// 口径来自原版 IslandConfig.SideMissionRespawnTimeInMinutes（发行版全岛 240 分钟）。
// 早期实现写成 24h + 0~12h：岛上一共只有 2~3 个侧任务地点，两处一清空，
// 全岛侧任务要空一整天，客户端看到的就是「岛屿敌人不再刷新」。
func (s *Store) sideMissionRespawnDelay(def map[string]any) time.Duration {
	minutes := num(def["sideMissionRespawnMinutes"])
	if minutes <= 0 || minutes > 1440 {
		minutes = 240
	}
	return time.Duration(minutes) * time.Minute
}

// sideMissionMax 返回侧任务同时存在的上限（IslandConfig.SideMissionHordeMaximumCount）。
// 原版 SpawnCount/MaximumCount 都是 2；Maximum 缺失时回落到 SpawnCount，最后兜底 2。
func sideMissionMax(def map[string]any) int {
	if v := num(def["sideMissionHordeMaximumCount"]); v > 0 {
		return v
	}
	if v := num(def["sideMissionHordeSpawnCount"]); v > 0 {
		return v
	}
	return 2
}

// missionRewardKey 把客户端 MissionGameMode 映射到岛屿奖励表的键名：
// 1 Reactivate、2 Onslaught、3 Survivor、4 Loot。0 Camp 不属于侧任务，
// 未知/缺档时按 Loot 处理（老存档只有 missionGuid 的场景）。
func missionRewardKey(mode int) string {
	switch mode {
	case 1:
		return "ReactivateMission"
	case 2:
		return "OnslaughtMission"
	case 3:
		return "SurvivorMission"
	}
	return "LootMission"
}

// missionTierColumn 把任务难度档位（0 Easy、1 Medium、2 Hard、3 Boss）映射到奖励表列。
func missionTierColumn(tier int) string {
	switch tier {
	case 1:
		return "medium"
	case 2:
		return "hard"
	case 3:
		return "boss"
	}
	return "easy"
}

// islandMissionRewards 取岛屿 IslandMissionRewards 表里某一类任务、某一档的奖励。
// 这是原版侧任务/事件尸群的奖励口径（数值由 tools/verify_numbers.py 逐行核对），
// 不是硬编码：表中该档为 0 的条目直接跳过。
func (s *Store) islandMissionRewards(def map[string]any, mode, tier int) []Reward {
	key := missionRewardKey(mode)
	if key == "" {
		return nil
	}
	return s.missionRewardsFrom(def, key, tier)
}

// boxCandidate 是多箱子抽签的一个候选项。
type boxCandidate struct {
	reward Reward
	weight float64
}

// missionRewardsFrom 是「从岛屿奖励表的某一列、某一档取奖励」的唯一实现。
//
// 非箱子奖励全部照发；箱子按方案「一个必得、多个按概率抽一个」处理：
//   - 该档位只有 1 个箱子 → 必得；
//   - ≥2 个 → 按各自 chance 加权抽一个；
//   - chance 全为 0（未配置）→ 等概率抽一个。
//     这条兜底很重要：老数据里多个箱子都没写 chance，等概率抽比「一个都不掉」
//     更接近原意，也不会让加了新箱子之后某个档位突然什么都不掉。
//
// 被本岛禁用的箱子不参与抽签（配置保留，重新启用即恢复）。
// 注意：这条口径只在**生成奖励**时跑一次，结果写进存档后就不再变，
// 所以改概率只影响之后新生成的任务。
func (s *Store) missionRewardsFrom(def map[string]any, key string, tier int) []Reward {
	column := missionTierColumn(tier)
	islandIndex := num(def["index"])

	out := []Reward{}
	boxes := []boxCandidate{}

	for _, v := range arr(obj(def["rewards"])[key]) {
		e := obj(v)
		guid := str(e["guid"])
		amount := num(e[column])
		if guid == "" || amount <= 0 {
			continue
		}
		r := Reward{GUID: guid, Amount: amount, Level: num(e["level"])}
		if s.Data.Boxes != nil && s.Data.Boxes.Boxes[guid] != nil {
			// 本岛禁用的箱子：既不参与抽签，也不作为「必得」发出去。
			if !s.boxEnabledAt(guid, islandIndex) {
				continue
			}
			boxes = append(boxes, boxCandidate{reward: r, weight: float64(num(e["chance"]))})
			continue
		}
		out = append(out, r)
	}

	switch len(boxes) {
	case 0:
		// 没有可用箱子，只发非箱子奖励。
	case 1:
		out = append(out, boxes[0].reward)
	default:
		out = append(out, s.pickWeightedBox(boxes)...)
	}
	return out
}

// pickWeightedBox 从多个候选箱子里抽一个。
//
// 两条口径：
//   - 有任一项配了 chance（>0）时按绝对百分比抽：掷 0~100，落在哪个区间就是哪个；
//     全部落空（合计 <100）表示这一档不掉箱子——这是合法配置，不是错误。
//   - 全部未配置（都为 0）时按等概率抽一个，见 missionRewardsFrom 的说明。
//
// 返回切片（而非单值）是为了与「非箱子奖励」共用同一条返回路径。
func (s *Store) pickWeightedBox(cands []boxCandidate) []Reward {
	if len(cands) == 0 {
		return nil
	}
	configured := false
	for _, c := range cands {
		if c.weight > 0 {
			configured = true
			break
		}
	}
	if !configured {
		// 等概率：用随机下标，不引入浮点误差。
		idx := int(s.randF() * float64(len(cands)))
		if idx >= len(cands) {
			idx = len(cands) - 1
		}
		return []Reward{cands[idx].reward}
	}

	roll := s.randF() * 100.0
	acc := 0.0
	for _, c := range cands {
		if c.weight <= 0 {
			continue
		}
		acc += c.weight
		if roll < acc {
			return []Reward{c.reward}
		}
	}
	// 合计不足 100 且掷点落在空隙里：这一档不掉箱子。
	return nil
}

// sideMissionSlot 返回侧任务地点在 islands.json.sideLocations 里的下标。
// 用它当槽位，objectId（side-i{slot}）在同一座岛上稳定，客户端不会因为
// 重启/轮询把同一个侧任务当成新对象重建。查不到时返回 -1。
func sideMissionSlot(def map[string]any, loc string) int {
	for i, v := range arr(def["sideLocations"]) {
		if str(obj(v)["id"]) == loc {
			return i
		}
	}
	return -1
}

// sideEntryMission 返回一条侧任务存档记录对应的阶段配置。
// 老存档只有 missionGuid/locationId：靠它把 mode/tier 补回来，
// 这样升级后同一个侧任务的奖励图标与原版一致，不需要等它重生。
func sideEntryMission(stage map[string]any, e map[string]any) map[string]any {
	guid, loc := str(e["missionGuid"]), str(e["locationId"])
	if guid != "" {
		for _, sv := range arr(stage["sides"]) {
			side := obj(sv)
			if str(side["guid"]) == guid {
				return side
			}
		}
	}
	if loc != "" {
		return sideConfigFor(stage, loc, "")
	}
	return nil
}

// sideConfigFor 在阶段侧任务里按地点（可选 missionGuid）找配置。
func sideConfigFor(stage map[string]any, loc, missionGuid string) map[string]any {
	var byLoc map[string]any
	for _, sv := range arr(stage["sides"]) {
		side := obj(sv)
		if str(side["locationId"]) != loc {
			continue
		}
		if missionGuid != "" && str(side["guid"]) == missionGuid {
			return side
		}
		if byLoc == nil {
			byLoc = side
		}
	}
	return byLoc
}

// sideMissionEntry 生成一条侧任务存档记录：任务、档位、奖励与倒计时一次锁定。
func (s *Store) sideMissionEntry(def map[string]any, slot int, side map[string]any, now time.Time) map[string]any {
	loc := str(side["locationId"])
	mode, tier := num(side["mode"]), num(side["tier"])
	return map[string]any{
		"slot":        slot,
		"locationId":  loc,
		"missionGuid": str(side["guid"]),
		"mode":        mode,
		"tier":        tier,
		"rewards":     rewardListJSON(s.islandMissionRewards(def, mode, tier)),
		"spawnedAt":   now.UnixMilli(),
		"expiresAt":   now.Add(s.sideMissionDuration(def)).UnixMilli(),
	}
}

// sideMissionCandidates 返回当前阶段能在每个侧任务地点刷出的任务（同地点随机挑一条）。
// 保持 stage.sides 里的地点顺序，保证同一次补刷的结果可复现。
func (s *Store) sideMissionCandidates(stage map[string]any) []map[string]any {
	byLoc := map[string][]map[string]any{}
	order := []string{}
	for _, v := range arr(stage["sides"]) {
		side := obj(v)
		loc := str(side["locationId"])
		if loc == "" || str(side["guid"]) == "" {
			continue
		}
		if _, ok := byLoc[loc]; !ok {
			order = append(order, loc)
		}
		byLoc[loc] = append(byLoc[loc], side)
	}
	out := make([]map[string]any, 0, len(order))
	for _, loc := range order {
		list := byLoc[loc]
		out = append(out, list[s.randN(len(list))])
	}
	return out
}

// processSideMissions 维护侧任务：到期清退、冷却后重生、以及**首次补足**。
//
// 原版 IslandConfig.SideMissionHordeSpawnCount=2，即岛上同时有 2 个侧任务；
// 早期实现只做了“到期/重生”，从没给新岛补过第一批，所以新存档里一个侧任务
// 都不会出现（客户端侧任务图标永远空白）。
func (s *Store) processSideMissions(configID string, def, stage, p map[string]any, now time.Time) {
	active := arr(p["sideMissions"])
	cooldowns := arr(p["sideCooldowns"])
	changed := false
	activeLocs := map[string]bool{}
	usedSlots := map[int]bool{}
	activeKept := []any{}
	for _, v := range active {
		e := obj(v)
		loc := str(e["locationId"])
		expiresAt := int64(num(e["expiresAt"]))
		if loc == "" {
			changed = true
			continue
		}
		if expiresAt <= 0 {
			expiresAt = now.Add(s.sideMissionDuration(def)).UnixMilli()
			e["spawnedAt"] = now.UnixMilli()
			e["expiresAt"] = expiresAt
			changed = true
		}
		if now.UnixMilli() >= expiresAt {
			cooldowns = append(cooldowns, map[string]any{
				"slot":        num(e["slot"]),
				"locationId":  loc,
				"missionGuid": str(e["missionGuid"]),
				"availableAt": now.Add(s.sideMissionRespawnDelay(def)).UnixMilli(),
			})
			changed = true
			continue
		}
		activeKept = append(activeKept, e)
		activeLocs[loc] = true
		usedSlots[num(e["slot"])] = true
	}
	active = activeKept

	cooldownsKept := []any{}
	for _, v := range cooldowns {
		e := obj(v)
		availableAt := int64(num(e["availableAt"]))
		loc := str(e["locationId"])
		if availableAt > now.UnixMilli() || loc == "" || activeLocs[loc] {
			cooldownsKept = append(cooldownsKept, e)
			continue
		}
		missionGuid := str(e["missionGuid"])
		side := sideConfigFor(stage, loc, missionGuid)
		if side == nil {
			// 阶段已经换掉、当前阶段没有这个地点的任务：保留冷却等下一阶段。
			cooldownsKept = append(cooldownsKept, e)
			continue
		}
		// 槽位优先回到地点下标：objectId 由 slot 拼成（side-i{slot}），
		// 换一个 slot 客户端就会把同一个侧任务当成新对象重建。
		slot := sideMissionSlot(def, loc)
		if slot < 0 || usedSlots[slot] {
			slot = num(e["slot"])
		}
		if slot < 0 || usedSlots[slot] {
			slot = nextFreeSlot(usedSlots)
		}
		active = append(active, s.sideMissionEntry(def, slot, side, now))
		activeLocs[loc] = true
		usedSlots[slot] = true
		changed = true
	}
	cooldowns = cooldownsKept

	// 首次补齐：当前阶段还有空地点时，刷到 IslandConfig.SideMissionHordeSpawnCount 为止。
	// 冷却中的地点不参与（刚打完/刚过期，24h 后才回来）。
	// 教程岛不补：它的尸群由 H01–H07 阶段机决定，多出来的侧任务会干扰教程脚本。
	if maxActive := sideMissionMax(def); configID != TutorialIsland && len(active) < maxActive {
		cooling := map[string]bool{}
		for _, v := range cooldowns {
			cooling[str(obj(v)["locationId"])] = true
		}
		for _, side := range s.sideMissionCandidates(stage) {
			if len(active) >= maxActive {
				break
			}
			loc := str(side["locationId"])
			if activeLocs[loc] || cooling[loc] {
				continue
			}
			slot := sideMissionSlot(def, loc)
			if slot < 0 || usedSlots[slot] {
				slot = nextFreeSlot(usedSlots)
			}
			active = append(active, s.sideMissionEntry(def, slot, side, now))
			activeLocs[loc] = true
			usedSlots[slot] = true
			changed = true
		}
	}

	if changed {
		p["sideMissions"] = active
		p["sideCooldowns"] = cooldowns
		s.saveIslandProgress(configID, p)
	}
}

// nextFreeSlot 返回最小的未占用槽位。
func nextFreeSlot(used map[int]bool) int {
	slot := 0
	for used[slot] {
		slot++
	}
	return slot
}

// campHordeMaximum 是 IslandConfig.CampHordeMaximumCount 的唯一取值入口：
// 取配置上限，缺省回落到 CampHordeSpawnCount，最后兜底 4。
func campHordeMaximum(def map[string]any) int {
	if def == nil {
		return 4
	}
	if v := num(def["campHordeMaximumCount"]); v > 0 {
		return v
	}
	if v := num(def["campHordeSpawnCount"]); v > 0 {
		return v
	}
	return 4
}

// raidHordeBounds 是非保护期允许的尸群数量区间：[maximum-2, maximum]，
// 也就是“数量合法性”的判定标准。
func raidHordeBounds(def map[string]any) (minimum, maximum int) {
	maximum = campHordeMaximum(def)
	minimum = maximum - 2
	if minimum < 1 {
		minimum = 1
	}
	return minimum, maximum
}

// campProtected 判断玩家营地是否仍在保护期内。
// 以 RaidProtectionInHours 为准：发行版该值为 0，任何历史时间戳都不算数
// （旧版本遗留值由 processRaidAttacks 清理）。
func (s *Store) campProtected(p map[string]any, now time.Time) bool {
	if s.campProtectionMs() <= 0 {
		return false
	}
	return int64(num(p["raidBlockedUntil"])) > now.UnixMilli()
}

// raidHordeCountStatus 按合法性规则给当前尸群数量分类：
// 保护期内必须恰好 1 股（loot，且不以玩家营地为目标）；
// 非保护期必须落在 [maximum-2, maximum]。
type raidHordeCountStatus int

const (
	raidCountLegal raidHordeCountStatus = iota
	raidCountTooFew
	raidCountTooMany
	raidCountProtectedIllegal
)

// raidHordeCountStatus 计算当前岛屿的尸群数量状态（供进岛检查与日志使用）。
func (s *Store) raidHordeCountStatus(def, p map[string]any, now time.Time) raidHordeCountStatus {
	list := raidHordes(p)
	if s.campProtected(p, now) {
		if len(list) != 1 {
			return raidCountProtectedIllegal
		}
		h := list[0]
		if h.Kind != "loot" {
			return raidCountProtectedIllegal
		}
		if h.targetsCamp(str(def["campLocation"])) {
			return raidCountProtectedIllegal
		}
		return raidCountLegal
	}
	minimum, maximum := raidHordeBounds(def)
	switch {
	case len(list) > maximum:
		return raidCountTooMany
	case len(list) < minimum:
		return raidCountTooFew
	}
	return raidCountLegal
}

// raidHordeMissingKind 报告非保护期下尸群种类是否缺位：合法组合要求
// loot 与 survivor 各至少 1 股（见 docs/架构与玩法/尸群刷新逻辑.md §7.4），全 loot 或
// 全 survivor 都算缺位。只用于非保护期；保护期“1 股 loot”由
// raidHordeCountStatus 单独判定，不在本函数职责内。
func (s *Store) raidHordeMissingKind(p map[string]any) bool {
	hasLoot, hasSurvivor := false, false
	for _, h := range raidHordes(p) {
		switch h.Kind {
		case "loot":
			hasLoot = true
		case "survivor":
			hasSurvivor = true
		}
	}
	return !hasLoot || !hasSurvivor
}

// processRaidArrivals 删除“抵达了无人营地”的尸群，
// 并把超过上限的移动中尸群裁掉（已抵达的战斗不动）。
func (s *Store) processRaidArrivals(configID string, def, p map[string]any, now time.Time) {
	list := raidHordes(p)
	friendLocs := s.friendCampLocations(p)
	out := make([]Horde, 0, len(list))
	changed := false
	for _, h := range list {
		if h.ArrivalAt <= 0 || now.UnixMilli() < h.ArrivalAt {
			out = append(out, h)
			continue
		}
		if h.TargetKind == "player" || friendLocs[h.Target] {
			// 好友营地是本地模拟对象，没有“玩家防守”这一环：尸群抵达后按同一个
			// 袭击窗口走完就当作好友自己处理掉。不清理的话它会永久占住一个位置，
			// 把上限吃满、后续尸群再也刷不出来（processRaidAttacks 只结算自己的营地）。
			if h.TargetKind != "player" && now.UnixMilli() >= h.ArrivalAt+s.campRaidWindowMs() {
				changed = true
				continue
			}
			out = append(out, h)
			// 抵达是有副作用的事件（客户端据此把尸群画成“正在攻打营地”）。
			// 时间戳用 arrivalAt，重复轮询靠 objectId 去重；归属按营地主人填，
			// 好友营地就不会被写成“攻打我的营地”。
			if owner := campOwner(p, def, h.Target, s.playerID()); owner != "" {
				if s.appendIslandEvent(p, map[string]any{
					"id": "evt-" + h.ID + "-raid", "type": eventStartRaiding,
					"timeStamp": h.ArrivalAt, "locationId": h.Target, "hordeId": h.ID,
					"mutationType": hordeMutationType(def, p, h), "playerProfileId": owner,
				}) {
					changed = true
				}
			}
			continue
		}
		changed = true // 到达的营地无人防守：丢弃这股尸群
	}
	maximum := campHordeMaximum(def)
	// 到达处理与超上限裁剪是本步骤唯一允许做的事；新尸群只在胜利补位
	// （maintainRaidHordes）或进岛检查（EnsureRaidHordeCount）时生成，
	// 普通轮询绝不刷怪。
	for len(out) > maximum {
		removed := false
		for i, h := range out {
			if now.UnixMilli() < h.ArrivalAt {
				out = append(out[:i], out[i+1:]...)
				removed = true
				changed = true
				break
			}
		}
		if !removed {
			break
		}
	}
	if changed || len(out) != len(list) {
		setRaidHordes(p, out)
		s.saveIslandProgress(configID, p)
	}
}

// campRaidWindowMs 返回尸群抵达玩家营地后的袭击窗口（毫秒）。
// 客户端按 arrivalAt + 窗口倒计时，归零即判定营地遭袭。
// 默认 48h，对应 HordeRaidInHours。
func (s *Store) campRaidWindowMs() int64 {
	h := s.config().RaidHours
	if h <= 0 {
		h = 48
	}
	return int64(h) * 3600000
}

// campProtectionMs 就是 RaidProtectionInHours：营地被袭击后的保护时长。
// 发行版资产把它序列化为 0，即原版不提供保护；只有数据文件缺少该键时，
// 才回落到 C# 字段默认值 12h。
func (s *Store) campProtectionMs() int64 {
	h := s.config().RaidProtectionHours
	if h <= 0 {
		return 0
	}
	return int64(h) * 3600000
}

// raidSurvivorLoss 是一次无人防守袭击造成的幸存者损失。
// 由 killSurvivorPerHordeLevel 表驱动（1~3 普通，4=Boss）；
// 发行版四项全为 1，本地按需求把 Boss 改为 2。
// 表缺失时退回“Boss 2、其余 1”的约定。
func (s *Store) raidSurvivorLoss(h Horde) int {
	level := h.HordeLevel
	if h.isBoss() {
		level = 4
	}
	if level < 1 {
		level = 1
	}
	if level > 4 {
		level = 4
	}
	return s.config().KillSurvivors(level)
}

// hordeSignature 用 id 串表示一组尸群，便于判断某次整理是否真的改写了列表。
func hordeSignature(list []Horde) string {
	var b strings.Builder
	for _, h := range list {
		b.WriteString(h.ID)
		b.WriteByte(',')
	}
	return b.String()
}

// missionTier 返回营地任务的难度档位（0 Easy、1 Normal、2 Hard、3 Boss），
// 未知任务返回 -1。
func missionTier(def map[string]any, missionID string) int {
	if missionID == "" || def == nil {
		return -1
	}
	for _, sv := range arr(def["stages"]) {
		for _, cv := range arr(obj(sv)["camps"]) {
			c := obj(cv)
			if str(c["guid"]) == missionID {
				return num(c["tier"])
			}
		}
	}
	return -1
}

// hordeMutationType 是原版客户端在尸群及其袭击事件上期望的 EMutationType：
// 0 Zombie、1 Mutated、2 Elite、3 Boss。
// 新尸群直接存该字段；旧存档按任务档位回退。
func hordeMutationType(def, p map[string]any, h Horde) int {
	if h.hasMutationType() && h.MutationType >= 0 && h.MutationType <= 3 {
		return h.MutationType
	}
	if t := missionTier(def, h.MissionConfigID); t >= 0 && t <= 3 {
		return t
	}
	if h.isBoss() {
		return 3
	}
	if h.Kind == "survivor" {
		return 2
	}
	return 0
}

// recordRaidEvent 记录原版服务端在营地被袭后下发的 PlayerCampRaidEvent。
// 客户端据此杀掉具名幸存者（SurvivorConfig.KillSurvivorIfNeeded）、
// 在事件栏展示袭击，并在营地播放火焰（GameEventsUI.ShowRaidFireAtCamp）。
//
// 同时补一条 type 17：客户端用它显示“幸存者 -N”，与 Raid 行互相印证。
// 两条都写进事件账本（events.go），去重与截断都由账本负责。
func (s *Store) recordRaidEvent(def, p map[string]any, h Horde, camp string, loss int, now time.Time) {
	// raidResults 为空时客户端会整条丢弃 PlayerCampRaidEvent（也就不会杀人/点火），
	// 但仍按原版行为保留这条记录：营地确实被袭了，只是没人可杀。
	results := []any{}
	if loss > 0 {
		results = append(results, map[string]any{"configId": SurvivorsGUID, "amount": loss})
	}
	s.appendIslandEvent(p, map[string]any{
		"id": "evt-" + h.ID + "-raid-result", "type": eventRaid,
		"timeStamp": now.UnixMilli(), "locationId": camp, "hordeId": h.ID,
		"mutationType": hordeMutationType(def, p, h), "raidResults": results,
		"playerProfileId": s.playerID(),
	})
	if loss > 0 {
		s.appendIslandEvent(p, map[string]any{
			"id": "evt-" + h.ID + "-survivors-loss", "type": eventSurvivorAmountChanged,
			"timeStamp": now.UnixMilli(), "locationId": camp,
			"amountChange": -loss, "playerProfileId": s.playerID(),
		})
	}
}

// raidMetalShare 是无人防守的袭击掠夺走的金属比例（按当前岛屿金属计）。
//
// 原版掠夺量的绝对值由服务端计算、资产里没有存，这里用固定比例近似，
// 再乘 raidFactors 的等级系数（发行版四档全 1.0）。
const raidMetalShare = 0.15

// raidMetalLoss 返回这次袭击掠夺的金属数量（不超过当前金属）。
func (s *Store) raidMetalLoss(p map[string]any, h Horde) int {
	metal := max(0, num(p["metal"]))
	if metal <= 0 {
		return 0
	}
	level := h.HordeLevel
	if h.isBoss() {
		level = 4
	}
	factor := s.config().RaidFactor(level)
	if factor <= 0 {
		return 0
	}
	lost := int(float64(metal) * raidMetalShare * factor)
	if lost > metal {
		lost = metal
	}
	return lost
}

// processRaidAttacks 结算已过袭击窗口的玩家营地袭击。
// 客户端按 arrivalAt + raidHours 倒计时；归零后尸群仍未被击败即判定遭袭：
// 扣幸存者（Boss 2、其余 1，下限 0）、删除该尸群、按配置开启保护期，
// 最后把尸群数量调整回合法状态。
func (s *Store) processRaidAttacks(configID string, def, p map[string]any, now time.Time) {
	if configID == TutorialIsland {
		return
	}
	// 结算前先记幸存者高水位：袭击会减员，而岛屿进度宝箱按“第一次达到门槛”发放，
	// 不能在减员后把已解锁的箱子重新锁上（campLevel 同样用这个值）。
	if bumpSurvivorsPeak(p) {
		s.saveIslandProgress(configID, p)
	}
	ownCamp := str(def["campLocation"])
	windowMs := s.campRaidWindowMs()
	nowMs := now.UnixMilli()
	list := raidHordes(p)
	kept := make([]Horde, 0, len(list))
	settled := 0
	for _, h := range list {
		// 只有停在玩家营地的尸群才能袭击它，且必须等满客户端倒计时的同一窗口
		// （arrivalAt + raidHours）。
		isPlayerRaid := h.targetsCamp(ownCamp)
		if h.ArrivalAt <= 0 || !isPlayerRaid || nowMs < h.ArrivalAt+windowMs {
			kept = append(kept, h)
			continue
		}
		loss := s.raidSurvivorLoss(h)
		before := num(p["survivors"])
		p["survivors"] = max(0, before-loss)
		// 记录“实际被杀的幸存者数”（营地可能已经空了），
		// 这样客户端只会杀它还记得名字的幸存者。
		killed := before - num(p["survivors"])
		// 库存与进度同减：营地头顶的“幸存者 M”读 Currency_Survivors 库存，
		// 只减进度会让它永远停在袭击前的人数（HUD 4/7 与营地 5 的来源）。
		s.addSurvivorStock(-killed)
		// 掠夺材料：按 raidFactors 缩放后从岛屿金属里扣。
		// 只写存档、不写 raidResults——客户端只把 Currency_Survivors 那一条
		// 当成“被杀的人”，混进金属会让它去杀一个不存在的幸存者。
		metalBefore := num(p["metal"])
		raided := s.raidMetalLoss(p, h)
		if raided > 0 {
			p["metal"] = max(0, metalBefore-raided)
		}
		settled++
		// 原版服务端通过 PlayerCampRaidEvent 上报袭击：客户端据此杀掉对应幸存者名字、
		// 在事件栏展示、并播放营地火焰。即使营地已经没有幸存者，也照样下发该事件。
		s.recordRaidEvent(def, p, h, ownCamp, killed, now)
		log.Printf("raid settled horde=%s target=%s boss=%v loss=%d survivors=%d->%d metal=%d->%d",
			h.ID, h.Target, h.isBoss(), loss, before, num(p["survivors"]), metalBefore, num(p["metal"]))
	}
	setRaidHordes(p, kept)

	protectionMs := s.campProtectionMs()
	clearedShield := false
	if protectionMs > 0 {
		if settled > 0 {
			// RaidProtectionInHours：配置值 > 0 时才开启保护窗口，
			// 同时启用“保护期：1 股”的数量裁剪。
			p["raidBlockedUntil"] = now.Add(time.Duration(protectionMs) * time.Millisecond).UnixMilli()
			log.Printf("camp protection until %s (islands=%s)",
				time.UnixMilli(int64(num(p["raidBlockedUntil"]))).UTC().Format(time.RFC3339), configID)
		}
	} else if _, ok := p["raidBlockedUntil"]; ok {
		// 发行版 RaidProtectionInHours = 0：永不发放护盾，
		// 因此把旧配置遗留的时间戳一并清掉。
		delete(p, "raidBlockedUntil")
		clearedShield = true
	}

	beforeCap := hordeSignature(kept)
	if s.campProtected(p, now) {
		// “保护期：1 股” —— 保护期内只保留 1 股 loot，
		// 且不允许任何尸群以玩家营地为目标。
		s.enforceProtectionCap(configID, def, p, now)
	}
	if settled > 0 || clearedShield || len(kept) != len(list) || hordeSignature(raidHordes(p)) != beforeCap {
		all := s.save("islands_progress.json")
		all[configID] = p
		_ = s.writeSave("islands_progress.json", all)
	}
}

// enforceProtectionCap 执行保护期约定：保护期内禁止任何尸群以玩家营地为目标，
// 全岛只保留恰好 1 股 loot 尸群（对应尸群引擎文档里的“保护期：1 股”）。
// 返回 true 表示尸群列表被改写。
func (s *Store) enforceProtectionCap(configID string, def, p map[string]any, now time.Time) bool {
	ownCamp := str(def["campLocation"])
	list := raidHordes(p)
	before := hordeSignature(list)
	var keep *Horde
	for i := range list {
		h := list[i]
		if h.Kind != "loot" {
			continue
		}
		if h.targetsCamp(ownCamp) {
			continue
		}
		keep = &list[i]
		break
	}
	out := make([]Horde, 0, 1)
	if keep != nil {
		out = append(out, *keep)
	} else if h, ok := s.newRaidHorde(configID, def, p, now, "loot", "", true); ok {
		// 没有可用的 loot 尸群：新建一股，且禁止它把玩家营地当目标。
		out = append(out, h)
	}
	setRaidHordes(p, out)
	return hordeSignature(out) != before
}

// maintainRaidHordes 只在打胜一场袭击后调用。
// 允许的组合：2 loot + 2 survivor、2 loot + 1 survivor、1 loot + 2 survivor；
// 不得超过上限，也不得低于合法下限（maximum-2）。
func (s *Store) maintainRaidHordes(configID string, def, p map[string]any, now time.Time, allowTopUp, blockPlayerCamp bool) {
	maximum := campHordeMaximum(def)
	list := raidHordes(p)
	// 执行硬上限时只删移动中的尸群；已抵达的战斗不能凭空消失。
	for len(list) > maximum {
		removed := false
		for i, h := range list {
			if now.UnixMilli() < h.ArrivalAt {
				list = append(list[:i], list[i+1:]...)
				removed = true
				break
			}
		}
		if !removed {
			break
		}
	}
	countKind := func(kind string) int {
		n := 0
		for _, h := range list {
			if h.Kind == kind {
				n++
			}
		}
		return n
	}
	trimKind := func(kind string, keep int) {
		for countKind(kind) > keep {
			removed := false
			for i, h := range list {
				if h.Kind == kind && now.UnixMilli() < h.ArrivalAt {
					list = append(list[:i], list[i+1:]...)
					removed = true
					break
				}
			}
			if !removed {
				break
			}
		}
	}
	trimKind("loot", 2)
	trimKind("survivor", 2)
	add := func(kind string) {
		if len(list) >= maximum {
			return
		}
		h, ok := s.newRaidHorde(configID, def, p, now, kind, "", blockPlayerCamp)
		if !ok {
			return
		}
		list = append(list, h)
		setRaidHordes(p, list)
	}
	type composition struct{ loot, survivor int }
	allowed := []composition{{2, 2}, {2, 1}, {1, 2}}
	loot, survivor := countKind("loot"), countKind("survivor")
	bestAdd := 1 << 30
	choices := []composition{}
	for _, c := range allowed {
		if c.loot < loot || c.survivor < survivor || c.loot+c.survivor > maximum {
			continue
		}
		adds := (c.loot - loot) + (c.survivor - survivor)
		if adds < bestAdd {
			bestAdd = adds
			choices = []composition{c}
		} else if adds == bestAdd {
			choices = append(choices, c)
		}
	}
	if len(choices) > 0 {
		target := choices[s.randN(len(choices))]
		for countKind("loot") < target.loot {
			before := len(list)
			add("loot")
			if len(list) == before {
				break
			}
		}
		for countKind("survivor") < target.survivor {
			before := len(list)
			add("survivor")
			if len(list) == before {
				break
			}
		}
		// 合法的 3 股组合（2+1 或 1+2）可以保持 3 股，也可以补成 2+2，
		// 两者各 50% 随机。
		loot, survivor = countKind("loot"), countKind("survivor")
		if allowTopUp && bestAdd == 0 && loot+survivor == 3 && maximum >= 4 && s.randN(2) == 0 {
			if loot < 2 {
				add("loot")
			} else if survivor < 2 {
				add("survivor")
			}
		}
	}
	// 兜底：若配置上限比最小合法组合还小，仍要保证数量落在
	// [maximum-2, maximum] 内。
	minimum, _ := raidHordeBounds(def)
	for len(list) < minimum {
		before := len(list)
		kind := "loot"
		if countKind("loot") >= countKind("survivor") {
			kind = "survivor"
		}
		add(kind)
		if len(list) == before {
			break
		}
	}
	setRaidHordes(p, list)
}

// EnsureRaidHordeCount 是进岛检查（/islands/my、/hasJoined、
// /updateMyIslandAndMyProfile）。它结算过期袭击、修复越界的尸群数量，
// 但数量合法时绝不新建，所以高频轮询不会刷出额外的怪。
func (s *Store) EnsureRaidHordeCount() {
	cfg := s.CurrentIsland()
	if cfg == TutorialIsland {
		return
	}
	def := obj(s.islandDefs()[cfg])
	if len(def) == 0 {
		return
	}
	now := s.now()
	p := s.loadIslandProgress(cfg)
	s.processRaidArrivals(cfg, def, p, now)
	s.processRaidAttacks(cfg, def, p, now)

	// processRaidAttacks 已经按保护期约定（“保护期：1 股”）整理过；
	// 非保护期则要求数量落在 [maximum-2, maximum]，且 loot 与 survivor
	// 各至少 1 股（不能全 loot / 全 survivor，见 docs/架构与玩法/尸群刷新逻辑.md §7.4）。
	if s.raidHordeCountStatus(def, p, now) == raidCountLegal && !s.raidHordeMissingKind(p) {
		return
	}
	// 没有营地任务的岛（Island_11 的两个变体只有侧任务与岛屿 Boss）永远补不出
	// 营地尸群，继续往下走只会每 32 秒打一条 "top-up skipped" 的日志。
	if len(arr(obj(arr(def["stages"])[0])["camps"])) == 0 {
		return
	}
	minimum, maximum := raidHordeBounds(def)
	protected := s.campProtected(p, now)
	log.Printf("raid horde composition illegal island=%s count=%d protected=%v legal=[%d,%d]",
		cfg, len(raidHordes(p)), protected, minimum, maximum)
	if protected {
		// 保护期的裁剪由 processRaidAttacks 在每次轮询时执行，
		// 这里不能再补员。
		return
	}
	s.maintainRaidHordes(cfg, def, p, now, false, false)
	if s.raidHordeCountStatus(def, p, now) != raidCountLegal {
		// 出生点/营地都被占满时宁可少一股，也不叠在一起。
		log.Printf("raid horde top-up skipped island=%s count=%d reason=no free spawn or target",
			cfg, len(raidHordes(p)))
	}
	s.saveIslandProgress(cfg, p)
}
