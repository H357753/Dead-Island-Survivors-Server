// 营地尸群组成的只读合法性判定。
//
// 规则本身住在 horde.go（raidHordeCountStatus / raidHordeMissingKind /
// raidHordeBounds），这里只把它们拼成一份可外传的快照，供控制面板显示
// 「当前这几股尸群合不合法」。之所以单独暴露：面板的「移除」是一次只删
// 一条的操作，删完可能落在非法状态（低于下限、或只剩一种 kind），而合法
// 性判定原本只存在于服务端进岛检查内部，面板看不见也说不清。
//
// 本文件不写存档：调用方把自己读到的进度对象传进来即可。面板与服务端
// 共享同一份 islands_progress.json，各自「读-改-写」，在这里顺手落盘会
// 与服务端下一次轮询的写回竞争。
package game

// HordeLegalityIssue 是尸群组成非法的机器码，中文文案由面板翻译。
//
// 用码不用句子：判定属于玩法层（英文日志与结构化返回值），面向玩家的
// 措辞属于面板（见 docs/运维/控制面板.md §2.6）。
type HordeLegalityIssue string

const (
	// HordeLegal 表示当前组成符合规则。
	HordeLegal HordeLegalityIssue = ""
	// HordeTooFew 表示股数低于合法下限（maximum-2）。
	HordeTooFew HordeLegalityIssue = "too_few"
	// HordeTooMany 表示股数超过上限（maximum）。
	HordeTooMany HordeLegalityIssue = "too_many"
	// HordeMissingKind 表示数量合法但只有一种尸群（必须 loot 与 survivor 并存）。
	HordeMissingKind HordeLegalityIssue = "missing_kind"
	// HordeProtectedIllegal 表示保护期内不满足「恰好 1 股 loot 且不攻打自己营地」。
	HordeProtectedIllegal HordeLegalityIssue = "protected_illegal"
)

// RaidHordeLegality 是某座岛营地尸群组成的合法性快照。
type RaidHordeLegality struct {
	// Applicable 为 false 表示这座岛不走营地尸群规则（教程岛）：
	// 它的尸群由任务链硬编码推进，套用数量区间只会误导。
	Applicable bool
	Count      int
	Loot       int
	Survivor   int
	// Minimum / Maximum 是当前配置下的合法股数区间。
	Minimum   int
	Maximum   int
	Protected bool
	Legal     bool
	Issue     HordeLegalityIssue
	// MissingKinds 是缺位的 kind（Issue 为 HordeMissingKind 时非空）。
	MissingKinds []string
}

// RaidHordeLegality 判定某座岛当前尸群组成是否合法。
//
// p 必须是调用方自己读到的岛屿进度对象；传 nil 等价于「一股都没有」。
// 判定口径与 EnsureRaidHordeCount 完全一致，两处不可能给出不同结论。
func (s *Store) RaidHordeLegality(configID string, p map[string]any) RaidHordeLegality {
	def := obj(s.islandDefs()[configID])
	out := RaidHordeLegality{Applicable: true}
	out.Minimum, out.Maximum = raidHordeBounds(def)
	if p == nil {
		p = map[string]any{}
	}
	list := raidHordes(p)
	out.Count = len(list)
	for _, h := range list {
		switch h.Kind {
		case "loot":
			out.Loot++
		case "survivor":
			out.Survivor++
		}
	}
	if configID == TutorialIsland {
		// 教程岛的尸群由 tutorialHordeStage 按任务推进，EnsureRaidHordeCount
		// 本身也会跳过它，这里如实标记「不适用」而不是判成非法。
		out.Applicable = false
		out.Legal = true
		return out
	}
	now := s.now()
	out.Protected = s.campProtected(p, now)

	if out.Protected {
		// 保护期只认「恰好 1 股 loot 且不攻打自己营地」，kind 缺位不作为
		// 单独原因——那本来就是保护期约定的一部分。
		if s.raidHordeCountStatus(def, p, now) != raidCountLegal {
			out.Issue = HordeProtectedIllegal
		} else {
			out.Legal = true
		}
		return out
	}

	switch s.raidHordeCountStatus(def, p, now) {
	case raidCountTooFew:
		out.Issue = HordeTooFew
	case raidCountTooMany:
		out.Issue = HordeTooMany
	}
	if out.Issue != HordeLegal {
		return out
	}
	if out.Loot == 0 {
		out.MissingKinds = append(out.MissingKinds, "loot")
	}
	if out.Survivor == 0 {
		out.MissingKinds = append(out.MissingKinds, "survivor")
	}
	if len(out.MissingKinds) > 0 {
		out.Issue = HordeMissingKind
		return out
	}
	out.Legal = true
	return out
}

// raidHordeLegalityRules 是规则说明的唯一出处，面板文案引用这里的口径。
//
// 保留为常量而非注释：面板要在界面上解释「为什么不合法」，措辞必须与
// 判定同源，否则改规则时界面还在说旧话。
const (
	RaidHordeRuleCount      = "股数必须落在 [上限-2, 上限]"
	RaidHordeRuleKind       = "战利品尸群与幸存者尸群必须各至少 1 股"
	RaidHordeRuleProtection = "保护期内只允许 1 股不攻打自己营地的战利品尸群"
)
