// 本文件是面板的"玩法参数"接口：读出一份可调项清单，按单项写回。
//
// 每次请求都重新读盘：参数文件可能被手改，面板显示的必须是磁盘上的真值。
// 11 张表解析约 20ms，配置页不是高频页面，这个代价换来"所见即所存"。
package panel

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"

	"di7d/server/internal/gamedata"
)

func (s *Server) handleConfigRead(w http.ResponseWriter, r *http.Request) {
	d, err := gamedata.LoadLoose(s.dataDir())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取数据表失败：%v", err)
		return
	}
	respondData(w, http.StatusOK, configView{Fields: d.ConfigFields(), Groups: configGroups})
}

// configView 是玩法参数页的 data 形状：字段清单 + 分组顺序。
type configView struct {
	Fields []gamedata.Field `json:"fields"`
	// Groups 是分组显示顺序，前端不必再从字段里自己推导。
	Groups []string `json:"groups"`
}

// configGroups 决定参数页的分组顺序。与 spec.go 里 Field.Group 的取值一致。
var configGroups = []string{"节奏", "尸群", "袭击与损失", "奖励与事件", "手提箱"}

type configPatch struct {
	ID    string `json:"id"`
	Value any    `json:"value"`
}

func (s *Server) handleConfigWrite(w http.ResponseWriter, r *http.Request) {
	var p configPatch
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON：%v", err)
		return
	}
	d, err := gamedata.LoadLoose(s.dataDir())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取数据表失败：%v", err)
		return
	}
	// 先备份再写：参数能改坏的东西比存档更广（岛屿、商店、箱子全在这几个文件里）。
	backup, err := s.backupFile(filepath.Join(s.dataDir(), gamedata.FileConfig))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "备份失败：%v", err)
		return
	}
	if err := d.SetConfigField(s.dataDir(), p.ID, p.Value); err != nil {
		var invalid *gamedata.ValidationError
		if errors.As(err, &invalid) {
			writeErr(w, http.StatusBadRequest, "%v", err)
			return
		}
		writeErr(w, http.StatusInternalServerError, "写入失败：%v", err)
		return
	}
	for _, f := range d.ConfigFields() {
		if f.ID == p.ID {
			// 参数写在进程内缓存里，必须重启服务端才被读取。
			respondWrite(w, writeResult{Changed: f, Backup: backup, Restart: true})
			return
		}
	}
	writeErr(w, http.StatusInternalServerError, "写入后找不到参数 %q", p.ID)
}
