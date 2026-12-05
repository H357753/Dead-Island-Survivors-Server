package gamedata

// IslandRoads 是一座岛的路网：命名地点 + 道路连接。
//
// 尸群的行军段数由 roadPath 决定（Spawn → Target 的最短路径），
// 所以 roads 一旦缺失，尸群会退化成"直接飞到营地"。
type IslandRoads struct {
	Asset     string              `json:"asset"`
	Locations map[string]Location `json:"locations"`
	Roads     []Road              `json:"roads"`
}

type Location struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Z    float64 `json:"z"`
	Type int     `json:"type"`
	Name string  `json:"name"`
}

type Road struct {
	A   string  `json:"a"`
	B   string  `json:"b"`
	Len float64 `json:"len"`
}

// Neighbors 返回与 loc 直接相连的地点。
func (r *IslandRoads) Neighbors(loc string) []string {
	out := make([]string, 0, 4)
	for _, road := range r.Roads {
		switch loc {
		case road.A:
			out = append(out, road.B)
		case road.B:
			out = append(out, road.A)
		}
	}
	return out
}
