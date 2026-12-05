// 本文件是「箱子在哪些岛启用」的读取侧，属玩法层。
//
// 为什么玩法层要读它：尸群奖励里「一个箱子必得、多个箱子按概率抽一个」这条规则
// 在**生成奖励时**执行（奖励一旦生成就锁定进存档）。抽取前必须先剔除本岛禁用的箱子，
// 否则面板上关掉的箱子仍然会被抽中。
//
// 数据由面板写（internal/panel/box_islands.go），格式：
//
//	{"disabled": {"<箱子guid>": [<岛序>, ...]}}
//
// 文件缺失 / 损坏 = 全部启用：这是「默认不干预」的口径，也让老部署零迁移。
package game

import "di7d/server/internal/jsonfile"

// boxIslandEnabledFile 是覆盖层文件名，与面板侧共用同一个名字。
const boxIslandEnabledFile = "box_island_enabled.json"

// boxDisabledIndex 读一次禁用表并缓存到这次调用结束。
//
// 不做跨请求缓存：面板改完开关后服务端要重启才生效（数据表都是进程内缓存），
// 每次读一个小文件的开销远小于一次误判——抽到禁用箱子是玩家能看见的错误。
// 真实开销：hordes 生成是低频路径（一个任务一次），文件几十字节。
type boxDisabledIndex map[string]map[int]bool

// loadBoxDisabled 读 server/box_island_enabled.json。
func (s *Store) loadBoxDisabled() boxDisabledIndex {
	out := boxDisabledIndex{}
	raw := jsonfile.ReadMap(s.DataDir + "/" + boxIslandEnabledFile)
	for guid, v := range obj(raw["disabled"]) {
		set := map[int]bool{}
		for _, idx := range arr(v) {
			// 只收 0~99 的整数岛序：坏掉的越界值直接丢弃，不带进判定。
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

// boxEnabledAt 判断箱子在某座岛是否启用。未登记即启用。
//
// 每次调用都重读文件：见 loadBoxDisabled 的说明。调用点在
// missionRewardsFrom 里，一个任务一次，不会成为热点。
func (s *Store) boxEnabledAt(guid string, islandIndex int) bool {
	set := s.loadBoxDisabled()[guid]
	if set == nil {
		return true
	}
	return !set[islandIndex]
}
