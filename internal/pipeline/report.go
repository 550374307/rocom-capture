package pipeline

import (
	"encoding/json"
	"log"

	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
	"github.com/whoisnian/rocom-parse/capture"
	"github.com/whoisnian/rocom-parse/gcp"
)

// 回顾(精灵报告)采集。
//
// 0x0253 全量下发每只精灵的报告(约 522 只、3 页),每页整页 upsert。
// 0x0255 回顾完成响应带 submit_pet_reward(累计可领洛克贝),只广播。
func (p *Pipeline) handleReport(m capture.Message, acc string) bool {
	if m.Direction == gcp.C2S {
		return false
	}
	switch m.Opcode {
	case scene.OpGetPetReportRsp:
		infos := scene.ParsePetReportRsp(m.AppBody)
		if len(infos) == 0 {
			return true
		}
		rows := make([]store.PetReportRow, 0, len(infos))
		for _, pi := range infos {
			rj, _ := json.Marshal(pi.Reports)
			rows = append(rows, store.PetReportRow{
				Gid: pi.Gid, ConfID: pi.ConfID, Reports: string(rj),
				Ratio: pi.Ratio, BaseCoin: pi.BaseCoin, TotalCoin: pi.TotalCoin,
			})
		}
		sc := p.st.For(acc)
		if err := sc.SetPetReports(rows); err != nil {
			log.Printf("回顾报告落库失败: %v", err)
		} else {
			p.srv.Hub().Broadcast("report", acc, map[string]any{"count": len(rows)})
		}
		return true

	case scene.OpFinishPetReportRsp:
		coin := scene.ParseFinishPetReportRsp(m.AppBody)
		log.Printf("用户 %s 回顾完成: 累计可领 %d 洛克贝", acc, coin)
		p.srv.Hub().Broadcast("report_done", acc, map[string]any{"coin": coin})
		return true
	}
	return false
}
