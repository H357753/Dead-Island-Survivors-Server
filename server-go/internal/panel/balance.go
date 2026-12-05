// 本文件是面板的「平衡调整」页：岛屿起始钢材（startMetal）、升级花费（upgrade_costs）
// 与宝箱档位（box_data）。
//
// startMetal 服务端已读取（首次进岛发放，见 internal/game/island.go）；
// upgrade_costs 改完需重启服务端 + 重新打包客户端资产（gamedata/build/gamedesign）
// 并推送到设备才双端生效——后者统一走 POST /api/gamedata/sync。
//
// box_data 只服务端读取（客户端开箱界面自算展示值），改完同样只需重启服务端；
// 它在 gamedata_sync.go 的受管表里登记为「仅服务端」，因此不进客户端资产。
package panel

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"di7d/server/internal/game"
	"di7d/server/internal/gamedata"
)

// balanceIsland 是平衡页里的岛屿起始钢材。
type balanceIsland struct {
	ConfigID   string `json:"configId"`
	Name       string `json:"name"`
	Index      int    `json:"index"`
	StartMetal int    `json:"startMetal"`
	Tutorial   bool   `json:"tutorial"`
}

// balanceLevel 是升级花费里的一级。
type balanceLevel struct {
	Cards int `json:"cards"`
	Coins int `json:"coins"`
}

// balanceUpgrade 是升级花费里的一件物品。
type balanceUpgrade struct {
	GUID string `json:"guid"`
	Name string `json:"name"`
	// Zh 是物品目录里的中文名；查不到时为空，前端回落到 Name。
	Zh     string         `json:"zh"`
	Rarity int            `json:"rarity"`
	Type   int            `json:"type"`
	Levels []balanceLevel `json:"levels"`
}

// ---- 宝箱档位 ----
//
// box_data.json 的 levels 下标就是岛序（教程岛 0 … Island_12），服务端按当前岛
// 索引取档（gamedata.Box.LevelFor），所以界面是一张「箱子 × 岛」的二维表，
// 一格就是一档的产出。单档箱子（levels 只有 1 项）所有岛共用同一份。

// balanceBoxLevel 是宝箱某一档的产出。
type balanceBoxLevel struct {
	TotalCards int                  `json:"totalCards"`
	PriceGems  int                  `json:"priceGems"`
	Rarities   []balanceBoxRarity   `json:"rarities"`
	Resources  []balanceBoxResource `json:"resources"`
}

// balanceBoxRarity 是某一档里按稀有度抽卡的规则：Pct 是该稀有度每张卡被抽到的比例。
type balanceBoxRarity struct {
	Rarity int     `json:"rarity"`
	Pct    float64 `json:"pct"`
	Min    int     `json:"min"`
	Max    int     `json:"max"`
}

// balanceBoxResource 是宝箱里的资源产出（金币/钢材/宝石）。
type balanceBoxResource struct {
	Item string `json:"item"`
	Zh   string `json:"zh"`
	Min  int    `json:"min"`
	Max  int    `json:"max"`
}

// balanceBox 是平衡页里的一个箱子。Group 按配置名前缀归类，Noise 是测试/占位条目。
type balanceBox struct {
	GUID     string            `json:"guid"`
	Name     string            `json:"name"`
	Zh       string            `json:"zh"`
	Group    string            `json:"group"`
	Noise    bool              `json:"noise"`
	OpenType int               `json:"openType"`
	Hours    float64           `json:"hoursToOpen"`
	Slots    int               `json:"slots"`
	Levels   []balanceBoxLevel `json:"levels"`
}

// boxGroup 把箱子配置名前缀翻成界面分组。
//
// 分组只决定显示顺序与折叠，不参与业务判断：新箱子命中不了任何前缀时归到
// 「其他箱」，不会因为不认识而消失。测试/占位箱子单独成组，界面上默认收起。
func boxGroup(name string) string {
	if boxNoise(name) {
		return "测试/占位"
	}
	switch {
	case strings.HasPrefix(name, "GachaBox_BoxCycle_"):
		return "循环箱"
	case strings.HasPrefix(name, "GachaBox_Shop_"):
		return "商店箱"
	case strings.HasPrefix(name, "GachaBox_GameEntry_"):
		return "教程箱"
	case strings.Contains(name, "Bundle"):
		return "礼包箱"
	case strings.HasPrefix(name, "GachaBox_Special_"):
		return "特殊箱"
	}
	return "其他箱"
}

