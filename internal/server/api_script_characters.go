package server

// api_script_characters.go 角色概览接口(二开新增)。
//
// 设计动机(YG 2026-12-05): 「角色」页要一次看到全部账号的实时状态 --
//   在线、心跳新鲜度、场景、世界坐标、朝向、移动模式、速度、体力、战斗、界面。
//   单账号详情用 /api/script/player_state, 多账号列表用这里, 前端一次请求拿全,
//   脚本也只需轮询一个接口就能知道「谁在线、在哪、在干什么」。
//
// 数据全部复用已有内存快照(lastPos/lastStamina/lastBattle/opSeen),
// 不新增采集链路、不新造协议字段。只读、无副作用、字段只增不改。

import (
	"net/http"
	"sort"
)

// characterRow 是一个账号的实时角色状态:player_state 的全部字段 +
// 账号展示信息 + 「是否真的抓到过数据」。
//
// 嵌入 scriptPlayerState 而不是重抄一遍字段: 两边同源,
// 分头维护必然漂移。
type characterRow struct {
	Account  string `json:"account"`
	Name     string `json:"name,omitempty"`
	PetCount int    `json:"petCount,omitempty"`
	// hasData 由内嵌的 scriptPlayerState 提供(见 playerStateFor),
	// 不在这里重复声明: 同名字段会互相遮蔽, 留一份才不会有第二个真相。

	scriptPlayerState
}

// handleScriptCharacters 返回全部已知账号的实时角色状态数组。
//
//	GET /api/script/characters
//
// 账号来源 = /api/accounts(库内账号, 按最近活跃排序) ∪ 内存快照里出现过的账号。
// 后者覆盖「刚登录、还没写库」的短暂窗口, 保证列表不会漏掉正在玩的账号。
func (s *Server) handleScriptCharacters(w http.ResponseWriter, r *http.Request) {
	accs, err := s.store.ListAccounts()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]characterRow, 0, len(accs)+2)
	seen := make(map[string]bool, len(accs))
	for _, a := range accs {
		if a.Account == "" {
			continue
		}
		seen[a.Account] = true
		out = append(out, s.newCharacterRow(a.Account, a.Name, a.PetCount))
	}

	// 快照里有、库里还没有的账号(刚登录尚未落库)补在后面, 按账号名排序保证顺序稳定。
	s.posMu.Lock()
	extra := make([]string, 0, len(s.lastPos))
	for acc := range s.lastPos {
		if acc != "" && !seen[acc] {
			extra = append(extra, acc)
		}
	}
	s.posMu.Unlock()
	sort.Strings(extra)
	for _, acc := range extra {
		out = append(out, s.newCharacterRow(acc, "", 0))
	}
	writeJSON(w, out)
}

// newCharacterRow 组装一行角色状态。
func (s *Server) newCharacterRow(acc, name string, petCount int) characterRow {
	st, _ := s.playerStateFor(acc, 0, 0)
	return characterRow{
		Account: acc, Name: name, PetCount: petCount,
		scriptPlayerState: st,
	}
}
