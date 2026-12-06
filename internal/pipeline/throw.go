package pipeline

// 投掷(丢球)统计的采集(二开新增)。
//
// 每收到一发 0x0200 BEGIN_THROW_REQ 就落一行 throw_log；
// 紧接着的 0x0201 BEGIN_THROW_RSP 带 ret_code，按 throw_id 回填。
//
// 实测(2026-12-06, Pal 骑乘静止连丢 51 发):
//   throw_id 从 544 单调递增、连续无缺号 = 每发都成功
//   item_conf_id 恒为 100274(调温球)
//   没实际捕获时不会出现 0x0206 PROCESS_THROW_REQ

import (
	"log"
	"time"

	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
	"github.com/whoisnian/rocom-parse/capture"
)

// handleThrow 处理投掷相关 opcode。返回 true 表示已消费该消息。
func (p *Pipeline) handleThrow(m capture.Message, acc string) bool {
	switch m.Opcode {
	case scene.OpBeginThrowReq:
		req, ok := scene.ParseBeginThrowReq(m.AppBody)
		if !ok {
			return true // 解析不出 item_conf_id 就忽略，不污染统计
		}
		name := ""
		info, found := p.db.BagItem(uint32(req.ItemConfID))
		if found {
			name = info.Name
		}
		sc := p.st.For(acc)
		rec := &store.ThrowLog{
			Account: acc, ThrowID: req.ThrowID, ItemConfID: req.ItemConfID,
			ItemName: name, Gid: req.Gid, ThrowType: req.ThrowType,
			RetCode: -1, Ok: false,
			AtMs: m.Time.UnixMilli(),
		}
		if rec.AtMs == 0 {
			rec.AtMs = time.Now().UnixMilli()
		}
		if err := sc.AppendThrow(rec); err != nil {
			log.Printf("投掷落库失败: %v", err)
		} else {
			// 前端角色页据此刷新
			p.srv.Hub().Broadcast("throw", acc, map[string]any{
				"throwId": req.ThrowID, "itemConfId": req.ItemConfID,
				"itemName": name, "gapMs": rec.GapMs, "atMs": rec.AtMs,
			})
		}
		return true

	case scene.OpBeginThrowRsp:
		code, ok := scene.ParseBeginThrowRspRetCode(m.AppBody)
		if !ok {
			return true
		}
		// 响应只带 ret_code 与 throw_id(后者在 field2，实测与请求一致)，
		// 靠它对齐到刚落的行。取不到 throw_id 时就更新最近一行。
		tid, gotID := scene.ParseBeginThrowRspThrowID(m.AppBody)
		sc := p.st.For(acc)
		if gotID {
			if err := sc.SetThrowRetCode(tid, code, code == 0); err != nil {
				log.Printf("投掷响应回填失败: %v", err)
			}
		} else {
			if err := sc.SetThrowRetCodeLatest(code, code == 0); err != nil {
				log.Printf("投掷响应回填(最近行)失败: %v", err)
			}
		}
		return true
	}
	return false
}