// boxGroupRank 是分组的固定顺序：按中文字典序排会让「其他箱」跑到最前面，
// 而这一页最常改的是循环箱（尸群/任务发放），其次才是商店。
func boxGroupRank(group string) int {
	switch group {
	case "循环箱":
		return 0
	case "商店箱":
		return 1
	case "教程箱":
		return 2
	case "礼包箱":
		return 3
	case "其他箱":
		return 4
	case "特殊箱":
		return 5
	case "测试/占位":
		return 6
	}
	return 7
}

// boxNoise 判定测试/占位箱子：它们没有真实发放入口，铺进矩阵只会干扰查找。
func boxNoise(name string) bool {
	return strings.Contains(name, "_Test_") || strings.Contains(name, "Dummy") ||
		strings.Contains(name, "NotInUse")
}

func (s *Server) handleBalanceRead(w http.ResponseWriter, r *http.Request) {
	d, err := gamedata.LoadLoose(s.dataDir())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取数据表失败：%v", err)
		return
	}
	islands := make([]balanceIsland, 0, len(d.Islands))
	for _, id := range d.SortedIslandIDs() {
		is := d.Islands[id]
		islands = append(islands, balanceIsland{
			ConfigID:   id,
			Name:       s.islandName(is.Index, is.Name),
			Index:      is.Index,
			StartMetal: is.StartMetal,
			Tutorial:   id == game.TutorialIsland,
		})
	}
	upgrades := make([]balanceUpgrade, 0)
	if d.Upgrades != nil {
		upgrades = make([]balanceUpgrade, 0, len(d.Upgrades.Items))
		for guid, it := range d.Upgrades.Items {
			if it == nil {
				continue
			}
			lv := make([]balanceLevel, 0, len(it.Levels))
			for _, l := range it.Levels {
				lv = append(lv, balanceLevel{Cards: l.Cards, Coins: l.Coins})
			}
			upgrades = append(upgrades, balanceUpgrade{
				GUID: guid, Name: it.Name, Zh: s.itemName(guid, ""),
				Rarity: it.Rarity, Type: it.Type, Levels: lv,
			})
		}
	}
	respondData(w, http.StatusOK, balanceView{
		Islands:    islands,
		Upgrades:   upgrades,
		Boxes:      s.balanceBoxes(d),
		StartMetal: true, // 服务端已读 startMetal（首次进岛发放）
	})
}

// balanceView 是平衡页的 data 形状。
type balanceView struct {
	Islands    any  `json:"islands"`
	Upgrades   any  `json:"upgrades"`
	Boxes      any  `json:"boxes"`
	StartMetal bool `json:"startMetalActive"`
}

// balanceBoxes 把 box_data 的箱子拍平成界面要的矩阵行。
//
// 顺序由服务端定死（分组 + 配置名）：前端按分组折叠渲染，每次刷新顺序都变会
// 让人找不到刚改过的箱子。资源的中文名走物品目录，查不到就留空让前端回落配置名。
func (s *Server) balanceBoxes(d *gamedata.Data) []balanceBox {
	out := make([]balanceBox, 0)
	if d.Boxes == nil {
		return out
	}
	out = make([]balanceBox, 0, len(d.Boxes.Boxes))
	for guid, b := range d.Boxes.Boxes {
		if b == nil {
			continue
		}
		levels := make([]balanceBoxLevel, 0, len(b.Levels))
		for _, l := range b.Levels {
			rarities := make([]balanceBoxRarity, 0, len(l.Rarities))
			for _, r := range l.Rarities {
				rarities = append(rarities, balanceBoxRarity{Rarity: r.Rarity, Pct: r.Pct, Min: r.Min, Max: r.Max})
			}
			// 不给前端 guid：写回靠档内下标定位，多传一个 guid 只会诱使前端去拼路径。
			resources := make([]balanceBoxResource, 0, len(l.Resources))
			for _, r := range l.Resources {
				resources = append(resources, balanceBoxResource{
					Item: r.Item, Zh: s.itemName(r.GUID, ""), Min: r.Min, Max: r.Max,
				})
			}
			levels = append(levels, balanceBoxLevel{
				TotalCards: l.TotalCards, PriceGems: l.PriceGems,
				Rarities: rarities, Resources: resources,
			})
		}
		out = append(out, balanceBox{
			GUID: guid, Name: b.Name, Zh: s.itemName(guid, ""),
			Group: boxGroup(b.Name), Noise: boxNoise(b.Name),
			OpenType: b.OpenType, Hours: b.HoursToOpen, Slots: b.Slots,
			Levels: levels,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := boxGroupRank(out[i].Group), boxGroupRank(out[j].Group)
		if ri != rj {
			return ri < rj
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// balancePatch 是平衡页的写入请求。startMetal 用 configId+value；
// upgrade 用 guid+level+coins/cards；upgradeBulk 用 cells 一次改多格
// （批量调整用，避免逐格一次 HTTP）；boxCellBulk 用 boxCells 改宝箱数字。
type balancePatch struct {
	Kind     string           `json:"kind"` // "startMetal" | "upgrade" | "upgradeBulk" | "boxCellBulk"
	ConfigID string           `json:"configId"`
	GUID     string           `json:"guid"`
	Level    int              `json:"level"`
	Coins    *int             `json:"coins"`
	Cards    *int             `json:"cards"`
	Value    *int             `json:"value"`
	Cells    []balanceCell    `json:"cells"`
	BoxCells []balanceBoxCell `json:"boxCells"`
}

// balanceBoxCell 是宝箱里的一个数字。
//
// Field 用点分下标描述落点（totalCards / priceGems / rarities.2.max /
// resources.0.min），而不是让前端拼 JSON 路径：路径必须停在这张表的已知形状里，
// 一个手滑的 field 不能写到 boxes 以外的节点。
// Value 用 float64 是因为 JSON 没有整数类型：整数格由 float64 收成 int，
// 概率格（pct）原样写回。
type balanceBoxCell struct {
	GUID  string  `json:"guid"`
	Level int     `json:"level"`
	Field string  `json:"field"`
	Value float64 `json:"value"`
}

// balanceCell 是批量写入的一格升级花费。
//
// Coins 与 Cards 都可空：页面上的金币与卡数是两个独立维度，
// 只传一个就只改那一个，传 0 才表示写成 0。
type balanceCell struct {
	GUID  string `json:"guid"`
	Level int    `json:"level"`
	Coins *int   `json:"coins"`
	Cards *int   `json:"cards"`
}

// maxBulkCells 是一次批量写入的上限。71 件物品 × 11 级也只有 700 多格，
// 这里只用来挡住失控请求，不参与业务判断。
const maxBulkCells = 5000

func (s *Server) handleBalanceWrite(w http.ResponseWriter, r *http.Request) {
	var p balancePatch
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}
	if p.Kind == "upgradeBulk" {
		s.writeUpgradeBulk(w, p)
		return
	}
	if p.Kind == "boxCellBulk" {
		s.writeBoxCells(w, p)
		return
	}
	var file, backup string
	var path []string
	switch p.Kind {
	case "startMetal":
		if p.ConfigID == "" || p.Value == nil || *p.Value < 0 {
			writeErr(w, http.StatusBadRequest, "startMetal 需要 configId 与 value（>=0）")
			return
		}
		file = gamedata.FileIslands
		path = []string{p.ConfigID, "startMetal"}
	case "upgrade":
		if p.GUID == "" || (p.Coins == nil && p.Cards == nil) {
			writeErr(w, http.StatusBadRequest, "upgrade 需要 guid 与 coins/cards")
			return
		}
		file = gamedata.FileUpgrades
		path = []string{"items", p.GUID, "levels", strconv.Itoa(p.Level)}
		if p.Coins != nil {
			path = append(path, "coins")
		} else {
			path = append(path, "cards")
		}
	default:
		writeErr(w, http.StatusBadRequest, "未知 kind：%q", p.Kind)
		return
	}

	full := filepath.Join(s.dataDir(), file)
	backup, _ = s.backupFile(full)
	value := any(p.Value)
	if p.Coins != nil {
		value = *p.Coins
	} else if p.Cards != nil {
		value = *p.Cards
	}
	if err := gamedata.Update(s.dataDir(), file, path, value); err != nil {
		writeErr(w, http.StatusInternalServerError, "写入失败：%v", err)
		return
	}
	// 升级花费与起始钢材都是服务端启动时加载的表，改完要重启才生效。
	respondWrite(w, writeResult{
		Changed: map[string]any{"kind": p.Kind, "path": path, "value": value},
		Backup:  backup,
		Restart: true,
	})
}

// writeUpgradeBulk 一次改多格升级花费。
//
// 走 gamedata.UpdateMany 而不是循环 Update：后者会把整份 upgrade_costs.json
// 重编码 N 遍，既慢又会把键序重排的 diff 放大 N 倍。
// 路径不存在（guid 拼错或 level 越界）按请求问题回 400，不当成写盘失败。
func (s *Server) writeUpgradeBulk(w http.ResponseWriter, p balancePatch) {
	if len(p.Cells) == 0 {
		writeErr(w, http.StatusBadRequest, "upgradeBulk 需要至少一格")
		return
	}
	if len(p.Cells) > maxBulkCells {
		writeErr(w, http.StatusBadRequest, "一次最多写 %d 格，收到 %d 格", maxBulkCells, len(p.Cells))
		return
	}
	edits := make([]gamedata.Edit, 0, len(p.Cells))
	for i, c := range p.Cells {
		if c.GUID == "" {
			writeErr(w, http.StatusBadRequest, "第 %d 格缺少 guid", i+1)
			return
		}
		if c.Level < 0 {
			writeErr(w, http.StatusBadRequest, "第 %d 格的 level 需要 >= 0", i+1)
			return
		}
		if c.Coins == nil && c.Cards == nil {
			writeErr(w, http.StatusBadRequest, "第 %d 格要至少给出 coins 或 cards", i+1)
			return
		}
		base := []string{"items", c.GUID, "levels", strconv.Itoa(c.Level)}
		if c.Coins != nil {
			if *c.Coins < 0 {
				writeErr(w, http.StatusBadRequest, "第 %d 格的 coins 需要 >= 0", i+1)
				return
			}
			edits = append(edits, gamedata.Edit{Path: append(append([]string{}, base...), "coins"), Value: *c.Coins})
		}
		if c.Cards != nil {
			if *c.Cards < 0 {
				writeErr(w, http.StatusBadRequest, "第 %d 格的 cards 需要 >= 0", i+1)
				return
			}
			edits = append(edits, gamedata.Edit{Path: append(append([]string{}, base...), "cards"), Value: *c.Cards})
		}
	}
	backup, _ := s.backupFile(filepath.Join(s.dataDir(), gamedata.FileUpgrades))
	if err := gamedata.UpdateMany(s.dataDir(), gamedata.FileUpgrades, edits); err != nil {
		writeErr(w, http.StatusBadRequest, "批量写入失败：%v", err)
		return
	}
	respondWrite(w, writeResult{
		Changed: map[string]any{"kind": "upgradeBulk", "updated": len(edits)},
		Backup:  backup,
		Restart: true,
	})
}

// boxIndexedFieldRe 匹配 rarities.<i>.pct 与 resources.<i>.min|max。
var boxIndexedFieldRe = regexp.MustCompile(`^(rarities|resources)\.(\d+)\.(min|max|pct)$`)

// writeBoxCells 一次写多个宝箱数字。
//
// 与升级花费同样走 UpdateMany：box_data.json 是 200KB 的表，38 箱 × 13 档，
// 逐格 Update 会把整份文件重编码几十遍，又会把键序重排的 diff 放大几十倍。
// 任何一格不合法就整体拒绝：写了一半的矩阵比没写更难核对。
func (s *Server) writeBoxCells(w http.ResponseWriter, p balancePatch) {
	if len(p.BoxCells) == 0 {
		writeErr(w, http.StatusBadRequest, "boxCellBulk 需要至少一格")
		return
	}
	if len(p.BoxCells) > maxBulkCells {
		writeErr(w, http.StatusBadRequest, "一次最多写 %d 格，收到 %d 格", maxBulkCells, len(p.BoxCells))
		return
	}
	edits := make([]gamedata.Edit, 0, len(p.BoxCells))
	for i, c := range p.BoxCells {
		if strings.TrimSpace(c.GUID) == "" {
			writeErr(w, http.StatusBadRequest, "第 %d 格缺少 guid", i+1)
			return
		}
		path, value, err := boxCellTarget(c)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "第 %d 格（%s 第 %d 档）：%v", i+1, c.GUID, c.Level, err)
			return
		}
		edits = append(edits, gamedata.Edit{Path: path, Value: value})
	}
	backup, _ := s.backupFile(filepath.Join(s.dataDir(), gamedata.FileBoxes))
	if err := gamedata.UpdateMany(s.dataDir(), gamedata.FileBoxes, edits); err != nil {
		// 档位或下标越界在 UpdateMany 里表现为「键不存在」，属于请求问题不是磁盘问题。
		writeErr(w, http.StatusBadRequest, "批量写入失败：%v", err)
		return
	}
	respondWrite(w, writeResult{
		Changed: map[string]any{"kind": "boxCellBulk", "updated": len(edits)},
		Backup:  backup,
		Restart: true,
	})
}

// boxCellTarget 把「箱子 + 档位 + 字段」翻译成 JSON 路径与可写入的值。
func boxCellTarget(c balanceBoxCell) ([]string, any, error) {
	if c.Level < 0 {
		return nil, nil, fmt.Errorf("档位需要 >= 0")
	}
	base := []string{"boxes", c.GUID, "levels", strconv.Itoa(c.Level)}
	field := strings.TrimSpace(c.Field)
	if field == "totalCards" || field == "priceGems" {
		n, err := wholeNumber(c.Value)
		if err != nil {
			return nil, nil, err
		}
		return append(base, field), n, nil
	}
	m := boxIndexedFieldRe.FindStringSubmatch(field)
	if m == nil {
		return nil, nil, fmt.Errorf("不认识的字段：%q", field)
	}
	group, index, leaf := m[1], m[2], m[3]
	if group == "resources" && leaf == "pct" {
		return nil, nil, fmt.Errorf("resources 没有 pct：%q", field)
	}
	if leaf == "pct" {
		// 概率是「每张卡被抽到的比例」，不是百分比；写成 5 会被当成 500%。
		if c.Value < 0 || c.Value > 1 {
			return nil, nil, fmt.Errorf("概率要填 0~1 的比例（0.03 表示 3%%），收到 %v", c.Value)
		}
		return append(base, group, index, leaf), c.Value, nil
	}
	n, err := wholeNumber(c.Value)
	if err != nil {
		return nil, nil, err
	}
	return append(base, group, index, leaf), n, nil
}

// wholeNumber 把前端传来的浮点收成非负整数。
//
// JSON 没有整数类型，100 传到后端也是 100.0；这里只放过整值，
// 挡住「8.5 张卡」这种写进去之后游戏读不懂的数。
func wholeNumber(v float64) (int, error) {
	if math.IsNaN(v) || v < 0 || v != math.Trunc(v) || v > math.MaxInt32 {
		return 0, fmt.Errorf("需要非负整数，收到 %v", v)
	}
	return int(v), nil
}

// pyCmd 组装跑 patch 脚本的命令：优先用项目内的持久 venv（.tools/pyenv），
// 避免每次 uv run 都触发 uv cache 初始化（面板进程里 AppData 的 uv cache 偶尔被拒）；
// venv 不存在时回落到 uv run --offline（首次部署的兜底）。
func (s *Server) pyCmd(script string) *exec.Cmd {
	py := filepath.Join(s.Root, ".tools", "pyenv", "Scripts", "python.exe")
	if _, err := os.Stat(py); err == nil {
		return exec.Command(py, script)
	}
	return exec.Command("uv", "run", "--offline", "--with", "UnityPy", "python", script)
}

// adbPath 返回随仓库的 adb 路径（tools/platform-tools/adb.exe）。
func (s *Server) adbPath() string {
	return filepath.Join(s.Root, "tools", "platform-tools", "adb.exe")
}

// adbPushGamedata 把外置 gamedata 推到设备的私有目录。设备未连接时 adb 会报错，
// 这里原样返回，让用户在界面上看到原因。
func (s *Server) adbPushGamedata() error {
	adb := s.adbPath()
	if _, err := os.Stat(adb); err != nil {
		return fmt.Errorf("找不到 adb：%s", adb)
	}
	src := filepath.Join(s.Root, "gamedata", "build", "gamedesign")
	dst := "/sdcard/Android/data/com.dsfishlabs.disurvivors/files/gamedata/gamedesign"
	out, err := exec.Command(adb, "push", src, dst).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v：%s", err, out)
	}
	return nil
}

// adbForceStopClient 冷启动客户端（强制停止，下次打开时重新读资产）。
func (s *Server) adbForceStopClient() error {
	out, err := exec.Command(s.adbPath(), "shell", "am", "force-stop",
		"com.dsfishlabs.disurvivors").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v：%s", err, out)
	}
	return nil
}
